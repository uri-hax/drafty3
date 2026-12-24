package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"

	"drafty3/store"
)

// column ids in the test dataset
const (
	colName     = 1 // single value, free text
	colUniv     = 2 // single value, from a list
	colSubField = 3 // many values, from a list
	colLangs    = 4 // many values, free text
)

type env struct {
	t     *testing.T
	e     *echo.Echo
	db    *gorm.DB
	users *gorm.DB
}

func setup(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()

	yaml := `Name: {type: string, edit: free_text}
University: {type: string, edit: dropdown}
SubField: {type: "string[]", edit: multi_select}
Languages: {type: "string[]", edit: multi_select_free_text}
`
	yamlPath := filepath.Join(dir, "test.yaml")
	if err := os.WriteFile(yamlPath, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := store.OpenDataset(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SyncColumns(db, yamlPath); err != nil {
		t.Fatal(err)
	}
	users, err := store.OpenUsers(filepath.Join(dir, "users.db"))
	if err != nil {
		t.Fatal(err)
	}

	for _, v := range []string{"Brown", "MIT"} {
		db.Exec(`INSERT INTO ColumnCellValues(idColumn, value) VALUES (?, ?)`, colUniv, v)
	}
	for _, v := range []string{"Databases", "HCI", "Systems"} {
		db.Exec(`INSERT INTO ColumnCellValues(idColumn, value) VALUES (?, ?)`, colSubField, v)
	}

	e := echo.New()
	e.Use(Identity(users))
	h := &Handler{DB: db, UsersDB: users, IssueRepo: "uri-hax/drafty-data"}
	h.RegisterRoutes(e.Group("/api/test"))
	e.POST("/api/users/sessions", CreateSession)

	return &env{t: t, e: e, db: db, users: users}
}

func person(n int) map[string]string {
	return map[string]string{ClientIDHeader: fmt.Sprintf("test-browser-%06d", n)}
}

func (v *env) agent(name string) map[string]string {
	v.t.Helper()
	var user store.User
	user = store.User{Kind: store.KindAgent, Name: &name}
	if err := v.users.Omit("createdAt").Create(&user).Error; err != nil {
		v.t.Fatal(err)
	}
	key := "key-" + name
	if err := v.users.Create(&store.AgentKey{IDUser: user.IDUser, KeyHash: HashToken(key), Active: 1}).Error; err != nil {
		v.t.Fatal(err)
	}
	return map[string]string{echo.HeaderAuthorization: "Bearer " + key}
}

func (v *env) do(method, path string, headers map[string]string, body any) (int, map[string]any) {
	v.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	for k, val := range headers {
		req.Header.Set(k, val)
	}
	rec := httptest.NewRecorder()
	v.e.ServeHTTP(rec, req)

	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func (v *env) newRow(values map[int64][]string) int64 {
	v.t.Helper()
	code, out := v.do(http.MethodPost, "/api/test/rows", person(1), map[string]any{"values": values})
	if code != http.StatusCreated {
		v.t.Fatalf("new row: %d %v", code, out)
	}
	return int64(out["idRow"].(float64))
}

func (v *env) edit(who map[string]string, body map[string]any) (int, map[string]any) {
	v.t.Helper()
	return v.do(http.MethodPost, "/api/test/edits", who, body)
}

// current returns a cell's current values
func (v *env) current(idRow, idColumn int64) []string {
	v.t.Helper()
	values := []string{}
	if err := v.db.Table("CellValue").Where("idRow = ? AND idColumn = ? AND active = 1", idRow, idColumn).
		Order("value").Pluck("value", &values).Error; err != nil {
		v.t.Fatal(err)
	}
	return values
}

func (v *env) lineID(idRow, idColumn int64, value string) int64 {
	v.t.Helper()
	var line store.CellValue
	if err := v.db.Where("idRow = ? AND idColumn = ? AND value = ?", idRow, idColumn, value).Take(&line).Error; err != nil {
		v.t.Fatalf("no line for %q: %v", value, err)
	}
	return line.IDCellValue
}

func (v *env) count(table, where string, args ...any) int64 {
	v.t.Helper()
	var n int64
	if err := v.db.Table(table).Where(where, args...).Count(&n).Error; err != nil {
		v.t.Fatal(err)
	}
	return n
}

func wantValues(t *testing.T, got []string, want ...string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func wantCode(t *testing.T, got, want int, out map[string]any) {
	t.Helper()
	if got != want {
		t.Fatalf("status %d, want %d: %v", got, want, out)
	}
}

// the June example: add, then remove, in a multi-value cell, and a modify in a single-value cell
func TestValuesEvolveOverTime(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colName: {"Shaun"}, colUniv: {"Brown"}, colSubField: {"Databases"}})

	code, out := v.edit(person(2), map[string]any{"idRow": row, "idColumn": colSubField, "value": "HCI"})
	wantCode(t, code, 200, out)
	wantValues(t, v.current(row, colSubField), "Databases", "HCI")

	code, out = v.edit(person(3), map[string]any{"idRow": row, "idColumn": colSubField, "target": v.lineID(row, colSubField, "Databases"), "remove": true})
	wantCode(t, code, 200, out)
	wantValues(t, v.current(row, colSubField), "HCI")

	code, out = v.edit(person(3), map[string]any{"idRow": row, "idColumn": colUniv, "value": "MIT"})
	wantCode(t, code, 200, out)
	wantValues(t, v.current(row, colUniv), "MIT")

	// nothing is lost: every value is still there, and every change is logged
	if n := v.count("CellValue", "idRow = ? AND idColumn = ?", row, colSubField); n != 2 {
		t.Fatalf("subfield lines = %d", n)
	}
	if n := v.count("Interaction", "type = ? AND idRow = ?", store.TypeEdit, row); n != 3 {
		t.Fatalf("edits = %d", n)
	}
}

// switching back reactivates the old line, and the log keeps the timeline
func TestSwitchingBackReusesTheLine(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colUniv: {"Brown"}})
	brown := v.lineID(row, colUniv, "Brown")

	v.edit(person(2), map[string]any{"idRow": row, "idColumn": colUniv, "value": "MIT"})
	code, out := v.edit(person(3), map[string]any{"idRow": row, "idColumn": colUniv, "value": "Brown"})
	wantCode(t, code, 200, out)

	wantValues(t, v.current(row, colUniv), "Brown")
	if n := v.count("CellValue", "idRow = ? AND idColumn = ?", row, colUniv); n != 2 {
		t.Fatalf("lines = %d, want one per distinct value", n)
	}
	if n := v.count("Interaction", "type = ? AND idCellValue = ?", store.TypeEdit, brown); n != 1 {
		t.Fatalf("restore was not logged against the original line")
	}

	// earlier values come back to the panel, most recently used first
	code, out = v.do(http.MethodGet, fmt.Sprintf("/api/test/cells/%d/%d", row, colUniv), nil, nil)
	wantCode(t, code, 200, out)
	earlier := out["earlier"].([]any)
	if len(earlier) != 1 || earlier[0].(map[string]any)["value"] != "MIT" {
		t.Fatalf("earlier = %v", earlier)
	}
}

