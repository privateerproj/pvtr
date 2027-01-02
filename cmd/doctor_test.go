package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"text/tabwriter"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/spf13/viper"
)

// doctorEnv isolates viper for a doctor test and returns a binaries-path
// that does not exist yet.
func doctorEnv(t *testing.T) string {
	t.Helper()
	t.Cleanup(viper.Reset)
	t.Setenv("PVTR_HUB_URL", "")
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
	t.Run("write directory left to its own check", func(t *testing.T) {
		binDir := doctorEnv(t)
		doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0")})
		path := doctorConfig(t, "targets:\n  a:\n    plugin: acme/a\n    policy:\n      catalogs: [c]\n      applicability: [x]\n")
		file := filepath.Join(t.TempDir(), "results")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		viper.Set("write-directory", file)
		expectDoctorCheck(t, doctorCheckConfig(), doctorOK, path+" (1 target checked)")
		expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorFail, "is not a directory")
	})
	t.Run("write directory that cannot be searched", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("permission bits do not stop this user from searching")
		}
		binDir := doctorEnv(t)
		doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0")})
		path := doctorConfig(t, "targets:\n  a:\n    plugin: acme/a\n    policy:\n      catalogs: [c]\n      applicability: [x]\n")
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "a"), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.Chmod(dir, 0o600); err != nil {
			t.Fatalf("chmod: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		viper.Set("write-directory", dir)
		expectDoctorCheck(t, doctorCheckConfig(), doctorOK, path+" (1 target checked)")
		expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorFail, "is not writable")
	})
	t.Run("target's own write directory", func(t *testing.T) {
		binDir := doctorEnv(t)
		doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0")})
		path := doctorConfig(t, "targets:\n  a:\n    plugin: acme/a\n    policy:\n      catalogs: [c]\n      applicability: [x]\n")
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		viper.Set("write-directory", dir)
		expectDoctorCheck(t, doctorCheckConfig(), doctorOK, path+" (1 target checked)")
		expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorFail, filepath.Join(dir, "a")+" is not a directory")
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
			t.Errorf("the writability check left files behind: %v", entries)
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
	t.Run("missing under read-only parent", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("permission bits do not stop this user from writing")
		}
		parent := filepath.Join(t.TempDir(), "readonly")
		if err := os.MkdirAll(parent, 0o555); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })
		for _, binDir := range []string{
			filepath.Join(parent, "plugins"),
			filepath.Join(parent, "nested", "plugins"),
		} {
			if err := os.MkdirAll(binDir, 0o755); err == nil {
				t.Fatalf("expected os.MkdirAll(%q) to fail under read-only parent", binDir)
			}
			check := doctorCheckBinariesPath(binDir)
			expectDoctorCheck(t, check, doctorFail, parent+" is not writable")
		}
	})
}

