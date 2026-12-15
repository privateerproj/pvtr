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

func TestDoctorRunOutputParity(t *testing.T) {
	e := newEnv(t)
	plugin := filepath.Join(e.work, exe("doctor-output-fixture"))
	build := exec.Command("go", "build", "-o", plugin, "./test/e2e/testdata/output-plugin")
	build.Dir = e.repo
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building doctor output fixture: %v\n%s", err, out)
	}
	if r := e.pvtr(t, "install", "--local", plugin); r.code != testPass {
		t.Fatalf("installing doctor output fixture:\n%s", r)
	}
	newTarget := func(t *testing.T, name string) (target, string) {
		t.Helper()
		marker := filepath.Join(t.TempDir(), "loaded")
		return target{
			name: name, plugin: "local/" + filepath.Base(plugin), catalog: "output-catalog",
			vars: map[string]string{"marker": marker},
		}, marker
	}

	t.Run("disabled writes ignore a blocked destination", func(t *testing.T) {
		scanner, marker := newTarget(t, "scanner")
		cfg := e.config(t, "json", scanner)
		editDoctorOutputConfig(t, cfg, func(config map[string]any) {
			config["write"] = false
		})
		results := e.results(cfg)
		if err := os.WriteFile(results, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		report := readDoctorOutputReport(t, e.pvtr(t, "doctor", "--offline", "--json", "-c", cfg), testPass)
		check := report.requireCheck(t, "write-directory", "skip")
		if !strings.Contains(check.Detail, "write is disabled") {
			t.Errorf("skip detail = %q", check.Detail)
		}
		report.requireCheck(t, "config", "ok")
		requireDoctorOutputAbsent(t, marker)

		if r := e.pvtr(t, "run", "-c", cfg); r.code != testPass {
			t.Fatalf("run with write disabled:\n%s", r)
		}
		if data, err := os.ReadFile(results); err != nil || string(data) != "keep" {
			t.Errorf("blocked destination changed: %q (%v)", data, err)
		}
		if data, err := os.ReadFile(marker); err != nil || string(data) != "scanner" {
			t.Errorf("loader marker = %q (%v)", data, err)
		}
	})

	t.Run("scoped output paths and diagnostics", func(t *testing.T) {
		healthy, healthyMarker := newTarget(t, "healthy")
		blocked, blockedMarker := newTarget(t, "blocked")
		cfg := e.config(t, "gemara", healthy, blocked)
		results := e.results(cfg)
		dir := filepath.Join(results, "blocked")
		log, yaml := filepath.Join(dir, "blocked.log"), filepath.Join(dir, "blocked.yaml")
		for _, path := range []string{log, yaml} {
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
		}

		r := e.pvtr(t, "doctor", "--offline", "--json", "-c", cfg)
		report := readDoctorOutputReport(t, r, testFail)
		report.requireCheck(t, "config", "ok")
		check := report.requireCheck(t, "write-directory", "fail")
		if got := strings.Join(check.Findings, "\n"); len(check.Findings) != 2 ||
			!strings.Contains(got, log) || !strings.Contains(got, yaml) {
			t.Errorf("output findings: %v", check.Findings)
		}
		text := e.pvtr(t, "doctor", "--offline", "-c", cfg)
		if text.code != testFail || strings.Count(text.stdout, log) != 1 || strings.Count(text.stdout, yaml) != 1 {
			t.Errorf("text doctor should report each blocked path once:\n%s", text)
		}
		if validate := e.pvtr(t, "config", "validate", "-c", cfg); validate.code != testFail ||
			!strings.Contains(validate.stdout, log) || !strings.Contains(validate.stdout, yaml) {
			t.Errorf("validation should report both blocked paths:\n%s", validate)
		}
		if run := e.pvtr(t, "run", "-c", cfg); run.code != internalError ||
			!strings.Contains(run.stderr, log) || !strings.Contains(run.stderr, yaml) {
			t.Errorf("run should stop before calling plugins:\n%s", run)
		}
		requireDoctorOutputAbsent(t, healthyMarker)
		requireDoctorOutputAbsent(t, blockedMarker)
		requireDoctorOutputAbsent(t, filepath.Join(results, "healthy"))

		env := []string{"PVTR_TARGET=HEALTHY"}
		scoped := e.run(t, env, "doctor", "--offline", "--json", "-c", cfg)
		report = readDoctorOutputReport(t, scoped, testPass)
		report.requireCheck(t, "config", "ok")
		report.requireCheck(t, "write-directory", "ok")
		requireDoctorOutputAbsent(t, filepath.Join(results, "healthy"))
		if run := e.run(t, env, "run", "-c", cfg); run.code != testPass {
			t.Fatalf("scoped run failed:\n%s", run)
		}
		if data, err := os.ReadFile(healthyMarker); err != nil || string(data) != "healthy" {
			t.Errorf("healthy loader marker = %q (%v)", data, err)
		}
		requireDoctorOutputAbsent(t, blockedMarker)
	})

	t.Run("existing outputs below a directory that disallows creation", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("requires Unix directory write permissions")
		}
		scanner, marker := newTarget(t, "scanner")
		cfg := e.config(t, "json", scanner)
		results := e.results(cfg)
		dir := filepath.Join(results, "scanner")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		log := filepath.Join(dir, "scanner.log")
		reportPath := filepath.Join(dir, "scanner.json")
		for _, path := range []string{log, reportPath} {
			if err := os.WriteFile(path, []byte("previous run"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, path := range []string{results, dir} {
			if err := os.Chmod(path, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(path, 0o755) })
		}

		report := readDoctorOutputReport(t, e.pvtr(t, "doctor", "--offline", "--json", "-c", cfg), testPass)
		report.requireCheck(t, "write-directory", "ok")
		requireDoctorOutputAbsent(t, marker)
		for _, path := range []string{log, reportPath} {
			if data, err := os.ReadFile(path); err != nil || string(data) != "previous run" {
				t.Errorf("doctor changed %s: %q (%v)", path, data, err)
			}
		}
		if run := e.pvtr(t, "run", "-c", cfg); run.code != testPass {
			t.Fatalf("run with reusable outputs:\n%s", run)
		}
		if data, err := os.ReadFile(reportPath); err != nil || !json.Valid(data) {
			t.Errorf("run did not replace the old result: %q (%v)", data, err)
		}
	})
}

