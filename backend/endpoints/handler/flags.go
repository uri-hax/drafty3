package handler

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"

	"drafty3/store"
)

// flags become public github issues automatically, so each user can only raise so many
const (
	humanFlagsPerHour = 20
	agentFlagsPerHour = 100
	maxFlagTextLength = 2000
)

// flagRequest flags a row (no IDColumn), a cell, or one value in a cell (IDCellValue)
type flagRequest struct {
	IDRow          int64   `json:"idRow"`
	IDColumn       *int64  `json:"idColumn"`
	IDCellValue    *int64  `json:"idCellValue"`
	Reason         string  `json:"reason"`
	Source         *string `json:"source"`
	SuggestedValue *string `json:"suggestedValue"`
	Reviewer       string  `json:"reviewer"` // human, ai, or either: always chosen, never assumed
}

// CreateFlag handles POST /flags, the one write open to both people and agents
func (h *Handler) CreateFlag(c echo.Context) error {
	who, err := getActor(c)
	if err != nil {
		return respondError(c, err)
	}

	var req flagRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, echo.Map{"error": "invalid request"})
	}

	req.Reason = strings.TrimSpace(req.Reason)
	req.Source = trimOptional(req.Source)
	req.SuggestedValue = trimOptional(req.SuggestedValue)

	if req.IDRow == 0 {
		return c.JSON(http.StatusBadRequest, echo.Map{"error": "idRow is required"})
	}
	if req.Reason == "" {
		return c.JSON(http.StatusBadRequest, echo.Map{"error": "say what's wrong, this starts a public conversation"})
	}
	if !store.IsReviewer(req.Reviewer) {
		return c.JSON(http.StatusBadRequest, echo.Map{"error": "choose who should review this: human, ai, or either"})
	}
	for _, text := range []*string{&req.Reason, req.Source, req.SuggestedValue} {
		if text != nil && len(*text) > maxFlagTextLength {
			return c.JSON(http.StatusBadRequest, echo.Map{"error": "text is too long"})
		}
	}
	// a reviewer can't check an agent's claim without evidence
	if who.Kind == store.KindAgent && req.Source == nil {
		return c.JSON(http.StatusBadRequest, echo.Map{"error": "agents must give a source"})
	}

	allowed, err := h.underFlagLimit(who)
	if err != nil {
		return respondError(c, err)
	}
	if !allowed {
		return c.JSON(http.StatusTooManyRequests, echo.Map{"error": "too many flags, please try again later"})
	}

	var flag store.Flag
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := loadActiveRow(tx, req.IDRow); err != nil {
			return err
		}

		idCellValue, err := resolveFlaggedValue(tx, req)
		if err != nil {
			return err
		}

		interaction := store.Interaction{
			IDSession:   who.SessionID,
			Type:        store.TypeFlagRaise,
			IDRow:       &req.IDRow,
			IDColumn:    req.IDColumn,
			IDCellValue: idCellValue,
		}
		if err := tx.Omit("timestamp").Create(&interaction).Error; err != nil {
			return err
		}

		flag = store.Flag{
			IDInteraction:  interaction.IDInteraction,
			IDRow:          req.IDRow,
			IDColumn:       req.IDColumn,
			IDCellValue:    idCellValue,
			Reason:         req.Reason,
			Source:         req.Source,
			SuggestedValue: req.SuggestedValue,
			Reviewer:       &req.Reviewer,
		}
		return tx.Create(&flag).Error
	})
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusCreated, flag)
}

// resolveFlaggedValue works out which value a flag is about: the one asked for, or the current value
// of a single-value cell, so someone flagging a cell never has to choose
func resolveFlaggedValue(tx *gorm.DB, req flagRequest) (*int64, error) {
	if req.IDColumn == nil {
		if req.IDCellValue != nil {
			return nil, &valueError{http.StatusBadRequest, "a flag on a value needs its column"}
		}
		return nil, nil
	}

	col, err := loadColumn(tx, *req.IDColumn)
	if err != nil {
		return nil, err
	}

	if req.IDCellValue != nil {
		var line store.CellValue
		err := tx.Where("idCellValue = ? AND idRow = ? AND idColumn = ?", *req.IDCellValue, req.IDRow, col.IDColumn).Take(&line).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, &valueError{http.StatusBadRequest, "that value isn't in this cell"}
		}
		if err != nil {
			return nil, err
		}
		return &line.IDCellValue, nil
	}

	if col.IsMultiValue == 1 {
		return nil, nil
	}

	var line store.CellValue
	err = tx.Where("idRow = ? AND idColumn = ? AND active = 1", req.IDRow, col.IDColumn).Take(&line).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &line.IDCellValue, nil
}

// underFlagLimit counts the flags a user raised in the last hour, across their sessions
func (h *Handler) underFlagLimit(who actor) (bool, error) {
	limit := int64(humanFlagsPerHour)
	if who.Kind == store.KindAgent {
		limit = agentFlagsPerHour
	}

	since := store.Stamp(time.Now().Add(-time.Hour))

	var sessions []int64
	err := h.UsersDB.Model(&store.Session{}).
		Where(`idUser = ? AND "end" >= ?`, who.UserID, since).
		Pluck("idSession", &sessions).Error
	if err != nil {
		return false, err
	}

	var count int64
	err = h.DB.Model(&store.Interaction{}).
		Where("type = ? AND timestamp >= ? AND idSession IN ?", store.TypeFlagRaise, since, sessions).
		Count(&count).Error
	return count < limit, err
}

// GetFlags handles GET /flags, optionally for one row or cell
func (h *Handler) GetFlags(c echo.Context) error {
	query := h.DB.Model(&store.Flag{}).Order("idFlag DESC").Limit(500)
	if idRow := c.QueryParam("idRow"); idRow != "" {
		query = query.Where("idRow = ?", idRow)
	}
	if idColumn := c.QueryParam("idColumn"); idColumn != "" {
		query = query.Where("idColumn = ?", idColumn)
	}

	flags := []store.Flag{}
	if err := query.Find(&flags).Error; err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusOK, h.flagViews(flags))
}

func trimOptional(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}