func TestDoctorCheckPlugins(t *testing.T) {
	t.Setenv("PVTR_HUB_URL", "")
	t.Run("nothing installed", func(t *testing.T) {
		binDir := doctorEnv(t)
		manifest, err := loadManifestPlugins(binDir)
		check := doctorCheckPlugins(binDir, manifest, err)
		expectDoctorCheck(t, check, doctorWarn, "no plugins installed")
		// The suggested install must go where doctor looked.
		if want := "install one with: pvtr install <namespace>/<plugin_id> --binaries-path " + shellQuote(binDir); check.Fix != want {
			t.Errorf("Fix = %q, want %q", check.Fix, want)
		}
	})
	t.Run("nothing installed in the default directory", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		viper.Reset()
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		binDir := defaultBinariesPath()
		check := doctorCheckPlugins(binDir, nil, nil)
		if want := "install one with: pvtr install <namespace>/<plugin_id>"; check.Fix != want {
			t.Errorf("Fix = %q, want %q", check.Fix, want)
		}
	})
	t.Run("nothing installed keeps the selected hub", func(t *testing.T) {
		binDir := doctorEnv(t)
		viper.Set("hub-url", "https://mirror.example.invalid")
		check := doctorCheckPlugins(binDir, nil, nil)
		want := "install one with: pvtr install <namespace>/<plugin_id> --binaries-path " + shellQuote(binDir) + " --hub-url https://mirror.example.invalid"
		if check.Fix != want {
			t.Errorf("Fix = %q, want %q", check.Fix, want)
		}
	})
	t.Run("nothing installed redacts hub credentials", func(t *testing.T) {
		binDir := doctorEnv(t)
		viper.Set("hub-url", "https://user:secret@mirror.example.invalid")
		check := doctorCheckPlugins(binDir, nil, nil)
		if strings.Contains(check.Fix, "secret") {
			t.Errorf("Fix leaked hub credentials: %q", check.Fix)
		}
		if want := " --hub-url <your hub URL>"; !strings.Contains(check.Fix, want) {
			t.Errorf("Fix = %q, want it to contain %q", check.Fix, want)
		}
	})
	t.Run("does not parse", func(t *testing.T) {
		binDir := doctorEnv(t)
		if err := os.MkdirAll(binDir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		writeManifest(t, binDir, "not json")
		manifest, err := loadManifestPlugins(binDir)
		expectDoctorCheck(t, doctorCheckPlugins(binDir, manifest, err), doctorFail, "cannot read")
	})
	t.Run("a missing binary warns", func(t *testing.T) {
		binDir := doctorEnv(t)
		plugin := doctorGrcPlugin("acme/a", "1.0.0")
		doctorInstall(t, binDir, []manifestPlugin{plugin}, plugin.BinaryPath)
		manifest, err := loadManifestPlugins(binDir)
		check := doctorCheckPlugins(binDir, manifest, err)
		expectDoctorCheck(t, check, doctorWarn, "acme/a@1.0.0 (missing)")
		if !strings.Contains(check.Fix, "reinstall") {
			t.Errorf("fix %q", check.Fix)
		}
	})
	t.Run("lists what pvtr env lists", func(t *testing.T) {
		binDir := doctorEnv(t)
		doctorInstall(t, binDir, []manifestPlugin{
			doctorGrcPlugin("acme/b", "2.0.0"),
			doctorGrcPlugin("acme/a", "1.0.0"),
			doctorGrcPlugin("acme/a-x", "1.0.0"),
			{Version: "1.0.0", BinaryPath: "nameless"},
		})
		manifest, err := loadManifestPlugins(binDir)
		check := doctorCheckPlugins(binDir, manifest, err)
		want := formatPluginList(discoverPlugins(newTestCLI(&bytes.Buffer{}, "", "", "").logger, binDir))
		expectDoctorCheck(t, check, doctorOK, "3 plugins: "+want)
		if want != "acme/a@1.0.0, acme/a-x@1.0.0, acme/b@2.0.0" {
			t.Errorf("unexpected env list %q", want)
		}
	})
}

func TestDoctor_DefaultBinariesPath(t *testing.T) {
	// Start clean too: another test can leave binaries-path bound to a flag
	// whose default was computed from the real home directory.
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("write-directory", filepath.Join(t.TempDir(), "results"))
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	binDir := filepath.Join(home, ".privateer", "bin")
	doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/home", "1.0.0")})
	t.Chdir(t.TempDir())

	c := newTestCLI(&bytes.Buffer{}, "1.2.3", "abc", "now")
	report := c.runDoctor(context.Background(), true)
	for _, check := range report.Checks {
		switch check.Name {
		case "binaries-path":
			expectDoctorCheck(t, check, doctorOK, binDir)
		case "plugins":
			expectDoctorCheck(t, check, doctorOK, "1 plugin: acme/home@1.0.0")
		}
	}
}

func TestDoctorCheckWriteDirectory(t *testing.T) {
	t.Run("write disabled skips blocked destination", func(t *testing.T) {
		doctorEnv(t)
		doctorConfig(t, "write: false\n")
		blocked := filepath.Join(t.TempDir(), "results")
		writeRunOutputTest(t, blocked, "keep")
		viper.Set("write-directory", blocked)
		expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorSkip, "write is disabled")
		assertRunOutputTest(t, blocked, "keep")
	})
	t.Run("existing outputs need no directory write access", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("permission bits do not stop this user from writing")
		}
		binDir := doctorEnv(t)
		doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0")})
		doctorConfig(t, runOutputTarget)
		dir := t.TempDir()
		targetDir := filepath.Join(dir, "a")
		mkdirRunOutputTest(t, targetDir)
		log := filepath.Join(targetDir, "a.log")
		result := filepath.Join(targetDir, "a.yaml")
		writeRunOutputTest(t, log, "previous log")
		writeRunOutputTest(t, result, "previous result")
		chmodRunOutputTest(t, targetDir, 0o555)
		chmodRunOutputTest(t, dir, 0o555)
		viper.Set("write-directory", dir)
		expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorOK, dir)
		assertRunOutputTest(t, log, "previous log")
		assertRunOutputTest(t, result, "previous result")
	})
	t.Run("created on first run", func(t *testing.T) {
		doctorEnv(t)
		expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorOK, "(created on the first run)")
	})
	t.Run("exists", func(t *testing.T) {
		doctorEnv(t)
		dir := t.TempDir()
		viper.Set("write-directory", dir)
		check := doctorCheckWriteDirectory()
		want := dir
		if runtime.GOOS == "windows" {
			want += " (write access not checked on this platform)"
		}
		if check.Status != doctorOK || check.Detail != want {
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
		t.Chdir(t.TempDir())
		viper.Set("write-directory", "")
		expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorOK, "evaluation_results")
	})
	t.Run("parent not writable", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("permission bits do not stop this user from writing")
		}
		doctorEnv(t)
		parent := filepath.Join(t.TempDir(), "locked")
		if err := os.Mkdir(parent, 0o555); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })
		viper.Set("write-directory", filepath.Join(parent, "results"))
		expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorFail, "is not writable")
	})
}

