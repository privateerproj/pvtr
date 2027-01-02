package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// doctorReportJSON mirrors cmd.doctorReport so the e2e suite checks the CLI's
// JSON contract directly through the compiled binary.
type doctorReportJSON struct {
	Version string            `json:"version"`
	Checks  []doctorCheckJSON `json:"checks"`
	Healthy bool              `json:"healthy"`
}

type doctorCheckJSON struct {
	Name     string   `json:"name"`
	Status   string   `json:"status"`
	Detail   string   `json:"detail"`
	Findings []string `json:"findings,omitempty"`
	Fix      string   `json:"fix,omitempty"`
}

func runDoctorJSON(t *testing.T, pe *env, args ...string) (result, doctorReportJSON, map[string]doctorCheckJSON) {
	t.Helper()
	r := pe.run(t, nil, append([]string{"doctor", "--json"}, args...)...)
	var report doctorReportJSON
	if err := json.Unmarshal([]byte(r.stdout), &report); err != nil {
		t.Fatalf("doctor --json did not print valid JSON: %v\n%s", err, r)
	}
	byName := make(map[string]doctorCheckJSON, len(report.Checks))
	for _, c := range report.Checks {
		byName[c.Name] = c
	}
	return r, report, byName
}

func writeDoctorConfig(t *testing.T, writeDir, hubURL string, plugins ...string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("hub-url: " + hubURL + "\nwrite-directory: " + writeDir + "\ntargets:\n")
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

func TestDoctor_HealthyOfflineAndReadOnly(t *testing.T) {
	e := newEnv(t)
	h := newFakeHub(t)
	h.publish("acme", "scanner", "1.2.0", h.indexDigest())

	pe := e.withPluginDir(t)
	installStubToVerify(t, pe, "scanner")
	resultsDir := filepath.Join(t.TempDir(), "results")
	cfg := writeDoctorConfig(t, resultsDir, h.URL(), verifiable("scanner"))

	before := snapshot(t, pe.bin)

	t.Run("healthy setup with reachable hub", func(t *testing.T) {
		r, report, checks := runDoctorJSON(t, pe, "-c", cfg, "--hub-url", h.URL())
		if r.code != testPass || !report.Healthy {
			t.Fatalf("expected healthy doctor run (exit 0), got exit=%d healthy=%t:\n%s", r.code, report.Healthy, r)
		}
		if !h.sawPrefix("/v1/plugins") {
			t.Errorf("expected doctor hub check to query /v1/plugins, saw %v", h.seen())
		}
		if c := checks["pvtr"]; c.Status != "ok" && c.Status != "warn" {
			t.Errorf("pvtr check = %+v, want ok or warn", c)
		}
		for _, name := range []string{"config", "binaries-path", "plugins", "plugin-binaries", "write-directory", "hub"} {
			if got := checks[name].Status; got != "ok" {
				t.Errorf("check %q status = %q, want ok (detail=%q, findings=%v)", name, got, checks[name].Detail, checks[name].Findings)
			}
		}
		// Doctor must remain read-only: plugin dir unchanged and write-directory not created.
		assertUnchanged(t, pe.bin, before)
		if _, err := os.Stat(resultsDir); !os.IsNotExist(err) {
			t.Errorf("expected doctor not to create write-directory %q, stat err=%v", resultsDir, err)
		}
	})

	t.Run("human-readable output", func(t *testing.T) {
		r := pe.run(t, nil, "-c", cfg, "--hub-url", h.URL(), "doctor")
		if r.code != testPass {
			t.Fatalf("expected doctor text output to pass, got:\n%s", r)
		}
		if !strings.Contains(r.stdout, "[ok]   pvtr ") && !strings.Contains(r.stdout, "[warn] pvtr ") {
			t.Errorf("expected pvtr check row with [ok] or [warn] in doctor output:\n%s", r.stdout)
		}
		for _, want := range []string{
			"[ok]   config ",
			"(1 target checked)",
			"[ok]   binaries-path ",
			"[ok]   plugins ",
			"[ok]   plugin-binaries ",
			"[ok]   write-directory ",
			"[ok]   hub             " + h.URL(),
			" 0 failed",
		} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("expected %q in doctor output:\n%s", want, r.stdout)
			}
		}
	})

	t.Run("offline skips hub check", func(t *testing.T) {
		beforeReqs := len(h.seen())
		r, report, checks := runDoctorJSON(t, pe, "-c", cfg, "--hub-url", unreachableHub, "--offline")
		if r.code != testPass || !report.Healthy {
			t.Fatalf("expected offline doctor run to pass, got exit=%d healthy=%t:\n%s", r.code, report.Healthy, r)
		}
		if got := checks["hub"].Status; got != "skip" {
			t.Errorf("hub check status = %q, want skip (detail=%q)", got, checks["hub"].Detail)
		}
		if len(h.seen()) != beforeReqs {
			t.Errorf("offline doctor made unexpected hub requests: %v", h.seen()[beforeReqs:])
		}
	})
}

