package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"gorm.io/gorm"

	"drafty3/store"
)

// manages the list of values a list-only column allows. There's deliberately no public route for this,
// so only someone with access to the server can change a list; each change is logged in Interaction.
func main() {
	dbPath := flag.String("db", "", "Path to the dataset db")
	usersPath := flag.String("users_db", "", "Path to the users db")
	column := flag.String("column", "", "Column name")
	add := flag.String("add", "", "Value to add to the list")
	remove := flag.String("remove", "", "Value to stop allowing; cells that hold it keep it")
	file := flag.String("file", "", "File with one value per line to add to the list")
	flag.Parse()

	if *dbPath == "" || *column == "" {
		log.Fatal("missing required --db and --column flags")
	}
	// don't let sqlite create an empty db from a mistyped path
	if _, err := os.Stat(*dbPath); err != nil {
		log.Fatal(err)
	}

	db, err := store.OpenDataset(*dbPath)
	if err != nil {
		log.Fatal(err)
	}

	var col store.DataColumn
	if err := db.Where("name = ?", *column).Take(&col).Error; err != nil {
		log.Fatalf("column %s not found", *column)
	}

	// no changes asked for: print the list
	if *add == "" && *remove == "" && *file == "" {
		var values []string
		if err := db.Table("ColumnCellValues").Where("idColumn = ? AND active = 1", col.IDColumn).Order("value").Pluck("value", &values).Error; err != nil {
			log.Fatal(err)
		}
		for _, v := range values {
			fmt.Println(v)
		}
		return
	}

	if *usersPath == "" {
		log.Fatal("changing a list requires --users_db, so the change can be logged")
	}
	usersDB, err := store.OpenUsers(*usersPath)
	if err != nil {
		log.Fatal(err)
	}
	idSession, err := store.SystemSession(usersDB, "admin")
	if err != nil {
		log.Fatal(err)
	}

	added := []string{}
	if *add != "" {
		added = append(added, *add)
	}
	if *file != "" {
		lines, err := readLines(*file)
		if err != nil {
			log.Fatal(err)
		}
		added = append(added, lines...)
	}

	err = db.Transaction(func(tx *gorm.DB) error {
		for _, value := range added {
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			if err := tx.Exec(`INSERT INTO ColumnCellValues(idColumn, value, active) VALUES (?, ?, 1)
				ON CONFLICT(idColumn, value) DO UPDATE SET active = 1`, col.IDColumn, value).Error; err != nil {
				return err
			}
			if err := logChange(tx, idSession, col.IDColumn, "add", value); err != nil {
				return err
			}
		}
		if *remove != "" {
			res := tx.Exec(`UPDATE ColumnCellValues SET active = 0 WHERE idColumn = ? AND value = ?`, col.IDColumn, *remove)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return fmt.Errorf("%q is not on the list", *remove)
			}
			return logChange(tx, idSession, col.IDColumn, "remove", *remove)
		}
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("Updated the list for %s", *column)
}

func logChange(tx *gorm.DB, idSession, idColumn int64, action, value string) error {
	return tx.Omit("timestamp").Create(&store.Interaction{
		IDSession: idSession,
		Type:      store.TypeListChange,
		IDColumn:  &idColumn,
		Details:   store.Details(map[string]any{"action": action, "value": value}),
	}).Error
}

func readLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var lines []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	return lines, scanner.Err()
}
