package main

import (
	"path/filepath"
	"strings"
	"testing"

	"drafty3/store"
)

func TestReport(t *testing.T) {
	dir := t.TempDir()
	dbPath, usersPath := filepath.Join(dir, "test.db"), filepath.Join(dir, "users.db")

	db, err := store.OpenDataset(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	users, err := store.OpenUsers(usersPath)
	if err != nil {
		t.Fatal(err)
	}

	for _, stmt := range []string{
		`INSERT INTO "User"(idUser, kind, name) VALUES (1, 'human', NULL), (2, 'human', NULL), (3, 'human', NULL), (4, 'human', NULL), (8, 'agent', 'a'), (9, 'system', 'seed')`,
		`INSERT INTO Session(idSession, idUser, "end") VALUES (1, 1, 'x'), (2, 2, 'x'), (3, 3, 'x'), (4, 4, 'x'), (8, 8, 'x'), (9, 9, 'x')`,
	} {
		if err := users.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, stmt := range []string{
		`INSERT INTO "Column"(idColumn, name) VALUES (1, 'Name')`,
		`INSERT INTO "Row"(idRow) VALUES (1), (2)`,
		`INSERT INTO CellValue(idCellValue, idRow, idColumn, value, idSession) VALUES (1, 1, 1, 'A', 9), (2, 1, 1, 'B', 1), (3, 2, 1, 'C', 2)`,
		`INSERT INTO Interaction(idInteraction, idSession, timestamp, type, idRow, idColumn, idCellValue, details) VALUES
		 (1, 9, '2026-01-01T00:00:00.000Z', 'seed', 1, 1, 1, NULL),
		 (2, 1, '2026-01-02T00:00:00.000Z', 'visit', NULL, NULL, NULL, NULL),
		 (3, 2, '2026-01-02T00:00:00.000Z', 'visit', NULL, NULL, NULL, NULL),
		 (4, 3, '2026-01-02T00:00:00.000Z', 'visit', NULL, NULL, NULL, NULL),
		 (5, 4, '2026-01-02T00:00:00.000Z', 'visit', NULL, NULL, NULL, NULL),
		 (6, 1, '2026-01-02T10:00:00.000Z', 'edit', 1, 1, 2, NULL),
		 (7, 1, '2026-01-02T10:00:01.000Z', 'edit', 1, 1, 2, NULL),
		 (8, 2, '2026-01-02T10:00:00.000Z', 'row_add', 2, 1, 3, NULL),
		 (9, 3, '2026-01-02T10:00:00.000Z', 'edit', 1, 1, 1, NULL),
		 (10, 3, '2026-01-02T10:00:02.000Z', 'edit', 1, 1, 2, '{"undoOf":9}'),
		 (11, 8, '2026-01-02T10:00:00.000Z', 'flag_raise', 1, 1, 2, NULL),
		 (12, 1, '2025-06-01T00:00:00.000Z', 'visit', NULL, NULL, NULL, NULL)`,
		`INSERT INTO Assessment(idCellValue, asOf, isCorrect, idSession) VALUES
		 (2, '2026-01-02T10:00:00.000Z', 1, 9),
		 (3, '2026-01-02T10:00:00.000Z', 0, 9),
		 (3, '2026-01-02T10:00:00.000Z', NULL, 9)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}

	report, err := buildReport(dbPath, usersPath, "year")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + report)

	lines := strings.Split(strings.TrimSpace(report), "\n")
	if len(lines) != 3 {
		t.Fatalf("report = %s", report)
	}

	// 2026: 4 visitors; 2 contributed (the third's edit was undone straight away); 3 contributions
	// (two edits and a row_add), 1 row added; two judgments with an answer, one correct
	fields := strings.Fields(lines[2])
	want := []string{"2026", "4", "50.0%", "1.5", "3", "1", "50.0%/2"}
	if strings.Join(fields, " ") != strings.Join(want, " ") {
		t.Fatalf("got %v, want %v", fields, want)
	}

	// someone who contributed always counts as a visitor, so r can't pass 100%
	if err := db.Exec(`INSERT INTO Interaction(idSession, timestamp, type, idRow, idColumn, idCellValue) VALUES (4, '2024-01-01T00:00:00.000Z', 'edit', 1, 1, 2)`).Error; err != nil {
		t.Fatal(err)
	}
	withoutVisit, err := buildReport(dbPath, usersPath, "year")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(withoutVisit, "100.0%") {
		t.Fatalf("report = %s", withoutVisit)
	}

	// 2025: one visitor and nothing else
	fields = strings.Fields(lines[1])
	want = []string{"2025", "1", "0.0%", "-", "0", "0", "-"}
	if strings.Join(fields, " ") != strings.Join(want, " ") {
		t.Fatalf("got %v, want %v", fields, want)
	}
}
