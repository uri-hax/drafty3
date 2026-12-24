package handler

import (
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"

	"drafty3/store"
)

const maxValueLength = 2000

// valueError is a rule an edit broke, reported to the person rather than treated as a server failure
type valueError struct {
	status  int
	message string
}

func (e *valueError) Error() string { return e.message }

// conflictError means the cell changed since the person last saw it
var errConflict = &valueError{http.StatusConflict, "this cell has changed, please check the newest value"}

// loadColumn returns an active column
func loadColumn(db *gorm.DB, idColumn int64) (store.DataColumn, error) {
	var col store.DataColumn
	err := db.Where("idColumn = ? AND active = 1", idColumn).Take(&col).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return col, &valueError{http.StatusNotFound, "column not found"}
	}
	return col, err
}

// loadActiveRow makes sure a row exists and hasn't been deleted
func loadActiveRow(db *gorm.DB, idRow int64) error {
	var row store.DataRow
	err := db.Where("idRow = ? AND active = 1", idRow).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &valueError{http.StatusNotFound, "row not found"}
	}
	return err
}

// normalizeValue trims a value and applies the column's rules. List-only values must be on the list and
// take its spelling. In free-text multi-value columns a different letter case reuses the column's most
// common spelling, so "python" doesn't become a different language from "Python".
func normalizeValue(tx *gorm.DB, col store.DataColumn, raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", &valueError{http.StatusBadRequest, "value is empty"}
	}
	if len(value) > maxValueLength {
		return "", &valueError{http.StatusBadRequest, "value is too long"}
	}

	if col.IsListOnly == 1 {
		var listed []string
		err := tx.Table("ColumnCellValues").
			Where("idColumn = ? AND active = 1 AND value = ? COLLATE NOCASE", col.IDColumn, value).
			Pluck("value", &listed).Error
		if err != nil {
			return "", err
		}
		for _, v := range listed {
			if v == value {
				return v, nil
			}
		}
		if len(listed) == 0 {
			return "", &valueError{http.StatusBadRequest, "value is not allowed for this column"}
		}
		return listed[0], nil
	}

	if col.IsMultiValue == 1 {
		var spelling []string
		err := tx.Table("CellValue").
			Where("idColumn = ? AND active = 1 AND value = ? COLLATE NOCASE", col.IDColumn, value).
			Group("value").Order("COUNT(*) DESC, value").Limit(1).
			Pluck("value", &spelling).Error
		if err != nil {
			return "", err
		}
		if len(spelling) == 1 {
			return spelling[0], nil
		}
	}

	return value, nil
}

// activateValue makes a value current in a cell, reusing its line if the cell has held it before.
// Returns false if it was already current.
func activateValue(tx *gorm.DB, who actor, col store.DataColumn, idRow int64, value string) (store.CellValue, bool, error) {
	var line store.CellValue
	err := tx.Where("idRow = ? AND idColumn = ? AND value = ?", idRow, col.IDColumn, value).Take(&line).Error
	if err == nil {
		if line.Active == 1 {
			return line, false, nil
		}
		if err := tx.Model(&store.CellValue{}).Where("idCellValue = ?", line.IDCellValue).Update("active", 1).Error; err != nil {
			return line, false, friendlyDBError(err)
		}
		line.Active = 1
		return line, true, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return line, false, err
	}

	line = store.CellValue{
		IDRow:        idRow,
		IDColumn:     col.IDColumn,
		Value:        value,
		Active:       1,
		IsMultiValue: col.IsMultiValue,
		IDSession:    who.SessionID,
	}
	if err := tx.Create(&line).Error; err != nil {
		return line, false, friendlyDBError(err)
	}
	return line, true, nil
}

func deactivateValue(tx *gorm.DB, idCellValue int64) error {
	return tx.Model(&store.CellValue{}).Where("idCellValue = ?", idCellValue).Update("active", 0).Error
}

// friendlyDBError turns the database's own rule violations into errors the person can act on
func friendlyDBError(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "value is not allowed"):
		return &valueError{http.StatusBadRequest, "value is not allowed for this column"}
	case strings.Contains(msg, "UNIQUE constraint failed"):
		return errConflict
	case strings.Contains(msg, "FOREIGN KEY constraint failed"):
		return &valueError{http.StatusBadRequest, "row, column, or value doesn't exist"}
	case strings.Contains(msg, "CHECK constraint failed"):
		return &valueError{http.StatusBadRequest, "invalid data"}
	}
	return err
}

// recordEdit logs one change to one value
func recordEdit(tx *gorm.DB, who actor, interactionType string, idRow, idColumn, idCellValue int64, details map[string]any) error {
	return tx.Omit("timestamp").Create(&store.Interaction{
		IDSession:   who.SessionID,
		Type:        interactionType,
		IDRow:       &idRow,
		IDColumn:    &idColumn,
		IDCellValue: &idCellValue,
		Details:     store.Details(details),
	}).Error
}

