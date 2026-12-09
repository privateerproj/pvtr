package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// doctorEnv isolates viper for a doctor test and returns a binaries-path
// that does not exist yet.
func doctorEnv(t *testing.T) string {
	t.Helper()
	t.Cleanup(viper.Reset)
	binDir := filepath.Join(t.TempDir(), "bin")
	viper.Set("binaries-path", binDir)
	viper.Set("write-directory", filepath.Join(t.TempDir(), "results"))
	return binDir
}

// doctorConfig writes content as the config file and loads it the way
// persistentPreRun does.
func doctorConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	viper.SetConfigFile(path)
	if err := viper.ReadInConfig(); err != nil {
		t.Logf("config does not parse (as some tests intend): %v", err)
	}
	return path
}

// doctorInstall records plugins in binDir's manifest, creating each binary
// unless it is listed in missing.
func doctorInstall(t *testing.T, binDir string, plugins []manifestPlugin, missing ...string) {
	t.Helper()
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	entries := map[string]manifestPlugin{}
	for _, p := range plugins {
		entries[p.Name+"@"+p.Version] = p
		skip := false
		for _, m := range missing {
			skip = skip || m == p.BinaryPath
		}
		if skip {
			continue
		}
		full := filepath.Join(binDir, p.BinaryPath)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatalf("write binary: %v", err)
		}
	}
	data, err := json.Marshal(map[string]any{"plugins": entries})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	writeManifest(t, binDir, string(data))
}

func doctorGrcPlugin(coord, version string) manifestPlugin {
	return manifestPlugin{Name: coord, Version: version, BinaryPath: filepath.Join(coord, version, "bin"), Coordinate: coord}
}

func expectDoctorCheck(t *testing.T, check doctorCheck, status, detail string) {
	t.Helper()
	if check.Status != status || !strings.Contains(check.Detail, detail) {
		t.Errorf("%s: got [%s] %q, want [%s] containing %q (fix: %q)", check.Name, check.Status, check.Detail, status, detail, check.Fix)
	}
}

// expectDoctorFinding checks one of check's findings contains want.
func expectDoctorFinding(t *testing.T, check doctorCheck, want string) {
	t.Helper()
	for _, f := range check.Findings {
		if strings.Contains(f, want) {
			return
		}
	}
	t.Errorf("%s: no finding contains %q in %q", check.Name, want, check.Findings)
}

