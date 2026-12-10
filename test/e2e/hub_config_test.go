package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeRunConfig writes a config whose targets use the given plugins and
// returns its path.
func writeRunConfig(t *testing.T, e *env, hubURL string, plugins ...string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("hub-url: " + hubURL + "\ntargets:\n")
	for i, p := range plugins {
		b.WriteString("  target" + string(rune('a'+i)) + ":\n")
		b.WriteString("    plugin: " + p + "\n")
		b.WriteString("    policy:\n      catalogs: [osps-baseline]\n      applicability: [maturity-1]\n")
	}
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestHub_InstallFromConfig(t *testing.T) {
	e := newEnv(t)
	h := newFakeHub(t)
	h.publish("acme", "scanner", "1.2.0", h.indexDigest())
	cfg := writeRunConfig(t, e, h.URL(), "acme/missing")

	pe := e.withPluginDir(t)
	seedManifest(t, pe.bin)
	before := snapshot(t, pe.bin)

	r := pe.run(t, nil, "-c", cfg, "install", "--from-config")
	if r.code == testPass {
		t.Fatalf("install --from-config succeeded for a plugin the hub does not have:\n%s", r)
	}
	if !strings.Contains(r.stderr, "installing acme/missing") || !strings.Contains(r.stderr, "not found on grc.store") {
		t.Errorf("expected the error to name the missing plugin:\n%s", r)
	}
	if !h.sawPrefix("/v1/plugins/acme/missing") {
		t.Errorf("the config's hub-url was not used: %v", h.seen())
	}
	assertUnchanged(t, pe.bin, before)
}

// A run with --autoinstall must stop before running anything when a plugin it
// needs cannot be installed, and must not leave results behind.
func TestHub_RunAutoinstallStopsBeforeRunning(t *testing.T) {
	e := newEnv(t)
	h := newFakeHub(t)
	h.publish("acme", "scanner", "1.2.0", h.indexDigest())

	for _, tc := range []struct {
		name   string
		plugin string
		want   string
	}{
		{"the plugin is not on the hub", "acme/missing", "not found on grc.store"},
		{"the plugin is not signed", "acme/scanner", "plugin index is not signed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := writeRunConfig(t, e, h.URL(), tc.plugin)
			pe := e.withPluginDir(t)
			before := snapshot(t, pe.bin)
			results := filepath.Join(t.TempDir(), "results")

			r := pe.run(t, nil, "-c", cfg, "run", "--autoinstall", "--write-directory", results)
			if r.code == testPass {
				t.Fatalf("run --autoinstall passed:\n%s", r)
			}
			if !strings.Contains(r.stderr, "autoinstall preflight failed") || !strings.Contains(r.stderr, tc.want) {
				t.Errorf("expected the preflight to name the problem:\n%s", r)
			}
			if _, err := os.Stat(results); !os.IsNotExist(err) {
				t.Errorf("a run that never started wrote results: %v", err)
			}
			assertUnchanged(t, pe.bin, before)
		})
	}
}
