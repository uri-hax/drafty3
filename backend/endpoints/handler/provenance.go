package handler

import (
	"net/http"
	"sort"

	"github.com/labstack/echo/v4"

	"drafty3/store"
)

// provenance says who or what first entered a value. It's shown with every value, because readers weigh a
// value by where it came from. A person is never identified: only that it was a person.
type provenance struct {
	Kind   string `json:"kind"`           // person, agent, imported, system, or unknown
	Name   string `json:"name,omitempty"` // an agent's or system user's name, e.g. flagger-v1; never a person's
	Since  string `json:"since"`          // when the value was first entered, or made current
	idUser int64  // to tell whether two sessions are the same contributor; never sent
}

// provenanceKinds looks up who each session belongs to in the shared users db
func (h *Handler) provenanceKinds(sessions []int64) (map[int64]provenance, error) {
	found := map[int64]provenance{}
	if len(sessions) == 0 {
		return found, nil
	}

	var rows []struct {
		IDSession int64
		IDUser    int64
		Kind      string
		Name      *string
	}
	err := h.UsersDB.Raw(`
		SELECT s.idSession AS id_session, s.idUser AS id_user, u.kind, u.name
		FROM Session s JOIN "User" u ON u.idUser = s.idUser
		WHERE s.idSession IN ?`, sessions).Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	for _, r := range rows {
		p := provenance{Kind: "unknown", idUser: r.IDUser}
		name := ""
		if r.Name != nil {
			name = *r.Name
		}
		switch r.Kind {
		case store.KindHuman:
			p.Kind = "person"
		case store.KindAgent:
			p.Kind, p.Name = "agent", name
		case store.KindSystem:
			if name == "seed" {
				p.Kind = "imported"
			} else {
				p.Kind, p.Name = "system", name
			}
		}
		found[r.IDSession] = p
	}
	return found, nil
}

// cellProvenance is one cell's contributor kinds for the grid's icons
type cellProvenance struct {
	IDRow  int64    `json:"idRow"`
	Column string   `json:"column"`
	Kinds  []string `json:"kinds"` // person, agent, system: one each, sorted
}

// GetProvenance handles GET /provenance: for every cell holding a value that a person, agent, or system user
// made current, which kinds of contributor those were. Imported values are the unmarked baseline and are
// left out, so the answer stays small however large the table is.
func (h *Handler) GetProvenance(c echo.Context) error {
	// each current value is credited to whoever last made it current (an edit, a new row, or the import)
	var lines []struct {
		IDRow     int64
		Name      string
		IDSession int64
	}
	err := h.DB.Raw(`
		SELECT v.idRow AS id_row, c.name, COALESCE(i.idSession, v.idSession) AS id_session
		FROM CellValue v
		JOIN "Column" c ON c.idColumn = v.idColumn AND c.active = 1
		JOIN "Row" r ON r.idRow = v.idRow AND r.active = 1
		LEFT JOIN (SELECT idCellValue, MAX(idInteraction) AS lastUsed FROM Interaction
		           WHERE type IN (?, ?, ?) AND idCellValue IS NOT NULL GROUP BY idCellValue) u
		       ON u.idCellValue = v.idCellValue
		LEFT JOIN Interaction i ON i.idInteraction = u.lastUsed
		WHERE v.active = 1`,
		store.TypeEdit, store.TypeRowAdd, store.TypeSeed).Scan(&lines).Error
	if err != nil {
		return respondError(c, err)
	}

	seen := map[int64]bool{}
	sessions := []int64{}
	for _, l := range lines {
		if !seen[l.IDSession] {
			seen[l.IDSession] = true
			sessions = append(sessions, l.IDSession)
		}
	}
	who, err := h.provenanceKinds(sessions)
	if err != nil {
		return respondError(c, err)
	}

	type key struct {
		idRow  int64
		column string
	}
	kinds := map[key]map[string]bool{}
	for _, l := range lines {
		p, ok := who[l.IDSession]
		if !ok || p.Kind == "imported" || p.Kind == "unknown" {
			continue
		}
		k := key{l.IDRow, l.Name}
		if kinds[k] == nil {
			kinds[k] = map[string]bool{}
		}
		kinds[k][p.Kind] = true
	}

	out := make([]cellProvenance, 0, len(kinds))
	for k, set := range kinds {
		cell := cellProvenance{IDRow: k.idRow, Column: k.column}
		for kind := range set {
			cell.Kinds = append(cell.Kinds, kind)
		}
		sort.Strings(cell.Kinds)
		out = append(out, cell)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IDRow != out[j].IDRow {
			return out[i].IDRow < out[j].IDRow
		}
		return out[i].Column < out[j].Column
	})
	return c.JSON(http.StatusOK, out)
}
