package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"drafty3/datasets"
	"drafty3/store"
)

const sample = "\xef\xbb\xbfTitle,Kind,Tags\n" +
	"Alpha,A,\"[\"\"x\"\",\"\"y\"\"]\"\n" +
	"Beta,A,\"[\"\"y\"\"]\"\n" +
	"Gamma,B,\n" +
	",,\n" +
	"Delta,A,\"[\"\"x\"\"]\"\n" +
	"Eta,A,\n" + "Theta,B,\n" + "Iota,A,\n" + "Kappa,B,\n"

func setup(t *testing.T) options {
	dir := t.TempDir()
	config := filepath.Join(dir, "datasets.json")
	os.WriteFile(config, []byte("{\n  \"old\": {\n    \"label\": \"Old\",\n    \"enabled\": true,\n    \"db\": \"old.db\"\n  }\n}\n"), 0o644)
	csvPath := filepath.Join(dir, "in.csv")
	os.WriteFile(csvPath, []byte(sample), 0o644)
	os.MkdirAll(filepath.Join(dir, "db"), 0o755)
	return options{CSV: csvPath, Name: "things", Label: "Things", Repo: "lab/things", DBDir: filepath.Join(dir, "db"),
		Users: filepath.Join(dir, "db", "users.db"), Config: config}
}

// the first run only writes a yaml guessed from the data; the second imports and registers the dataset
func TestTwoRuns(t *testing.T) {
	o := setup(t)
	if err := run(o); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(o.DBDir, "things.db")
	if _, err := os.Stat(dbPath); err == nil {
		t.Fatal("first run should not create the db")
	}

	yamlPath := filepath.Join(filepath.Dir(o.Config), "public", "datasets", "things", "columns.yaml")
	cols, err := datasets.ReadColumns(yamlPath)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]datasets.Column{}
	for _, c := range cols {
		got[c.Name] = c
	}
	if got["Title"].Edit != "free_text" || got["Kind"].Edit != "dropdown_free_text" || !got["Tags"].IsMultiValue() {
		t.Fatalf("guesses = %+v", cols)
	}

	// make Kind list-only, as someone reviewing the yaml might
	raw, _ := os.ReadFile(yamlPath)
	os.WriteFile(yamlPath, []byte(strings.Replace(string(raw), "edit: dropdown_free_text", "edit: dropdown", 1)), 0o644)

	if err := run(o); err != nil {
		t.Fatal(err)
	}

	db, err := store.OpenDataset(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	var rows, values, seeds int64
	db.Model(&store.DataRow{}).Count(&rows)
	db.Model(&store.CellValue{}).Where("active = 1").Count(&values)
	db.Model(&store.Interaction{}).Where("type = ?", store.TypeSeed).Count(&seeds)
	// 8 titles, 8 kinds, 4 tags (the blank line is skipped)
	if rows != 8 || values != 20 || seeds != 20 {
		t.Errorf("rows %d values %d seeds %d", rows, values, seeds)
	}
	var list []string
	db.Raw(`SELECT value FROM ColumnCellValues ORDER BY value`).Scan(&list)
	if strings.Join(list, ",") != "A,B" {
		t.Errorf("list = %v", list)
	}

	var all map[string]datasets.Dataset
	raw, _ = os.ReadFile(o.Config)
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	entry := all["things"]
	if all["old"].Label != "Old" || entry.CSV != "datasets/things/data.csv" || entry.IssueRepo != "lab/things" || !entry.Enabled {
		t.Errorf("config = %s", raw)
	}

	if err := run(o); err == nil || !strings.Contains(err.Error(), "already has") {
		t.Errorf("a third run should refuse, got %v", err)
	}
}

// a CSV column missing from the yaml would be lost, so nothing is imported
func TestColumnNotInYAML(t *testing.T) {
	o := setup(t)
	yamlPath := filepath.Join(filepath.Dir(o.Config), "public", "datasets", "things", "columns.yaml")
	os.MkdirAll(filepath.Dir(yamlPath), 0o755)
	os.WriteFile(yamlPath, []byte("Title:\n  type: string\n  edit: free_text\n"), 0o644)

	err := run(o)
	if err == nil || !strings.Contains(err.Error(), "Kind, Tags") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(o.DBDir, "things.db")); err == nil {
		t.Error("db should not be created")
	}
}

func TestSplitCell(t *testing.T) {
	cases := []struct {
		cell, sep string
		multi     bool
		want      string
	}{
		{" a ", "", false, "a"},
		{`["b","a","b"]`, "", true, "b|a"},
		{"a; b;;a", ";", true, "a|b"},
		{"a;b", "", true, "a;b"},
		{"  ", ";", true, ""},
	}
	for _, c := range cases {
		if got := strings.Join(splitCell(c.cell, c.multi, c.sep), "|"); got != c.want {
			t.Errorf("splitCell(%q) = %q, want %q", c.cell, got, c.want)
		}
	}
}

func TestBadName(t *testing.T) {
	o := setup(t)
	o.Name = "../x"
	if err := run(o); err == nil {
		t.Error("should refuse a name that isn't a safe folder name")
	}
}

// a CSV published by Drafty can be imported as a new dataset; its old row ids aren't data
func TestDraftyCSVLeavesOutRowIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "drafty.csv")
	os.WriteFile(path, []byte("idRow,Name\n7,a\n9,b\n"), 0o644)
	header, rows, err := readCSV(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(header, ",") != "Name" || len(rows) != 2 || rows[1][0] != "b" {
		t.Errorf("header %v rows %v", header, rows)
	}
}