func TestDoctor_HubStates(t *testing.T) {
	e := newEnv(t)
	pe := e.withPluginDir(t)
	installStubToVerify(t, pe, "scanner")
	resultsDir := filepath.Join(t.TempDir(), "results")
	cfg := writeDoctorConfig(t, resultsDir, unreachableHub, verifiable("scanner"))

	t.Run("unreachable hub warns without failing", func(t *testing.T) {
		r, report, checks := runDoctorJSON(t, pe, "-c", cfg, "--hub-url", unreachableHub)
		if r.code != testPass || !report.Healthy {
			t.Fatalf("expected unreachable hub to warn only, got exit=%d healthy=%t:\n%s", r.code, report.Healthy, r)
		}
		if got := checks["hub"].Status; got != "warn" {
			t.Errorf("hub check status = %q, want warn", got)
		}
	})

	t.Run("invalid hub URL fails", func(t *testing.T) {
		r, report, checks := runDoctorJSON(t, pe, "-c", cfg, "--hub-url", "ftp://invalid.example")
		if r.code != testFail || report.Healthy {
			t.Fatalf("expected invalid hub URL to fail (exit 1), got exit=%d healthy=%t:\n%s", r.code, report.Healthy, r)
		}
		if got := checks["hub"].Status; got != "fail" {
			t.Errorf("hub check status = %q, want fail", got)
		}
		if checks["hub"].Fix == "" {
			t.Errorf("expected hub check to include a fix hint: %+v", checks["hub"])
		}
	})
}

func TestDoctor_FailureModes(t *testing.T) {
	e := newEnv(t)

	t.Run("modified plugin binary fails plugin-binaries", func(t *testing.T) {
		pe := e.withPluginDir(t)
		binary := installStubToVerify(t, pe, "scanner")
		cfg := writeRunConfig(t, pe, unreachableHub, verifiable("scanner"))
		if err := os.WriteFile(binary, []byte("tampered\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		r, report, checks := runDoctorJSON(t, pe, "-c", cfg, "--offline")
		if r.code != testFail || report.Healthy {
			t.Fatalf("expected tampered binary to fail doctor, got exit=%d healthy=%t:\n%s", r.code, report.Healthy, r)
		}
		if got := checks["plugin-binaries"].Status; got != "fail" {
			t.Errorf("plugin-binaries status = %q, want fail (%+v)", got, checks["plugin-binaries"])
		}
		if checks["plugin-binaries"].Fix == "" {
			t.Errorf("expected plugin-binaries fix suggestion: %+v", checks["plugin-binaries"])
		}
	})

	t.Run("deleted plugin binary warns in plugins and fails plugin-binaries", func(t *testing.T) {
		pe := e.withPluginDir(t)
		binary := installStubToVerify(t, pe, "scanner")
		cfg := writeRunConfig(t, pe, unreachableHub, verifiable("scanner"))
		if err := os.Remove(binary); err != nil {
			t.Fatal(err)
		}

		r, report, checks := runDoctorJSON(t, pe, "-c", cfg, "--offline")
		if r.code != testFail || report.Healthy {
			t.Fatalf("expected missing binary to fail doctor, got exit=%d healthy=%t:\n%s", r.code, report.Healthy, r)
		}
		if got := checks["plugins"].Status; got != "warn" {
			t.Errorf("plugins status = %q, want warn (%+v)", got, checks["plugins"])
		}
		if got := checks["plugin-binaries"].Status; got != "fail" {
			t.Errorf("plugin-binaries status = %q, want fail (%+v)", got, checks["plugin-binaries"])
		}
	})

	t.Run("corrupt plugins.json fails plugins and skips plugin-binaries", func(t *testing.T) {
		pe := e.withPluginDir(t)
		cfg := writeRunConfig(t, pe, unreachableHub, "acme/scanner")
		if err := os.MkdirAll(pe.bin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pe.bin, "plugins.json"), []byte("{not json"), 0o644); err != nil {
			t.Fatal(err)
		}

		r, report, checks := runDoctorJSON(t, pe, "-c", cfg, "--offline")
		if r.code != testFail || report.Healthy {
			t.Fatalf("expected corrupt plugins.json to fail doctor, got exit=%d healthy=%t:\n%s", r.code, report.Healthy, r)
		}
		if got := checks["plugins"].Status; got != "fail" {
			t.Errorf("plugins status = %q, want fail (%+v)", got, checks["plugins"])
		}
		if got := checks["plugin-binaries"].Status; got != "skip" {
			t.Errorf("plugin-binaries status = %q, want skip (%+v)", got, checks["plugin-binaries"])
		}
	})

	t.Run("config referencing uninstalled plugin fails config check", func(t *testing.T) {
		pe := e.withPluginDir(t)
		installStubToVerify(t, pe, "scanner")
		cfg := writeRunConfig(t, pe, unreachableHub, "acme/missing")

		r, report, checks := runDoctorJSON(t, pe, "-c", cfg, "--offline")
		if r.code != testFail || report.Healthy {
			t.Fatalf("expected invalid config to fail doctor, got exit=%d healthy=%t:\n%s", r.code, report.Healthy, r)
		}
		if got := checks["config"].Status; got != "fail" {
			t.Errorf("config status = %q, want fail (%+v)", got, checks["config"])
		}
		if len(checks["config"].Findings) == 0 {
			t.Errorf("expected config check to surface findings: %+v", checks["config"])
		}
	})
}
