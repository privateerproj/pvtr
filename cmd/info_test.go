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
	"github.com/privateerproj/privateer-sdk/command/harness"
)

type infoHubRecord struct {
	Namespace      string           `json:"namespace"`
	PluginID       string           `json:"plugin_id"`
	LatestVersion  string           `json:"latest_version"`
	SignerIdentity string           `json:"signer_identity,omitempty"`
	Releases       []infoHubRelease `json:"releases"`
}

type infoHubRelease struct {
	Version     string `json:"version"`
	IndexDigest string `json:"index_digest,omitempty"`
	Signed      bool   `json:"signed"`
}

func newInfoTestHub(t *testing.T, status int, records map[string]infoHubRecord) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/v1/plugins/") {
			http.NotFound(w, r)
			return
		}
		if status != 0 && status != http.StatusOK {
			http.Error(w, http.StatusText(status), status)
			return
		}
		coord := strings.TrimPrefix(r.URL.Path, "/v1/plugins/")
		rec, ok := records[coord]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rec)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runInfoCLI(t *testing.T, hubURL, binDir string, args ...string) (code int, stdout, stderr string) {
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

	fullArgs := append([]string{"--hub-url", hubURL, "--binaries-path", binDir, "info"}, args...)
	c.rootCmd.SetArgs(fullArgs)
	code = c.executeWithArgs(fullArgs)
	return code, outBuf.String(), errBuf.String()
}

func TestInfoCmd_Shape(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addInfoCmd()

	cmd, _, err := c.rootCmd.Find([]string{"info"})
	if err != nil {
		t.Fatalf("expected to find info command: %v", err)
	}
	if cmd.Name() != "info" {
		t.Fatalf("info resolved to %q, want the SDK's info command", cmd.Name())
	}
	if !strings.Contains(cmd.Short, "grc.store") {
		t.Errorf("unexpected short help: %q", cmd.Short)
	}
	if cmd.Flags().Lookup("json") == nil {
		t.Error("expected --json flag")
	}
}

func TestInfoCmd_MissingArgIsBadUsage(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addInfoCmd()

	c.rootCmd.SetArgs([]string{"info"})
	err := c.rootCmd.Execute()
	if got := harness.ExitCode(err); got != harness.BadUsage {
		t.Fatalf("exit code = %d, want %d (BadUsage); err = %v", got, harness.BadUsage, err)
	}
}

func TestInfoCmd_BadUsage(t *testing.T) {
	hub := newInfoTestHub(t, http.StatusOK, nil)
	binDir := filepath.Join(t.TempDir(), "bin")

	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "malformed coordinate", args: []string{"notacoordinate"}},
		{name: "coordinate with version", args: []string{"acme/scanner@1.0.0"}},
		{name: "extra positional arg", args: []string{"acme/scanner", "extra"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := runInfoCLI(t, hub.URL, binDir, tc.args...)
			if code != int(command.BadUsage) {
				t.Fatalf("exit code = %d, want %d (BadUsage); stderr = %s", code, command.BadUsage, stderr)
			}
		})
	}
}