// editRequest is one change to one value in a cell.
//   - single-value column: Value sets it (empty or Remove clears it), Seen is the value the person was shown
//   - multi-value column: Value alone adds, Target plus Value replaces that line, Target plus Remove removes it
type editRequest struct {
	IDRow    int64   `json:"idRow"`
	IDColumn int64   `json:"idColumn"`
	Value    *string `json:"value"`
	Target   *int64  `json:"target"`
	Remove   bool    `json:"remove"`
	Seen     *string `json:"seen"`
	UndoOf   *int64  `json:"undoOf"` // the edit this undoes, so an immediate undo can be left out of counts
}

// applyEdit makes the change in one transaction: a value change and its log entry can't happen separately.
// Returns false if nothing needed to change.
func applyEdit(tx *gorm.DB, who actor, req editRequest) (bool, error) {
	if err := loadActiveRow(tx, req.IDRow); err != nil {
		return false, err
	}
	col, err := loadColumn(tx, req.IDColumn)
	if err != nil {
		return false, err
	}

	details := map[string]any{}
	if req.UndoOf != nil {
		details["undoOf"] = *req.UndoOf
	}

	if col.IsMultiValue == 1 {
		return applyMultiValueEdit(tx, who, col, req, details)
	}
	return applySingleValueEdit(tx, who, col, req, details)
}

func applySingleValueEdit(tx *gorm.DB, who actor, col store.DataColumn, req editRequest, details map[string]any) (bool, error) {
	var current *store.CellValue
	var found store.CellValue
	err := tx.Where("idRow = ? AND idColumn = ? AND active = 1", req.IDRow, col.IDColumn).Take(&found).Error
	if err == nil {
		current = &found
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, err
	}

	// refuse the save if the person was looking at a value that's since changed
	if req.Seen != nil {
		shown := strings.TrimSpace(*req.Seen)
		if (current == nil && shown != "") || (current != nil && current.Value != shown) {
			return false, errConflict
		}
	}

	raw := ""
	if req.Value != nil && !req.Remove {
		raw = strings.TrimSpace(*req.Value)
	}

	// clearing the cell
	if raw == "" {
		if current == nil {
			return false, nil
		}
		if err := deactivateValue(tx, current.IDCellValue); err != nil {
			return false, err
		}
		details["removed"] = true
		return true, recordEdit(tx, who, store.TypeEdit, req.IDRow, col.IDColumn, current.IDCellValue, details)
	}

	value, err := normalizeValue(tx, col, raw)
	if err != nil {
		return false, err
	}
	if current != nil && current.Value == value {
		return false, nil
	}

	if current != nil {
		if err := deactivateValue(tx, current.IDCellValue); err != nil {
			return false, err
		}
		details["replaces"] = current.IDCellValue
	}
	line, _, err := activateValue(tx, who, col, req.IDRow, value)
	if err != nil {
		return false, err
	}
	return true, recordEdit(tx, who, store.TypeEdit, req.IDRow, col.IDColumn, line.IDCellValue, details)
}

func applyMultiValueEdit(tx *gorm.DB, who actor, col store.DataColumn, req editRequest, details map[string]any) (bool, error) {
	// removing or replacing a line someone else already changed is a conflict
	var target *store.CellValue
	if req.Target != nil {
		var found store.CellValue
		err := tx.Where("idCellValue = ? AND idRow = ? AND idColumn = ?", *req.Target, req.IDRow, col.IDColumn).Take(&found).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, &valueError{http.StatusNotFound, "value not found in this cell"}
		}
		if err != nil {
			return false, err
		}
		if found.Active == 0 {
			return false, errConflict
		}
		target = &found
	}

	if req.Remove {
		if target == nil {
			return false, &valueError{http.StatusBadRequest, "choose a value to remove"}
		}
		if err := deactivateValue(tx, target.IDCellValue); err != nil {
			return false, err
		}
		details["removed"] = true
		return true, recordEdit(tx, who, store.TypeEdit, req.IDRow, col.IDColumn, target.IDCellValue, details)
	}

	if req.Value == nil {
		return false, &valueError{http.StatusBadRequest, "value is required"}
	}
	value, err := normalizeValue(tx, col, *req.Value)
	if err != nil {
		return false, err
	}
	if target != nil && target.Value == value {
		return false, nil
	}

	if target != nil {
		if err := deactivateValue(tx, target.IDCellValue); err != nil {
			return false, err
		}
		details["replaces"] = target.IDCellValue
	}

	line, changed, err := activateValue(tx, who, col, req.IDRow, value)
	if err != nil {
		return false, err
	}
	// adding a value that's already in the cell changes nothing, unless it also replaced another
	if !changed && target == nil {
		return false, nil
	}
	return true, recordEdit(tx, who, store.TypeEdit, req.IDRow, col.IDColumn, line.IDCellValue, details)
}