// a course that uses three languages, changing over time
func TestCourseWithThreeLanguages(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colName: {"CS 101"}, colLangs: {"Python", "Java", "C"}})
	wantValues(t, v.current(row, colLangs), "C", "Java", "Python")

	// each value is its own data point
	if n := v.count("Interaction", "type = ? AND idRow = ?", store.TypeRowAdd, row); n != 4 {
		t.Fatalf("row_add interactions = %d, want one per value", n)
	}

	// add
	v.edit(person(2), map[string]any{"idRow": row, "idColumn": colLangs, "value": "Rust"})
	// remove
	java := v.lineID(row, colLangs, "Java")
	v.edit(person(2), map[string]any{"idRow": row, "idColumn": colLangs, "target": java, "remove": true})
	// replace is one edit, recording what it replaced
	before := v.count("Interaction", "type = ?", store.TypeEdit)
	v.edit(person(2), map[string]any{"idRow": row, "idColumn": colLangs, "target": v.lineID(row, colLangs, "C"), "value": "Go"})
	if after := v.count("Interaction", "type = ?", store.TypeEdit); after != before+1 {
		t.Fatalf("replace logged %d edits, want 1", after-before)
	}
	if n := v.count("Interaction", "json_extract(details, '$.replaces') = ?", v.lineID(row, colLangs, "C")); n != 1 {
		t.Fatal("replace didn't record what it replaced")
	}
	wantValues(t, v.current(row, colLangs), "Go", "Python", "Rust")

	// restoring Java reuses its line
	v.edit(person(3), map[string]any{"idRow": row, "idColumn": colLangs, "value": "Java"})
	wantValues(t, v.current(row, colLangs), "Go", "Java", "Python", "Rust")
	if v.lineID(row, colLangs, "Java") != java {
		t.Fatal("restoring made a new line")
	}

	// letter case reuses the spelling already in the column
	other := v.newRow(map[int64][]string{colLangs: {"python"}})
	wantValues(t, v.current(other, colLangs), "Python")

	// removing everything leaves an empty cell
	for _, l := range v.current(row, colLangs) {
		v.edit(person(3), map[string]any{"idRow": row, "idColumn": colLangs, "target": v.lineID(row, colLangs, l), "remove": true})
	}
	if got := v.current(row, colLangs); len(got) != 0 {
		t.Fatalf("expected empty cell, got %v", got)
	}
}

// the bug replaying the June example found: two people adding values at once must both succeed
func TestSimultaneousAddsBothSurvive(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colLangs: {"HCI"}})

	langs := []string{"Systems", "Theory", "Rust", "Go", "C", "Java", "Lua", "Zig"}
	var wg sync.WaitGroup
	codes := make([]int, len(langs))
	for i, lang := range langs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _ := v.edit(person(100+i), map[string]any{"idRow": row, "idColumn": colLangs, "value": lang})
			codes[i] = code
		}()
	}
	wg.Wait()

	for i, code := range codes {
		if code != 200 {
			t.Fatalf("add %s: %d", langs[i], code)
		}
	}
	if got := v.current(row, colLangs); len(got) != len(langs)+1 {
		t.Fatalf("got %v, some values were lost", got)
	}
}

// a single-value cell never ends up with two values, whatever arrives at once
func TestSimultaneousSingleValueEdits(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colName: {"Start"}})

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v.edit(person(200+i), map[string]any{"idRow": row, "idColumn": colName, "value": fmt.Sprintf("Name %d", i)})
		}()
	}
	wg.Wait()

	if got := v.current(row, colName); len(got) != 1 {
		t.Fatalf("got %d current values: %v", len(got), got)
	}
	if n := v.count("Interaction", "type = ? AND idRow = ?", store.TypeEdit, row); n != 20 {
		t.Fatalf("edits logged = %d, want all 20", n)
	}
}

