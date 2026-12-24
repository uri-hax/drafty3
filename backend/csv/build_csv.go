package main

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	_ "modernc.org/sqlite"

	"drafty3/datasets"
	"drafty3/store"
)

// how many changes the public edit history shows
const historyLimit = 5000

// model of a column in the csv, from the dataset yaml and the Column table
type Column struct {
	IDColumn     int
	Name         string
	IsMultiValue bool
}

// main function to read flags and error accordingly if issues and call run function for logic
func main() {
	// get flags and parse them
	dbPath := flag.String("db", "", "Path to SQLite database file (single dataset)")
	outPath := flag.String("out", "", "Path to output CSV file (single dataset)")
	yamlPath := flag.String("yaml", "", "Path to the dataset yaml listing the columns to publish (single dataset)")
	historyPath := flag.String("history_out", "", "Path to output edit history CSV (single dataset, optional)")
	usersPath := flag.String("users_db", "", "Path to the users db, so the edit history can show who made each edit (optional)")
	configPath := flag.String("datasets", "", "Path to datasets.json, builds every enabled dataset")
	dbRoot := flag.String("db_root", "", "Directory holding the dataset dbs (with --datasets)")
	outDir := flag.String("out_dir", "", "Directory to write each dataset's csv into (with --datasets)")
	yamlDir := flag.String("yaml_dir", "", "Directory holding the dataset yamls, i.e. public/ (with --datasets)")
	flag.Parse()

	users, err := loadSessionUsers(*usersPath)
	if err != nil {
		log.Fatalf("build_csv failed: %v", err)
	}

	// build every enabled dataset
	if *configPath != "" {
		if *dbRoot == "" || *outDir == "" || *yamlDir == "" {
			log.Fatal("--datasets requires --db_root, --out_dir, and --yaml_dir")
		}
		if err := runAll(*configPath, *dbRoot, *outDir, *yamlDir, users); err != nil {
			log.Fatalf("build_csv failed: %v", err)
		}
		return
	}

	// make sure required flags are provided
	if *dbPath == "" || *outPath == "" || *yamlPath == "" {
		log.Fatal("missing required --db, --out, and --yaml flags")
	}

	// call the run function for the logic
	if err := run(*dbPath, *outPath, *historyPath, *yamlPath, users); err != nil {
		log.Fatalf("build_csv failed: %v", err)
	}
}

// runAll builds the csvs for each enabled dataset in datasets.json, named by its csv and editHistory fields
func runAll(configPath, dbRoot, outDir, yamlDir string, users map[int64]sessionUser) error {
	enabled, err := datasets.Load(configPath)
	if err != nil {
		return err
	}

	for _, name := range datasets.Names(enabled) {
		ds := enabled[name]
		dbPath := filepath.Join(dbRoot, ds.DB)

		// don't let sqlite create an empty db for a dataset that hasn't been set up
		if _, err := os.Stat(dbPath); err != nil {
			return fmt.Errorf("dataset %s: %w", name, err)
		}

		historyPath := ""
		if ds.EditHistory != "" {
			historyPath = filepath.Join(outDir, ds.EditHistory)
		}
		if err := run(dbPath, filepath.Join(outDir, ds.CSV), historyPath, filepath.Join(yamlDir, ds.YAML), users); err != nil {
			return fmt.Errorf("dataset %s: %w", name, err)
		}
	}
	return nil
}

// run function to open the db and build the csvs
func run(dbPath, outPath, historyPath, yamlPath string, users map[int64]sessionUser) error {
	// open the db and eventually close it
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()

	// ping it to ensure we're connected
	if err := db.Ping(); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}

	columns, err := loadColumns(db, yamlPath)
	if err != nil {
		return err
	}

	if err := buildCSV(db, columns, outPath); err != nil {
		return err
	}
	if historyPath != "" {
		return buildHistory(db, columns, historyPath, users)
	}
	return nil
}

// sessionUser is who a session belongs to, as far as the public edit history may say: a person only by an
// anonymous number, an agent or system user by name
type sessionUser struct {
	IDUser int64
	Kind   string
	Name   string
}