// doctor only reads: a full run leaves the working directory, the plugins
// directory and the write directory's parent exactly as they were.
func TestDoctor_WritesNothing(t *testing.T) {
	binDir := doctorEnv(t)
	doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0")})
	cwd := t.TempDir()
	t.Chdir(cwd)
	viper.Set("write-directory", "")
	before := map[string][]string{cwd: dirNames(t, cwd), binDir: dirNames(t, binDir)}

	c := newTestCLI(&bytes.Buffer{}, "1.2.3", "abc", "now")
	_ = c.runDoctor(context.Background(), true)

	for dir, names := range before {
		if after := dirNames(t, dir); strings.Join(after, ",") != strings.Join(names, ",") {
			t.Errorf("doctor changed %s: %v -> %v", dir, names, after)
		}
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names
}

func TestDoctorCheckHub(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ok/v1/plugins" {
			_, _ = w.Write([]byte("{\"items\":[]}\n \t"))
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	// Only the scheme and host are shown; a path can hold a token.
	ok := doctorCheckHub(context.Background(), srv.URL+"/ok")
	expectDoctorCheck(t, ok, doctorOK, srv.URL)
	if ok.Detail != srv.URL {
		t.Errorf("detail = %q, want only %q", ok.Detail, srv.URL)
	}
	expectDoctorCheck(t, doctorCheckHub(context.Background(), srv.URL+"/down"), doctorWarn, "answered 502 Bad Gateway")
	unreachable := doctorCheckHub(context.Background(), "http://127.0.0.1:1")
	expectDoctorCheck(t, unreachable, doctorWarn, "cannot reach http://127.0.0.1:1")
	if !strings.Contains(unreachable.Fix, "Installed plugins still run") {
		t.Errorf("unexpected fix %q", unreachable.Fix)
	}
	expectDoctorCheck(t, doctorCheckHub(context.Background(), "http://bad host"), doctorFail, "the hub URL is not a valid http or https URL")
	expectDoctorCheck(t, doctorCheckHub(context.Background(), "http://:8080"), doctorFail, "the hub URL is not a valid http or https URL")
}

func TestDoctorCheckHub_InvalidPluginList(t *testing.T) {
	for _, body := range []string{"<html>not a plugin list</html>", `{"items":{}}`, `{"items":[]}garbage`, `{"items":[]}{"items":[]}`} {
		t.Run(body, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/plugins" {
					t.Errorf("unexpected request path %q", r.URL.Path)
				}
				_, _ = w.Write([]byte(body))
			}))
			t.Cleanup(srv.Close)

			check := doctorCheckHub(context.Background(), srv.URL)
			expectDoctorCheck(t, check, doctorWarn, "invalid plugin list")
			if strings.Contains(check.Detail, body) {
				t.Errorf("hub response appeared in diagnostic: %q", check.Detail)
			}
		})
	}
}

func TestDoctorCheckHub_ResponseLimit(t *testing.T) {
	const limit = 1 << 20
	const prefix = `{"items":[],"padding":"`
	const suffix = `"}`
	padding := limit - len(prefix) - len(suffix)
	cases := []struct {
		name, body, status, detail string
	}{
		{"at limit", prefix + strings.Repeat("x", padding) + suffix, doctorOK, ""},
		{"above limit", prefix + strings.Repeat("x", padding+1) + suffix, doctorWarn, "inconclusive"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			check := doctorCheckHub(context.Background(), srv.URL)
			expectDoctorCheck(t, check, tc.status, tc.detail)
			if strings.Contains(check.Detail, "invalid plugin list") {
				t.Errorf("valid plugin list was called invalid: %q", check.Detail)
			}
		})
	}
}

