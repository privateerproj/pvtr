package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// These tests run pvtr update against fakeHub. A real hub install requires a
// signed index, which the fake hub does not serve, so update outcomes are
// exercised via --dry-run and refusal/failure paths using recordHubInstall.
func TestHub_Update(t *testing.T) {
	e := newEnv(t)

	for _, tc := range []struct {
		name    string
		publish string
		pinned  string
		args    []string
		code    int
		status  string
		wantTo  string
	}{
		{
			name:    "dry-run reports available update without modifying plugins",
			publish: "1.3.0",
			pinned:  fakeSigner,
			args:    []string{"--dry-run"},
			code:    testPass,
			status:  "would-update",
			wantTo:  "1.3.0",
		},
		{
			name:    "up-to-date plugin succeeds",
			publish: "1.2.0",
			pinned:  fakeSigner,
			code:    testPass,
			status:  "up-to-date",
		},
		{
			name:   "plugin no longer published is skipped",
			pinned: fakeSigner,
			code:   testPass,
			status: "skipped",
		},
		{
			name:    "changed signer identity is refused without attempting install",
			publish: "1.3.0",
			pinned:  "https://example.com/old-signer",
			code:    internalError,
			status:  "identity-changed",
			wantTo:  "1.3.0",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFakeHub(t)
			if tc.publish != "" {
				h.publish("acme", "scanner", tc.publish, h.indexDigest())
			}
			pe := e.withPluginDir(t)
			recordHubInstall(t, pe.bin, "acme/scanner", "1.2.0", tc.pinned)
			before := snapshot(t, pe.bin)

			args := append([]string{"--hub-url", h.URL(), "update", "--json"}, tc.args...)
			r := pe.run(t, nil, args...)

			if r.code != tc.code {
				t.Errorf("exit %d, want %d:\n%s", r.code, tc.code, r)
			}
			report := decodeUpdateReport(t, r)
			if len(report) != 1 || report[0].Name != "acme/scanner" || report[0].From != "1.2.0" || report[0].To != tc.wantTo || report[0].Status != tc.status {
				t.Errorf("want acme/scanner from=1.2.0 to=%q status=%q:\n%s", tc.wantTo, tc.status, r)
			}
			assertUnchanged(t, pe.bin, before)
		})
	}
}

func TestHub_UpdateDryRunPruneRespectsConfigPins(t *testing.T) {
	e := newEnv(t)
	h := newFakeHub(t)
	h.publish("acme", "scanner", "1.3.0", h.indexDigest())

	t.Run("unpinned version would be pruned", func(t *testing.T) {
		pe := e.withPluginDir(t)
		recordHubInstall(t, pe.bin, "acme/scanner", "1.2.0", fakeSigner)
		before := snapshot(t, pe.bin)

		r := pe.run(t, nil, "--hub-url", h.URL(), "update", "--dry-run", "--prune", "--json")
		if r.code != testPass {
			t.Fatalf("exit %d, want %d:\n%s", r.code, testPass, r)
		}
		report := decodeUpdateReport(t, r)
		if len(report) != 1 || report[0].Status != "would-update" || !slices.Equal(report[0].Pruned, []string{"1.2.0"}) || len(report[0].Kept) != 0 {
			t.Errorf("expected would-update with pruned=[1.2.0] and empty kept:\n%s", r)
		}
		assertUnchanged(t, pe.bin, before)
	})

	t.Run("version pinned in active config is kept", func(t *testing.T) {
		pe := e.withPluginDir(t)
		recordHubInstall(t, pe.bin, "acme/scanner", "1.2.0", fakeSigner)
		before := snapshot(t, pe.bin)

		cfg := filepath.Join(t.TempDir(), "config.yml")
		content := "targets:\n  pinned:\n    plugin: acme/scanner\n    version: \"1.2.0\"\n    policy:\n      catalogs: [osps-baseline]\n      applicability: [maturity-1]\n"
		if err := os.WriteFile(cfg, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		r := pe.run(t, nil, "-c", cfg, "--hub-url", h.URL(), "update", "--dry-run", "--prune", "--json")
		if r.code != testPass {
			t.Fatalf("exit %d, want %d:\n%s", r.code, testPass, r)
		}
		report := decodeUpdateReport(t, r)
		if len(report) != 1 || report[0].Status != "would-update" || !slices.Equal(report[0].Kept, []string{"1.2.0"}) || len(report[0].Pruned) != 0 {
			t.Errorf("expected would-update with kept=[1.2.0] and empty pruned:\n%s", r)
		}
		if len(report[0].ConfigPins) != 1 || report[0].ConfigPins[0].Target != "pinned" || report[0].ConfigPins[0].Version != "1.2.0" {
			t.Errorf("expected configPins=[{pinned 1.2.0}]:\n%s", r)
		}
		assertUnchanged(t, pe.bin, before)
	})
}

func TestHub_UpdateFailures(t *testing.T) {
	e := newEnv(t)

	t.Run("hub cannot be reached", func(t *testing.T) {
		pe := e.withPluginDir(t)
		recordHubInstall(t, pe.bin, "acme/scanner", "1.2.0", fakeSigner)
		before := snapshot(t, pe.bin)

		r := pe.pvtr(t, "update", "--json")
		if r.code != internalError {
			t.Errorf("exit %d, want %d:\n%s", r.code, internalError, r)
		}
		report := decodeUpdateReport(t, r)
		if len(report) != 1 || report[0].Name != "acme/scanner" || report[0].Status != "failed" {
			t.Errorf("expected acme/scanner failed:\n%s", r)
		}
		assertUnchanged(t, pe.bin, before)
	})

	t.Run("plugin not installed", func(t *testing.T) {
		r := e.withPluginDir(t).pvtr(t, "update", "acme/missing")
		if r.code != badUsage || !strings.Contains(r.stderr, "acme/missing is not installed") {
			t.Errorf("want exit %d naming missing plugin:\n%s", badUsage, r)
		}
	})

	t.Run("malformed active config", func(t *testing.T) {
		pe := e.withPluginDir(t)
		recordHubInstall(t, pe.bin, "acme/scanner", "1.2.0", fakeSigner)
		before := snapshot(t, pe.bin)

		cfg := filepath.Join(t.TempDir(), "broken.yml")
		if err := os.WriteFile(cfg, []byte("targets: [\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		r := pe.pvtr(t, "-c", cfg, "update")
		if r.code != badUsage {
			t.Errorf("exit %d, want %d:\n%s", r.code, badUsage, r)
		}
		assertUnchanged(t, pe.bin, before)
	})
}

type updateReportEntry struct {
	Name       string   `json:"name"`
	From       string   `json:"from"`
	To         string   `json:"to"`
	Status     string   `json:"status"`
	Pruned     []string `json:"pruned"`
	Kept       []string `json:"kept"`
	ConfigPins []struct {
		Target  string `json:"target"`
		Version string `json:"version"`
	} `json:"configPins"`
}

func decodeUpdateReport(t *testing.T, r result) []updateReportEntry {
	t.Helper()
	var report []updateReportEntry
	if err := json.Unmarshal([]byte(r.stdout), &report); err != nil {
		t.Fatalf("update --json did not print JSON: %v\n%s", err, r)
	}
	return report
}