// every interaction is recorded under load, one user and session per person
func TestConcurrentFirstRequestsMakeOneUser(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colName: {"Row"}})

	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, out := v.do(http.MethodPost, "/api/test/interactions", person(500), map[string]any{"type": "click", "idRow": row, "idColumn": colName})
			if code != http.StatusCreated {
				t.Errorf("click: %d %v", code, out)
			}
		}()
	}
	wg.Wait()

	if n := v.count("Interaction", "type = ?", store.TypeClick); n != 40 {
		t.Fatalf("clicks recorded = %d of 40", n)
	}
	var users, sessions int64
	v.users.Table("User").Count(&users)
	v.users.Table("Session").Count(&sessions)
	if users != 2 || sessions != 2 { // person 1 made the row, person 500 clicked
		t.Fatalf("users = %d, sessions = %d, want 2 of each", users, sessions)
	}
}

// a save based on an out-of-date value is refused and shows the newer value
func TestStaleSingleValueEditIsRefused(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colUniv: {"Brown"}})

	code, out := v.edit(person(2), map[string]any{"idRow": row, "idColumn": colUniv, "value": "MIT", "seen": "Brown"})
	wantCode(t, code, 200, out)

	code, out = v.edit(person(3), map[string]any{"idRow": row, "idColumn": colUniv, "value": "Brown", "seen": "Brown"})
	wantCode(t, code, http.StatusConflict, out)
	cell := out["cell"].(map[string]any)
	if cell["current"].([]any)[0].(map[string]any)["value"] != "MIT" {
		t.Fatalf("conflict should show the newer value: %v", cell)
	}
	wantValues(t, v.current(row, colUniv), "MIT")
}

// removing a value someone else already removed is a conflict, not a silent no-op
func TestStaleMultiValueRemoveIsRefused(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colLangs: {"C", "Go"}})
	c := v.lineID(row, colLangs, "C")

	code, out := v.edit(person(2), map[string]any{"idRow": row, "idColumn": colLangs, "target": c, "remove": true})
	wantCode(t, code, 200, out)
	code, out = v.edit(person(3), map[string]any{"idRow": row, "idColumn": colLangs, "target": c, "remove": true})
	wantCode(t, code, http.StatusConflict, out)
}

// list-only and one-value rules hold through the API
func TestColumnRules(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colName: {"A"}, colUniv: {"Brown"}, colSubField: {"HCI"}})

	code, out := v.edit(person(2), map[string]any{"idRow": row, "idColumn": colUniv, "value": "Hogwarts"})
	wantCode(t, code, http.StatusBadRequest, out)

	code, out = v.edit(person(2), map[string]any{"idRow": row, "idColumn": colSubField, "value": "Quantum"})
	wantCode(t, code, http.StatusBadRequest, out)

	// list values take the list's spelling
	code, out = v.edit(person(2), map[string]any{"idRow": row, "idColumn": colUniv, "value": "mit"})
	wantCode(t, code, 200, out)
	wantValues(t, v.current(row, colUniv), "MIT")

	// a new row can't put two values in a single-value column, or an off-list value anywhere
	code, out = v.do(http.MethodPost, "/api/test/rows", person(2), map[string]any{"values": map[int64][]string{colName: {"A", "B"}}})
	wantCode(t, code, http.StatusBadRequest, out)
	code, out = v.do(http.MethodPost, "/api/test/rows", person(2), map[string]any{"values": map[int64][]string{colUniv: {"Hogwarts"}}})
	wantCode(t, code, http.StatusBadRequest, out)
	if n := v.count("Row", "1 = 1"); n != 1 {
		t.Fatalf("refused rows must not be created, rows = %d", n)
	}
	code, out = v.do(http.MethodPost, "/api/test/rows", person(2), map[string]any{"values": map[int64][]string{}})
	wantCode(t, code, http.StatusBadRequest, out)

	// unknown values and columns are refused
	code, out = v.edit(person(2), map[string]any{"idRow": 9999, "idColumn": colName, "value": "x"})
	wantCode(t, code, http.StatusNotFound, out)
	code, out = v.edit(person(2), map[string]any{"idRow": row, "idColumn": 9999, "value": "x"})
	wantCode(t, code, http.StatusNotFound, out)
}

