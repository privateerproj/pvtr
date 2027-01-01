package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type envInfoJSON struct {
	Binary string `json:"binary"`
	Config struct {
		Path   string `json:"path"`
		Status string `json:"status"`
	} `json:"config"`
	PluginsDir string `json:"pluginsDir"`
	Plugins    []struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Missing bool   `json:"missing,omitempty"`
	} `json:"plugins"`
	Version string `json:"version"`
}

func TestInit_WorkflowAndValidation(t *testing.T) {
	e := newEnv(t)

	t.Run("init with installed plugin scaffolds valid config that passes config validate", func(t *testing.T) {
		pe := e.withPluginDir(t)
		installStubToVerify(t, pe, "scanner")
		outCfg := filepath.Join(t.TempDir(), "config.yml")

		r := pe.run(t, nil, "init", outCfg, "--catalog", "osps-baseline", "--applicability", "maturity-1")
		if r.code != testPass {
			t.Fatalf("init failed:\n%s", r)
		}
		data, err := os.ReadFile(outCfg)
		if err != nil {
			t.Fatalf("read generated config: %v", err)
		}
		if !strings.Contains(string(data), verifiable("scanner")) {
			t.Errorf("generated config does not reference installed plugin %q:\n%s", verifiable("scanner"), data)
		}

		vr := pe.run(t, nil, "-c", outCfg, "config", "validate")
		if vr.code != testPass {
			t.Fatalf("config validate on init output failed:\n%s", vr)
		}

		// Local unsigned plugin must fail config validate when --require-signed-plugins is on.
		sr := pe.run(t, nil, "-c", outCfg, "--require-signed-plugins", "config", "validate")
		if sr.code != testFail {
			t.Fatalf("expected config validate --require-signed-plugins to fail for local plugin, got exit %d:\n%s", sr.code, sr)
		}
		if !strings.Contains(sr.stdout, "not signed") {
			t.Errorf("expected unsigned-plugin finding in validate output:\n%s", sr)
		}
	})

	t.Run("init refuses overwrite without --force and overwrites with --force", func(t *testing.T) {
		pe := e.withPluginDir(t)
		outCfg := filepath.Join(t.TempDir(), "config.yml")
		if err := os.WriteFile(outCfg, []byte("original: true\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		r := pe.run(t, nil, "init", outCfg, "--plugin", "acme/scanner")
		if r.code == testPass {
			t.Fatalf("expected init to refuse overwriting existing file without --force:\n%s", r)
		}
		got, err := os.ReadFile(outCfg)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "original: true\n" {
			t.Fatalf("existing config was modified without --force: %q", got)
		}

		fr := pe.run(t, nil, "init", outCfg, "--plugin", "acme/scanner", "--force")
		if fr.code != testPass {
			t.Fatalf("init --force failed:\n%s", fr)
		}
		updated, err := os.ReadFile(outCfg)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(updated), "acme/scanner") {
			t.Errorf("expected overwritten config to contain acme/scanner:\n%s", updated)
		}
	})

	t.Run("init stdout prints pure YAML and rejects bad extension", func(t *testing.T) {
		pe := e.withPluginDir(t)
		r := pe.run(t, nil, "init", "-", "--catalog", "osps-baseline", "--applicability", "maturity-1")
		if r.code != testPass {
			t.Fatalf("init - failed:\n%s", r)
		}
		if !strings.Contains(r.stdout, "targets:") {
			t.Errorf("expected YAML config on stdout:\n%s", r)
		}
		if strings.Contains(r.stdout, "No plugins are installed") {
			t.Errorf("informational hint leaked to stdout instead of stderr:\n%s", r)
		}
		if !strings.Contains(r.stderr, "No plugins are installed") {
			t.Errorf("expected empty-plugins hint on stderr:\n%s", r)
		}

		bad := pe.run(t, nil, "init", filepath.Join(t.TempDir(), "config.txt"))
		if bad.code == testPass {
			t.Fatalf("expected init to reject .txt output path:\n%s", bad)
		}
	})
}

func TestEnv_ReportsConfigAndPluginBinaryStates(t *testing.T) {
	e := newEnv(t)

	t.Run("json reports installed plugin and valid config", func(t *testing.T) {
		pe := e.withPluginDir(t)
		binary := installStubToVerify(t, pe, "scanner")
		cfg := writeRunConfig(t, pe, unreachableHub, verifiable("scanner"))

		r := pe.run(t, nil, "-c", cfg, "env", "--json")
		if r.code != testPass {
			t.Fatalf("env --json failed:\n%s", r)
		}
		var info envInfoJSON
		if err := json.Unmarshal([]byte(r.stdout), &info); err != nil {
			t.Fatalf("env --json invalid JSON: %v\n%s", err, r)
		}
		if info.Config.Status != "found" || info.Config.Path != cfg {
			t.Errorf("config = %+v, want found at %q", info.Config, cfg)
		}
		if len(info.Plugins) != 1 || info.Plugins[0].Name != verifiable("scanner") || info.Plugins[0].Missing {
			t.Errorf("plugins = %+v, want [%s] with Missing=false", info.Plugins, verifiable("scanner"))
		}

		// Delete binary and confirm both JSON and text output surface the missing binary.
		if err := os.Remove(binary); err != nil {
			t.Fatal(err)
		}
		mr := pe.run(t, nil, "-c", cfg, "env", "--json")
		if mr.code != testPass {
			t.Fatalf("env --json with missing binary failed:\n%s", mr)
		}
		var missingInfo envInfoJSON
		if err := json.Unmarshal([]byte(mr.stdout), &missingInfo); err != nil {
			t.Fatalf("env --json invalid JSON: %v\n%s", err, mr)
		}
		if len(missingInfo.Plugins) != 1 || !missingInfo.Plugins[0].Missing {
			t.Errorf("plugins = %+v, want Missing=true after binary deletion", missingInfo.Plugins)
		}

		tr := pe.run(t, nil, "-c", cfg, "env")
		if tr.code != testPass || !strings.Contains(tr.stdout, "(missing)") {
			t.Errorf("expected human env output to mark missing binary:\n%s", tr)
		}
	})

	t.Run("missing explicit config reports not found in env and fails config validate", func(t *testing.T) {
		pe := e.withPluginDir(t)
		missingCfg := filepath.Join(t.TempDir(), "does-not-exist.yml")
		r := pe.run(t, nil, "-c", missingCfg, "env", "--json")
		if r.code != testPass {
			t.Fatalf("expected env -c <missing> to exit 0 and report config status, got:\n%s", r)
		}
		var info envInfoJSON
		if err := json.Unmarshal([]byte(r.stdout), &info); err != nil {
			t.Fatalf("env --json invalid JSON: %v\n%s", err, r)
		}
		if info.Config.Status != "not found" || info.Config.Path != missingCfg {
			t.Errorf("config = %+v, want not found for %q", info.Config, missingCfg)
		}

		vr := pe.run(t, nil, "-c", missingCfg, "config", "validate")
		if vr.code == testPass {
			t.Fatalf("expected config validate -c <missing> to fail:\n%s", vr)
		}
	})
}
