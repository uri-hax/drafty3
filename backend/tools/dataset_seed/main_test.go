package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"drafty3/store"
)

const oldSchema = `
CREATE TABLE SuggestionType (idSuggestionType INTEGER PRIMARY KEY, name TEXT);
CREATE TABLE SuggestionTypeValues (idSuggestionType INT, value TEXT, active INT);
CREATE TABLE UniqueId (idUniqueID INTEGER PRIMARY KEY, active INT);
CREATE TABLE Suggestions (idSuggestion INTEGER PRIMARY KEY, idSuggestionType INT, idUniqueID INT, idProfile INT,
  suggestion TEXT, active INT, confidence INT, last_updated TEXT);
INSERT INTO SuggestionType VALUES (1, 'Name'), (2, 'University'), (9, 'SubField'), (11, 'PhotoURL');
INSERT INTO SuggestionTypeValues VALUES (2, 'Brown', 1), (2, 'MIT', 1), (9, 'HCI', 1), (9, 'Databases', 1), (9, 'Systems', 1);
INSERT INTO UniqueId VALUES (50, 0);
INSERT INTO Suggestions (idSuggestionType, idUniqueID, suggestion, active, confidence, last_updated) VALUES
  (1, 10, 'Lee', 1, 1, '2020-01-02 03:04:05'),
  -- competing values, the higher confidence one wins and the other stays possible
  (2, 10, 'MIT', 1, 5, '2020-02-01 00:00:00'),
  (2, 10, 'Brown', 1, 2, '2019-01-01 00:00:00'),
  -- an old value no longer active
  (2, 11, 'Brown', 0, 1, '2018-01-01 00:00:00'),
  (2, 11, 'MIT', 1, 2, '2021-01-01 00:00:00'),
  -- someone cleared this cell: the blank outranks the older value, so it stays empty
  (1, 11, 'Old Name', 1, 1, '2018-01-01 00:00:00'),
  (1, 11, '', 1, 2, '2021-01-01 00:00:00'),
  -- a blank that's outranked changes nothing
  (1, 12, '', 1, 1, '2018-01-01 00:00:00'),
  (1, 12, 'Kim', 1, 2, '2021-01-01 00:00:00'),
  -- multi-value: separate active rows, a JSON list, and an inactive list merge per value
  (9, 10, 'HCI', 1, 1, '2020-01-01 00:00:00'),
  (9, 10, '["Databases","HCI"]', 1, 2, '2020-02-01 00:00:00'),
  (9, 10, '["Systems"]', 0, 3, '2020-03-01 00:00:00'),
  -- a quoted JSON string is unwrapped
  (1, 13, '"Quoted"', 1, 1, '2020-01-01 00:00:00'),
  -- a column not in the yaml is kept, retired
  (11, 10, 'http://photo', 1, 1, '2020-01-01 00:00:00'),
  -- a deleted row stays deleted, a row with no UniqueId entry counts as active
  (1, 50, 'Gone', 1, 1, '2020-01-01 00:00:00');
`

const seedYAML = `Name: {type: string, edit: free_text}
University: {type: string, edit: dropdown}
SubField: {type: "string[]", edit: multi_select}
`

