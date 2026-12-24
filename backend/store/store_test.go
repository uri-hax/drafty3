package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSyncColumns(t *testing.T) {
	dir := t.TempDir()
	db, err := OpenDataset(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}

	write := func(content string) string {
		path := filepath.Join(dir, "test.yaml")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}

	path := write(`Name: {type: string, edit: free_text}
University: {type: string, edit: dropdown}
Tags: {type: "string[]", edit: multi_select}
Gender: {type: string, edit: dropdown, public_issues: false}
`)
	if err := SyncColumns(db, path); err != nil {
		t.Fatal(err)
	}

	get := func(name string) DataColumn {
		var col DataColumn
		if err := db.Where("name = ?", name).Take(&col).Error; err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return col
	}
	if col := get("University"); col.IsListOnly != 1 || col.IsMultiValue != 0 || col.PublicIssues != 1 {
		t.Errorf("University = %+v", col)
	}
	if col := get("Tags"); col.IsListOnly != 1 || col.IsMultiValue != 1 {
		t.Errorf("Tags = %+v", col)
	}
	if col := get("Gender"); col.PublicIssues != 0 {
		t.Errorf("Gender = %+v", col)
	}

	// running again changes nothing and keeps ids
	before := get("Name").IDColumn
	if err := SyncColumns(db, path); err != nil {
		t.Fatal(err)
	}
	if get("Name").IDColumn != before {
		t.Error("id changed")
	}

	// a column leaving the yaml is retired, not deleted
	path = write(`Name: {type: string, edit: free_text}
University: {type: string, edit: free_text}
Tags: {type: "string[]", edit: multi_select}
`)
	if err := SyncColumns(db, path); err != nil {
		t.Fatal(err)
	}
	if get("Gender").Active != 0 {
		t.Error("Gender should be retired")
	}
	if get("University").IsListOnly != 0 {
		t.Error("University should no longer be list-only")
	}

	// a column with values can't switch between single and multi-value
	db.Exec(`INSERT INTO "Row"(idRow) VALUES (1)`)
	db.Exec(`INSERT INTO CellValue(idRow, idColumn, value, idSession) VALUES (1, ?, 'x', 1)`, get("Name").IDColumn)
	path = write(`Name: {type: "string[]", edit: multi_select_free_text}
`)
	if err := SyncColumns(db, path); err == nil {
		t.Error("expected a refusal")
	}
}

func TestEncodeValues(t *testing.T) {
	got := EncodeValues([]string{"Machine Learning & Data Mining", "Databases"})
	if got != `["Databases","Machine Learning & Data Mining"]` {
		t.Errorf("got %s", got)
	}
}

// a db made before Flag.reviewer existed gets the column on open, and keeps its old flags without a choice
func TestOldDatasetGetsFlagReviewer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := OpenDataset(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`ALTER TABLE Flag DROP COLUMN reviewer`,
		`INSERT INTO "Row"(idRow) VALUES (1)`,
		`INSERT INTO Interaction(idInteraction, idSession, type) VALUES (1, 1, 'flag_raise')`,
		`INSERT INTO Flag(idFlag, idInteraction, idRow, reason) VALUES (1, 1, 1, 'from before')`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	sqlDB, _ := db.DB()
	sqlDB.Close()

	// opening twice adds the column once
	for i := 0; i < 2; i++ {
		if db, err = OpenDataset(path); err != nil {
			t.Fatal(err)
		}
	}
	var old Flag
	if err := db.Take(&old, 1).Error; err != nil || old.Reviewer != nil {
		t.Fatalf("old flag = %+v, %v", old, err)
	}
	if err := db.Exec(`UPDATE Flag SET reviewer = 'nobody' WHERE idFlag = 1`).Error; err == nil {
		t.Fatal("an unknown reviewer was accepted")
	}
	if err := db.Exec(`UPDATE Flag SET reviewer = 'ai' WHERE idFlag = 1`).Error; err != nil {
		t.Fatal(err)
	}
}
