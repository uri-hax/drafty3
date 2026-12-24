// Package handler holds the API routes for one dataset and the shared users db.
package handler

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"

	"drafty3/store"
)

// how far back GET /changes looks: longer than the csv takes to rebuild and reach the site
const recentChangesWindow = 24 * time.Hour

// the interaction types a browser may log directly; edits and flags have their own routes
var loggableTypes = map[string]bool{
	store.TypeVisit:      true,
	store.TypeClick:      true,
	store.TypeSearch:     true,
	store.TypeSort:       true,
	store.TypeWebSearch:  true,
	store.TypeAIRequest:  true,
	store.TypeAIWish:     true,
	store.TypeEditCancel: true,
}

// what a cancelled change would have done, and why it wasn't saved
var (
	cancelActions = map[string]bool{"set": true, "clear": true, "add": true, "remove": true, "replace": true}
	cancelReasons = map[string]bool{"cancel": true, "replaced": true, "closed": true}
)

// checkEditCancel keeps an edit_cancel's details to a known shape and size
func checkEditCancel(details map[string]any) string {
	for key, allowed := range map[string]map[string]bool{"action": cancelActions, "reason": cancelReasons} {
		s, ok := details[key].(string)
		if !ok || !allowed[s] {
			return key + " is missing or unknown"
		}
	}
	for _, key := range []string{"value", "from"} {
		if v, ok := details[key]; ok && v != nil {
			s, isText := v.(string)
			if !isText || len(s) > maxFlagTextLength {
				return key + " must be text of at most 2000 characters"
			}
		}
	}
	return ""
}

// how much an AI assistant may do on its own, in the ai_wish answers
var aiAutonomyLevels = map[string]bool{"answer": true, "suggest": true, "act_undoable": true, "autonomous": true}

// checkAIWish keeps the free-text answers to the Ask AI questions to a known shape and size
func checkAIWish(details map[string]any) string {
	answered := false
	for _, key := range []string{"want", "why"} {
		v, ok := details[key]
		if !ok || v == nil {
			continue
		}
		s, isText := v.(string)
		if !isText || len(s) > maxFlagTextLength {
			return key + " must be text of at most 2000 characters"
		}
		if strings.TrimSpace(s) != "" {
			answered = true
		}
	}
	if v, ok := details["autonomy"]; ok && v != nil {
		s, isText := v.(string)
		if !isText || !aiAutonomyLevels[s] {
			return "autonomy must be answer, suggest, act_undoable, or autonomous"
		}
		answered = true
	}
	if !answered {
		return "answer at least one question"
	}
	return ""
}

// Handler serves one dataset
type Handler struct {
	DB      *gorm.DB
	UsersDB *gorm.DB
	// IssueRepo is the public "owner/name" repo flags become issues in, used to link to them
	IssueRepo string
}

// respondError sends rule violations back as they are and hides anything unexpected
func respondError(c echo.Context, err error) error {
	var vErr *valueError
	if errors.As(err, &vErr) {
		return c.JSON(vErr.status, echo.Map{"error": vErr.message})
	}
	var httpErr *echo.HTTPError
	if errors.As(err, &httpErr) {
		return c.JSON(httpErr.Code, echo.Map{"error": httpErr.Message})
	}
	var friendly *valueError
	if errors.As(friendlyDBError(err), &friendly) {
		return c.JSON(friendly.status, echo.Map{"error": friendly.message})
	}
	c.Logger().Errorf("%s %s: %v", c.Request().Method, c.Request().URL.Path, err)
	return c.JSON(http.StatusInternalServerError, echo.Map{"error": "something went wrong"})
}