// the database itself refuses bad values, even if the server has a bug
func TestDatabaseEnforcesRules(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colUniv: {"Brown"}, colSubField: {"HCI", "Systems"}})

	if err := v.db.Exec(`INSERT INTO CellValue(idRow, idColumn, value, active, idSession) VALUES (?, ?, 'Hogwarts', 1, 1)`, row, colUniv).Error; err == nil {
		t.Fatal("off-list value was allowed")
	}
	if err := v.db.Exec(`INSERT INTO CellValue(idRow, idColumn, value, active, idSession) VALUES (?, ?, 'MIT', 1, 1)`, row, colUniv).Error; err == nil {
		t.Fatal("second current value was allowed")
	}
	if err := v.db.Exec(`INSERT INTO CellValue(idRow, idColumn, value, active, isMultiValue, idSession) VALUES (?, ?, 'x', 0, 1, 1)`, row, colName).Error; err == nil {
		t.Fatal("wrong isMultiValue copy was allowed")
	}
	if err := v.db.Exec(`UPDATE CellValue SET value = 'Quantum' WHERE idRow = ? AND value = 'HCI'`, row).Error; err == nil {
		t.Fatal("changing text to an off-list value was allowed")
	}
	if err := v.db.Exec(`INSERT INTO Interaction(idSession, type, details) VALUES (1, 'click', 'not json')`).Error; err == nil {
		t.Fatal("bad details were allowed")
	}
	if err := v.db.Exec(`INSERT INTO CellValue(idRow, idColumn, value, idSession) VALUES (9999, 1, 'x', 1)`).Error; err == nil {
		t.Fatal("value for a missing row was allowed")
	}

	// inactive off-list history is allowed
	if err := v.db.Exec(`INSERT INTO CellValue(idRow, idColumn, value, active, idSession) VALUES (?, ?, 'OldU', 0, 1)`, row, colUniv).Error; err != nil {
		t.Fatalf("history was refused: %v", err)
	}
}

// taking a value off a list leaves cells alone, but it can't be chosen or restored
func TestRetiredListValue(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colUniv: {"Brown"}})

	v.db.Exec(`UPDATE ColumnCellValues SET active = 0 WHERE idColumn = ? AND value = 'Brown'`, colUniv)
	wantValues(t, v.current(row, colUniv), "Brown")

	code, out := v.edit(person(2), map[string]any{"idRow": row, "idColumn": colUniv, "value": "MIT"})
	wantCode(t, code, 200, out)
	code, out = v.edit(person(2), map[string]any{"idRow": row, "idColumn": colUniv, "value": "Brown"})
	wantCode(t, code, http.StatusBadRequest, out)

	code, out = v.do(http.MethodGet, fmt.Sprintf("/api/test/cells/%d/%d", row, colUniv), nil, nil)
	wantCode(t, code, 200, out)
	earlier := out["earlier"].([]any)[0].(map[string]any)
	if earlier["value"] != "Brown" || earlier["isAllowed"] != false {
		t.Fatalf("earlier = %v", earlier)
	}
}

// agents can flag, and only flag
func TestAgentsCanOnlyFlag(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colName: {"A"}})
	agent := v.agent("flagger-v1")

	for _, attempt := range []struct {
		path string
		body map[string]any
	}{
		{"/api/test/edits", map[string]any{"idRow": row, "idColumn": colName, "value": "B"}},
		{"/api/test/rows", map[string]any{"values": map[int64][]string{colName: {"B"}}}},
		{fmt.Sprintf("/api/test/rows/%d/delete", row), map[string]any{"comment": "x"}},
		{"/api/test/interactions", map[string]any{"type": "click"}},
	} {
		code, out := v.do(http.MethodPost, attempt.path, agent, attempt.body)
		wantCode(t, code, http.StatusForbidden, out)
	}
	wantValues(t, v.current(row, colName), "A")

	// agents must give a source, people don't have to
	code, out := v.do(http.MethodPost, "/api/test/flags", agent, map[string]any{"reviewer": "either", "idRow": row, "reason": "duplicate"})
	wantCode(t, code, http.StatusBadRequest, out)
	code, out = v.do(http.MethodPost, "/api/test/flags", agent, map[string]any{"reviewer": "either", "idRow": row, "reason": "duplicate", "source": "https://example.edu", "suggestedValue": "B"})
	wantCode(t, code, http.StatusCreated, out)

	// a suggested value never becomes a value by itself
	wantValues(t, v.current(row, colName), "A")

	// a bad key is refused
	code, out = v.do(http.MethodPost, "/api/test/flags", map[string]string{echo.HeaderAuthorization: "Bearer nope"}, map[string]any{"reviewer": "either", "idRow": row, "reason": "x"})
	wantCode(t, code, http.StatusUnauthorized, out)
}