// loadSessionUsers maps each session to its user, for the edit history; empty without a users db
func loadSessionUsers(path string) (map[int64]sessionUser, error) {
	users := map[int64]sessionUser{}
	if path == "" {
		return users, nil
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open users db: %w", err)
	}
	defer db.Close()

	rows, err := db.Query(`SELECT s.idSession, s.idUser, u.kind, COALESCE(u.name, '') FROM Session s JOIN "User" u ON u.idUser = s.idUser`)
	if err != nil {
		return nil, fmt.Errorf("query sessions: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var idSession int64
		var user sessionUser
		if err := rows.Scan(&idSession, &user.IDUser, &user.Kind, &user.Name); err != nil {
			return nil, fmt.Errorf("scan session: %w", err)
		}
		users[idSession] = user
	}
	return users, rows.Err()
}

// loadColumns gets the columns listed in the dataset yaml, in yaml order, with their ids;
// the yaml decides what's published, since the Column table can hold retired columns
func loadColumns(db *sql.DB, yamlPath string) ([]Column, error) {
	yamlColumns, err := datasets.ReadColumns(yamlPath)
	if err != nil {
		return nil, err
	}

	columns := make([]Column, 0, len(yamlColumns))
	for _, yc := range yamlColumns {
		col := Column{Name: yc.Name}
		err := db.QueryRow(`SELECT idColumn, isMultiValue FROM "Column" WHERE name = ?`, yc.Name).
			Scan(&col.IDColumn, &col.IsMultiValue)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("column %s in %s is not in the db", yc.Name, yamlPath)
		} else if err != nil {
			return nil, fmt.Errorf("query column %s: %w", yc.Name, err)
		}
		columns = append(columns, col)
	}

	return columns, nil
}

// loadCurrentRows reads the current value of every published cell in rows that haven't been deleted,
// keyed by row then column position; multi-value cells have several values
func loadCurrentRows(db *sql.DB, columns []Column) (map[int]map[int][]string, error) {
	columnIndex := make(map[int]int, len(columns))
	for i, col := range columns {
		columnIndex[col.IDColumn] = i
	}

	rows, err := db.Query(`
		SELECT v.idRow, v.idColumn, v.value
		FROM CellValue v
		JOIN "Row" r ON r.idRow = v.idRow
		WHERE v.active = 1 AND r.active = 1`)
	if err != nil {
		return nil, fmt.Errorf("query CellValue: %w", err)
	}
	defer rows.Close()

	current := make(map[int]map[int][]string)
	for rows.Next() {
		var idRow, idColumn int
		var value string
		if err := rows.Scan(&idRow, &idColumn, &value); err != nil {
			return nil, fmt.Errorf("scan row: %w", err)
		}

		// skip values in columns that aren't in the csv
		position, ok := columnIndex[idColumn]
		if !ok {
			continue
		}

		if current[idRow] == nil {
			current[idRow] = make(map[int][]string)
		}
		current[idRow][position] = append(current[idRow][position], value)
	}
	return current, rows.Err()
}

// buildCSV builds a csv file with one row per idRow and one column per yaml column
func buildCSV(db *sql.DB, columns []Column, outPath string) error {
	current, err := loadCurrentRows(db, columns)
	if err != nil {
		return err
	}

	// create a sorted list of row ids for consistent output order
	ids := make([]int, 0, len(current))
	for id := range current {
		ids = append(ids, id)
	}
	sort.Ints(ids)

	// set the header row from the column names
	header := []string{"idRow"}
	for _, col := range columns {
		header = append(header, col.Name)
	}

	records := make([][]string, 0, len(ids))
	for _, id := range ids {
		record := make([]string, len(columns)+1)
		record[0] = strconv.Itoa(id)
		for position, col := range columns {
			record[position+1] = cellText(col, current[id][position])
		}
		records = append(records, record)
	}

	if err := writeCSV(outPath, header, records); err != nil {
		return err
	}

	// log success and return
	log.Printf("Wrote CSV to %s with %d rows and %d columns", outPath, len(ids), len(columns))
	return nil
}

// cellText writes a cell's values the way the frontend reads them; multi-value cells are a sorted JSON array
func cellText(col Column, values []string) string {
	if len(values) == 0 {
		return ""
	}
	if col.IsMultiValue {
		return store.EncodeValues(values)
	}
	return values[0]
}