func paramID(c echo.Context, name string) (int64, error) {
	id, err := strconv.ParseInt(c.Param(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, &valueError{http.StatusBadRequest, "invalid " + name}
	}
	return id, nil
}

// HealthCheck handles GET /health
func HealthCheck(c echo.Context) error {
	return c.JSON(http.StatusOK, echo.Map{"status": "healthy"})
}

// GetColumns handles GET /columns
func (h *Handler) GetColumns(c echo.Context) error {
	columns := []store.DataColumn{}
	if err := h.DB.Where("active = 1").Order("idColumn").Find(&columns).Error; err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusOK, columns)
}

// GetColumnValues handles GET /columns/:id/values: a list-only column's allowed values, or for any other
// column the values already in use, as suggestions
func (h *Handler) GetColumnValues(c echo.Context) error {
	idColumn, err := paramID(c, "id")
	if err != nil {
		return respondError(c, err)
	}

	col, err := loadColumn(h.DB, idColumn)
	if err != nil {
		return respondError(c, err)
	}

	values := []string{}
	table := "CellValue"
	if col.IsListOnly == 1 {
		table = "ColumnCellValues"
	}
	err = h.DB.Table(table).
		Where("idColumn = ? AND active = 1", idColumn).
		Distinct("value").Order("value").Limit(5000).
		Pluck("value", &values).Error
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusOK, echo.Map{"isListOnly": col.IsListOnly == 1, "values": values})
}

// valueLine is one value shown in the cell panel
type valueLine struct {
	IDCellValue int64      `json:"idCellValue"`
	Value       string     `json:"value"`
	IsAllowed   bool       `json:"isAllowed"`
	AddedBy     provenance `json:"addedBy"`
	// who last made a current value current, when that's someone other than who first entered it, e.g.
	// switching a cell back to an earlier value
	MadeCurrentBy *provenance `json:"madeCurrentBy,omitempty"`
}

// flagView is a flag plus a link to its public conversation, once the issue exists
type flagView struct {
	store.Flag
	IssueURL string `json:"issueUrl,omitempty"`
}

// cellView is everything the cell panel needs
type cellView struct {
	IDRow    int64       `json:"idRow"`
	IDColumn int64       `json:"idColumn"`
	Current  []valueLine `json:"current"`
	Earlier  []valueLine `json:"earlier"`
	Flags    []flagView  `json:"flags"`
}

func (h *Handler) flagViews(flags []store.Flag) []flagView {
	views := make([]flagView, 0, len(flags))
	for _, f := range flags {
		view := flagView{Flag: f}
		if f.GithubIssue != nil && h.IssueRepo != "" {
			view.IssueURL = fmt.Sprintf("https://github.com/%s/issues/%d", h.IssueRepo, *f.GithubIssue)
		}
		views = append(views, view)
	}
	return views
}

