package e2e

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestHub_Search exercises `pvtr search` end to end against fakeHub's
// GET /v1/plugins listing: keyword filtering, --signed filtering, --json
// output, and error handling when the hub fails.
func TestHub_Search(t *testing.T) {
	e := newEnv(t)

	t.Run("filters by keyword and ranks exact plugin ID first", func(t *testing.T) {
		h := newFakeHub(t)
		h.publish("acme", "my-repo-check", "0.4.0", h.indexDigest())
		h.publish("acme", "repo", "2.0.0", h.indexDigest())
		h.publish("acme", "k8s-audit", "0.5.0", h.indexDigest())

		r := e.run(t, nil, "--hub-url", h.URL(), "search", "repo")
		if r.code != testPass {
			t.Fatalf("search failed:\n%s", r)
		}
		if strings.Contains(r.stdout, "acme/k8s-audit") {
			t.Errorf("did not expect non-matching plugin in output:\n%s", r)
		}
		exactIdx := strings.Index(r.stdout, "acme/repo")
		subIdx := strings.Index(r.stdout, "acme/my-repo-check")
		if exactIdx < 0 || subIdx < 0 || exactIdx > subIdx {
			t.Errorf("expected exact match acme/repo before alphabetically earlier acme/my-repo-check:\n%s", r)
		}
		if !h.sawPrefix("/v1/plugins") {
			t.Errorf("hub listing was never requested: %v", h.seen())
		}
	})

	t.Run("filters to signed releases with --signed and formats --json", func(t *testing.T) {
		h := newFakeHub(t)
		h.publish("openssf", "github-repo", "1.2.0", h.indexDigest())
		h.mu.Lock()
		h.listing = append(h.listing, listingItem{
			Namespace:     "acme",
			PluginID:      "github-unsigned",
			LatestVersion: "0.1.0",
			Signed:        false,
		})
		h.mu.Unlock()

		r := e.run(t, nil, "--hub-url", h.URL(), "search", "github", "--signed", "--json")
		if r.code != testPass {
			t.Fatalf("search --signed --json failed:\n%s", r)
		}
		var results []struct {
			Coordinate    string   `json:"coordinate"`
			LatestVersion string   `json:"latestVersion"`
			Signed        bool     `json:"signed"`
			Installed     []string `json:"installed"`
		}
		if err := json.Unmarshal([]byte(r.stdout), &results); err != nil {
			t.Fatalf("search --json did not parse: %v\n%s", err, r)
		}
		if len(results) != 1 {
			t.Fatalf("expected 1 signed result, got %d:\n%s", len(results), r)
		}
		got := results[0]
		if got.Coordinate != "openssf/github-repo" || got.LatestVersion != "1.2.0" || !got.Signed {
			t.Errorf("unexpected search result: %+v", got)
		}
	})

	t.Run("fails cleanly when the hub returns an error", func(t *testing.T) {
		h := newFakeHub(t)
		h.mu.Lock()
		h.listingStatus = 500
		h.mu.Unlock()

		r := e.run(t, nil, "--hub-url", h.URL(), "search")
		if r.code != internalError {
			t.Fatalf("want exit %d:\n%s", internalError, r)
		}
		if r.stdout != "" {
			t.Errorf("expected empty stdout on hub failure:\n%s", r)
		}
		if !strings.Contains(r.stderr, "500") {
			t.Errorf("expected status 500 in stderr:\n%s", r)
		}
		if strings.Contains(r.stderr, "Usage:") {
			t.Errorf("expected usage text to be suppressed on hub error:\n%s", r)
		}
	})
}
