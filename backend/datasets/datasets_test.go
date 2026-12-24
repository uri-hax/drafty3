package datasets

import "testing"

// a dataset's own issue repo wins; without one its flags go to the shared repo
func TestRepoOr(t *testing.T) {
	if got := (Dataset{IssueRepo: "drafty-data/csprofs"}).RepoOr("shared/repo"); got != "drafty-data/csprofs" {
		t.Errorf("own repo = %q", got)
	}
	if got := (Dataset{}).RepoOr("shared/repo"); got != "shared/repo" {
		t.Errorf("fallback = %q", got)
	}
	if got := (Dataset{}).RepoOr(""); got != "" {
		t.Errorf("neither = %q", got)
	}
}