// loadCell reads a cell's current values, its earlier values with the most recently used first, and the
// flags on it or its row
func (h *Handler) loadCell(idRow, idColumn int64) (cellView, error) {
	view := cellView{IDRow: idRow, IDColumn: idColumn, Current: []valueLine{}, Earlier: []valueLine{}}

	col, err := loadColumn(h.DB, idColumn)
	if err != nil {
		return view, err
	}
	var row store.DataRow
	if err := h.DB.Where("idRow = ?", idRow).Take(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return view, &valueError{http.StatusNotFound, "row not found"}
		}
		return view, err
	}

	var lines []struct {
		IDCellValue int64
		Value       string
		Active      int64
		IsAllowed   int64
		IDSession   int64
		CreatedAt   string
		SetSession  *int64
		SetAt       *string
	}
	err = h.DB.Raw(`
		SELECT v.idCellValue AS id_cell_value, v.value, v.active, v.idSession AS id_session, v.createdAt AS created_at,
		       li.idSession AS set_session, li.timestamp AS set_at,
		       (c.isListOnly = 0 OR EXISTS (
		          SELECT 1 FROM ColumnCellValues a
		          WHERE a.idColumn = v.idColumn AND a.value = v.value AND a.active = 1)) AS is_allowed
		FROM CellValue v
		JOIN "Column" c ON c.idColumn = v.idColumn
		LEFT JOIN (SELECT idCellValue, MAX(idInteraction) AS lastUsed FROM Interaction
		           WHERE idRow = ? AND idColumn = ? AND type IN (?, ?, ?) GROUP BY idCellValue) u
		       ON u.idCellValue = v.idCellValue
		LEFT JOIN Interaction li ON li.idInteraction = u.lastUsed
		WHERE v.idRow = ? AND v.idColumn = ?
		ORDER BY u.lastUsed DESC, v.idCellValue DESC`,
		idRow, idColumn, store.TypeEdit, store.TypeRowAdd, store.TypeSeed, idRow, idColumn).
		Scan(&lines).Error
	if err != nil {
		return view, err
	}

	sessions := make([]int64, 0, len(lines))
	for _, line := range lines {
		sessions = append(sessions, line.IDSession)
		if line.SetSession != nil {
			sessions = append(sessions, *line.SetSession)
		}
	}
	who, err := h.provenanceKinds(sessions)
	if err != nil {
		return view, err
	}

	for _, line := range lines {
		added, ok := who[line.IDSession]
		if !ok {
			added = provenance{Kind: "unknown"}
		}
		added.Since = line.CreatedAt
		item := valueLine{IDCellValue: line.IDCellValue, Value: line.Value, IsAllowed: line.IsAllowed == 1, AddedBy: added}
		// for an earlier value the last interaction may be its removal, so this is only for current ones
		if line.Active == 1 && line.SetSession != nil && line.SetAt != nil {
			if set, ok := who[*line.SetSession]; ok && set.idUser != added.idUser {
				set.Since = *line.SetAt
				item.MadeCurrentBy = &set
			}
		}
		if line.Active == 1 {
			view.Current = append(view.Current, item)
		} else {
			view.Earlier = append(view.Earlier, item)
		}
	}
	sort.Slice(view.Current, func(i, j int) bool { return view.Current[i].Value < view.Current[j].Value })

	var flags []store.Flag
	err = h.DB.Where("idRow = ? AND (idColumn = ? OR idColumn IS NULL)", idRow, col.IDColumn).
		Order("idFlag DESC").Limit(50).Find(&flags).Error
	if err != nil {
		return view, err
	}
	view.Flags = h.flagViews(flags)

	return view, nil
}

// GetCell handles GET /cells/:row/:column
func (h *Handler) GetCell(c echo.Context) error {
	idRow, err := paramID(c, "row")
	if err != nil {
		return respondError(c, err)
	}
	idColumn, err := paramID(c, "column")
	if err != nil {
		return respondError(c, err)
	}

	cell, err := h.loadCell(idRow, idColumn)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusOK, cell)
}

// GetChanges handles GET /changes: the current state of every row changed recently. The grid loads from
// a csv rebuilt on a schedule, so the app applies this on top and people see edits right away.
func (h *Handler) GetChanges(c echo.Context) error {
	since := store.Stamp(time.Now().Add(-recentChangesWindow))

	var rowIDs []int64
	err := h.DB.Model(&store.Interaction{}).
		Where("type IN ? AND timestamp >= ? AND idRow IS NOT NULL",
			[]string{store.TypeEdit, store.TypeRowAdd, store.TypeRowDelete}, since).
		Distinct("idRow").Limit(5000).
		Pluck("idRow", &rowIDs).Error
	if err != nil {
		return respondError(c, err)
	}

	type changedRow struct {
		IDRow  int64               `json:"idRow"`
		Active bool                `json:"active"`
		Cells  map[string][]string `json:"cells"`
	}
	changed := map[int64]*changedRow{}

	if len(rowIDs) > 0 {
		var rows []store.DataRow
		if err := h.DB.Where("idRow IN ?", rowIDs).Find(&rows).Error; err != nil {
			return respondError(c, err)
		}
		for _, row := range rows {
			changed[row.IDRow] = &changedRow{IDRow: row.IDRow, Active: row.Active == 1, Cells: map[string][]string{}}
		}

		var values []struct {
			IDRow int64
			Name  string
			Value string
		}
		err = h.DB.Raw(`
			SELECT v.idRow AS id_row, c.name, v.value
			FROM CellValue v JOIN "Column" c ON c.idColumn = v.idColumn
			WHERE v.active = 1 AND c.active = 1 AND v.idRow IN ?
			ORDER BY v.value`, rowIDs).Scan(&values).Error
		if err != nil {
			return respondError(c, err)
		}
		for _, v := range values {
			if row := changed[v.IDRow]; row != nil {
				row.Cells[v.Name] = append(row.Cells[v.Name], v.Value)
			}
		}
	}

	out := make([]*changedRow, 0, len(changed))
	for _, row := range changed {
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IDRow < out[j].IDRow })
	return c.JSON(http.StatusOK, out)
}

