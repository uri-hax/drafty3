package main

import (
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"

	"gorm.io/gorm"
	_ "modernc.org/sqlite"

	"drafty3/datasets"
	"drafty3/store"
)

// creates a new dataset db from a copy of an old one. The old db is only ever read, so it stays as an
// untouched archive. Row and column ids are kept, so history can be followed across the two: idUniqueID
// becomes idRow and idSuggestionType becomes idColumn with the same numbers.
//
// A current value that's missing from a list-only column's list has to be decided on, so by default the
// tool reports them and stops. Use --offlist add to put them on the list, or --offlist history to keep
// them as earlier values only.
func main() {
	oldPath := flag.String("old_db", "", "Path to a copy of the old dataset db")
	newPath := flag.String("new_db", "", "Path of the new dataset db")
	usersPath := flag.String("users_db", "", "Path to the users db")
	yamlPath := flag.String("yaml", "", "Path to the dataset yaml")
	offlist := flag.String("offlist", "", "What to do with current values missing from a list: add or history")
	flag.Parse()

	if *oldPath == "" || *newPath == "" || *usersPath == "" || *yamlPath == "" {
		log.Fatal("missing required --old_db, --new_db, --users_db, and --yaml flags")
	}
	if *offlist != "" && *offlist != "add" && *offlist != "history" {
		log.Fatal("--offlist must be add or history")
	}

	if err := run(*oldPath, *newPath, *usersPath, *yamlPath, *offlist); err != nil {
		log.Fatal(err)
	}
}

// oldColumn is a SuggestionType from the old db
type oldColumn struct {
	ID       int64
	Name     string
	Multi    bool
	ListOnly bool
	Public   bool
	Active   bool
	Allowed  map[string]bool
}

// seedValue is one distinct value a cell has held, gathered from the old suggestions
type seedValue struct {
	Value      string
	Active     bool
	Confidence int64
	FirstSeen  string
	Order      int64
}

func run(oldPath, newPath, usersPath, yamlPath, offlist string) error {
	if _, err := os.Stat(newPath); err == nil {
		return fmt.Errorf("%s already exists, not touching it", newPath)
	}
	if _, err := os.Stat(oldPath); err != nil {
		return err
	}

	// read-only, so the archive can't be changed by accident
	old, err := sql.Open("sqlite", "file:"+oldPath+"?mode=ro")
	if err != nil {
		return fmt.Errorf("open old db: %w", err)
	}
	defer old.Close()

	yamlColumns, err := datasets.ReadColumns(yamlPath)
	if err != nil {
		return err
	}

	columns, err := readOldColumns(old, yamlColumns)
	if err != nil {
		return err
	}

	rowActive, err := readOldRows(old)
	if err != nil {
		return err
	}

	cells, err := readOldValues(old, columns, rowActive)
	if err != nil {
		return err
	}

	// report current values missing from a list before creating anything
	missing := findOffList(columns, cells)
	if len(missing) > 0 && offlist == "" {
		names := make([]string, 0, len(missing))
		for name := range missing {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			values := make([]string, 0, len(missing[name]))
			for v := range missing[name] {
				values = append(values, v)
			}
			sort.Strings(values)
			fmt.Printf("%s: %d current values aren't on its list\n", name, len(values))
			for _, v := range values {
				fmt.Printf("  %s\n", v)
			}
		}
		return fmt.Errorf("decide what to do with these: rerun with --offlist add or --offlist history")
	}

	usersDB, err := store.OpenUsers(usersPath)
	if err != nil {
		return err
	}
	idSession, err := store.SystemSession(usersDB, "seed")
	if err != nil {
		return err
	}

	db, err := store.OpenDataset(newPath)
	if err != nil {
		return err
	}

	lines := 0
	err = db.Transaction(func(tx *gorm.DB) error {
		for _, col := range columns {
			if err := tx.Exec(`INSERT INTO "Column"(idColumn, name, isMultiValue, isListOnly, publicIssues, active) VALUES (?, ?, ?, ?, ?, ?)`,
				col.ID, col.Name, col.Multi, col.ListOnly, col.Public, col.Active).Error; err != nil {
				return fmt.Errorf("insert column %s: %w", col.Name, err)
			}
			if !col.ListOnly {
				continue
			}
			allowed := col.Allowed
			if offlist == "add" {
				for v := range missing[col.Name] {
					allowed[v] = true
				}
			}
			for v := range allowed {
				if err := tx.Exec(`INSERT INTO ColumnCellValues(idColumn, value) VALUES (?, ?)`, col.ID, v).Error; err != nil {
					return fmt.Errorf("insert list value: %w", err)
				}
			}
		}

		ids := make([]int64, 0, len(rowActive))
		for id := range rowActive {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			if err := tx.Exec(`INSERT INTO "Row"(idRow, active) VALUES (?, ?)`, id, rowActive[id]).Error; err != nil {
				return fmt.Errorf("insert row %d: %w", id, err)
			}
		}

		byID := map[int64]*oldColumn{}
		for i := range columns {
			byID[columns[i].ID] = &columns[i]
		}

		keys := make([][2]int64, 0, len(cells))
		for key := range cells {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i][0] != keys[j][0] {
				return keys[i][0] < keys[j][0]
			}
			return keys[i][1] < keys[j][1]
		})

		// each value gets a seed interaction, so its history has a starting point. They're written lowest
		// ranked first, so the old ranking survives as "most recently used" in the new system.
		for _, key := range keys {
			col := byID[key[1]]
			values := cells[key]
			sort.SliceStable(values, func(i, j int) bool {
				if values[i].Confidence != values[j].Confidence {
					return values[i].Confidence < values[j].Confidence
				}
				return values[i].Order < values[j].Order
			})

			for _, v := range values {
				active := v.Active
				// keeping an off-list value as history only
				if active && col.ListOnly && offlist == "history" && missing[col.Name][v.Value] {
					active = false
				}

				line := store.CellValue{
					IDRow:        key[0],
					IDColumn:     key[1],
					Value:        v.Value,
					Active:       boolInt(active),
					IsMultiValue: boolInt(col.Multi),
					IDSession:    idSession,
				}
				if err := tx.Omit("createdAt").Create(&line).Error; err != nil {
					return fmt.Errorf("row %d column %s value %q: %w", key[0], col.Name, v.Value, err)
				}
				if err := tx.Exec(`UPDATE CellValue SET createdAt = ? WHERE idCellValue = ?`, v.FirstSeen, line.IDCellValue).Error; err != nil {
					return err
				}
				if err := tx.Exec(`INSERT INTO Interaction(idSession, timestamp, type, idRow, idColumn, idCellValue) VALUES (?, ?, ?, ?, ?, ?)`,
					idSession, v.FirstSeen, store.TypeSeed, key[0], key[1], line.IDCellValue).Error; err != nil {
					return err
				}
				lines++
			}
		}
		return nil
	})
	if err != nil {
		os.Remove(newPath)
		return err
	}

	log.Printf("Seeded %s: %d rows, %d columns, %d cell value lines", newPath, len(rowActive), len(columns), lines)
	return nil
}