func TestDoctorCheckConfig(t *testing.T) {
	t.Run("none found", func(t *testing.T) {
		doctorEnv(t)
		check := doctorCheckConfig()
		expectDoctorCheck(t, check, doctorWarn, "no config file found")
		if !strings.Contains(check.Fix, "--config") {
			t.Errorf("unexpected fix %q", check.Fix)
		}
	})
	t.Run("explicit path missing", func(t *testing.T) {
		doctorEnv(t)
		viper.SetConfigFile(filepath.Join(t.TempDir(), "missing.yml"))
		check := doctorCheckConfig()
		expectDoctorCheck(t, check, doctorFail, "1 error, 0 warnings")
		expectDoctorFinding(t, check, "does not exist")
	})
	t.Run("directory", func(t *testing.T) {
		doctorEnv(t)
		viper.SetConfigFile(t.TempDir())
		expectDoctorFinding(t, doctorCheckConfig(), "is a directory")
	})
	t.Run("does not parse", func(t *testing.T) {
		doctorEnv(t)
		doctorConfig(t, "targets: [\n")
		check := doctorCheckConfig()
		expectDoctorCheck(t, check, doctorFail, "1 error")
		expectDoctorFinding(t, check, "cannot parse")
	})
	t.Run("no targets", func(t *testing.T) {
		doctorEnv(t)
		doctorConfig(t, "loglevel: info\n")
		check := doctorCheckConfig()
		expectDoctorCheck(t, check, doctorFail, "1 error")
		expectDoctorFinding(t, check, "no targets are defined")
	})
	t.Run("ok", func(t *testing.T) {
		binDir := doctorEnv(t)
		doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0"), doctorGrcPlugin("acme/b", "1.0.0")})
		path := doctorConfig(t, "targets:\n  a:\n    plugin: acme/a\n    policy:\n      catalogs: [c]\n      applicability: [x]\n  b:\n    plugin: acme/b\n    policy:\n      catalogs: [c]\n      applicability: [x]\n")
		check := doctorCheckConfig()
		expectDoctorCheck(t, check, doctorOK, path+" (2 targets checked)")
		if len(check.Findings) != 0 || check.Fix != "" {
			t.Errorf("unexpected findings %q, fix %q", check.Findings, check.Fix)
		}
	})
	t.Run("plugin not installed", func(t *testing.T) {
		doctorEnv(t)
		doctorConfig(t, "targets:\n  absent:\n    plugin: acme/absent\n")
		check := doctorCheckConfig()
		expectDoctorCheck(t, check, doctorFail, "error")
		expectDoctorFinding(t, check, "error: targets.absent: ")
		expectDoctorFinding(t, check, "pvtr install acme/absent")
	})
	t.Run("autoinstall makes a missing plugin a warning", func(t *testing.T) {
		binDir := doctorEnv(t)
		doctorInstall(t, binDir, nil)
		doctorConfig(t, "autoinstall: true\ntargets:\n  absent:\n    plugin: acme/absent\n    policy:\n      catalogs: [c]\n      applicability: [x]\n")
		check := doctorCheckConfig()
		expectDoctorCheck(t, check, doctorWarn, "0 errors, 1 warning")
		expectDoctorFinding(t, check, "autoinstall is on")
	})
	t.Run("reports what config validate reports", func(t *testing.T) {
		doctorEnv(t)
		doctorConfig(t, "output: xml\nconcurrency: -1\nservices:\n  a: {}\n")
		check := doctorCheckConfig()
		report := validateConfig(validationTarget(""))
		if len(report.Findings) < 3 || len(check.Findings) != len(report.Findings) {
			t.Fatalf("doctor has %d findings, config validate %d: %q", len(check.Findings), len(report.Findings), check.Findings)
		}
		for i, f := range report.Findings {
			if !strings.HasSuffix(check.Findings[i], f.Message) || !strings.HasPrefix(check.Findings[i], f.Severity+": ") {
				t.Errorf("finding %d = %q, config validate has %+v", i, check.Findings[i], f)
			}
		}
	})
}

func TestDoctorCheckBinariesPath(t *testing.T) {
	t.Run("missing is a warning", func(t *testing.T) {
		binDir := doctorEnv(t)
		check := doctorCheckBinariesPath(binDir)
		expectDoctorCheck(t, check, doctorWarn, "does not exist yet")
		if !strings.Contains(check.Fix, "first pvtr install") {
			t.Errorf("unexpected fix %q", check.Fix)
		}
	})
	t.Run("a file", func(t *testing.T) {
		binDir := doctorEnv(t)
		if err := os.WriteFile(binDir, []byte("x"), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
		expectDoctorCheck(t, doctorCheckBinariesPath(binDir), doctorFail, "is not a directory")
	})
	t.Run("writable", func(t *testing.T) {
		binDir := doctorEnv(t)
		if err := os.MkdirAll(binDir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		expectDoctorCheck(t, doctorCheckBinariesPath(binDir), doctorOK, binDir)
		if entries, _ := os.ReadDir(binDir); len(entries) != 0 {
			t.Errorf("the write probe left files behind: %v", entries)
		}
	})
	t.Run("read-only", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("permission bits do not stop this user from writing")
		}
		binDir := doctorEnv(t)
		if err := os.MkdirAll(binDir, 0o555); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(binDir, 0o755) })
		expectDoctorCheck(t, doctorCheckBinariesPath(binDir), doctorFail, "is not writable")
	})
}

