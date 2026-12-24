package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"

	"drafty3/datasets"
	"drafty3/store"
)

// turns flags into public github issues, one way: nothing is read back from github. Run from cron. If
// github is down, flags stay waiting and the next run posts them.
//
// Needs GITHUB_TOKEN, limited to issues on the conversation repo, and GITHUB_REPO as "owner/name".
// Issue text must never identify a contributor, so browser ids and sessions are left out.
func main() {
	configPath := flag.String("datasets", "", "Path to datasets.json")
	dbRoot := flag.String("db_root", "", "Directory holding the dataset dbs")
	siteURL := flag.String("site", "https://drafty-research.github.io/drafty", "Base url of the spreadsheet site")
	maxPerRun := flag.Int("max", 30, "Most issues to create in one run, to stay under github's limits")
	delay := flag.Duration("delay", 2500*time.Millisecond, "Wait between issues, to stay under github's limits")
	flag.Parse()

	// GITHUB_REPO is the shared repo, for datasets without their own issueRepo in datasets.json
	token, sharedRepo := os.Getenv("GITHUB_TOKEN"), os.Getenv("GITHUB_REPO")
	if *configPath == "" || *dbRoot == "" || token == "" {
		log.Fatal("requires --datasets, --db_root, and the GITHUB_TOKEN env var")
	}

	apiBase := os.Getenv("GITHUB_API")
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}

	enabled, err := datasets.Load(*configPath)
	if err != nil {
		log.Fatal(err)
	}

	// one client per repo, so each keeps its own record of the labels it has made
	clients := map[string]*github{}
	httpClient := &http.Client{Timeout: 30 * time.Second}

	remaining := *maxPerRun
	for _, name := range datasets.Names(enabled) {
		dbPath := filepath.Join(*dbRoot, enabled[name].DB)
		if _, err := os.Stat(dbPath); err != nil {
			continue
		}
		repo := enabled[name].RepoOr(sharedRepo)
		if repo == "" {
			log.Printf("%s: no issueRepo in datasets.json and no GITHUB_REPO, skipping", name)
			continue
		}
		if clients[repo] == nil {
			clients[repo] = &github{base: apiBase, repo: repo, token: token, http: httpClient, labels: map[string]bool{}}
		}

		db, err := store.OpenDataset(dbPath)
		if err != nil {
			log.Fatal(err)
		}

		posted, err := syncDataset(db, clients[repo], name, strings.TrimRight(*siteURL, "/"), remaining, *delay)
		log.Printf("%s: created %d issues", name, posted)
		if err != nil {
			log.Fatalf("%s: %v", name, err)
		}
		remaining -= posted
		if remaining <= 0 {
			break
		}
	}
}

// pendingFlag is a flag waiting for an issue, with what the issue needs to show
type pendingFlag struct {
	IDFlag         int64
	IDRow          int64
	Reason         string
	Source         *string
	SuggestedValue *string
	Reviewer       *string
	ColumnName     *string
	FlaggedValue   *string
}

// syncDataset posts flags oldest first, skipping columns kept out of public issues
func syncDataset(db *gorm.DB, client *github, dataset, site string, limit int, delay time.Duration) (int, error) {
	var flags []pendingFlag
	err := db.Raw(`
		SELECT f.idFlag AS id_flag, f.idRow AS id_row, f.reason, f.source, f.suggestedValue AS suggested_value,
		       f.reviewer, c.name AS column_name, v.value AS flagged_value
		FROM Flag f
		LEFT JOIN "Column" c ON c.idColumn = f.idColumn
		LEFT JOIN CellValue v ON v.idCellValue = f.idCellValue
		WHERE f.githubIssue IS NULL AND (c.idColumn IS NULL OR c.publicIssues = 1)
		ORDER BY f.idFlag
		LIMIT ?`, limit).Scan(&flags).Error
	if err != nil {
		return 0, err
	}

	posted := 0
	for i, f := range flags {
		if i > 0 {
			time.Sleep(delay)
		}

		labels := []string{"dataset:" + dataset}
		if f.ColumnName != nil {
			labels = append(labels, "column:"+*f.ColumnName)
		}
		// agents and people can filter issues by who was asked to review them
		if f.Reviewer != nil {
			labels = append(labels, "review:"+*f.Reviewer)
		}
		marker := issueMarker(dataset, f.IDFlag)

		number, err := client.findIssue(marker)
		if err != nil {
			return posted, err
		}
		if number == 0 {
			number, err = client.createIssue(issueTitle(dataset, f), issueBody(dataset, site, f), labels)
			if err != nil {
				return posted, err
			}
		}

		// if saving fails, the marker stops the next run from posting it twice
		if err := db.Model(&store.Flag{}).Where("idFlag = ?", f.IDFlag).Update("githubIssue", number).Error; err != nil {
			return posted, err
		}
		posted++
	}
	return posted, nil
}

