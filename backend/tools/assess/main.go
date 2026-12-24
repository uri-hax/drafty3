package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"drafty3/store"
)

// supports auditing accuracy from a random sample, since checking everything isn't sustainable.
//
// "sample" writes a csv to fill in: leave is_correct as 1, 0, or empty for couldn't tell.
//   - contributions: values people entered, to judge as of the date they were entered
//   - dataset: values current now, to judge as of today
//
// "import" records the filled in csv as Assessments.
func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: assess sample|import [flags]")
	}

	switch os.Args[1] {
	case "sample":
		runSample(os.Args[2:])
	case "import":
		runImport(os.Args[2:])
	default:
		log.Fatal("usage: assess sample|import [flags]")
	}
}

func runSample(args []string) {
	fs := flag.NewFlagSet("sample", flag.ExitOnError)
	dbPath := fs.String("db", "", "Path to the dataset db")
	kind := fs.String("kind", "contributions", "What to sample: contributions or dataset")
	size := fs.Int("n", 100, "Sample size")
	from := fs.String("from", "", "Only contributions on or after this date (optional)")
	to := fs.String("to", "", "Only contributions before this date (optional)")
	out := fs.String("out", "", "Path of the csv to write")
	_ = fs.Parse(args)

	if *dbPath == "" || *out == "" {
		log.Fatal("missing required --db and --out flags")
	}
	db := mustOpen(*dbPath)

	type sampled struct {
		IDCellValue int64
		IDRow       int64
		Name        string
		Value       string
		AsOf        string
	}
	var picked []sampled
	var err error

	switch *kind {
	case "contributions":
		query := db.Table("Interaction AS i").
			Select(`v.idCellValue AS id_cell_value, v.idRow AS id_row, c.name, v.value, i.timestamp AS as_of`).
			Joins(`JOIN CellValue v ON v.idCellValue = i.idCellValue`).
			Joins(`JOIN "Column" c ON c.idColumn = v.idColumn`).
			Where(`i.type IN ? AND json_extract(i.details, '$.removed') IS NULL AND json_extract(i.details, '$.undoOf') IS NULL`,
				[]string{store.TypeEdit, store.TypeRowAdd})
		if *from != "" {
			query = query.Where("i.timestamp >= ?", *from)
		}
		if *to != "" {
			query = query.Where("i.timestamp < ?", *to)
		}
		err = query.Order("RANDOM()").Limit(*size).Scan(&picked).Error
	case "dataset":
		err = db.Raw(`
			SELECT v.idCellValue AS id_cell_value, v.idRow AS id_row, c.name, v.value,
			       strftime('%Y-%m-%dT%H:%M:%fZ', 'now') AS as_of
			FROM CellValue v
			JOIN "Column" c ON c.idColumn = v.idColumn AND c.active = 1
			JOIN "Row" r ON r.idRow = v.idRow AND r.active = 1
			WHERE v.active = 1
			ORDER BY RANDOM() LIMIT ?`, *size).Scan(&picked).Error
	default:
		log.Fatal("--kind must be contributions or dataset")
	}
	if err != nil {
		log.Fatal(err)
	}

	file, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()

	writer := csv.NewWriter(file)
	if err := writer.Write([]string{"idCellValue", "idRow", "column", "value", "asOf", "is_correct"}); err != nil {
		log.Fatal(err)
	}
	for _, p := range picked {
		record := []string{strconv.FormatInt(p.IDCellValue, 10), strconv.FormatInt(p.IDRow, 10), p.Name, p.Value, p.AsOf, ""}
		if err := writer.Write(record); err != nil {
			log.Fatal(err)
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		log.Fatal(err)
	}
	log.Printf("Wrote %d values to %s", len(picked), *out)
}

func runImport(args []string) {
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	dbPath := fs.String("db", "", "Path to the dataset db")
	usersPath := fs.String("users_db", "", "Path to the users db")
	in := fs.String("in", "", "Path of the filled in csv")
	assessor := fs.String("assessor", "auditor", "Name for who judged these values")
	_ = fs.Parse(args)

	if *dbPath == "" || *usersPath == "" || *in == "" {
		log.Fatal("missing required --db, --users_db, and --in flags")
	}
	db := mustOpen(*dbPath)

	usersDB, err := store.OpenUsers(*usersPath)
	if err != nil {
		log.Fatal(err)
	}
	idSession, err := store.SystemSession(usersDB, *assessor)
	if err != nil {
		log.Fatal(err)
	}

	file, err := os.Open(*in)
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()

	records, err := csv.NewReader(file).ReadAll()
	if err != nil {
		log.Fatal(err)
	}
	if len(records) < 2 {
		log.Fatal("nothing to import")
	}

	columns := map[string]int{}
	for i, name := range records[0] {
		columns[name] = i
	}
	for _, name := range []string{"idCellValue", "asOf", "is_correct"} {
		if _, ok := columns[name]; !ok {
			log.Fatalf("csv is missing the %s column", name)
		}
	}

	err = db.Transaction(func(tx *gorm.DB) error {
		for line, record := range records[1:] {
			idCellValue, err := strconv.ParseInt(record[columns["idCellValue"]], 10, 64)
			if err != nil {
				return fmt.Errorf("line %d: bad idCellValue", line+2)
			}

			var isCorrect any
			switch strings.TrimSpace(record[columns["is_correct"]]) {
			case "1":
				isCorrect = 1
			case "0":
				isCorrect = 0
			case "":
				isCorrect = nil
			default:
				return fmt.Errorf("line %d: is_correct must be 1, 0, or empty", line+2)
			}

			if err := tx.Exec(`INSERT INTO Assessment(idCellValue, asOf, isCorrect, idSession) VALUES (?, ?, ?, ?)`,
				idCellValue, record[columns["asOf"]], isCorrect, idSession).Error; err != nil {
				return fmt.Errorf("line %d: %w", line+2, err)
			}
		}
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("Recorded %d assessments", len(records)-1)
}

func mustOpen(path string) *gorm.DB {
	// don't let sqlite create an empty db from a mistyped path
	if _, err := os.Stat(path); err != nil {
		log.Fatal(err)
	}
	db, err := store.OpenDataset(path)
	if err != nil {
		log.Fatal(err)
	}
	return db
}
