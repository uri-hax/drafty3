package main

import (
	"flag"
	"log"
	"os"

	"drafty3/store"
)

// creates a new, empty dataset db from its yaml. Then use column_values to fill any list-only columns.
// To bring in data from the old system use dataset_seed instead.
func main() {
	dbPath := flag.String("db", "", "Path of the new dataset db")
	yamlPath := flag.String("yaml", "", "Path to the dataset yaml")
	flag.Parse()

	if *dbPath == "" || *yamlPath == "" {
		log.Fatal("missing required --db and --yaml flags")
	}
	if _, err := os.Stat(*dbPath); err == nil {
		log.Fatalf("%s already exists, not touching it", *dbPath)
	}

	db, err := store.OpenDataset(*dbPath)
	if err != nil {
		log.Fatal(err)
	}
	if err := store.SyncColumns(db, *yamlPath); err != nil {
		log.Fatal(err)
	}

	var columns []store.DataColumn
	if err := db.Order("idColumn").Find(&columns).Error; err != nil {
		log.Fatal(err)
	}
	for _, col := range columns {
		log.Printf("column %d %s (multi-value: %d, list-only: %d)", col.IDColumn, col.Name, col.IsMultiValue, col.IsListOnly)
	}
	log.Printf("Created %s", *dbPath)
}