// flags can be on a row, a cell, or one value in a cell
func TestFlagTargets(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colName: {"Lee"}, colLangs: {"Go", "Rust"}})
	rust := v.lineID(row, colLangs, "Rust")

	// row
	code, out := v.do(http.MethodPost, "/api/test/flags", person(2), map[string]any{"reviewer": "either", "idRow": row, "reason": "listed twice"})
	wantCode(t, code, http.StatusCreated, out)
	if out["idCellValue"] != nil || out["idColumn"] != nil {
		t.Fatalf("row flag = %v", out)
	}

	// single-value cell: the current value is recorded automatically
	code, out = v.do(http.MethodPost, "/api/test/flags", person(2), map[string]any{"reviewer": "either", "idRow": row, "idColumn": colName, "reason": "misspelled"})
	wantCode(t, code, http.StatusCreated, out)
	if int64(out["idCellValue"].(float64)) != v.lineID(row, colName, "Lee") {
		t.Fatalf("cell flag = %v", out)
	}

	// multi-value cell, no value chosen
	code, out = v.do(http.MethodPost, "/api/test/flags", person(2), map[string]any{"reviewer": "either", "idRow": row, "idColumn": colLangs, "reason": "out of date"})
	wantCode(t, code, http.StatusCreated, out)
	if out["idCellValue"] != nil {
		t.Fatalf("multi cell flag = %v", out)
	}

	// one value in a multi-value cell
	code, out = v.do(http.MethodPost, "/api/test/flags", person(2), map[string]any{"reviewer": "either", "idRow": row, "idColumn": colLangs, "idCellValue": rust, "reason": "doesn't use rust"})
	wantCode(t, code, http.StatusCreated, out)
	if int64(out["idCellValue"].(float64)) != rust {
		t.Fatalf("value flag = %v", out)
	}

	// a value from a different cell, a missing reason, and a deleted row are refused
	code, out = v.do(http.MethodPost, "/api/test/flags", person(2), map[string]any{"reviewer": "either", "idRow": row, "idColumn": colName, "idCellValue": rust, "reason": "x"})
	wantCode(t, code, http.StatusBadRequest, out)
	code, out = v.do(http.MethodPost, "/api/test/flags", person(2), map[string]any{"reviewer": "either", "idRow": row, "reason": "   "})
	wantCode(t, code, http.StatusBadRequest, out)

	// each flag is logged as an interaction
	if n := v.count("Interaction", "type = ?", store.TypeFlagRaise); n != 4 {
		t.Fatalf("flag_raise = %d", n)
	}

	// the flagged version stays recorded after the value changes, and links to its issue
	v.db.Exec(`UPDATE Flag SET githubIssue = 123 WHERE idCellValue = ?`, rust)
	v.edit(person(3), map[string]any{"idRow": row, "idColumn": colLangs, "target": rust, "remove": true})
	code, out = v.do(http.MethodGet, fmt.Sprintf("/api/test/cells/%d/%d", row, colLangs), nil, nil)
	wantCode(t, code, 200, out)
	flags := out["flags"].([]any)
	if len(flags) != 3 { // the row flag and the two language flags, not the name flag
		t.Fatalf("flags = %v", flags)
	}
	if flags[0].(map[string]any)["issueUrl"] != "https://github.com/uri-hax/drafty-data/issues/123" {
		t.Fatalf("issue link = %v", flags[0])
	}
}

// whoever raises a flag always chooses who should review it: nothing is assumed
func TestFlagReviewerChoice(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colName: {"A"}})

	for _, reviewer := range []any{nil, "", "someone", "HUMAN"} {
		body := map[string]any{"idRow": row, "reason": "x"}
		if reviewer != nil {
			body["reviewer"] = reviewer
		}
		code, out := v.do(http.MethodPost, "/api/test/flags", person(2), body)
		wantCode(t, code, http.StatusBadRequest, out)
	}
	if n := v.count("Flag", "1 = 1"); n != 0 {
		t.Fatalf("flags without a valid choice were saved: %d", n)
	}

	for _, reviewer := range []string{store.ReviewerHuman, store.ReviewerAI, store.ReviewerEither} {
		code, out := v.do(http.MethodPost, "/api/test/flags", person(2), map[string]any{"idRow": row, "reason": "x", "reviewer": reviewer})
		wantCode(t, code, http.StatusCreated, out)
		if out["reviewer"] != reviewer {
			t.Fatalf("reviewer = %v, want %s", out["reviewer"], reviewer)
		}
	}

	// agents choose too
	agent := v.agent("flagger-v1")
	code, out := v.do(http.MethodPost, "/api/test/flags", agent, map[string]any{"idRow": row, "reason": "x", "source": "https://example.edu"})
	wantCode(t, code, http.StatusBadRequest, out)
}

// the hourly limit stops anonymous flags from flooding the public repo
func TestFlagRateLimit(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colName: {"A"}})

	for i := 0; i < humanFlagsPerHour; i++ {
		code, out := v.do(http.MethodPost, "/api/test/flags", person(2), map[string]any{"reviewer": "either", "idRow": row, "reason": "x"})
		wantCode(t, code, http.StatusCreated, out)
	}
	code, out := v.do(http.MethodPost, "/api/test/flags", person(2), map[string]any{"reviewer": "either", "idRow": row, "reason": "x"})
	wantCode(t, code, http.StatusTooManyRequests, out)

	// someone else isn't affected
	code, out = v.do(http.MethodPost, "/api/test/flags", person(3), map[string]any{"reviewer": "either", "idRow": row, "reason": "x"})
	wantCode(t, code, http.StatusCreated, out)
}

// identity needs a valid browser id, stores only its hash, and never returns it
func TestIdentity(t *testing.T) {
	v := setup(t)

	code, out := v.do(http.MethodPost, "/api/users/sessions", nil, nil)
	wantCode(t, code, http.StatusBadRequest, out)
	code, out = v.do(http.MethodPost, "/api/users/sessions", map[string]string{ClientIDHeader: "short"}, nil)
	wantCode(t, code, http.StatusBadRequest, out)

	code, first := v.do(http.MethodPost, "/api/users/sessions", person(7), nil)
	wantCode(t, code, 200, first)
	code, second := v.do(http.MethodPost, "/api/users/sessions", person(7), nil)
	wantCode(t, code, 200, second)
	if first["idUser"] != second["idUser"] || first["idSession"] != second["idSession"] {
		t.Fatalf("same browser should keep its user and session: %v %v", first, second)
	}

	var token string
	v.users.Table("User").Where("idUser = ?", first["idUser"]).Pluck("clientToken", &token)
	if token != HashToken("test-browser-000007") {
		t.Fatalf("stored token isn't the hash: %s", token)
	}

	// an expired session starts a new one on the next interaction
	v.users.Exec(`UPDATE Session SET "end" = '2000-01-01T00:00:00.000Z' WHERE idUser = ?`, first["idUser"])
	code, third := v.do(http.MethodPost, "/api/users/sessions", person(7), nil)
	wantCode(t, code, 200, third)
	if third["idUser"] != first["idUser"] || third["idSession"] == first["idSession"] {
		t.Fatalf("expected a new session for the same user: %v %v", first, third)
	}
}