func setupOld(t *testing.T, extra string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.db")
	db, err := sql.Open("sqlite", oldPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(oldSchema + extra); err != nil {
		t.Fatal(err)
	}
	yamlPath := filepath.Join(dir, "seed.yaml")
	if err := os.WriteFile(yamlPath, []byte(seedYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, yamlPath
}

func TestSeed(t *testing.T) {
	dir, yamlPath := setupOld(t, "")
	oldPath, newPath, usersPath := filepath.Join(dir, "old.db"), filepath.Join(dir, "new.db"), filepath.Join(dir, "users.db")

	before, _ := os.ReadFile(oldPath)
	if err := run(oldPath, newPath, usersPath, yamlPath, ""); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(oldPath)
	if string(before) != string(after) {
		t.Fatal("the old db was changed")
	}

	db, err := store.OpenDataset(newPath)
	if err != nil {
		t.Fatal(err)
	}

	current := func(row, col int) string {
		var values []string
		db.Table("CellValue").Where("idRow = ? AND idColumn = ? AND active = 1", row, col).Order("value").Pluck("value", &values)
		return fmt.Sprint(values)
	}
	for _, c := range []struct {
		row, col int
		want     string
	}{
		{10, 1, "[Lee]"},
		{10, 2, "[MIT]"},
		{11, 2, "[MIT]"},
		{11, 1, "[]"},
		{12, 1, "[Kim]"},
		{13, 1, "[Quoted]"},
		{10, 9, "[Databases HCI]"},
	} {
		if got := current(c.row, c.col); got != c.want {
			t.Errorf("row %d column %d: got %s, want %s", c.row, c.col, got, c.want)
		}
	}

	// ids are kept, deleted rows stay deleted, and earlier values are still possible
	var active int64
	db.Table("Row").Where("idRow = 50").Pluck("active", &active)
	if active != 0 {
		t.Error("row 50 should stay deleted")
	}
	var earlier []string
	db.Table("CellValue").Where("idRow = 10 AND idColumn = 2 AND active = 0").Pluck("value", &earlier)
	if fmt.Sprint(earlier) != "[Brown]" {
		t.Errorf("earlier = %v", earlier)
	}
	db.Table("CellValue").Where("idRow = 10 AND idColumn = 9 AND active = 0").Pluck("value", &earlier)
	if fmt.Sprint(earlier) != "[Systems]" {
		t.Errorf("earlier list values = %v", earlier)
	}

	// every line has a seed interaction, none count as edits, and the old date is kept
	var lines, seeds, edits int64
	db.Table("CellValue").Count(&lines)
	db.Table("Interaction").Where("type = ?", store.TypeSeed).Count(&seeds)
	db.Table("Interaction").Where("type <> ?", store.TypeSeed).Count(&edits)
	if lines != seeds || edits != 0 {
		t.Errorf("lines %d, seeds %d, other interactions %d", lines, seeds, edits)
	}
	var created string
	db.Table("CellValue").Where("idRow = 10 AND idColumn = 1").Pluck("createdAt", &created)
	if created != "2020-01-02T03:04:05.000Z" {
		t.Errorf("createdAt = %s", created)
	}

	// a column left out of the yaml is kept but retired
	var col store.DataColumn
	db.Where("idColumn = 11").Take(&col)
	if col.Active != 0 || col.Name != "PhotoURL" {
		t.Errorf("column = %+v", col)
	}
	if got := current(10, 11); got != "[http://photo]" {
		t.Errorf("retired column value = %s", got)
	}

	// new rows continue after the highest old id
	row := store.DataRow{Active: 1}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.IDRow != 51 {
		t.Errorf("next row id = %d", row.IDRow)
	}

	// it won't overwrite an existing db
	if err := run(oldPath, newPath, usersPath, yamlPath, ""); err == nil {
		t.Error("expected a refusal to overwrite")
	}
}

func TestSeedOffListValues(t *testing.T) {
	extra := `INSERT INTO Suggestions (idSuggestionType, idUniqueID, suggestion, active, confidence, last_updated)
	          VALUES (2, 20, 'Hogwarts', 1, 1, '2020-01-01 00:00:00');`

	// no decision: it stops and creates nothing
	dir, yamlPath := setupOld(t, extra)
	oldPath, newPath, usersPath := filepath.Join(dir, "old.db"), filepath.Join(dir, "new.db"), filepath.Join(dir, "users.db")
	if err := run(oldPath, newPath, usersPath, yamlPath, ""); err == nil {
		t.Fatal("expected it to stop")
	}
	if _, err := os.Stat(newPath); err == nil {
		t.Fatal("it should create nothing without a decision")
	}

	// add: the value goes on the list and stays current
	if err := run(oldPath, newPath, usersPath, yamlPath, "add"); err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenDataset(newPath)
	if err != nil {
		t.Fatal(err)
	}
	var value string
	db.Table("CellValue").Where("idRow = 20 AND active = 1").Pluck("value", &value)
	if value != "Hogwarts" {
		t.Errorf("value = %q", value)
	}

	// history: the value is kept as an earlier value, and the cell is empty
	historyPath := filepath.Join(dir, "history.db")
	if err := run(oldPath, historyPath, usersPath, yamlPath, "history"); err != nil {
		t.Fatal(err)
	}
	hist, err := store.OpenDataset(historyPath)
	if err != nil {
		t.Fatal(err)
	}
	var active int64
	hist.Table("CellValue").Where("idRow = 20 AND value = 'Hogwarts'").Pluck("active", &active)
	if active != 0 {
		t.Error("value should be history only")
	}
}
