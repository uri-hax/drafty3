package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"drafty3/datasets"
	"drafty3/store"
)

// adds a new dataset from any CSV, in two runs. The first writes a starting columns.yaml guessed from
// the data and stops, because whether a column holds one value or a list can't be changed once it has
// values. Review it, then run again with the same flags: the rows are imported as provided by the seed
// user (shown as "imported"), list-only columns get their lists, and the dataset is added to datasets.json.
func main() {
	csvPath := flag.String("csv", "", "The CSV to import; its first line names the columns")
	name := flag.String("name", "", "Short name for the dataset, used in its url, folder and db (e.g. csprofs)")
	label := flag.String("label", "", "Name shown on the homepage (default: --name)")
	repo := flag.String("repo", "", "GitHub repo (owner/name) its flags become issues in (default: GITHUB_REPO)")
	dbDir := flag.String("db_dir", "", "Directory holding the dataset dbs")
	usersPath := flag.String("users_db", "", "Path to the users db")
	configPath := flag.String("datasets", "", "Path to datasets.json (default: found from the working directory)")
	separator := flag.String("separator", "", "In multi-value columns, split cells that aren't JSON lists on this (e.g. ;)")
	flag.Parse()

	if *csvPath == "" || *name == "" || *dbDir == "" || *usersPath == "" {
		log.Fatal("missing required --csv, --name, --db_dir and --users_db flags")
	}
	if err := run(options{
		CSV: *csvPath, Name: *name, Label: *label, Repo: *repo, DBDir: *dbDir,
		Users: *usersPath, Config: *configPath, Separator: *separator,
	}); err != nil {
		log.Fatal(err)
	}
}

type options struct {
	CSV, Name, Label, Repo, DBDir, Users, Config, Separator string
}

// the first column of every CSV build_csv publishes
const rowIDColumn = "idRow"

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func run(o options) error {
	if !validName.MatchString(o.Name) {
		return fmt.Errorf("--name %q: use lowercase letters, digits, - and _", o.Name)
	}
	if o.Label == "" {
		o.Label = o.Name
	}
	if o.Config == "" {
		path, err := datasets.FindConfig()
		if err != nil {
			return err
		}
		o.Config = path
	}

	existing, err := readConfig(o.Config)
	if err != nil {
		return err
	}
	if _, taken := existing[o.Name]; taken {
		return fmt.Errorf("%s already has a dataset called %s", o.Config, o.Name)
	}
	dbPath := filepath.Join(o.DBDir, o.Name+".db")
	if _, err := os.Stat(dbPath); err == nil {
		return fmt.Errorf("%s already exists, not touching it", dbPath)
	}

	header, rows, err := readCSV(o.CSV)
	if err != nil {
		return err
	}

	folder := filepath.Join("datasets", o.Name)
	publicDir := filepath.Join(filepath.Dir(o.Config), "public")
	yamlPath := filepath.Join(publicDir, folder, "columns.yaml")

	// first run: write a yaml to review, and stop
	if _, err := os.Stat(yamlPath); os.IsNotExist(err) {
		if err := os.MkdirAll(filepath.Dir(yamlPath), 0o755); err != nil {
			return err
		}
		guesses := guessColumns(header, rows, o.Separator)
		if err := os.WriteFile(yamlPath, writeYAML(guesses), 0o644); err != nil {
			return err
		}
		log.Printf("Wrote %s from %d rows:", yamlPath, len(rows))
		for _, g := range guesses {
			log.Printf("  %-24s %-9s %s", g.Name, g.Type, g.Edit)
		}
		log.Printf("Check it, especially which columns hold lists (type: string[]), then run this again to import.")
		return nil
	}

	columns, err := datasets.ReadColumns(yamlPath)
	if err != nil {
		return err
	}
	if err := checkHeader(header, columns); err != nil {
		return err
	}

	usersDB, err := store.OpenUsers(o.Users)
	if err != nil {
		return err
	}
	idSession, err := store.SystemSession(usersDB, "seed")
	if err != nil {
		return err
	}

	db, err := store.OpenDataset(dbPath)
	if err != nil {
		return err
	}
	counts, err := importRows(db, yamlPath, columns, header, rows, idSession, o.Separator)
	if err != nil {
		if sqlDB, e := db.DB(); e == nil {
			sqlDB.Close()
		}
		for _, suffix := range []string{"", "-wal", "-shm"} {
			os.Remove(dbPath + suffix)
		}
		return err
	}

	entry := datasets.Dataset{
		Label:       o.Label,
		Enabled:     true,
		DB:          o.Name + ".db",
		CSV:         filepath.ToSlash(filepath.Join(folder, "data.csv")),
		YAML:        filepath.ToSlash(filepath.Join(folder, "columns.yaml")),
		EditHistory: filepath.ToSlash(filepath.Join(folder, "edit-history.csv")),
		IssueRepo:   o.Repo,
	}
	if err := addToConfig(o.Config, o.Name, entry); err != nil {
		return fmt.Errorf("imported into %s but couldn't update %s: %w", dbPath, o.Config, err)
	}

	log.Printf("Created %s: %d rows, %d values, %d list values", dbPath, counts.Rows, counts.Values, counts.ListValues)
	log.Printf("Added %s to %s", o.Name, o.Config)
	log.Printf("Still to do:")
	log.Printf("  1. Build its CSVs now (cron does this every 15 minutes):")
	log.Printf("     go run csv/build_csv.go --db %s --users_db %s --yaml %s --out %s --history_out %s",
		dbPath, o.Users, yamlPath, filepath.Join(publicDir, entry.CSV), filepath.Join(publicDir, entry.EditHistory))
	if o.Repo != "" {
		log.Printf("  2. Create the GitHub repo %s with issues on, and give the sync's token or app access to it", o.Repo)
	} else {
		log.Printf("  2. Its flags go to GITHUB_REPO; to give it its own repo, add \"issueRepo\": \"owner/name\" to its entry")
	}
	log.Printf("  3. Restart the backend so it serves the new dataset, and redeploy the frontend")
	return nil
}