// A hub's reason phrase is never printed, so a hostile hub cannot put escape
// sequences on the terminal, and a password in the hub URL is redacted.
func TestDoctorCheckHub_PrintsOnlySafeText(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = bufio.NewReader(conn).ReadString('\n')
			_, _ = conn.Write([]byte("HTTP/1.1 502 \x1b]0;pwned\x07\x1b[2Jgone\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
			_ = conn.Close()
		}
	}()

	hub := "http://ci-user:s3cret@" + ln.Addr().String()
	check := doctorCheckHub(context.Background(), hub)
	expectDoctorCheck(t, check, doctorWarn, "answered 502 Bad Gateway")
	if strings.ContainsAny(check.Detail, "\x1b\x07") || strings.Contains(check.Detail, "gone") {
		t.Errorf("the hub's reason phrase reached the output: %q", check.Detail)
	}
	if strings.Contains(check.Detail, "s3cret") || strings.Contains(check.Detail, "ci-user") {
		t.Errorf("the credentials reached the output: %q", check.Detail)
	}
	if want := "http://" + ln.Addr().String() + " answered"; !strings.HasPrefix(check.Detail, want) {
		t.Errorf("expected only the scheme and host, got %q", check.Detail)
	}

	unreachable := doctorCheckHub(context.Background(), "http://ci-user:s3cret@127.0.0.1:1")
	if strings.Contains(unreachable.Detail, "s3cret") || strings.Contains(unreachable.Detail, "ci-user") {
		t.Errorf("the credentials reached the unreachable detail: %q", unreachable.Detail)
	}
}

// TestDoctorCheckHub_NeverPrintsCredentials covers each place a hub URL can
// carry a secret, and a URL that does not parse, which cannot be redacted and
// so must not be printed at all.
func TestDoctorCheckHub_NeverPrintsCredentials(t *testing.T) {
	failing := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connection refused")
	})}
	orig := doctorHTTPClient
	doctorHTTPClient = failing
	t.Cleanup(func() { doctorHTTPClient = orig })

	cases := []struct {
		name, hubURL, secret, wantDetail string
	}{
		{"password", "https://ci-user:s3cret@hub.example", "s3cret", "cannot reach https://hub.example: "},
		{"user name token", "https://ghp_tokenvalue@hub.example", "ghp_tokenvalue", "cannot reach https://hub.example: "},
		{"query token", "https://hub.example/api?token=s3cret", "s3cret", "the hub URL must not have a query or fragment"},
		{"fragment token", "https://hub.example/api#s3cret", "s3cret", "the hub URL must not have a query or fragment"},
		{"trailing question mark", "https://hub.example?", "unused", "the hub URL must not have a query or fragment"},
		{"trailing hash", "https://hub.example/api#", "unused", "the hub URL must not have a query or fragment"},
		{"path", "https://hub.example/t/s3cret", "s3cret", "cannot reach https://hub.example: "},
		{"unparseable with password", "http://ci-user:s3cret@bad host", "s3cret", "the hub URL is not a valid http or https URL"},
		{"control character", "https://ci-user:s3cret@hub.example\x7f", "s3cret", "the hub URL is not a valid http or https URL"},
		{"no scheme", "ci-user:s3cret@hub.example", "s3cret", "the hub URL is not a valid http or https URL"},
		{"other scheme", "ftp://ci-user:s3cret@hub.example", "s3cret", "the hub URL is not a valid http or https URL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			check := doctorCheckHub(context.Background(), tc.hubURL)
			for _, text := range []string{check.Detail, check.Fix} {
				if strings.Contains(text, tc.secret) {
					t.Errorf("the secret reached the output: %q", text)
				}
			}
			if !strings.HasPrefix(check.Detail, tc.wantDetail) {
				t.Errorf("detail = %q, want prefix %q", check.Detail, tc.wantDetail)
			}
		})
	}
}

func TestDoctorCheckHubOffline_RejectsQueryAndFragment(t *testing.T) {
	for _, hubURL := range []string{
		"https://hub.example/api?token=s3cret",
		"https://hub.example?",
		"https://hub.example/api#s3cret",
		"https://hub.example/api#",
	} {
		t.Run(hubURL, func(t *testing.T) {
			check := doctorCheckHubOffline(context.Background(), hubURL)
			expectDoctorCheck(t, check, doctorFail, "the hub URL must not have a query or fragment")
			if strings.Contains(check.Detail, "s3cret") || strings.Contains(check.Fix, "s3cret") {
				t.Errorf("secret leaked in offline hub check: detail=%q fix=%q", check.Detail, check.Fix)
			}
		})
	}
}