func TestInfoCmd_JSON(t *testing.T) {
	const hubSigner = "https://github.com/acme/scanner/.github/workflows/release.yml@refs/heads/main"
	hub := newInfoTestHub(t, http.StatusOK, map[string]infoHubRecord{
		"acme/scanner": {
			Namespace:      "acme",
			PluginID:       "scanner",
			LatestVersion:  "1.3.0",
			SignerIdentity: hubSigner,
			Releases: []infoHubRelease{
				{Version: "1.3.0", IndexDigest: "sha256:aaa", Signed: true},
				{Version: "1.2.0", IndexDigest: "sha256:bbb", Signed: true},
			},
		},
	})

	t.Run("published and not installed", func(t *testing.T) {
		binDir := filepath.Join(t.TempDir(), "bin")
		code, stdout, stderr := runInfoCLI(t, hub.URL, binDir, "acme/scanner", "--json")
		if code != int(command.TestPass) {
			t.Fatalf("exit code = %d, want %d (TestPass); stderr = %s", code, command.TestPass, stderr)
		}

		var got struct {
			Coordinate     string `json:"coordinate"`
			Published      bool   `json:"published"`
			LatestVersion  string `json:"latestVersion"`
			SignerIdentity string `json:"signerIdentity"`
			Installed      []struct {
				Version string `json:"version"`
			} `json:"installed"`
		}
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("invalid JSON %v:\n%s", err, stdout)
		}
		if got.Coordinate != "acme/scanner" || !got.Published || got.LatestVersion != "1.3.0" || got.SignerIdentity != hubSigner {
			t.Errorf("unexpected JSON payload: %+v\nraw:\n%s", got, stdout)
		}
		if len(got.Installed) != 0 {
			t.Errorf("expected no installed versions, got %v", got.Installed)
		}
	})

	for _, tc := range []struct {
		name         string
		pinned       string
		wantIdentity string
	}{
		{name: "matching pinned signer", pinned: hubSigner, wantIdentity: "match"},
		{name: "mismatched pinned signer", pinned: "https://example.com/old-signer", wantIdentity: "changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binDir := filepath.Join(t.TempDir(), "bin")
			p := doctorGrcPlugin("acme/scanner", "1.2.0")
			p.SignerIdentity = tc.pinned
			doctorInstall(t, binDir, []manifestPlugin{p})

			code, stdout, stderr := runInfoCLI(t, hub.URL, binDir, "acme/scanner", "--json")
			if code != int(command.TestPass) {
				t.Fatalf("exit code = %d, want %d (TestPass); stderr = %s", code, command.TestPass, stderr)
			}

			var got struct {
				Coordinate string `json:"coordinate"`
				Installed  []struct {
					Version   string `json:"version"`
					Published bool   `json:"published"`
				} `json:"installed"`
				PinnedIdentity  string `json:"pinnedIdentity"`
				Identity        string `json:"identity"`
				UpdateAvailable bool   `json:"updateAvailable"`
			}
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatalf("invalid JSON %v:\n%s", err, stdout)
			}
			if got.Coordinate != "acme/scanner" || len(got.Installed) != 1 || got.Installed[0].Version != "1.2.0" || !got.Installed[0].Published {
				t.Errorf("unexpected installed info: %+v\nraw:\n%s", got, stdout)
			}
			if got.PinnedIdentity != tc.pinned {
				t.Errorf("pinnedIdentity = %q, want %q", got.PinnedIdentity, tc.pinned)
			}
			if got.Identity != tc.wantIdentity {
				t.Errorf("identity = %q, want %q\nraw:\n%s", got.Identity, tc.wantIdentity, stdout)
			}
			if !got.UpdateAvailable {
				t.Errorf("expected updateAvailable=true\nraw:\n%s", stdout)
			}
		})
	}
}

func TestInfoCmd_NotPublishedExitsTestFail(t *testing.T) {
	hub := newInfoTestHub(t, http.StatusOK, map[string]infoHubRecord{})
	binDir := filepath.Join(t.TempDir(), "bin")

	code, stdout, stderr := runInfoCLI(t, hub.URL, binDir, "acme/missing", "--json")
	if code != int(command.TestFail) {
		t.Fatalf("exit code = %d, want %d (TestFail); stderr = %s", code, command.TestFail, stderr)
	}
	var got struct {
		Coordinate string `json:"coordinate"`
		Published  bool   `json:"published"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("invalid JSON %v:\n%s", err, stdout)
	}
	if got.Coordinate != "acme/missing" || got.Published {
		t.Errorf("unexpected JSON payload for missing plugin: %+v", got)
	}
}

func TestInfoCmd_HubErrorExitsInternalError(t *testing.T) {
	binDir := filepath.Join(t.TempDir(), "bin")

	t.Run("hub returns 500", func(t *testing.T) {
		hub := newInfoTestHub(t, http.StatusInternalServerError, nil)
		code, _, stderr := runInfoCLI(t, hub.URL, binDir, "acme/scanner")
		if code != int(command.InternalError) {
			t.Fatalf("exit code = %d, want %d (InternalError); stderr = %s", code, command.InternalError, stderr)
		}
	})

	t.Run("hub unreachable", func(t *testing.T) {
		hub := newInfoTestHub(t, http.StatusOK, nil)
		hub.Close()
		code, _, stderr := runInfoCLI(t, hub.URL, binDir, "acme/scanner")
		if code != int(command.InternalError) {
			t.Fatalf("exit code = %d, want %d (InternalError); stderr = %s", code, command.InternalError, stderr)
		}
	})
}
