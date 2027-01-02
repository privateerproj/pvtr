package e2e

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// This test builds a small SDK plugin from the checkout. The loader records
// whether evaluation started, while the SDK owns the actual log and results.
func TestRunOutputPreflight(t *testing.T) {
	e := newEnv(t)
	plugin := filepath.Join(e.work, exe("output-fixture"))
	build := exec.Command("go", "build", "-o", plugin, "./test/e2e/testdata/output-plugin")
	build.Dir = e.repo
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building output fixture: %v\n%s", err, out)
	}
	if r := e.pvtr(t, "install", "--local", plugin); r.code != testPass {
		t.Fatalf("install output fixture:\n%s", r)
	}
	pluginName := "local/" + filepath.Base(plugin)
	newTarget := func(t *testing.T, name string) (target, string) {
		marker := filepath.Join(t.TempDir(), "loaded")
		return target{
			name: name, plugin: pluginName, catalog: "output-catalog",
			vars: map[string]string{"marker": marker},
		}, marker
	}

	for _, tc := range []struct {
		name, format, blocked string
	}{
		{name: "log filename is a directory", format: "json", blocked: "scanner.log"},
		{name: "JSON result filename is a directory", format: "json", blocked: "scanner.json"},
		{name: "Gemara uses the YAML filename", format: "gemara", blocked: "scanner.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scanner, marker := newTarget(t, "scanner")
			cfg := e.config(t, tc.format, scanner)
			dir := filepath.Join(e.results(cfg), "scanner")
			blocked := filepath.Join(dir, tc.blocked)
			if err := os.MkdirAll(blocked, 0o755); err != nil {
				t.Fatal(err)
			}
			// A previous writable output must survive even when the other
			// output is blocked and the plugin would normally truncate it.
			other := "scanner.log"
			if tc.blocked == other {
				other = "scanner.json"
			}
			previous := filepath.Join(dir, other)
			if err := os.WriteFile(previous, []byte("previous run"), 0o600); err != nil {
				t.Fatal(err)
			}
			validate := e.pvtr(t, "config", "validate", "-c", cfg)
			if validate.code != testFail || !strings.Contains(validate.stdout, tc.blocked) {
				t.Errorf("validate should name the blocked destination:\n%s", validate)
			}
			run := e.pvtr(t, "run", "-c", cfg)
			if run.code != internalError || !strings.Contains(run.stderr, "pvtr run cannot write output file") || !strings.Contains(run.stderr, blocked) {
				t.Errorf("run should fail before plugin startup:\n%s", run)
			}
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("loader started despite blocked output: %v", err)
			}
			if got, err := os.ReadFile(previous); err != nil || string(got) != "previous run" {
				t.Errorf("previous output changed: %q (%v)", got, err)
			}
			if info, err := os.Stat(blocked); err != nil || !info.IsDir() {
				t.Errorf("blocked destination changed: %v (%v)", info, err)
			}
		})
	}

	t.Run("symlinks to the null device remain writable", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("requires a filesystem path for the null device")
		}
		scanner, marker := newTarget(t, "scanner")
		cfg := e.config(t, "json", scanner)
		dir := filepath.Join(e.results(cfg), "scanner")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		names := []string{"scanner.log", "scanner.json"}
		for _, name := range names {
			if err := os.Symlink(os.DevNull, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
		if r := e.pvtr(t, "config", "validate", "-c", cfg); r.code != testPass {
			t.Fatalf("null outputs should validate:\n%s", r)
		}
		if r := e.pvtr(t, "run", "-c", cfg); r.code != testPass {
			t.Fatalf("run with null outputs failed:\n%s", r)
		}
		if got, err := os.ReadFile(marker); err != nil || string(got) != "scanner" {
			t.Errorf("loader marker = %q (%v)", got, err)
		}
		for _, name := range names {
			if got, err := os.Readlink(filepath.Join(dir, name)); err != nil || got != os.DevNull {
				t.Errorf("%s points to %q (%v), want %q", name, got, err, os.DevNull)
			}
		}
	})

	t.Run("healthy target can run when unselected target is blocked", func(t *testing.T) {
		healthy, healthyMarker := newTarget(t, "healthy")
		blocked, blockedMarker := newTarget(t, "blocked")
		cfg := e.config(t, "json", healthy, blocked)
		badPath := filepath.Join(e.results(cfg), "blocked", "blocked.json")
		if err := os.MkdirAll(badPath, 0o755); err != nil {
			t.Fatal(err)
		}
		validate := e.pvtr(t, "config", "validate", "-c", cfg, "--target", "HEALTHY")
		if validate.code != testPass {
			t.Fatalf("selected target should validate:\n%s", validate)
		}
		run := e.pvtr(t, "run", "-c", cfg, "--target", "HEALTHY")
		if run.code != testPass {
			t.Fatalf("selected target should run:\n%s", run)
		}
		if got, err := os.ReadFile(healthyMarker); err != nil || string(got) != "healthy" {
			t.Errorf("healthy loader marker = %q (%v)", got, err)
		}
		if _, err := os.Stat(blockedMarker); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("unselected loader marker exists: %v", err)
		}
		resultPath := filepath.Join(e.results(cfg), "healthy", "healthy.json")
		data, err := os.ReadFile(resultPath)
		if err != nil || !json.Valid(data) {
			t.Errorf("selected target's SDK result is missing or invalid: %q (%v)", data, err)
		}
	})

	t.Run("write false runs without touching blocked destinations", func(t *testing.T) {
		scanner, marker := newTarget(t, "scanner")
		cfg := e.config(t, "json", scanner)
		dir := filepath.Join(e.results(cfg), "scanner")
		for _, name := range []string{"scanner.log", "scanner.json"} {
			if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		run := e.pvtr(t, "run", "-c", cfg, "--write=false")
		if run.code != testPass {
			t.Fatalf("write-disabled run failed:\n%s", run)
		}
		if got, err := os.ReadFile(marker); err != nil || string(got) != "scanner" {
			t.Errorf("write-disabled loader marker = %q (%v)", got, err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 2 {
			t.Fatalf("unexpected destination entries: %v (%v)", entries, err)
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				t.Errorf("write-disabled run replaced %s", entry.Name())
			}
		}
	})
}
