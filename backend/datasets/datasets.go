package datasets

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

// Dataset is one entry in the repo root datasets.json, shared by the backend, cron jobs, and frontend
type Dataset struct {
	Label       string `json:"label"`
	Enabled     bool   `json:"enabled"`
	DB          string `json:"db"`
	CSV         string `json:"csv"`
	YAML        string `json:"yaml"`
	EditHistory string `json:"editHistory"`
	// the public "owner/name" GitHub repo this dataset's flags become issues in, so each dataset's
	// conversations stay with their own community. Empty uses GITHUB_REPO
	IssueRepo string `json:"issueRepo,omitempty"`
}

// RepoOr returns the dataset's own issue repo, or the shared fallback when it has none
func (d Dataset) RepoOr(fallback string) string {
	if d.IssueRepo != "" {
		return d.IssueRepo
	}
	return fallback
}

// Load reads datasets.json and returns the enabled datasets keyed by name
func Load(path string) (map[string]Dataset, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read datasets config: %w", err)
	}

	var all map[string]Dataset
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, fmt.Errorf("parse datasets config: %w", err)
	}

	enabled := make(map[string]Dataset)
	for name, ds := range all {
		if ds.Enabled {
			enabled[name] = ds
		}
	}
	return enabled, nil
}

// Names returns the dataset names in a stable order
func Names(all map[string]Dataset) []string {
	names := make([]string, 0, len(all))
	for name := range all {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// FindConfig returns the DATASETS_CONFIG env var if set, otherwise the first datasets.json found
// walking up from the working directory (the backend runs from backend/ in prod and backend/endpoints/ in dev)
func FindConfig() (string, error) {
	if path := os.Getenv("DATASETS_CONFIG"); path != "" {
		return path, nil
	}

	for _, path := range []string{"datasets.json", "../datasets.json", "../../datasets.json"} {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("datasets.json not found, set DATASETS_CONFIG")
}
