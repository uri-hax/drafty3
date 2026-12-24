package main

import (
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"

	_ "modernc.org/sqlite"

	"drafty3/store"
)

// reports how people are maintaining a dataset, per period:
//
//	V visitors       people with at least one visit
//	r conversion     share of visitors who contributed
//	E contributions  contributions per contributor
//	N contributions  edits and row_adds, one per data point
//	U rows added     new rows
//	alpha accuracy   share of assessed contributions judged correct as of when they were made
//
// Only people count: seeded values, system users, and agents are excluded. An edit undone straight away is
// left out along with its undo. Missing data isn't in here, since it can't be seen from the logs.
func main() {
	dbPath := flag.String("db", "", "Path to the dataset db")
	usersPath := flag.String("users_db", "", "Path to the users db")
	period := flag.String("period", "year", "Group by year or month")
	flag.Parse()

	if *dbPath == "" || *usersPath == "" {
		log.Fatal("missing required --db and --users_db flags")
	}
	for _, path := range []string{*dbPath, *usersPath} {
		if _, err := os.Stat(path); err != nil {
			log.Fatal(err)
		}
	}
	if *period != "year" && *period != "month" {
		log.Fatal("--period must be year or month")
	}

	report, err := buildReport(*dbPath, *usersPath, *period)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(report)
}

type periodStats struct {
	visitors      map[int64]bool
	contributors  map[int64]bool
	contributions int
	rowsAdded     map[int64]bool
	assessed      int
	correct       int
}

func newStats() *periodStats {
	return &periodStats{visitors: map[int64]bool{}, contributors: map[int64]bool{}, rowsAdded: map[int64]bool{}}
}

func buildReport(dbPath, usersPath, period string) (string, error) {
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
	if err != nil {
		return "", err
	}
	defer db.Close()

	// one connection, since ATTACH only applies to the connection it ran on
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`ATTACH DATABASE ? AS users`, "file:"+usersPath+"?mode=ro"); err != nil {
		return "", fmt.Errorf("attach users db: %w", err)
	}

	length := 4
	if period == "month" {
		length = 7
	}

	stats := map[string]*periodStats{}
	get := func(key string) *periodStats {
		if stats[key] == nil {
			stats[key] = newStats()
		}
		return stats[key]
	}

	// visitors and contributions, from people only
	rows, err := db.Query(`
		SELECT substr(i.timestamp, 1, ?), s.idUser, i.type, i.idRow
		FROM Interaction i
		JOIN users.Session s ON s.idSession = i.idSession
		JOIN users."User" u ON u.idUser = s.idUser
		WHERE u.kind = ?
		  AND i.type IN (?, ?, ?)
		  AND json_extract(i.details, '$.undoOf') IS NULL
		  AND i.idInteraction NOT IN (
		    SELECT json_extract(details, '$.undoOf') FROM Interaction
		    WHERE type = ? AND json_extract(details, '$.undoOf') IS NOT NULL)`,
		length, store.KindHuman, store.TypeVisit, store.TypeEdit, store.TypeRowAdd, store.TypeEdit)
	if err != nil {
		return "", fmt.Errorf("query interactions: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var key, kind string
		var idUser int64
		var idRow sql.NullInt64
		if err := rows.Scan(&key, &idUser, &kind, &idRow); err != nil {
			return "", err
		}
		s := get(key)
		switch kind {
		case store.TypeVisit:
			s.visitors[idUser] = true
		case store.TypeEdit:
			s.visitors[idUser] = true // anyone who contributed visited, even if the visit wasn't logged
			s.contributors[idUser] = true
			s.contributions++
		case store.TypeRowAdd:
			s.visitors[idUser] = true
			s.contributors[idUser] = true
			s.contributions++
			s.rowsAdded[idRow.Int64] = true
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}

	// judgments of contributions, as of the contribution's date; each judgment counts once,
	// even if the same value was entered several times that day
	assessments, err := db.Query(`
		SELECT substr(MIN(i.timestamp), 1, ?), a.isCorrect
		FROM Assessment a
		JOIN Interaction i ON i.idCellValue = a.idCellValue
		  AND i.type IN (?, ?)
		  AND substr(a.asOf, 1, 10) = substr(i.timestamp, 1, 10)
		WHERE a.isCorrect IS NOT NULL
		  AND json_extract(i.details, '$.removed') IS NULL
		GROUP BY a.idAssessment`,
		length, store.TypeEdit, store.TypeRowAdd)
	if err != nil {
		return "", fmt.Errorf("query assessments: %w", err)
	}
	defer assessments.Close()

	for assessments.Next() {
		var key string
		var isCorrect int
		if err := assessments.Scan(&key, &isCorrect); err != nil {
			return "", err
		}
		s := get(key)
		s.assessed++
		s.correct += isCorrect
	}
	if err := assessments.Err(); err != nil {
		return "", err
	}

	keys := make([]string, 0, len(stats))
	for key := range stats {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var out strings.Builder
	fmt.Fprintf(&out, "%-8s %9s %8s %8s %8s %8s %10s\n", period, "V", "r", "E", "N", "U", "alpha")
	for _, key := range keys {
		s := stats[key]

		r, e := "-", "-"
		if len(s.visitors) > 0 {
			r = fmt.Sprintf("%.1f%%", 100*float64(len(s.contributors))/float64(len(s.visitors)))
		}
		if len(s.contributors) > 0 {
			e = fmt.Sprintf("%.1f", float64(s.contributions)/float64(len(s.contributors)))
		}
		alpha := "-"
		if s.assessed > 0 {
			alpha = fmt.Sprintf("%.1f%%/%d", 100*float64(s.correct)/float64(s.assessed), s.assessed)
		}

		fmt.Fprintf(&out, "%-8s %9d %8s %8s %8d %8d %10s\n", key, len(s.visitors), r, e, s.contributions, len(s.rowsAdded), alpha)
	}
	return out.String(), nil
}