type doctorOutputCheck struct {
	Name     string
	Status   string
	Detail   string
	Findings []string
}

type doctorOutputReport struct {
	Healthy bool
	Checks  []doctorOutputCheck
}

func readDoctorOutputReport(t *testing.T, r result, code int) doctorOutputReport {
	t.Helper()
	if r.code != code {
		t.Fatalf("doctor exit = %d, want %d:\n%s", r.code, code, r)
	}
	var report doctorOutputReport
	if err := json.Unmarshal([]byte(r.stdout), &report); err != nil {
		t.Fatalf("decoding doctor output: %v\n%s", err, r)
	}
	if report.Healthy != (code == testPass) {
		t.Errorf("doctor healthy = %t for exit %d", report.Healthy, code)
	}
	return report
}

func (r doctorOutputReport) requireCheck(t *testing.T, name, status string) doctorOutputCheck {
	t.Helper()
	for _, check := range r.Checks {
		if check.Name == name {
			if check.Status != status {
				t.Fatalf("%s status = %q, want %q: %+v", name, check.Status, status, check)
			}
			return check
		}
	}
	t.Fatalf("doctor omitted check %s: %+v", name, r.Checks)
	return doctorOutputCheck{}
}

func editDoctorOutputConfig(t *testing.T, path string, edit func(map[string]any)) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	edit(cfg)
	data, err = json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func requireDoctorOutputAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected %s to be absent: %v", path, err)
	}
}