func TestDoctorCheckManifestAndBinaries(t *testing.T) {
	t.Run("nothing installed", func(t *testing.T) {
		binDir := doctorEnv(t)
		plugins, err := loadManifestPlugins(binDir)
		expectDoctorCheck(t, doctorCheckManifest(binDir, plugins, err), doctorWarn, "no plugins installed")
		expectDoctorCheck(t, doctorCheckPluginBinaries(binDir, plugins, err), doctorSkip, "no plugins")
	})
	t.Run("does not parse", func(t *testing.T) {
		binDir := doctorEnv(t)
		if err := os.MkdirAll(binDir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		writeManifest(t, binDir, "not json")
		plugins, err := loadManifestPlugins(binDir)
		expectDoctorCheck(t, doctorCheckManifest(binDir, plugins, err), doctorFail, "cannot read")
		expectDoctorCheck(t, doctorCheckPluginBinaries(binDir, plugins, err), doctorSkip, "no plugins")
	})
	t.Run("all binaries present", func(t *testing.T) {
		binDir := doctorEnv(t)
		doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0"), doctorGrcPlugin("acme/b", "2.0.0")})
		plugins, err := loadManifestPlugins(binDir)
		expectDoctorCheck(t, doctorCheckManifest(binDir, plugins, err), doctorOK, "(2 plugins)")
		expectDoctorCheck(t, doctorCheckPluginBinaries(binDir, plugins, err), doctorOK, "all 2 binaries present")
	})
	t.Run("missing binaries name the fix", func(t *testing.T) {
		binDir := doctorEnv(t)
		local := manifestPlugin{Name: "local/mine", Version: "local", BinaryPath: "local/mine"}
		escaping := manifestPlugin{Name: "acme/esc", Version: "1.0.0", BinaryPath: "../outside", Coordinate: "acme/esc"}
		doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0"), doctorGrcPlugin("acme/gone", "1.0.0"), local, escaping},
			filepath.Join("acme/gone", "1.0.0", "bin"), "local/mine", "../outside")
		plugins, err := loadManifestPlugins(binDir)
		check := doctorCheckPluginBinaries(binDir, plugins, err)
		expectDoctorCheck(t, check, doctorFail, "acme/esc@1.0.0, acme/gone@1.0.0, local/mine@local")
		for _, want := range []string{"pvtr install acme/gone@1.0.0", "reinstall local/mine@local from its original binary"} {
			if !strings.Contains(check.Fix, want) {
				t.Errorf("expected %q in fix %q", want, check.Fix)
			}
		}
	})
}

func TestDoctorCheckWriteDirectory(t *testing.T) {
	t.Run("created on first run", func(t *testing.T) {
		doctorEnv(t)
		expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorOK, "(created on the first run)")
	})
	t.Run("exists", func(t *testing.T) {
		doctorEnv(t)
		dir := t.TempDir()
		viper.Set("write-directory", dir)
		check := doctorCheckWriteDirectory()
		if check.Status != doctorOK || check.Detail != dir {
			t.Errorf("got %+v", check)
		}
	})
	t.Run("a file in the way", func(t *testing.T) {
		doctorEnv(t)
		file := filepath.Join(t.TempDir(), "results")
		if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
		viper.Set("write-directory", filepath.Join(file, "nested"))
		expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorFail, "is not a directory")
	})
	t.Run("defaults to evaluation_results", func(t *testing.T) {
		doctorEnv(t)
		viper.Set("write-directory", "")
		expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorOK, "evaluation_results")
	})
}

func TestDoctorCheckHub(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ok/v1/plugins" {
			_, _ = w.Write([]byte(`{"items":[]}`))
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	expectDoctorCheck(t, doctorCheckHub(context.Background(), srv.URL+"/ok"), doctorOK, srv.URL+"/ok")
	expectDoctorCheck(t, doctorCheckHub(context.Background(), srv.URL+"/down"), doctorWarn, "answered 502 Bad Gateway")
	unreachable := doctorCheckHub(context.Background(), "http://127.0.0.1:1")
	expectDoctorCheck(t, unreachable, doctorWarn, "cannot reach http://127.0.0.1:1")
	if !strings.Contains(unreachable.Fix, "Installed plugins still run") {
		t.Errorf("unexpected fix %q", unreachable.Fix)
	}
	expectDoctorCheck(t, doctorCheckHub(context.Background(), "http://bad host"), doctorFail, "is not a valid hub URL")
}

func TestDoctorHubURL(t *testing.T) {
	// NewCLI binds hub-url to a flag with a default; start clean so an
	// earlier test's binding cannot hide the env var.
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("PVTR_HUB_URL", "")
	if got := doctorHubURL(); got != defaultHubURL {
		t.Errorf("default = %q", got)
	}
	t.Setenv("PVTR_HUB_URL", "https://env.example/")
	if got := doctorHubURL(); got != "https://env.example" {
		t.Errorf("env = %q", got)
	}
	viper.Set("hub-url", "https://flag.example")
	if got := doctorHubURL(); got != "https://flag.example" {
		t.Errorf("flag = %q", got)
	}
}