// only known types can be logged directly, so nobody can fake an edit through the log
func TestInteractionTypes(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colName: {"A"}, colLangs: {"C", "Go"}})

	for _, kind := range []string{"edit", "row_add", "flag_raise", "seed", "nonsense"} {
		code, out := v.do(http.MethodPost, "/api/test/interactions", person(2), map[string]any{"type": kind, "idRow": row})
		wantCode(t, code, http.StatusBadRequest, out)
	}

	// a click records which version of a single-value cell was on screen
	code, out := v.do(http.MethodPost, "/api/test/interactions", person(2), map[string]any{"type": "click", "idRow": row, "idColumn": colName})
	wantCode(t, code, http.StatusCreated, out)
	var click store.Interaction
	v.db.Where("idInteraction = ?", int64(out["idInteraction"].(float64))).Take(&click)
	if click.IDCellValue == nil || *click.IDCellValue != v.lineID(row, colName, "A") {
		t.Fatalf("click = %+v", click)
	}

	code, out = v.do(http.MethodPost, "/api/test/interactions", person(2), map[string]any{"type": "search", "idColumn": colName, "details": map[string]any{"value": "a", "matched": []string{"A"}}})
	wantCode(t, code, http.StatusCreated, out)
	// a web search for a row's info keeps the query that was opened
	code, out = v.do(http.MethodPost, "/api/test/interactions", person(2), map[string]any{"type": "web_search", "idRow": row, "idColumn": colName, "details": map[string]any{"engine": "google", "query": `"A" name`}})
	wantCode(t, code, http.StatusCreated, out)
	if n := v.count("Interaction", "type = ? AND json_extract(details, '$.query') = ?", store.TypeWebSearch, `"A" name`); n != 1 {
		t.Fatalf("web_search = %d", n)
	}

	// the Ask AI placeholder: opening it, then answering how an assistant should work
	code, out = v.do(http.MethodPost, "/api/test/interactions", person(2), map[string]any{"type": "ai_request", "idRow": row, "idColumn": colName})
	wantCode(t, code, http.StatusCreated, out)
	for _, bad := range []map[string]any{
		{},                                  // nothing answered
		{"want": "   ", "why": ""},          // only blanks
		{"autonomy": "everything"},          // not a level
		{"want": strings.Repeat("x", 2001)}, // too long
		{"want": 5},                         // not text
	} {
		code, out = v.do(http.MethodPost, "/api/test/interactions", person(2), map[string]any{"type": "ai_wish", "idRow": row, "idColumn": colName, "details": bad})
		wantCode(t, code, http.StatusBadRequest, out)
	}
	code, out = v.do(http.MethodPost, "/api/test/interactions", person(2), map[string]any{"type": "ai_wish", "idRow": row, "idColumn": colName,
		"details": map[string]any{"want": "check their faculty page", "autonomy": "suggest", "why": "I want the final say", "edit": "free_text"}})
	wantCode(t, code, http.StatusCreated, out)
	if n := v.count("Interaction", "type = ? AND json_extract(details, '$.autonomy') = 'suggest'", store.TypeAIWish); n != 1 {
		t.Fatalf("ai_wish = %d", n)
	}

	// a change started in the panel but never confirmed is logged, without touching the cell
	code, out = v.do(http.MethodPost, "/api/test/interactions", person(2), map[string]any{"type": "edit_cancel", "idRow": row, "idColumn": colName,
		"details": map[string]any{"action": "set", "value": "B", "from": "A", "reason": "cancel"}})
	wantCode(t, code, http.StatusCreated, out)
	wantValues(t, v.current(row, colName), "A")
	for _, bad := range []map[string]any{
		{"type": "edit_cancel", "idRow": row, "idColumn": colName, "details": map[string]any{"action": "set"}},                                                         // no reason
		{"type": "edit_cancel", "idRow": row, "idColumn": colName, "details": map[string]any{"action": "delete", "reason": "cancel"}},                                  // unknown action
		{"type": "edit_cancel", "idRow": row, "details": map[string]any{"action": "set", "reason": "cancel"}},                                                          // no cell
		{"type": "edit_cancel", "idRow": row, "idColumn": colName, "details": map[string]any{"action": "add", "reason": "closed", "value": strings.Repeat("x", 2001)}}, // too long
	} {
		code, out = v.do(http.MethodPost, "/api/test/interactions", person(2), bad)
		wantCode(t, code, http.StatusBadRequest, out)
	}

	code, out = v.do(http.MethodPost, "/api/test/interactions", person(2), map[string]any{"type": "click", "idRow": 9999})
	wantCode(t, code, http.StatusBadRequest, out)
}