// TestDoctorCheckHub_DropsEscapesFromErrors checks a client error that quotes
// what a server sent, such as a certificate's names, cannot put terminal
// escape sequences in the output.
func TestDoctorCheckHub_DropsEscapesFromErrors(t *testing.T) {
	orig := doctorHTTPClient
	doctorHTTPClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("x509: certificate is valid for \x1b]0;pwned\x07\x1b[2Jevil.example, not hub.example")
	})}
	t.Cleanup(func() { doctorHTTPClient = orig })

	check := doctorCheckHub(context.Background(), "https://hub.example")
	expectDoctorCheck(t, check, doctorWarn, "cannot reach https://hub.example: x509: certificate is valid for")
	if strings.ContainsAny(check.Detail, "\x1b\x07") {
		t.Errorf("escape bytes reached the output: %q", check.Detail)
	}
	if !strings.Contains(check.Detail, "evil.example, not hub.example") {
		t.Errorf("expected the printable part of the error kept, got %q", check.Detail)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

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
	// Count the probes, so the test fails if doctor stops asking the hub
	// that hub-url names, rather than passing on a probe of grc.store.
	var probes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/plugins" {
			probes.Add(1)
		}
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer srv.Close()
	viper.Set("hub-url", srv.URL)

	out, err := runDoctorCmd(t)
	if err != nil {
		t.Fatalf("expected a healthy setup to pass, got %v\n%s", err, out)
	}
	if got := probes.Load(); got != 1 {
		t.Errorf("the hub-url server got %d probes of /v1/plugins, want 1", got)
	}
	for _, want := range []string{"pvtr 1.2.3", "(1 target checked)", "[ok]   hub             " + srv.URL, " 0 failed"} {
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
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeManifest(t, binDir, "not json")
	doctorConfig(t, "policy:\n  catalogs: [c]\n  applicability: [x]\ntargets:\n  a:\n    plugin: acme/missing\n")

	out, err := runDoctorCmd(t, "--offline")
	if err == nil || err.Error() != "2 checks failed" {
		t.Fatalf("expected 2 failed checks, got %v\n%s", err, out)
	}
	for _, want := range []string{
		"[fail] config",
		"error: targets.a: loading plugin manifest: parsing ",
		"fix: fix each finding above; pvtr config validate reports the same list",
		"[fail] plugins",
		"cannot read " + filepath.Join(binDir, pluginManifestFile),
		"[skip] plugin-binaries skipped (plugins.json does not parse)",
		"[skip] hub             skipped (--offline)",
		", 2 failed, 2 skipped.",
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
	if got := strings.Join(names, ","); got != "pvtr,config,binaries-path,plugins,plugin-binaries,write-directory,hub" {
		t.Errorf("checks = %s", got)
	}
}

func TestDoctorCmd_RejectsArgs(t *testing.T) {
	doctorEnv(t)
	if _, err := runDoctorCmd(t, "extra"); err == nil {
		t.Error("expected an error for a positional argument")
	}
}

func TestDoctorCmd_OutputFailureReturnsError(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		limit int
	}{
		{name: "text/no bytes accepted", args: []string{"doctor", "--offline"}},
		{name: "text/partial write", args: []string{"doctor", "--offline"}, limit: 20},
		{name: "json/no bytes accepted", args: []string{"doctor", "--offline", "--json"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doctorEnv(t)

			c := newTestCLIWithWriter(&failingWriter{limit: tt.limit}, "1.2.3", "abc", "now")
			c.addDoctorCmd()

			var stderr bytes.Buffer
			c.rootCmd.SetErr(&stderr)
			c.rootCmd.SetArgs(tt.args)

			err := c.rootCmd.Execute()
			if !errors.Is(err, errWriteFailed) {
				t.Fatalf("expected error wrapping %v, got %v", errWriteFailed, err)
			}
			if !strings.Contains(err.Error(), "writing doctor output") {
				t.Errorf("expected error to name the failed output, got: %v", err)
			}
			if !strings.Contains(stderr.String(), errWriteFailed.Error()) {
				t.Errorf("expected the failure to be reported on stderr, got:\n%s", stderr.String())
			}
			if strings.Contains(stderr.String(), "Usage:") {
				t.Errorf("expected no usage help for an output failure, got:\n%s", stderr.String())
			}
			var ie *exitCodeError
			if !errors.As(err, &ie) || ie.ExitCode() != int(command.InternalError) {
				t.Errorf("expected InternalError exit code (%d), got err: %v", int(command.InternalError), err)
			}
		})
	}
}

