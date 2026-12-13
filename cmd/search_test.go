package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
)

type searchHubItem struct {
	Namespace     string `json:"namespace"`
	PluginID      string `json:"plugin_id"`
	LatestVersion string `json:"latest_version"`
	Signed        bool   `json:"signed"`
}

type searchJSONItem struct {
	Coordinate    string   `json:"coordinate"`
	LatestVersion string   `json:"latestVersion"`
	Signed        bool     `json:"signed"`
	Installed     []string `json:"installed"`
}

func newSearchTestHub(t *testing.T, status int, items []searchHubItem) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/plugins" {
			http.NotFound(w, r)
			return
		}
		if status != 0 && status != http.StatusOK {
			http.Error(w, http.StatusText(status), status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runSearchCLI(t *testing.T, hubURL, binDir string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	t.Cleanup(viper.Reset)
	viper.Reset()

	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	for _, key := range []string{
		"PVTR_HUB_URL",
		"PVTR_CONFIG",
		"PVTR_BINARIES_PATH",
		"PVTR_LOGLEVEL",
	} {
		t.Setenv(key, "")
	}
	t.Chdir(t.TempDir())

	var outBuf, errBuf bytes.Buffer
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
	c.rootCmd.SetOut(&outBuf)
	c.rootCmd.SetErr(&errBuf)

	fullArgs := append([]string{"--hub-url", hubURL, "--binaries-path", binDir, "search"}, args...)
	c.rootCmd.SetArgs(fullArgs)
	code = c.executeWithArgs(fullArgs)
	return code, outBuf.String(), errBuf.String()
}

func TestSearchCmd_Flags(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addSearchCmd()

	cmd, _, err := c.rootCmd.Find([]string{"search"})
	if err != nil {
		t.Fatalf("expected to find search command: %v", err)
	}
	for _, name := range []string{"signed", "json"} {
		flag := cmd.Flags().Lookup(name)
		if flag == nil {
			t.Errorf("expected --%s flag to be registered on search", name)
			continue
		}
		if flag.DefValue != "false" {
			t.Errorf("expected --%s default to be false, got %q", name, flag.DefValue)
		}
	}
}

func TestSearchCmd_ListsFiltersRanksAndShowsInstalled(t *testing.T) {
	hub := newSearchTestHub(t, http.StatusOK, []searchHubItem{
		{Namespace: "acme", PluginID: "my-repo-check", LatestVersion: "0.4.0", Signed: true},
		{Namespace: "openssf", PluginID: "github-repo", LatestVersion: "1.2.0", Signed: true},
		{Namespace: "acme", PluginID: "repo", LatestVersion: "2.0.0", Signed: true},
		{Namespace: "acme", PluginID: "k8s-audit", LatestVersion: "0.9.0", Signed: false},
	})
	binDir := filepath.Join(t.TempDir(), "bin")
	doctorInstall(t, binDir, []manifestPlugin{
		doctorGrcPlugin("openssf/github-repo", "1.1.0"),
	})

	t.Run("no terms lists every plugin and installed version", func(t *testing.T) {
		code, stdout, stderr := runSearchCLI(t, hub.URL, binDir)
		if code != int(command.TestPass) {
			t.Fatalf("expected exit %d, got %d (stderr: %s)", command.TestPass, code, stderr)
		}
		for _, want := range []string{
			"PLUGIN", "LATEST", "SIGNED", "INSTALLED",
			"openssf/github-repo", "1.2.0", "1.1.0",
			"acme/k8s-audit",
			"4 of 4 plugins",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("expected output to contain %q, got:\n%s", want, stdout)
			}
		}
	})

	t.Run("keyword filtering ranks exact plugin ID first", func(t *testing.T) {
		code, stdout, stderr := runSearchCLI(t, hub.URL, binDir, "repo")
		if code != int(command.TestPass) {
			t.Fatalf("expected exit %d, got %d (stderr: %s)", command.TestPass, code, stderr)
		}
		if strings.Contains(stdout, "acme/k8s-audit") {
			t.Errorf("did not expect non-matching plugin in output:\n%s", stdout)
		}
		exactIdx := strings.Index(stdout, "acme/repo")
		subIdx := strings.Index(stdout, "acme/my-repo-check")
		if exactIdx < 0 || subIdx < 0 || exactIdx > subIdx {
			t.Errorf("expected exact plugin ID match acme/repo before alphabetically earlier acme/my-repo-check, got:\n%s", stdout)
		}
	})

	t.Run("no match prints empty summary", func(t *testing.T) {
		code, stdout, stderr := runSearchCLI(t, hub.URL, binDir, "nonexistent")
		if code != int(command.TestPass) {
			t.Fatalf("expected exit %d, got %d (stderr: %s)", command.TestPass, code, stderr)
		}
		if !strings.Contains(stdout, "No plugins matching") {
			t.Errorf("expected no-match message, got:\n%s", stdout)
		}
	})
}

func TestSearchCmd_SignedOnlyAndJSON(t *testing.T) {
	hub := newSearchTestHub(t, http.StatusOK, []searchHubItem{
		{Namespace: "openssf", PluginID: "github-repo", LatestVersion: "1.2.0", Signed: true},
		{Namespace: "acme", PluginID: "github-unsigned", LatestVersion: "0.1.0", Signed: false},
	})
	binDir := filepath.Join(t.TempDir(), "bin")
	doctorInstall(t, binDir, []manifestPlugin{
		doctorGrcPlugin("openssf/github-repo", "1.0.0"),
	})

	t.Run("--signed omits unsigned plugins", func(t *testing.T) {
		code, stdout, stderr := runSearchCLI(t, hub.URL, binDir, "github", "--signed")
		if code != int(command.TestPass) {
			t.Fatalf("expected exit %d, got %d (stderr: %s)", command.TestPass, code, stderr)
		}
		if !strings.Contains(stdout, "openssf/github-repo") {
			t.Errorf("expected signed plugin in output:\n%s", stdout)
		}
		if strings.Contains(stdout, "acme/github-unsigned") {
			t.Errorf("did not expect unsigned plugin in --signed output:\n%s", stdout)
		}
	})

	t.Run("--json outputs structured results", func(t *testing.T) {
		code, stdout, stderr := runSearchCLI(t, hub.URL, binDir, "github", "--signed", "--json")
		if code != int(command.TestPass) {
			t.Fatalf("expected exit %d, got %d (stderr: %s)", command.TestPass, code, stderr)
		}
		var results []searchJSONItem
		if err := json.Unmarshal([]byte(stdout), &results); err != nil {
			t.Fatalf("expected valid JSON, got %v:\n%s", err, stdout)
		}
		if len(results) != 1 {
			t.Fatalf("expected 1 result, got %d: %+v", len(results), results)
		}
		got := results[0]
		if got.Coordinate != "openssf/github-repo" || got.LatestVersion != "1.2.0" || !got.Signed {
			t.Errorf("unexpected JSON item: %+v", got)
		}
		if len(got.Installed) != 1 || got.Installed[0] != "1.0.0" {
			t.Errorf("expected installed=[1.0.0], got %v", got.Installed)
		}
	})

	t.Run("--json with no matches returns empty array", func(t *testing.T) {
		code, stdout, stderr := runSearchCLI(t, hub.URL, binDir, "does-not-exist", "--json")
		if code != int(command.TestPass) {
			t.Fatalf("expected exit %d, got %d (stderr: %s)", command.TestPass, code, stderr)
		}
		var results []searchJSONItem
		if err := json.Unmarshal([]byte(stdout), &results); err != nil {
			t.Fatalf("expected valid JSON array, got %v:\n%s", err, stdout)
		}
		if len(results) != 0 {
			t.Errorf("expected 0 results, got %d", len(results))
		}
	})
}

func TestSearchCmd_HubErrorAndBadFlag(t *testing.T) {
	hub := newSearchTestHub(t, http.StatusInternalServerError, nil)
	binDir := filepath.Join(t.TempDir(), "bin")

	code, stdout, stderr := runSearchCLI(t, hub.URL, binDir)
	if code != int(command.TestFail) {
		t.Fatalf("expected exit %d on hub 500, got %d (stderr: %s)", command.TestFail, code, stderr)
	}
	if stdout != "" {
		t.Errorf("expected empty stdout on hub failure, got:\n%s", stdout)
	}
	if !strings.Contains(stderr, "500") {
		t.Errorf("expected stderr to mention status 500, got:\n%s", stderr)
	}
	if strings.Contains(stderr, "Usage:") {
		t.Errorf("expected usage text to be suppressed on runtime hub error, got:\n%s", stderr)
	}

	code, stdout, stderr = runSearchCLI(t, hub.URL, binDir, "--unknown-flag")
	if code != int(command.BadUsage) {
		t.Errorf("expected exit %d for unknown flag, got %d", command.BadUsage, code)
	}
	if !strings.Contains(stderr, "unknown flag") {
		t.Errorf("expected stderr to mention 'unknown flag', got:\n%s", stderr)
	}
	if !strings.Contains(stdout, "Usage:") {
		t.Errorf("expected usage output on bad flag, got stdout:\n%s", stdout)
	}
}