func TestDoctorCheckPvtrBinary(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skip("no executable path")
	}

	t.Run("not on PATH", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		check := doctorCheckPvtrBinary()
		expectDoctorCheck(t, check, doctorWarn, "no pvtr on PATH")
		if !strings.Contains(check.Fix, filepath.Dir(self)) {
			t.Errorf("unexpected fix %q", check.Fix)
		}
	})
	t.Run("another pvtr first on PATH", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("LookPath needs an .exe on Windows")
		}
		dir := t.TempDir()
		other := filepath.Join(dir, "pvtr")
		if err := os.WriteFile(other, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatalf("write: %v", err)
		}
		t.Setenv("PATH", dir)
		expectDoctorCheck(t, doctorCheckPvtrBinary(), doctorWarn, "but "+other+" comes first on PATH")
	})
	t.Run("this binary first on PATH", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("LookPath needs an .exe on Windows")
		}
		dir := t.TempDir()
		if err := os.Symlink(self, filepath.Join(dir, "pvtr")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		t.Setenv("PATH", dir)
		expectDoctorCheck(t, doctorCheckPvtrBinary(), doctorOK, self)
	})
}

func TestDoctorCount(t *testing.T) {
	for want, got := range map[string]string{
		"1 target":         doctorCount(1, "target"),
		"0 warnings":       doctorCount(0, "warning"),
		"3 binaries":       doctorCount(3, "binary"),
		"1 binary":         doctorCount(1, "binary"),
		"2 target plugins": doctorCount(2, "target plugin"),
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// runDoctorCmd runs `pvtr doctor` with args against the current viper state.
func runDoctorCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.2.3", "abc", "now")
	c.addDoctorCmd()
	c.rootCmd.SetOut(&buf)
	c.rootCmd.SetErr(&buf)
	c.rootCmd.SetArgs(append([]string{"doctor"}, args...))
	err := c.rootCmd.Execute()
	return buf.String(), err
}

func TestDoctorCmd_Healthy(t *testing.T) {
	binDir := doctorEnv(t)
	doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0")})
	doctorConfig(t, "policy:\n  catalogs: [c]\n  applicability: [x]\ntargets:\n  a:\n    plugin: acme/a\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer srv.Close()
	viper.Set("hub-url", srv.URL)

	out, err := runDoctorCmd(t)
	if err != nil {
		t.Fatalf("expected a healthy setup to pass, got %v\n%s", err, out)
	}
	for _, want := range []string{"pvtr 1.2.3", "(1 target checked)", "[ok]   hub", " 0 failed"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Usage:") {
		t.Errorf("unexpected usage text:\n%s", out)
	}
}

func TestDoctorCmd_FailureExitsNonZero(t *testing.T) {
	binDir := doctorEnv(t)
	doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0")}, filepath.Join("acme/a", "1.0.0", "bin"))
	doctorConfig(t, "policy:\n  catalogs: [c]\n  applicability: [x]\ntargets:\n  a:\n    plugin: acme/missing\n")

	out, err := runDoctorCmd(t, "--offline")
	if err == nil || err.Error() != "2 checks failed" {
		t.Fatalf("expected 2 failed checks, got %v\n%s", err, out)
	}
	for _, want := range []string{
		"[fail] plugin binaries",
		"fix: pvtr install acme/a@1.0.0",
		"[fail] config",
		"error: targets.a: plugin acme/missing is not installed",
		"fix: fix each finding above; pvtr config validate reports the same list",
		"[skip] hub             skipped (--offline)",
		", 2 failed, 1 skipped.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Usage:") {
		t.Errorf("unexpected usage text:\n%s", out)
	}
}

func TestDoctorCmd_JSON(t *testing.T) {
	doctorEnv(t)

	out, err := runDoctorCmd(t, "--offline", "--json")
	if err != nil {
		t.Fatalf("doctor: %v\n%s", err, out)
	}
	var report doctorReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if !report.Healthy || report.Version != "1.2.3" || len(report.Checks) != 7 {
		t.Errorf("unexpected report: %+v", report)
	}
	names := make([]string, len(report.Checks))
	for i, c := range report.Checks {
		names[i] = c.Name
	}
	if got := strings.Join(names, ","); got != "pvtr,config,binaries-path,manifest,plugin binaries,write-directory,hub" {
		t.Errorf("checks = %s", got)
	}
}

func TestDoctorCmd_RejectsArgs(t *testing.T) {
	doctorEnv(t)
	if _, err := runDoctorCmd(t, "extra"); err == nil {
		t.Error("expected an error for a positional argument")
	}
}
