package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"

	"drafty3/store"
)

// fakeGitHub records what a run asks github to do
type fakeGitHub struct {
	issues  []map[string]any
	labels  []string
	search  map[string]int64
	failing bool
}

func (f *fakeGitHub) server(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Errorf("missing token on %s", r.URL.Path)
		}
		switch {
		case f.failing:
			w.WriteHeader(http.StatusBadGateway)
		case strings.HasPrefix(r.URL.Path, "/search/issues"):
			items := []map[string]any{}
			for marker, number := range f.search {
				if strings.Contains(r.URL.Query().Get("q"), marker) {
					items = append(items, map[string]any{"number": number})
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"items": items})
		case strings.HasSuffix(r.URL.Path, "/labels"):
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.labels = append(f.labels, body["name"].(string))
			w.WriteHeader(http.StatusCreated)
		case strings.HasSuffix(r.URL.Path, "/issues"):
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.issues = append(f.issues, body)
			json.NewEncoder(w).Encode(map[string]any{"number": 100 + len(f.issues)})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
}

func setupFlags(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := store.OpenDataset(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`INSERT INTO "Column"(idColumn, name, publicIssues) VALUES (1, 'JoinYear', 1), (2, 'Gender', 0)`,
		`INSERT INTO "Row"(idRow) VALUES (12)`,
		`INSERT INTO CellValue(idCellValue, idRow, idColumn, value, active, idSession) VALUES (5, 12, 1, '2022', 1, 987654)`,
		`INSERT INTO Interaction(idInteraction, idSession, type) VALUES (1, 987654, 'flag_raise')`,
		`INSERT INTO Flag(idFlag, idInteraction, idRow, idColumn, idCellValue, reason, source, suggestedValue, reviewer)
		 VALUES (1, 1, 12, 1, 5, 'Page says 2023, cc @someone see #5', 'https://example.edu/a', '2023', 'human')`,
		`INSERT INTO Flag(idFlag, idInteraction, idRow, reason) VALUES (2, 1, 12, 'listed twice')`,
		`INSERT INTO Flag(idFlag, idInteraction, idRow, idColumn, reason) VALUES (3, 1, 12, 2, 'sensitive')`,
		`INSERT INTO Flag(idFlag, idInteraction, idRow, reason, githubIssue) VALUES (4, 1, 12, 'already posted', 7)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func newClient(url string) *github {
	return &github{base: url, repo: "uri-hax/drafty-data", token: "token", http: http.DefaultClient, labels: map[string]bool{}}
}

func TestFlagsBecomeIssues(t *testing.T) {
	db := setupFlags(t)
	fake := &fakeGitHub{search: map[string]int64{}}
	server := fake.server(t)
	defer server.Close()

	posted, err := syncDataset(db, newClient(server.URL), "csprofs", "https://site/drafty3", 30, 0)
	if err != nil {
		t.Fatal(err)
	}
	if posted != 2 || len(fake.issues) != 2 {
		t.Fatalf("posted %d, issues %d", posted, len(fake.issues))
	}

	first := fake.issues[0]
	title, body := first["title"].(string), first["body"].(string)
	if !strings.Contains(title, "JoinYear") || !strings.Contains(title, "2022") {
		t.Errorf("title = %s", title)
	}
	for _, want := range []string{"2022", "https://example.edu/a", "2023", "https://site/drafty3/csprofs?row=12&col=JoinYear&fromFlag=1", "drafty-flag-csprofs-1"} {
		if !strings.Contains(body, want) {
			t.Errorf("body is missing %q:\n%s", want, body)
		}
	}

	// anonymous text can't ping people or link other issues, and nothing identifies the contributor
	if strings.Contains(body, "@someone") || strings.Contains(body, " #5") {
		t.Errorf("body wasn't neutralized:\n%s", body)
	}
	if strings.Contains(body, "987654") {
		t.Errorf("session id leaked:\n%s", body)
	}

	// the reviewer choice is a label and a line in the body; a flag from before the choice has neither
	if !strings.Contains(body, "**Review by:** a person") {
		t.Errorf("body is missing the reviewer:\n%s", body)
	}
	if !strings.Contains(fmt.Sprint(first["labels"]), "review:human") {
		t.Errorf("labels = %v", first["labels"])
	}
	if strings.Contains(fmt.Sprint(fake.issues[1]["labels"]), "review:") || strings.Contains(fake.issues[1]["body"].(string), "Review by") {
		t.Errorf("a flag with no choice got one: %v", fake.issues[1])
	}

	// a row flag links to the row with no column
	if !strings.Contains(fake.issues[1]["body"].(string), "csprofs?row=12&fromFlag=2") {
		t.Errorf("row link: %s", fake.issues[1]["body"])
	}

	// numbers are saved, the sensitive column stays private, posted flags aren't touched
	var numbers []struct {
		IDFlag      int64
		GithubIssue *int64
	}
	db.Table("Flag").Select("idFlag AS id_flag, githubIssue AS github_issue").Order("idFlag").Scan(&numbers)
	if *numbers[0].GithubIssue != 101 || *numbers[1].GithubIssue != 102 || numbers[2].GithubIssue != nil || *numbers[3].GithubIssue != 7 {
		t.Errorf("issue numbers = %+v", numbers)
	}

	// labels are created once
	if strings.Count(strings.Join(fake.labels, ","), "dataset:csprofs") != 1 {
		t.Errorf("labels = %v", fake.labels)
	}

	// a second run has nothing to do
	posted, err = syncDataset(db, newClient(server.URL), "csprofs", "https://site/drafty3", 30, 0)
	if err != nil || posted != 0 {
		t.Errorf("second run posted %d, %v", posted, err)
	}
}

// if a run crashed after creating an issue but before saving its number, the next run finds it
func TestNoDuplicateAfterCrash(t *testing.T) {
	db := setupFlags(t)
	fake := &fakeGitHub{search: map[string]int64{"drafty-flag-csprofs-1": 55}}
	server := fake.server(t)
	defer server.Close()

	if _, err := syncDataset(db, newClient(server.URL), "csprofs", "https://site", 30, 0); err != nil {
		t.Fatal(err)
	}
	if len(fake.issues) != 1 {
		t.Fatalf("issues created = %d, flag 1 must not be posted again", len(fake.issues))
	}
	var number int64
	db.Table("Flag").Where("idFlag = 1").Pluck("githubIssue", &number)
	if number != 55 {
		t.Errorf("number = %d", number)
	}
}

// if github is down, flags wait for the next run
func TestGitHubDown(t *testing.T) {
	db := setupFlags(t)
	fake := &fakeGitHub{failing: true}
	server := fake.server(t)
	defer server.Close()

	if _, err := syncDataset(db, newClient(server.URL), "csprofs", "https://site", 30, 0); err == nil {
		t.Fatal("expected an error")
	}
	var waiting int64
	db.Table("Flag").Where("githubIssue IS NULL").Count(&waiting)
	if waiting != 3 {
		t.Errorf("waiting = %d", waiting)
	}
}