// deleted rows keep their history, can't be edited, and show up in recent changes
func TestDeleteRowAndChanges(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colName: {"A"}, colLangs: {"C", "Go"}})
	kept := v.newRow(map[int64][]string{colName: {"B"}})

	code, out := v.do(http.MethodPost, fmt.Sprintf("/api/test/rows/%d/delete", row), person(2), map[string]any{"comment": "  "})
	wantCode(t, code, http.StatusBadRequest, out)
	code, out = v.do(http.MethodPost, fmt.Sprintf("/api/test/rows/%d/delete", row), person(2), map[string]any{"comment": "not a real course"})
	wantCode(t, code, 200, out)

	wantValues(t, v.current(row, colName), "A")
	code, out = v.edit(person(2), map[string]any{"idRow": row, "idColumn": colName, "value": "Z"})
	wantCode(t, code, http.StatusNotFound, out)
	code, out = v.do(http.MethodPost, fmt.Sprintf("/api/test/rows/%d/delete", row), person(2), map[string]any{"comment": "again"})
	wantCode(t, code, http.StatusNotFound, out)

	req := httptest.NewRequest(http.MethodGet, "/api/test/changes", nil)
	rec := httptest.NewRecorder()
	v.e.ServeHTTP(rec, req)
	var changes []struct {
		IDRow  int64               `json:"idRow"`
		Active bool                `json:"active"`
		Cells  map[string][]string `json:"cells"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &changes); err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 || changes[0].IDRow != row || changes[0].Active || changes[1].IDRow != kept || !changes[1].Active {
		t.Fatalf("changes = %+v", changes)
	}
	if fmt.Sprint(changes[1].Cells["Name"]) != "[B]" {
		t.Fatalf("changes cells = %+v", changes[1].Cells)
	}
}

// undoing records what it undid, so an immediate undo can be left out of counts
func TestUndo(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colName: {"A"}})

	code, out := v.edit(person(2), map[string]any{"idRow": row, "idColumn": colName, "value": "B"})
	wantCode(t, code, 200, out)
	idEdit := int64(out["idEdit"].(float64))
	if idEdit == 0 || out["changed"] != true {
		t.Fatalf("edit = %v", out)
	}

	code, out = v.edit(person(2), map[string]any{"idRow": row, "idColumn": colName, "value": "A", "undoOf": idEdit})
	wantCode(t, code, 200, out)
	wantValues(t, v.current(row, colName), "A")
	if n := v.count("Interaction", "json_extract(details, '$.undoOf') = ?", idEdit); n != 1 {
		t.Fatal("undo wasn't linked to the edit")
	}

	// saving the same value again changes and logs nothing
	before := v.count("Interaction", "type = ?", store.TypeEdit)
	code, out = v.edit(person(2), map[string]any{"idRow": row, "idColumn": colName, "value": "A"})
	wantCode(t, code, 200, out)
	if out["changed"] != false || v.count("Interaction", "type = ?", store.TypeEdit) != before {
		t.Fatalf("no-op was logged: %v", out)
	}

	// clearing a single-value cell
	code, out = v.edit(person(2), map[string]any{"idRow": row, "idColumn": colName, "remove": true})
	wantCode(t, code, 200, out)
	if got := v.current(row, colName); len(got) != 0 {
		t.Fatalf("cell not cleared: %v", got)
	}
}

// column routes give the panel what it needs
func TestColumnRoutes(t *testing.T) {
	v := setup(t)
	v.newRow(map[int64][]string{colLangs: {"Go", "C"}})

	req := httptest.NewRequest(http.MethodGet, "/api/test/columns", nil)
	rec := httptest.NewRecorder()
	v.e.ServeHTTP(rec, req)
	var columns []store.DataColumn
	if err := json.Unmarshal(rec.Body.Bytes(), &columns); err != nil {
		t.Fatal(err)
	}
	if len(columns) != 4 || columns[1].IsListOnly != 1 || columns[3].IsMultiValue != 1 {
		t.Fatalf("columns = %+v", columns)
	}

	code, out := v.do(http.MethodGet, fmt.Sprintf("/api/test/columns/%d/values", colUniv), nil, nil)
	wantCode(t, code, 200, out)
	if fmt.Sprint(out["values"]) != "[Brown MIT]" || out["isListOnly"] != true {
		t.Fatalf("list values = %v", out)
	}
	code, out = v.do(http.MethodGet, fmt.Sprintf("/api/test/columns/%d/values", colLangs), nil, nil)
	wantCode(t, code, 200, out)
	if fmt.Sprint(out["values"]) != "[C Go]" || out["isListOnly"] != false {
		t.Fatalf("suggested values = %v", out)
	}
}

// every value says who or what first entered it: a person (never which one), a named agent, or the import
func TestValueProvenance(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colName: {"Lee"}, colLangs: {"Go"}})

	// a value from the earlier system, and one an agent entered
	seed, err := store.SystemSession(v.users, "seed")
	if err != nil {
		t.Fatal(err)
	}
	name := "fixer-v1"
	agent := store.User{Kind: store.KindAgent, Name: &name}
	v.users.Omit("createdAt").Create(&agent)
	agentSession := store.Session{IDUser: agent.IDUser, Start: "2026-01-01T00:00:00.000Z", End: "2026-01-01T00:00:00.000Z"}
	v.users.Create(&agentSession)
	v.db.Exec(`INSERT INTO CellValue(idRow, idColumn, value, active, isMultiValue, idSession) VALUES (?, ?, 'C', 1, 1, ?)`, row, colLangs, seed)
	v.db.Exec(`INSERT INTO CellValue(idRow, idColumn, value, active, isMultiValue, idSession) VALUES (?, ?, 'Rust', 1, 1, ?)`, row, colLangs, agentSession.IDSession)

	code, out := v.do(http.MethodGet, fmt.Sprintf("/api/test/cells/%d/%d", row, colLangs), nil, nil)
	wantCode(t, code, 200, out)
	got := map[string]map[string]any{}
	for _, line := range out["current"].([]any) {
		l := line.(map[string]any)
		got[l["value"].(string)] = l["addedBy"].(map[string]any)
	}

	if got["Go"]["kind"] != "person" || got["Go"]["name"] != nil {
		t.Errorf("person's value = %v", got["Go"])
	}
	if got["C"]["kind"] != "imported" {
		t.Errorf("imported value = %v", got["C"])
	}
	if got["Rust"]["kind"] != "agent" || got["Rust"]["name"] != "fixer-v1" {
		t.Errorf("agent's value = %v", got["Rust"])
	}
	if since, _ := got["Go"]["since"].(string); since == "" {
		t.Errorf("no date on %v", got["Go"])
	}
}

// switching a cell back to an earlier value credits both who first entered it and who made it current
func TestMadeCurrentBy(t *testing.T) {
	v := setup(t)
	row := v.newRow(map[int64][]string{colUniv: {"Brown"}}) // person 1 enters Brown

	cell := func() map[string]any {
		t.Helper()
		code, out := v.do(http.MethodGet, fmt.Sprintf("/api/test/cells/%d/%d", row, colUniv), nil, nil)
		wantCode(t, code, 200, out)
		return out["current"].([]any)[0].(map[string]any)
	}

	// whoever entered a value and made it current is credited once
	if c := cell(); c["madeCurrentBy"] != nil {
		t.Fatalf("new value = %v", c)
	}

	v.edit(person(2), map[string]any{"idRow": row, "idColumn": colUniv, "value": "MIT"})
	v.edit(person(3), map[string]any{"idRow": row, "idColumn": colUniv, "value": "Brown"})
	c := cell()
	made, _ := c["madeCurrentBy"].(map[string]any)
	if c["value"] != "Brown" || made["kind"] != "person" || made["since"] == "" {
		t.Fatalf("switched back = %v", c)
	}

	// the person who entered it switching it back again is just them
	v.edit(person(2), map[string]any{"idRow": row, "idColumn": colUniv, "value": "MIT"})
	v.edit(person(1), map[string]any{"idRow": row, "idColumn": colUniv, "value": "Brown"})
	if c := cell(); c["madeCurrentBy"] != nil {
		t.Fatalf("restored by its author = %v", c)
	}
}

// the grid marks cells whose values people or agents made current; imported values are the unmarked baseline
func TestGridProvenance(t *testing.T) {
	v := setup(t)
	byPerson := v.newRow(map[int64][]string{colName: {"Lee"}})
	deleted := v.newRow(map[int64][]string{colName: {"Gone"}})
	v.do(http.MethodPost, fmt.Sprintf("/api/test/rows/%d/delete", deleted), person(2), map[string]any{"comment": "duplicate"})

	seed, _ := store.SystemSession(v.users, "seed")
	name := "fixer-v1"
	agent := store.User{Kind: store.KindAgent, Name: &name}
	v.users.Omit("createdAt").Create(&agent)
	agentSession := store.Session{IDUser: agent.IDUser, Start: "2026-01-01T00:00:00.000Z", End: "2026-01-01T00:00:00.000Z"}
	v.users.Create(&agentSession)
	v.db.Exec(`INSERT INTO "Row"(idRow) VALUES (900)`)
	v.db.Exec(`INSERT INTO CellValue(idRow, idColumn, value, active, isMultiValue, idSession) VALUES (900, ?, 'Imported Name', 1, 0, ?)`, colName, seed)
	v.db.Exec(`INSERT INTO CellValue(idRow, idColumn, value, active, isMultiValue, idSession) VALUES (900, ?, 'Go', 1, 1, ?), (900, ?, 'C', 1, 1, ?)`,
		colLangs, agentSession.IDSession, colLangs, seed)

	req := httptest.NewRequest(http.MethodGet, "/api/test/provenance", nil)
	rec := httptest.NewRecorder()
	v.e.ServeHTTP(rec, req)
	wantCode(t, rec.Code, 200, nil)
	var cells []struct {
		IDRow  int64    `json:"idRow"`
		Column string   `json:"column"`
		Kinds  []string `json:"kinds"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cells); err != nil {
		t.Fatal(err)
	}

	got := map[string]string{}
	for _, c := range cells {
		got[fmt.Sprintf("%d/%s", c.IDRow, c.Column)] = strings.Join(c.Kinds, ",")
	}
	want := map[string]string{
		fmt.Sprintf("%d/Name", byPerson): "person",
		"900/Languages":                  "agent", // the imported C isn't marked, the agent's Go is
	}
	if len(got) != len(want) {
		t.Fatalf("cells = %v, want %v", got, want) // the imported name and the deleted row aren't marked
	}
	for k, kinds := range want {
		if got[k] != kinds {
			t.Errorf("%s = %q, want %q", k, got[k], kinds)
		}
	}
}