// issueMarker is searched for before creating an issue, in case an earlier run crashed before saving its number
func issueMarker(dataset string, idFlag int64) string {
	return fmt.Sprintf("drafty-flag-%s-%d", dataset, idFlag)
}

func issueTitle(dataset string, f pendingFlag) string {
	subject := fmt.Sprintf("row %d", f.IDRow)
	if f.ColumnName != nil {
		subject = fmt.Sprintf("%s in row %d", *f.ColumnName, f.IDRow)
	}
	title := fmt.Sprintf("[%s] %s", dataset, subject)
	if f.FlaggedValue != nil {
		title += fmt.Sprintf(": %q may be wrong", truncate(*f.FlaggedValue, 80))
	}
	return neutralize(title)
}

func issueBody(dataset, site string, f pendingFlag) string {
	link := fmt.Sprintf("%s/%s?row=%d", site, dataset, f.IDRow)
	if f.ColumnName != nil {
		link += "&col=" + url.QueryEscape(*f.ColumnName)
	}
	link += fmt.Sprintf("&fromFlag=%d", f.IDFlag)

	var b strings.Builder
	if f.FlaggedValue != nil {
		fmt.Fprintf(&b, "**Value:** %s\n\n", neutralize(*f.FlaggedValue))
	}
	fmt.Fprintf(&b, "**Reason:** %s\n\n", neutralize(f.Reason))
	if f.Source != nil {
		fmt.Fprintf(&b, "**Source:** %s\n\n", neutralize(*f.Source))
	}
	if f.SuggestedValue != nil {
		fmt.Fprintf(&b, "**Suggested value:** %s\n\n", neutralize(*f.SuggestedValue))
	}
	if f.Reviewer != nil {
		fmt.Fprintf(&b, "**Review by:** %s\n\n", reviewerText(*f.Reviewer))
	}
	fmt.Fprintf(&b, "**[View or edit this in the spreadsheet](%s)**\n\n", link)
	fmt.Fprintf(&b, "`%s`\n", issueMarker(dataset, f.IDFlag))
	return b.String()
}

// reviewerText says in words who the flagger asked to review the flag
func reviewerText(reviewer string) string {
	switch reviewer {
	case store.ReviewerHuman:
		return "a person"
	case store.ReviewerAI:
		return "an AI agent"
	default:
		return "a person or an AI agent"
	}
}

// neutralize stops anonymous text from pinging people or linking to other issues on github, and from
// starting its own markdown structure
func neutralize(s string) string {
	s = strings.ReplaceAll(s, "@", "@​")
	s = strings.ReplaceAll(s, "#", "#​")
	return strings.Join(strings.Fields(s), " ")
}

func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

// github is the small part of the github api this needs
type github struct {
	base   string
	repo   string
	token  string
	http   *http.Client
	labels map[string]bool
}

func (g *github) do(method, path string, body any, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequest(method, g.base+path, reader)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	res, err := g.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()

	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return res.StatusCode, err
	}
	if res.StatusCode >= 300 {
		return res.StatusCode, fmt.Errorf("github %s %s: %d %s", method, path, res.StatusCode, truncate(string(raw), 300))
	}
	if out != nil {
		return res.StatusCode, json.Unmarshal(raw, out)
	}
	return res.StatusCode, nil
}

// findIssue returns the issue already posted for a marker, or 0
func (g *github) findIssue(marker string) (int64, error) {
	var found struct {
		Items []struct {
			Number int64 `json:"number"`
		} `json:"items"`
	}
	q := url.QueryEscape(fmt.Sprintf(`"%s" repo:%s is:issue`, marker, g.repo))
	if _, err := g.do(http.MethodGet, "/search/issues?q="+q, nil, &found); err != nil {
		return 0, err
	}
	if len(found.Items) > 0 {
		return found.Items[0].Number, nil
	}
	return 0, nil
}

func (g *github) createIssue(title, body string, labels []string) (int64, error) {
	for _, label := range labels {
		if err := g.ensureLabel(label); err != nil {
			return 0, err
		}
	}

	var created struct {
		Number int64 `json:"number"`
	}
	_, err := g.do(http.MethodPost, "/repos/"+g.repo+"/issues", map[string]any{
		"title":  title,
		"body":   body,
		"labels": labels,
	}, &created)
	return created.Number, err
}

// ensureLabel creates a label the first time it's used; 422 means it already exists
func (g *github) ensureLabel(name string) error {
	if g.labels[name] {
		return nil
	}
	status, err := g.do(http.MethodPost, "/repos/"+g.repo+"/labels", map[string]any{"name": name, "color": "2a9cff"}, nil)
	if err != nil && status != http.StatusUnprocessableEntity {
		return err
	}
	g.labels[name] = true
	return nil
}