// buildHistory writes the newest changes as a csv for the edit history page
func buildHistory(db *sql.DB, columns []Column, outPath string, users map[int64]sessionUser) error {
	columnNames := make(map[int64]string, len(columns))
	for _, col := range columns {
		columnNames[int64(col.IDColumn)] = col.Name
	}

	rowLabels, err := loadRowLabels(db, columns)
	if err != nil {
		return err
	}

	// row_add is logged per value, so one added row becomes one line here
	rows, err := db.Query(`
		SELECT i.timestamp, i.idSession, i.type, i.idRow, i.idColumn, i.details,
		       v.value,
		       (SELECT r.value FROM CellValue r
		        WHERE r.idCellValue = json_extract(i.details, '$.replaces')) AS replaced
		FROM Interaction i
		LEFT JOIN CellValue v ON v.idCellValue = i.idCellValue
		WHERE i.type IN (?, ?, ?)
		ORDER BY i.idInteraction DESC
		LIMIT ?`, store.TypeEdit, store.TypeRowAdd, store.TypeRowDelete, historyLimit)
	if err != nil {
		return fmt.Errorf("query history: %w", err)
	}
	defer rows.Close()

	seenAddedRows := map[int64]bool{}
	var records [][]string
	for rows.Next() {
		var timestamp, kind string
		var idSession int64
		var idRow, idColumn sql.NullInt64
		var details, value, replaced sql.NullString
		if err := rows.Scan(&timestamp, &idSession, &kind, &idRow, &idColumn, &details, &value, &replaced); err != nil {
			return fmt.Errorf("scan history: %w", err)
		}

		var action, column, from, to string
		switch kind {
		case store.TypeRowDelete:
			action, to = "del row", "[row deleted]"
		case store.TypeRowAdd:
			if seenAddedRows[idRow.Int64] {
				continue
			}
			seenAddedRows[idRow.Int64] = true
			action, to = "add row", "[row added]"
		default:
			name, published := columnNames[idColumn.Int64]
			if !published {
				continue
			}
			action, column = "edit cell", name
			from, to = describeEdit(details.String, value.String, replaced.String)
		}

		records = append(records, []string{
			toHour(timestamp),
			editedBy(users, idSession),
			action,
			rowLabels[idRow.Int64],
			column,
			from,
			to,
		})
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate history: %w", err)
	}

	header := []string{"When", "EditedBy", "Action", "Row", "Column", "ChangedFrom", "ChangedTo"}
	if err := writeCSV(outPath, header, records); err != nil {
		return err
	}
	log.Printf("Wrote edit history to %s with %d changes", outPath, len(records))
	return nil
}

// toHour shortens a stored timestamp to its date and hour (UTC), e.g. 2026-12-23 23:00
func toHour(timestamp string) string {
	if len(timestamp) < len("2006-01-02T15") {
		return timestamp
	}
	return timestamp[:10] + " " + timestamp[11:13] + ":00"
}

// describeEdit gives an edit's old and new value
func describeEdit(details, value, replaced string) (string, string) {
	var parsed struct {
		Removed bool `json:"removed"`
	}
	if details != "" {
		_ = json.Unmarshal([]byte(details), &parsed)
	}
	if parsed.Removed {
		return value, ""
	}
	return replaced, value
}

// editedBy says who or what made a change without identifying anyone: people by an anonymous number,
// agents by name (which carries their model and version), and values loaded from the earlier system as imported
func editedBy(users map[int64]sessionUser, idSession int64) string {
	user, ok := users[idSession]
	if !ok {
		return "unknown"
	}
	switch user.Kind {
	case store.KindHuman:
		return fmt.Sprintf("person %d", user.IDUser)
	case store.KindAgent:
		return "agent " + user.Name
	case store.KindSystem:
		if user.Name == "seed" {
			return "imported"
		}
		return user.Name
	}
	return "unknown"
}

// loadRowLabels names each row by its first published column, including deleted rows
func loadRowLabels(db *sql.DB, columns []Column) (map[int64]string, error) {
	labels := map[int64]string{}
	if len(columns) == 0 {
		return labels, nil
	}

	rows, err := db.Query(`SELECT idRow, value FROM CellValue WHERE idColumn = ? AND active = 1 ORDER BY value DESC`, columns[0].IDColumn)
	if err != nil {
		return nil, fmt.Errorf("query row labels: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var idRow int64
		var value string
		if err := rows.Scan(&idRow, &value); err != nil {
			return nil, fmt.Errorf("scan row label: %w", err)
		}
		labels[idRow] = value
	}
	return labels, rows.Err()
}

// writeCSV creates the output directory if needed and writes the file
func writeCSV(outPath string, header []string, records [][]string) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}

	file, err := os.Create(outPath)
	if err != nil {
		return fmt.Errorf("create output csv: %w", err)
	}
	defer file.Close()

	writer := csv.NewWriter(file)
	if err := writer.Write(header); err != nil {
		return fmt.Errorf("write header: %w", err)
	}
	if err := writer.WriteAll(records); err != nil {
		return fmt.Errorf("write rows: %w", err)
	}
	return writer.Error()
}