// interactionRequest logs something a person did that doesn't change data
type interactionRequest struct {
	Type     string         `json:"type"`
	IDRow    *int64         `json:"idRow"`
	IDColumn *int64         `json:"idColumn"`
	Details  map[string]any `json:"details"`
}

// CreateInteraction handles POST /interactions
func (h *Handler) CreateInteraction(c echo.Context) error {
	who, err := getHuman(c)
	if err != nil {
		return respondError(c, err)
	}

	var req interactionRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, echo.Map{"error": "invalid request"})
	}
	if !loggableTypes[req.Type] {
		return c.JSON(http.StatusBadRequest, echo.Map{"error": "unknown interaction type"})
	}
	if req.Type == store.TypeAIWish {
		if problem := checkAIWish(req.Details); problem != "" {
			return c.JSON(http.StatusBadRequest, echo.Map{"error": problem})
		}
	}
	if req.Type == store.TypeEditCancel {
		if req.IDRow == nil || req.IDColumn == nil {
			return c.JSON(http.StatusBadRequest, echo.Map{"error": "a cancelled change needs its cell"})
		}
		if problem := checkEditCancel(req.Details); problem != "" {
			return c.JSON(http.StatusBadRequest, echo.Map{"error": problem})
		}
	}

	interaction := store.Interaction{
		IDSession: who.SessionID,
		Type:      req.Type,
		IDRow:     req.IDRow,
		IDColumn:  req.IDColumn,
		Details:   store.Details(req.Details),
	}

	// a click on a single-value cell records which version of the cell the person was looking at
	if req.Type == store.TypeClick && req.IDRow != nil && req.IDColumn != nil {
		var ids []int64
		err := h.DB.Model(&store.CellValue{}).
			Where("idRow = ? AND idColumn = ? AND active = 1 AND isMultiValue = 0", *req.IDRow, *req.IDColumn).
			Limit(1).Pluck("idCellValue", &ids).Error
		if err != nil {
			return respondError(c, err)
		}
		if len(ids) == 1 {
			interaction.IDCellValue = &ids[0]
		}
	}

	if err := h.DB.Omit("timestamp").Create(&interaction).Error; err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusCreated, echo.Map{"idInteraction": interaction.IDInteraction})
}

// RegisterRoutes adds one dataset's routes
func (h *Handler) RegisterRoutes(api *echo.Group) {
	api.GET("/health", HealthCheck)
	api.GET("/columns", h.GetColumns)
	api.GET("/columns/:id/values", h.GetColumnValues)
	api.GET("/cells/:row/:column", h.GetCell)
	api.GET("/changes", h.GetChanges)
	api.GET("/provenance", h.GetProvenance)
	api.GET("/flags", h.GetFlags)

	api.POST("/edits", h.CreateEdit)
	api.POST("/rows", h.CreateRow)
	api.POST("/rows/:id/delete", h.DeleteRow)
	api.POST("/interactions", h.CreateInteraction)
	api.POST("/flags", h.CreateFlag)
}