// readCSV returns the header and rows. Every row must have a cell for every column.
func readCSV(path string) ([]string, [][]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")) // spreadsheet apps often add a BOM

	r := csv.NewReader(bytes.NewReader(raw))
	dropFirst := false
	header, err := r.Read()
	if err == io.EOF {
		return nil, nil, fmt.Errorf("%s is empty", path)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}

	// a CSV published by Drafty starts with its row ids, which are Drafty's own and not data
	if len(header) > 0 && strings.TrimSpace(header[0]) == rowIDColumn {
		log.Printf("Leaving out the %s column, which a Drafty CSV carries; rows get new ids", rowIDColumn)
		header = header[1:]
		dropFirst = true
	}

	seen := map[string]bool{}
	for i, h := range header {
		h = strings.TrimSpace(h)
		header[i] = h
		if h == "" {
			return nil, nil, fmt.Errorf("%s: column %d has no name", path, i+1)
		}
		if seen[h] {
			return nil, nil, fmt.Errorf("%s: two columns are called %q", path, h)
		}
		seen[h] = true
	}

	var rows [][]string
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", path, err)
		}
		if dropFirst {
			row = row[1:]
		}
		// skip blank lines spreadsheets leave at the end
		blank := true
		for _, cell := range row {
			if strings.TrimSpace(cell) != "" {
				blank = false
				break
			}
		}
		if !blank {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return nil, nil, fmt.Errorf("%s has no rows", path)
	}
	return header, rows, nil
}

// checkHeader makes sure no CSV column would be dropped. Columns only in the yaml start out empty.
func checkHeader(header []string, columns []datasets.Column) error {
	inYAML := map[string]bool{}
	for _, c := range columns {
		inYAML[c.Name] = true
	}
	var missing []string
	for _, h := range header {
		if !inYAML[h] {
			missing = append(missing, h)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("these CSV columns aren't in the yaml: %s; add them or delete them from the CSV", strings.Join(missing, ", "))
	}
	return nil
}

// splitCell returns a cell's values: a multi-value cell may be a JSON list, like the published CSVs,
// or text split on the separator
func splitCell(cell string, multi bool, separator string) []string {
	cell = strings.TrimSpace(cell)
	if cell == "" {
		return nil
	}
	if !multi {
		return []string{cell}
	}

	parts, isList := jsonList(cell)
	if !isList {
		if separator != "" {
			parts = strings.Split(cell, separator)
		} else {
			parts = []string{cell}
		}
	}

	seen := map[string]bool{}
	var values []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			values = append(values, p)
		}
	}
	return values
}

// jsonList parses a cell written as a JSON list of strings
func jsonList(cell string) ([]string, bool) {
	if !strings.HasPrefix(cell, "[") {
		return nil, false
	}
	var parts []string
	return parts, json.Unmarshal([]byte(cell), &parts) == nil
}

type counts struct{ Rows, Values, ListValues int }