// CreateEdit handles POST /edits
func (h *Handler) CreateEdit(c echo.Context) error {
	who, err := getHuman(c)
	if err != nil {
		return respondError(c, err)
	}

	var req editRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, echo.Map{"error": "invalid request"})
	}
	if req.IDRow == 0 || req.IDColumn == 0 {
		return c.JSON(http.StatusBadRequest, echo.Map{"error": "idRow and idColumn are required"})
	}

	var changed bool
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		var txErr error
		changed, txErr = applyEdit(tx, who, req)
		return txErr
	})

	// a refused edit still returns the cell, so the person sees what it holds now
	if err != nil {
		var vErr *valueError
		if errors.As(err, &vErr) && vErr.status == http.StatusConflict {
			cell, cellErr := h.loadCell(req.IDRow, req.IDColumn)
			if cellErr != nil {
				return respondError(c, cellErr)
			}
			return c.JSON(http.StatusConflict, echo.Map{"error": vErr.message, "cell": cell})
		}
		return respondError(c, err)
	}

	cell, err := h.loadCell(req.IDRow, req.IDColumn)
	if err != nil {
		return respondError(c, err)
	}

	// the id of the edit lets the client offer an undo
	var idEdit int64
	if changed {
		h.DB.Model(&store.Interaction{}).
			Where("idSession = ? AND type = ? AND idRow = ? AND idColumn = ?", who.SessionID, store.TypeEdit, req.IDRow, req.IDColumn).
			Select("MAX(idInteraction)").Scan(&idEdit)
	}
	return c.JSON(http.StatusOK, echo.Map{"changed": changed, "idEdit": idEdit, "cell": cell})
}

// newRowRequest holds a new row's values by column id; multi-value columns can have several
type newRowRequest struct {
	Values map[int64][]string `json:"values"`
}

// CreateRow handles POST /rows. Each value is logged as its own row_add, since each is a data point.
func (h *Handler) CreateRow(c echo.Context) error {
	who, err := getHuman(c)
	if err != nil {
		return respondError(c, err)
	}

	var req newRowRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, echo.Map{"error": "invalid request"})
	}

	var idRow int64
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		row := store.DataRow{Active: 1}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		idRow = row.IDRow

		// a stable order keeps ids predictable
		idColumns := make([]int64, 0, len(req.Values))
		for idColumn := range req.Values {
			idColumns = append(idColumns, idColumn)
		}
		sort.Slice(idColumns, func(i, j int) bool { return idColumns[i] < idColumns[j] })

		added := 0
		for _, idColumn := range idColumns {
			col, err := loadColumn(tx, idColumn)
			if err != nil {
				return err
			}

			values := req.Values[idColumn]
			if col.IsMultiValue == 0 && len(values) > 1 {
				return &valueError{http.StatusBadRequest, col.Name + " can only have one value"}
			}

			for _, raw := range values {
				if strings.TrimSpace(raw) == "" {
					continue
				}
				value, err := normalizeValue(tx, col, raw)
				if err != nil {
					return &valueError{http.StatusBadRequest, col.Name + ": " + err.Error()}
				}
				line, changed, err := activateValue(tx, who, col, idRow, value)
				if err != nil {
					return err
				}
				if !changed {
					continue
				}
				if err := recordEdit(tx, who, store.TypeRowAdd, idRow, idColumn, line.IDCellValue, nil); err != nil {
					return err
				}
				added++
			}
		}

		if added == 0 {
			return &valueError{http.StatusBadRequest, "a new row needs at least one value"}
		}
		return nil
	})
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusCreated, echo.Map{"idRow": idRow})
}

// DeleteRow handles POST /rows/:id/delete. The row's values stay as they were, so its history is complete.
func (h *Handler) DeleteRow(c echo.Context) error {
	who, err := getHuman(c)
	if err != nil {
		return respondError(c, err)
	}

	idRow, err := paramID(c, "id")
	if err != nil {
		return respondError(c, err)
	}

	var req struct {
		Comment string `json:"comment"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, echo.Map{"error": "invalid request"})
	}
	comment := strings.TrimSpace(req.Comment)
	if comment == "" {
		return c.JSON(http.StatusBadRequest, echo.Map{"error": "say why this row should be deleted"})
	}

	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := loadActiveRow(tx, idRow); err != nil {
			return err
		}
		if err := tx.Model(&store.DataRow{}).Where("idRow = ?", idRow).Update("active", 0).Error; err != nil {
			return err
		}
		return tx.Omit("timestamp").Create(&store.Interaction{
			IDSession: who.SessionID,
			Type:      store.TypeRowDelete,
			IDRow:     &idRow,
			Details:   store.Details(map[string]any{"comment": comment}),
		}).Error
	})
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusOK, echo.Map{"idRow": idRow})
}