func TestDoctorCheckBinariesPath_BrokenSymlink(t *testing.T) {
	t.Run("broken symlink at binaries-path fails", func(t *testing.T) {
		base := t.TempDir()
		broken := filepath.Join(base, "bad-bin")
		if err := os.Symlink(filepath.Join(base, "missing"), broken); err != nil {
			t.Skipf("symlink: %v", err)
		}
		check := doctorCheckBinariesPath(broken)
		expectDoctorCheck(t, check, doctorFail, broken+" is a broken symlink")
	})

	t.Run("symlink through regular file fails as broken symlink", func(t *testing.T) {
		base := t.TempDir()
		regular := filepath.Join(base, "file")
		if err := os.WriteFile(regular, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		broken := filepath.Join(base, "bad-enotdir")
		if err := os.Symlink(filepath.Join(regular, "sub"), broken); err != nil {
			t.Skipf("symlink: %v", err)
		}
		check := doctorCheckBinariesPath(broken)
		expectDoctorCheck(t, check, doctorFail, broken+" is a broken symlink")
	})

	t.Run("broken symlink at parent of binaries-path fails", func(t *testing.T) {
		base := t.TempDir()
		brokenParent := filepath.Join(base, "bad-parent")
		if err := os.Symlink(filepath.Join(base, "missing"), brokenParent); err != nil {
			t.Skipf("symlink: %v", err)
		}
		check := doctorCheckBinariesPath(filepath.Join(brokenParent, "bin"))
		expectDoctorCheck(t, check, doctorFail, brokenParent+" is a broken symlink")
	})

	t.Run("valid symlink to existing directory passes", func(t *testing.T) {
		base := t.TempDir()
		realDir := filepath.Join(base, "real-bin")
		if err := os.MkdirAll(realDir, 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(base, "good-bin")
		if err := os.Symlink(realDir, link); err != nil {
			t.Skipf("symlink: %v", err)
		}
		check := doctorCheckBinariesPath(link)
		expectDoctorCheck(t, check, doctorOK, link)
	})
}

func TestInspectWriteDirectory_BrokenSymlink(t *testing.T) {
	t.Run("broken symlink at write-directory reports problem", func(t *testing.T) {
		base := t.TempDir()
		broken := filepath.Join(base, "bad-out")
		if err := os.Symlink(filepath.Join(base, "missing"), broken); err != nil {
			t.Skipf("symlink: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(broken, "target"), 0o750); err == nil {
			t.Fatal("expected os.MkdirAll to fail on broken symlink")
		}
		atFault, _, problem := inspectWriteDirectory(filepath.Join(broken, "target"))
		if problem == nil {
			t.Fatal("expected problem for broken symlink write-directory, got nil")
		}
		if atFault != broken {
			t.Errorf("atFault = %q, want %q", atFault, broken)
		}
		if !strings.Contains(problem.reason, "is a broken symlink") {
			t.Errorf("reason = %q, want broken symlink message", problem.reason)
		}
	})

	t.Run("symlink through regular file reports broken symlink", func(t *testing.T) {
		base := t.TempDir()
		regular := filepath.Join(base, "file")
		if err := os.WriteFile(regular, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		broken := filepath.Join(base, "bad-enotdir")
		if err := os.Symlink(filepath.Join(regular, "sub"), broken); err != nil {
			t.Skipf("symlink: %v", err)
		}
		atFault, _, problem := inspectWriteDirectory(filepath.Join(broken, "target"))
		if problem == nil {
			t.Fatal("expected problem for ENOTDIR symlink write-directory, got nil")
		}
		if atFault != broken {
			t.Errorf("atFault = %q, want %q", atFault, broken)
		}
		if !strings.Contains(problem.reason, "is a broken symlink") {
			t.Errorf("reason = %q, want broken symlink message", problem.reason)
		}
	})

	t.Run("valid symlink to writable directory passes", func(t *testing.T) {
		base := t.TempDir()
		realDir := filepath.Join(base, "real-out")
		if err := os.MkdirAll(realDir, 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(base, "good-out")
		if err := os.Symlink(realDir, link); err != nil {
			t.Skipf("symlink: %v", err)
		}
		_, _, problem := inspectWriteDirectory(filepath.Join(link, "target"))
		if problem != nil {
			t.Errorf("expected nil problem for valid symlink directory, got %+v", problem)
		}
	})
}

func TestDoctor_SanitizesUntrustedOutput(t *testing.T) {
	t.Run("escapes and tabs in plugins.json are stripped", func(t *testing.T) {
		binDir := doctorEnv(t)
		evil := manifestPlugin{
			Name:       "acme/a\x1b[2J\n[ok]\thub",
			Version:    "1.0.0\r\x07",
			BinaryPath: "acme/a/1.0.0/bin",
		}
		doctorInstall(t, binDir, []manifestPlugin{evil})

		manifest, err := loadManifestPlugins(binDir)
		check := doctorCheckPlugins(binDir, manifest, err)
		if strings.ContainsAny(check.Detail, "\x1b\x07\r\n\t") {
			t.Errorf("plugins check detail keeps control runes: %q", check.Detail)
		}
		if !strings.Contains(check.Detail, "acme/a[2J[ok]hub@1.0.0") {
			t.Errorf("expected sanitized plugin name in detail, got %q", check.Detail)
		}
	})

	t.Run("escapes in config and write-directory are stripped", func(t *testing.T) {
		binDir := doctorEnv(t)
		doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0")})
		doctorConfig(t, "targets:\n  \"evil\\u001b[2J\":\n    plugin: \"<bad\\u001b[2J\\n[ok]>\"\n    policy:\n      catalogs: [c]\n      applicability: [x]\n")
		viper.Set("binaries-path", binDir+"\x1b[2J\n[ok]")
		viper.Set("write-directory", filepath.Join(t.TempDir(), "out\x1b[2J\t[ok]"))

		cfgCheck := doctorCheckConfig()
		if len(cfgCheck.Findings) == 0 {
			t.Fatal("expected config findings")
		}
		for _, text := range append([]string{cfgCheck.Detail, cfgCheck.Fix}, cfgCheck.Findings...) {
			if strings.ContainsAny(text, "\x1b\r\n\t") {
				t.Errorf("config check keeps control runes: %q", text)
			}
		}

		binCheck := doctorCheckBinariesPath(viper.GetString("binaries-path"))
		if strings.ContainsAny(binCheck.Detail, "\x1b\r\n\t") {
			t.Errorf("binaries-path check keeps control runes: %q", binCheck.Detail)
		}

		emptyPluginsCheck := doctorCheckPlugins(viper.GetString("binaries-path"), nil, nil)
		if strings.ContainsAny(emptyPluginsCheck.Fix, "\x1b\r\n\t") {
			t.Errorf("empty plugins check fix keeps control runes: %q", emptyPluginsCheck.Fix)
		}

		writeCheck := doctorCheckWriteDirectory()
		if strings.ContainsAny(writeCheck.Detail, "\x1b\r\n\t") {
			t.Errorf("write-directory check keeps control runes: %q", writeCheck.Detail)
		}
	})

	t.Run("writeDoctorReport drops escapes and control chars across fields", func(t *testing.T) {
		var buf bytes.Buffer
		w := tabwriter.NewWriter(&buf, 1, 1, 1, ' ', 0)
		report := doctorReport{
			Version: "1.0.0\x1b[2J\n",
			Checks: []doctorCheck{
				{
					Name:     "config",
					Status:   doctorFail,
					Detail:   "bad\x1b[31m\t\n[ok]\thub\tok",
					Findings: []string{"error: targets.a: <foo\x1b[2J\n[ok]>"},
					Fix:      "fix\x07\r\n\tline",
				},
			},
		}
		if err := writeDoctorReport(w, report); err != nil {
			t.Fatalf("writeDoctorReport: %v", err)
		}
		out := buf.String()
		if strings.ContainsAny(out, "\x1b\x07\r") {
			t.Errorf("doctor report kept control bytes: %q", out)
		}
		if strings.Contains(out, "\n[ok]") {
			t.Errorf("doctor report allowed newline-forged row: %q", out)
		}
	})
}

func TestDoctorCmd_OfflineFailsInvalidHubURL(t *testing.T) {
	t.Setenv("PVTR_HUB_URL", "")

	t.Run("from config file", func(t *testing.T) {
		binDir := doctorEnv(t)
		doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0")})
		doctorConfig(t, "hub-url: \"ftp://ci-user:s3cret@hub.example\"\ntargets:\n  a:\n    plugin: acme/a\n    policy:\n      catalogs: [c]\n      applicability: [x]\n")

		var stdout, stderr bytes.Buffer
		c := newTestCLI(&stdout, "1.2.3", "abc", "now")
		c.addDoctorCmd()
		c.rootCmd.SetOut(&stdout)
		c.rootCmd.SetErr(&stderr)
		c.rootCmd.SetArgs([]string{"doctor", "--offline", "--json"})

		err := c.rootCmd.Execute()
		if err == nil || err.Error() != "2 checks failed" {
			t.Fatalf("expected 2 failed checks, got %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
		}
		for _, output := range []string{stdout.String(), stderr.String()} {
			if strings.Contains(output, "s3cret") || strings.Contains(output, "ci-user") {
				t.Errorf("credentials leaked in doctor output:\n%s", output)
			}
		}
		var report doctorReport
		if jerr := json.Unmarshal(stdout.Bytes(), &report); jerr != nil {
			t.Fatalf("invalid JSON: %v\n%s", jerr, stdout.String())
		}
		if report.Healthy {
			t.Errorf("expected Healthy=false, got report: %+v", report)
		}
		var cfgCheck, hubCheck *doctorCheck
		for i := range report.Checks {
			switch report.Checks[i].Name {
			case "config":
				cfgCheck = &report.Checks[i]
			case "hub":
				hubCheck = &report.Checks[i]
			}
		}
		if cfgCheck == nil || cfgCheck.Status != doctorFail {
			t.Fatalf("expected failing config check, got %+v", cfgCheck)
		}
		expectDoctorFinding(t, *cfgCheck, "error: hub-url: the hub URL is not a valid http or https URL")
		if hubCheck == nil || hubCheck.Status != doctorFail {
			t.Fatalf("expected failing hub check under --offline, got %+v", hubCheck)
		}
		expectDoctorCheck(t, *hubCheck, doctorFail, "the hub URL is not a valid http or https URL")
	})

	t.Run("from PVTR_HUB_URL without config file", func(t *testing.T) {
		doctorEnv(t)
		t.Setenv("PVTR_HUB_URL", "ftp://ci-user:s3cret@hub.example")

		var stdout, stderr bytes.Buffer
		c := newTestCLI(&stdout, "1.2.3", "abc", "now")
		c.addDoctorCmd()
		c.rootCmd.SetOut(&stdout)
		c.rootCmd.SetErr(&stderr)
		c.rootCmd.SetArgs([]string{"doctor", "--offline", "--json"})

		err := c.rootCmd.Execute()
		if err == nil || err.Error() != "1 check failed" {
			t.Fatalf("expected 1 failed check, got %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
		}
		for _, output := range []string{stdout.String(), stderr.String()} {
			if strings.Contains(output, "s3cret") || strings.Contains(output, "ci-user") {
				t.Errorf("credentials leaked in doctor output:\n%s", output)
			}
		}
		var report doctorReport
		if jerr := json.Unmarshal(stdout.Bytes(), &report); jerr != nil {
			t.Fatalf("invalid JSON: %v\n%s", jerr, stdout.String())
		}
		if report.Healthy {
			t.Errorf("expected Healthy=false, got report: %+v", report)
		}
		var cfgCheck, hubCheck *doctorCheck
		for i := range report.Checks {
			switch report.Checks[i].Name {
			case "config":
				cfgCheck = &report.Checks[i]
			case "hub":
				hubCheck = &report.Checks[i]
			}
		}
		if cfgCheck == nil || cfgCheck.Status != doctorWarn {
			t.Fatalf("expected warning config check without config file, got %+v", cfgCheck)
		}
		if hubCheck == nil || hubCheck.Status != doctorFail {
			t.Fatalf("expected failing hub check under --offline, got %+v", hubCheck)
		}
		expectDoctorCheck(t, *hubCheck, doctorFail, "the hub URL is not a valid http or https URL")
	})
}

// TestDoctorCmd_HintsNeverPrintHubPath checks the pasteable hints in doctor's
// text and JSON output show a hub URL with a path only as the placeholder,
// matching the hub check, which shows only the scheme and host.
func TestDoctorCmd_HintsNeverPrintHubPath(t *testing.T) {
	t.Setenv("PVTR_HUB_URL", "")
	for _, args := range [][]string{{"--offline"}, {"--offline", "--json"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			binDir := doctorEnv(t)
			plugin := doctorGrcPlugin("acme/a", "1.0.0")
			doctorInstall(t, binDir, []manifestPlugin{plugin}, plugin.BinaryPath)
			doctorConfig(t, "hub-url: \"https://mirror.example.invalid/team-a\"\ntargets:\n  a:\n    plugin: acme/a\n    policy:\n      catalogs: [c]\n      applicability: [x]\n")

			out, _ := runDoctorCmd(t, args...)
			if strings.Contains(out, "team-a") {
				t.Errorf("doctor printed the hub path:\n%s", out)
			}
			if !strings.Contains(out, "your hub URL") {
				t.Errorf("expected a --hub-url placeholder in:\n%s", out)
			}
		})
	}
}