func importRows(db *gorm.DB, yamlPath string, columns []datasets.Column, header []string, rows [][]string, idSession int64, separator string) (counts, error) {
	var n counts
	if err := store.SyncColumns(db, yamlPath); err != nil {
		return n, err
	}

	var stored []store.DataColumn
	if err := db.Find(&stored).Error; err != nil {
		return n, err
	}
	byName := map[string]store.DataColumn{}
	for _, c := range stored {
		byName[c.Name] = c
	}

	type target struct {
		col   store.DataColumn
		index int
	}
	targets := make([]target, 0, len(header))
	for i, h := range header {
		targets = append(targets, target{byName[h], i})
	}

	err := db.Transaction(func(tx *gorm.DB) error {
		// list-only columns allow exactly the values the CSV already has
		for _, t := range targets {
			if t.col.IsListOnly == 0 {
				continue
			}
			allowed := map[string]bool{}
			for _, row := range rows {
				for _, v := range splitCell(row[t.index], t.col.IsMultiValue == 1, separator) {
					allowed[v] = true
				}
			}
			values := make([]string, 0, len(allowed))
			for v := range allowed {
				values = append(values, v)
			}
			sort.Strings(values)
			for _, v := range values {
				if err := tx.Exec(`INSERT INTO ColumnCellValues(idColumn, value) VALUES (?, ?)`, t.col.IDColumn, v).Error; err != nil {
					return err
				}
				n.ListValues++
			}
		}

		for i, row := range rows {
			r := store.DataRow{Active: 1}
			if err := tx.Omit("createdAt").Create(&r).Error; err != nil {
				return err
			}
			n.Rows++

			for _, t := range targets {
				for _, v := range splitCell(row[t.index], t.col.IsMultiValue == 1, separator) {
					line := store.CellValue{
						IDRow: r.IDRow, IDColumn: t.col.IDColumn, Value: v, Active: 1,
						IsMultiValue: t.col.IsMultiValue, IDSession: idSession,
					}
					if err := tx.Omit("createdAt").Create(&line).Error; err != nil {
						return fmt.Errorf("CSV line %d, column %s, value %q: %w", i+2, t.col.Name, v, err)
					}
					// a starting point for each value's history, the same as dataset_seed gives
					if err := tx.Omit("timestamp").Create(&store.Interaction{
						IDSession: idSession, Type: store.TypeSeed,
						IDRow: &r.IDRow, IDColumn: &t.col.IDColumn, IDCellValue: &line.IDCellValue,
					}).Error; err != nil {
						return err
					}
					n.Values++
				}
			}
		}
		return nil
	})
	return n, err
}

type guess struct {
	Name, Type, Edit, Width string
	Search                  bool
}

// guessColumns suggests settings from the data alone, never from column names: cells that are JSON
// lists (or split on the separator) make a multi-value column, and a few values repeated across many
// rows get suggestions. Nothing is made list-only; that's for a person to decide.
func guessColumns(header []string, rows [][]string, separator string) []guess {
	width := 100 / len(header)
	if width < 5 {
		width = 5
	}

	guesses := make([]guess, 0, len(header))
	for i, h := range header {
		filled, lists := 0, 0
		distinct := map[string]bool{}
		for _, row := range rows {
			cell := strings.TrimSpace(row[i])
			if cell == "" {
				continue
			}
			filled++
			if _, isList := jsonList(cell); isList {
				lists++
			} else if separator != "" && strings.Contains(cell, separator) {
				lists++
			}
			for _, v := range splitCell(cell, true, separator) {
				distinct[v] = true
			}
		}

		g := guess{Name: h, Type: "string", Edit: "free_text", Width: fmt.Sprintf("%d%%", width), Search: i == 0}
		multi := filled > 0 && lists*2 >= filled
		// on average each value is used in 4 or more rows, so suggesting the ones already used helps
		repeats := len(distinct) > 0 && len(distinct)*4 <= filled
		switch {
		case multi:
			g.Type, g.Edit = "string[]", "multi_select_free_text"
		case repeats:
			g.Edit = "dropdown_free_text"
		}
		guesses = append(guesses, g)
	}
	return guesses
}

func writeYAML(guesses []guess) []byte {
	var b strings.Builder
	b.WriteString(`# Guessed from the CSV by dataset_add. Check each column, then rerun dataset_add to import.
#   type: string, or string[] for a list of values. Can't be changed once the column has values.
#   edit: free_text, dropdown_free_text (suggests values already used), multi_select_free_text,
#         or dropdown / multi_select to allow only the values on the column's list
#   search: true marks the columns that identify a row in a web search for its info
#   public_issues: false keeps flags on a sensitive column from becoming public GitHub issues

`)
	for i, g := range guesses {
		if i > 0 {
			b.WriteString("\n")
		}
		key, _ := yaml.Marshal(g.Name) // quotes names yaml would misread
		fmt.Fprintf(&b, "%s:\n", strings.TrimSpace(string(key)))
		fmt.Fprintf(&b, "  type: %s\n  width: %q\n  edit: %s\n", g.Type, g.Width, g.Edit)
		if g.Search {
			b.WriteString("  search: true\n")
		}
	}
	return []byte(b.String())
}

func readConfig(path string) (map[string]json.RawMessage, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return all, nil
}

// addToConfig appends the entry at the end of datasets.json, leaving the rest of the file as it was
func addToConfig(path, name string, entry datasets.Dataset) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	body := bytes.TrimRight(raw, " \t\r\n")
	if len(body) == 0 || body[len(body)-1] != '}' {
		return fmt.Errorf("%s doesn't end with }", path)
	}
	body = bytes.TrimRight(body[:len(body)-1], " \t\r\n")

	key, _ := json.Marshal(name)
	value, err := json.MarshalIndent(entry, "  ", "  ")
	if err != nil {
		return err
	}

	var out bytes.Buffer
	out.Write(body)
	if body[len(body)-1] != '{' {
		out.WriteString(",")
	}
	fmt.Fprintf(&out, "\n  %s: %s\n}\n", key, value)

	var check map[string]datasets.Dataset
	if err := json.Unmarshal(out.Bytes(), &check); err != nil {
		return fmt.Errorf("the updated file wouldn't parse: %w", err)
	}
	return os.WriteFile(path, out.Bytes(), 0o644)
}