// readOldColumns reads every old column. Columns in the yaml are published; the rest are kept but
// retired, so nothing is lost and they can be published later by adding them to the yaml.
func readOldColumns(old *sql.DB, yamlColumns []datasets.Column) ([]oldColumn, error) {
	listed := map[string]datasets.Column{}
	for _, yc := range yamlColumns {
		listed[yc.Name] = yc
	}

	rows, err := old.Query(`SELECT idSuggestionType, name FROM SuggestionType WHERE name IS NOT NULL ORDER BY idSuggestionType`)
	if err != nil {
		return nil, fmt.Errorf("read old columns: %w", err)
	}
	defer rows.Close()

	var columns []oldColumn
	found := map[string]bool{}
	for rows.Next() {
		var col oldColumn
		if err := rows.Scan(&col.ID, &col.Name); err != nil {
			return nil, err
		}
		yc, published := listed[col.Name]
		col.Active = published
		col.Multi = published && yc.IsMultiValue()
		col.ListOnly = published && yc.IsListOnly()
		col.Public = !published || yc.AllowsPublicIssues()
		col.Allowed = map[string]bool{}
		found[col.Name] = true
		columns = append(columns, col)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for name := range listed {
		if !found[name] {
			return nil, fmt.Errorf("column %s in the yaml is not in the old db", name)
		}
	}

	// the old list of allowed values
	for i := range columns {
		if !columns[i].ListOnly {
			continue
		}
		listRows, err := old.Query(`SELECT value FROM SuggestionTypeValues WHERE idSuggestionType = ? AND active = 1`, columns[i].ID)
		if err != nil {
			return nil, fmt.Errorf("read list for %s: %w", columns[i].Name, err)
		}
		for listRows.Next() {
			var v sql.NullString
			if err := listRows.Scan(&v); err != nil {
				listRows.Close()
				return nil, err
			}
			if t := strings.TrimSpace(v.String); t != "" {
				columns[i].Allowed[t] = true
			}
		}
		listRows.Close()
	}
	return columns, nil
}

// readOldRows returns each row's active flag. Old values could exist with no UniqueId entry; those rows
// were never deleted, so they count as active.
func readOldRows(old *sql.DB) (map[int64]int64, error) {
	active := map[int64]int64{}

	rows, err := old.Query(`SELECT DISTINCT idUniqueID FROM Suggestions`)
	if err != nil {
		return nil, fmt.Errorf("read old rows: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		active[id] = 1
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	marks, err := old.Query(`SELECT idUniqueID, active FROM UniqueId`)
	if err != nil {
		return nil, fmt.Errorf("read old UniqueId: %w", err)
	}
	defer marks.Close()
	for marks.Next() {
		var id, a int64
		if err := marks.Scan(&id, &a); err != nil {
			return nil, err
		}
		active[id] = a
	}
	return active, marks.Err()
}

// readOldValues gathers each cell's distinct values. In multi-value columns, JSON lists and separate rows
// both become one line per value. In single-value columns only the highest-confidence active value stays
// current, matching what the old system published.
func readOldValues(old *sql.DB, columns []oldColumn, rowActive map[int64]int64) (map[[2]int64][]seedValue, error) {
	multi := map[int64]bool{}
	for _, col := range columns {
		multi[col.ID] = col.Multi
	}

	rows, err := old.Query(`
		SELECT idSuggestion, idUniqueID, idSuggestionType, suggestion, active, confidence, last_updated
		FROM Suggestions ORDER BY idSuggestion`)
	if err != nil {
		return nil, fmt.Errorf("read old suggestions: %w", err)
	}
	defer rows.Close()

	byCell := map[[2]int64]map[string]*seedValue{}
	// the best active blank per single-value cell: someone cleared the cell, so if it outranks every other
	// active value the cell stays empty, as the old system published it
	clearedAt := map[[2]int64]seedValue{}
	known := map[int64]bool{}
	for _, col := range columns {
		known[col.ID] = true
	}

	for rows.Next() {
		var idSuggestion, idRow, idColumn int64
		var suggestion sql.NullString
		var active, confidence sql.NullInt64
		var lastUpdated sql.NullString
		if err := rows.Scan(&idSuggestion, &idRow, &idColumn, &suggestion, &active, &confidence, &lastUpdated); err != nil {
			return nil, fmt.Errorf("scan old suggestion: %w", err)
		}
		if !known[idColumn] {
			continue
		}

		key := [2]int64{idRow, idColumn}
		if byCell[key] == nil {
			byCell[key] = map[string]*seedValue{}
		}

		values := splitValue(suggestion.String, multi[idColumn])
		if len(values) == 0 && !multi[idColumn] && active.Int64 == 1 {
			best, seen := clearedAt[key]
			if !seen || outranks(confidence.Int64, idSuggestion, best.Confidence, best.Order) {
				clearedAt[key] = seedValue{Confidence: confidence.Int64, Order: idSuggestion}
			}
		}

		for _, value := range values {
			seen := byCell[key][value]
			if seen == nil {
				seen = &seedValue{Value: value, FirstSeen: normalizeTime(lastUpdated.String), Order: idSuggestion}
				byCell[key][value] = seen
			}
			if active.Int64 == 1 {
				seen.Active = true
			}
			if confidence.Int64 >= seen.Confidence {
				seen.Confidence = confidence.Int64
			}
			if t := normalizeTime(lastUpdated.String); t < seen.FirstSeen {
				seen.FirstSeen = t
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	cells := make(map[[2]int64][]seedValue, len(byCell))
	for key, values := range byCell {
		list := make([]seedValue, 0, len(values))
		for _, v := range values {
			list = append(list, *v)
		}

		// keep one current value in a single-value cell: highest confidence, then newest
		if !multi[key[1]] {
			best := -1
			for i, v := range list {
				if !v.Active {
					continue
				}
				if best < 0 || outranks(v.Confidence, v.Order, list[best].Confidence, list[best].Order) {
					best = i
				}
			}
			if cleared, ok := clearedAt[key]; ok && best >= 0 &&
				outranks(cleared.Confidence, cleared.Order, list[best].Confidence, list[best].Order) {
				best = -1
			}
			for i := range list {
				list[i].Active = i == best
			}
		}
		cells[key] = list
	}
	return cells, nil
}

// outranks compares old suggestions: highest confidence, then newest
func outranks(confidence, order, otherConfidence, otherOrder int64) bool {
	if confidence != otherConfidence {
		return confidence > otherConfidence
	}
	return order > otherOrder
}

// splitValue cleans an old suggestion: quoted JSON strings are unwrapped, and in multi-value columns JSON
// lists are split into their values
func splitValue(raw string, isMulti bool) []string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}

	if isMulti && strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		var list []string
		if err := json.Unmarshal([]byte(s), &list); err == nil {
			out := make([]string, 0, len(list))
			for _, v := range list {
				if t := strings.TrimSpace(v); t != "" {
					out = append(out, t)
				}
			}
			return out
		}
	}

	var single string
	if err := json.Unmarshal([]byte(s), &single); err == nil {
		s = strings.TrimSpace(single)
		if s == "" {
			return nil
		}
	}
	return []string{s}
}

// normalizeTime converts old timestamps to the new format where possible, so they sort correctly
func normalizeTime(raw string) string {
	t := strings.TrimSpace(raw)
	if len(t) >= 19 {
		t = strings.Replace(t[:19], " ", "T", 1)
		return t + ".000Z"
	}
	return "1970-01-01T00:00:00.000Z"
}

// findOffList lists current values missing from a list-only column's list
func findOffList(columns []oldColumn, cells map[[2]int64][]seedValue) map[string]map[string]bool {
	byID := map[int64]oldColumn{}
	for _, col := range columns {
		byID[col.ID] = col
	}

	missing := map[string]map[string]bool{}
	for key, values := range cells {
		col := byID[key[1]]
		if !col.ListOnly {
			continue
		}
		for _, v := range values {
			if v.Active && !col.Allowed[v.Value] {
				if missing[col.Name] == nil {
					missing[col.Name] = map[string]bool{}
				}
				missing[col.Name][v.Value] = true
			}
		}
	}
	return missing
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
