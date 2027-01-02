// Package e2e runs pvtr the way a plugin author does: generate a plugin from
// the real templates, build it, install it with install --local, list it and
// run it. It checks exit codes and result files for passing, failing and
// broken runs.
//
// It needs a checkout of privateerproj/plugin-generator-templates, named by
// PVTR_E2E_TEMPLATES, and is skipped without one. Every pvtr command gets a
// temporary HOME, a temporary plugin directory and an unreachable hub URL, so
// the test never reads the user's config and never talks to grc.store. The
// generated plugin builds against the SDK version in pvtr's go.mod, so an SDK
// release does not change what the test checks.
package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TemplatesEnv names the plugin-generator-templates checkout to generate from.
const TemplatesEnv = "PVTR_E2E_TEMPLATES"

// unreachableHub is where every pvtr command looks for grc.store. Nothing
// listens there, so a command that needed the hub would fail instead of
// reaching the real one.
const unreachableHub = "http://127.0.0.1:9"

const (
	// pluginName is the generated plugin's service name. The fixtures import
	// github.com/e2eorg/e2esvc, so it must match them.
	pluginName = "e2esvc"
	pluginOrg  = "e2eorg"
	catalogID  = "e2e-catalog"
)

// installedAs is the name install --local registers. It is the binary's file
// name, so it keeps the .exe extension on Windows.
var installedAs = "local/" + exe(pluginName)

// pinnedModules are built at the versions pvtr's go.mod requires, not the
// latest ones generate-plugin fetches.
var pinnedModules = []string{
	"github.com/privateerproj/privateer-sdk",
	"github.com/gemaraproj/go-gemara",
}

// Exit codes pvtr returns, from privateer-sdk/shared.
const (
	testPass      = 0
	testFail      = 1
	aborted       = 2
	internalError = 3
	badUsage      = 4
)

// env is one sandbox: a pvtr binary, a HOME, a plugin directory and a working
// directory, all under a temporary directory.
type env struct {
	repo    string
	binary  string
	home    string
	bin     string
	work    string
	environ []string
}

// result is what a command did.
type result struct {
	code   int
	stdout string
	stderr string
}

func (r result) String() string {
	return "exit " + strconv.Itoa(r.code) + "\nstdout:\n" + r.stdout + "\nstderr:\n" + r.stderr
}

func TestLocalPlugin(t *testing.T) {
	templates := os.Getenv(TemplatesEnv)
	if templates == "" {
		t.Skipf("set %s to a plugin-generator-templates checkout to run the end to end test", TemplatesEnv)
	}
	templates, err := filepath.Abs(templates)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(templates, "main.go.tmpl")); err != nil {
		t.Fatalf("%s=%s does not look like a plugin-generator-templates checkout: %v", TemplatesEnv, templates, err)
	}

	e := newEnv(t)
	plugin := generatePlugin(t, e, templates)

	t.Run("install --local", func(t *testing.T) {
		r := e.pvtr(t, "install", "--local", plugin)
		if r.code != testPass {
			t.Fatalf("install --local failed:\n%s", r)
		}
		if !strings.Contains(r.stdout+r.stderr, "Installed local plugin "+exe(pluginName)) {
			t.Errorf("install --local did not report the install:\n%s", r)
		}
		if _, err := os.Stat(filepath.Join(e.bin, "local", exe(pluginName))); err != nil {
			t.Errorf("installed binary is missing: %v", err)
		}
		manifest, err := os.ReadFile(filepath.Join(e.bin, "plugins.json"))
		if err != nil {
			t.Fatalf("plugins.json: %v", err)
		}
		if !bytes.Contains(manifest, []byte(installedAs)) {
			t.Errorf("plugins.json does not list %s:\n%s", installedAs, manifest)
		}
	})

	t.Run("install --local again replaces the plugin", func(t *testing.T) {
		r := e.pvtr(t, "install", "--local", plugin)
		if r.code != testPass {
			t.Fatalf("second install --local failed:\n%s", r)
		}
		list := e.pvtr(t, "list", "--installed")
		if n := strings.Count(list.stdout, installedAs); n != 1 {
			t.Errorf("list --installed shows %s %d times, want once:\n%s", installedAs, n, list)
		}
	})

	t.Run("install --local fails for a missing binary", func(t *testing.T) {
		before, err := os.ReadFile(filepath.Join(e.bin, "plugins.json"))
		if err != nil {
			t.Fatal(err)
		}
		missing := filepath.Join(e.work, exe("no-such-plugin"))
		r := e.pvtr(t, "install", "--local", missing)
		// Only a nonzero code is checked, so the test does not pin which
		// code install uses for this error.
		if r.code == testPass {
			t.Fatalf("install --local of a missing binary succeeded:\n%s", r)
		}
		if !strings.Contains(r.stderr, "cannot access") {
			t.Errorf("stderr does not explain the missing binary:\n%s", r)
		}
		after, err := os.ReadFile(filepath.Join(e.bin, "plugins.json"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Errorf("a failed install changed plugins.json:\n%s", after)
		}
	})

	t.Run("env lists the installed plugin", func(t *testing.T) {
		r := e.pvtr(t, "env")
		if r.code != testPass {
			t.Fatalf("env failed:\n%s", r)
		}
		if !strings.Contains(r.stdout, installedAs+"@local") {
			t.Errorf("env does not list %s@local:\n%s", installedAs, r)
		}
	})

	t.Run("list --installed", func(t *testing.T) {
		r := e.pvtr(t, "list", "--installed")
		if r.code != testPass {
			t.Fatalf("list --installed failed:\n%s", r)
		}
		row := lineContaining(r.stdout, installedAs)
		if row == "" || !strings.Contains(row, "true") {
			t.Errorf("list --installed does not show %s as installed:\n%s", installedAs, r)
		}
	})

	t.Run("run", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			outcome string
			code    int
			result  string
		}{
			{"passing step", "pass", testPass, "Passed"},
			{"failing step", "fail", testFail, "Failed"},
			{"step that needs review", "review", testFail, "Needs Review"},
			{"step with an unknown result", "other", testFail, "Unknown"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cfg := e.config(t, "json", target{name: "myTarget", vars: map[string]string{"outcome": tc.outcome}})
				r := e.pvtr(t, "run", "-c", cfg)
				if r.code != tc.code {
					t.Fatalf("want exit %d:\n%s", tc.code, r)
				}
				// pvtr lowercases target names, and so the results directory.
				got := readResults(t, filepath.Join(e.results(cfg), "mytarget", "mytarget.json"))
				if got.PluginName != pluginName || got.ServiceName != "mytarget" {
					t.Errorf("results are for plugin %q and service %q", got.PluginName, got.ServiceName)
				}
				suite := got.suite(t, catalogID)
				if suite.Result != tc.result {
					t.Errorf("suite result = %q, want %q", suite.Result, tc.result)
				}
				log := suite.requirement(t, "E2E.C01.TR01")
				if log.Result != tc.result {
					t.Errorf("E2E.C01.TR01 result = %q, want %q (%s)", log.Result, tc.result, log.Message)
				}
				if !slices.ContainsFunc(log.Steps, func(s string) bool { return strings.HasSuffix(s, "reusable_steps.NotImplemented") }) {
					t.Errorf("E2E.C01.TR01 did not run the generated plan's step: %v", log.Steps)
				}
				// E2E.C02.TR01 applies only to "extended", which this
				// target does not request, so its step must not run.
				other := suite.requirement(t, "E2E.C02.TR01")
				if other.StepsExecuted != 0 || other.Result == "Passed" || other.Result == "Failed" {
					t.Errorf("E2E.C02.TR01 ran outside its applicability: result %q, %d steps", other.Result, other.StepsExecuted)
				}
			})
		}
	})

	t.Run("run writes each output format", func(t *testing.T) {
		for _, tc := range []struct {
			output string
			file   string
			check  func(t *testing.T, data []byte)
		}{
			{"yaml", "mytarget.yaml", func(t *testing.T, data []byte) {
				if !bytes.Contains(data, []byte("entry-id: E2E.C01.TR01")) {
					t.Errorf("YAML results do not mention E2E.C01.TR01:\n%s", data)
				}
			}},
			{"json", "mytarget.json", func(t *testing.T, data []byte) {
				var v results
				if err := json.Unmarshal(data, &v); err != nil {
					t.Errorf("JSON results do not parse: %v", err)
				}
			}},
			{"sarif", "mytarget.sarif", func(t *testing.T, data []byte) {
				var v struct {
					Version string `json:"version"`
					Runs    []struct {
						Results []struct {
							RuleID string `json:"ruleId"`
						} `json:"results"`
					} `json:"runs"`
				}
				if err := json.Unmarshal(data, &v); err != nil {
					t.Fatalf("SARIF results do not parse: %v", err)
				}
				if v.Version != "2.1.0" || len(v.Runs) != 1 || len(v.Runs[0].Results) == 0 || v.Runs[0].Results[0].RuleID != "E2E.C01.TR01" {
					t.Errorf("SARIF does not report the failed requirement:\n%s", data)
				}
			}},
		} {
			t.Run(tc.output, func(t *testing.T) {
				cfg := e.config(t, tc.output, target{name: "myTarget", vars: map[string]string{"outcome": "fail"}})
				r := e.pvtr(t, "run", "-c", cfg)
				if r.code != testFail {
					t.Fatalf("want exit %d:\n%s", testFail, r)
				}
				data, err := os.ReadFile(filepath.Join(e.results(cfg), "mytarget", tc.file))
				if err != nil {
					t.Fatalf("results file: %v", err)
				}
				tc.check(t, data)
			})
		}
	})

	t.Run("run with two targets reports the worse outcome", func(t *testing.T) {
		cfg := e.config(t, "json",
			target{name: "passing", vars: map[string]string{"outcome": "pass"}},
			target{name: "failing", vars: map[string]string{"outcome": "fail"}, applicability: []string{"default", "extended"}},
		)
		r := e.pvtr(t, "run", "-c", cfg)
		if r.code != testFail {
			t.Fatalf("want exit %d:\n%s", testFail, r)
		}
		passing := readResults(t, filepath.Join(e.results(cfg), "passing", "passing.json")).suite(t, catalogID)
		if passing.Result != "Passed" {
			t.Errorf("passing target result = %q, want Passed", passing.Result)
		}
		failing := readResults(t, filepath.Join(e.results(cfg), "failing", "failing.json")).suite(t, catalogID)
		for _, id := range []string{"E2E.C01.TR01", "E2E.C02.TR01"} {
			if got := failing.requirement(t, id).Result; got != "Failed" {
				t.Errorf("failing target %s = %q, want Failed: the extended group applies", id, got)
			}
		}
	})

	t.Run("run scoped to one target keeps the plugin's log", func(t *testing.T) {
		// The plugin writes the target's log. pvtr must not open it too:
		// two writers at their own offsets lose the plugin's lines or leave
		// NUL bytes, depending on how much pvtr logs.
		for _, level := range []string{"info", "debug"} {
			t.Run(level, func(t *testing.T) {
				cfg := e.config(t, "yaml", target{name: "myTarget", vars: map[string]string{"outcome": "fail"}})
				r := e.pvtr(t, "run", "-c", cfg, "--target", "myTarget", "-l", level)
				if r.code != testFail {
					t.Fatalf("want exit %d:\n%s", testFail, r)
				}
				entries, err := os.ReadDir(e.results(cfg))
				if err != nil {
					t.Fatal(err)
				}
				var dirs []string
				for _, entry := range entries {
					dirs = append(dirs, entry.Name())
				}
				if !slices.Equal(dirs, []string{"mytarget"}) {
					t.Errorf("results directory holds %v, want only the plugin's mytarget", dirs)
				}
				data, err := os.ReadFile(filepath.Join(e.results(cfg), "mytarget", "mytarget.log"))
				if err != nil {
					t.Fatalf("run log: %v", err)
				}
				if bytes.IndexByte(data, 0) >= 0 {
					t.Errorf("run log holds NUL bytes:\n%q", data)
				}
				if !bytes.Contains(data, []byte("E2E.C01.TR01: fixture failed")) {
					t.Errorf("run log lost the plugin's failure:\n%s", data)
				}
			})
		}
	})

	t.Run("run with write off leaves no files", func(t *testing.T) {
		cfg := e.config(t, "yaml", target{name: "myTarget", vars: map[string]string{"outcome": "pass"}})
		r := e.pvtr(t, "run", "-c", cfg, "--write=false")
		if r.code != testPass {
			t.Fatalf("want exit %d:\n%s", testPass, r)
		}
		if _, err := os.Stat(e.results(cfg)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("results directory exists with write off: %v", err)
		}
	})

	t.Run("run fails", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			target target
			code   int
			stderr string
		}{
			{
				name:   "when the plugin is not installed",
				target: target{name: "myTarget", plugin: "e2eorg/not-installed", vars: map[string]string{"outcome": "pass"}},
				code:   badUsage,
				stderr: "requested plugin that is not installed: e2eorg/not-installed",
			},
			{
				name:   "when the plugin lacks the requested catalog",
				target: target{name: "myTarget", catalog: "no-such-catalog", vars: map[string]string{"outcome": "pass"}},
				code:   badUsage,
				stderr: "no requested catalogs matched available suites",
			},
			{
				name:   "when the loader fails",
				target: target{name: "myTarget", vars: map[string]string{"outcome": "pass", "loader": "fail"}},
				code:   internalError,
				stderr: "fixture loader failed",
			},
			{
				name:   "when a step panics",
				target: target{name: "myTarget", vars: map[string]string{"outcome": "panic"}},
				code:   internalError,
				stderr: "fixture step panicked",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cfg := e.config(t, "json", tc.target)
				r := e.pvtr(t, "run", "-c", cfg)
				if r.code != tc.code {
					t.Fatalf("want exit %d:\n%s", tc.code, r)
				}
				if !strings.Contains(r.stderr, tc.stderr) {
					t.Errorf("stderr does not contain %q:\n%s", tc.stderr, r)
				}
				if _, err := os.Stat(filepath.Join(e.results(cfg), "mytarget", "mytarget.json")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("a failed run wrote results: %v", err)
				}
			})
		}
	})

	t.Run("the plugin runs on its own with debug", func(t *testing.T) {
		cfg := e.config(t, "json", target{name: "myTarget", vars: map[string]string{"outcome": "fail"}})
		cmd := exec.Command(plugin, "debug", "--config", cfg, "--target", "myTarget")
		cmd.Dir = e.work
		cmd.Env = e.environ
		out, err := cmd.CombinedOutput()
		// The exit code is not checked: debug exits 0 even when controls
		// fail (privateer-sdk#328).
		var exitErr *exec.ExitError
		if err != nil && !errors.As(err, &exitErr) {
			t.Fatalf("running the plugin: %v", err)
		}
		files, _ := filepath.Glob(filepath.Join(e.results(cfg), "*", "*.json"))
		if len(files) != 1 {
			t.Fatalf("debug wrote %d JSON results files, want 1:\n%s", len(files), out)
		}
		if got := readResults(t, files[0]).suite(t, catalogID).requirement(t, "E2E.C01.TR01").Result; got != "Failed" {
			t.Errorf("E2E.C01.TR01 = %q under debug, want Failed", got)
		}
	})

	// An interrupt asks the running plugin to stop and waits for it, instead
	// of exiting and leaving it running.
	t.Run("an interrupted run waits for the plugin to stop", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("an interrupt cannot be sent to a process on Windows")
		}
		busy := filepath.Join(t.TempDir(), "busy")
		cfg := e.config(t, "json", target{name: "busy", vars: map[string]string{"outcome": "slow", "busy_file": busy}})
		cmd := exec.Command(e.binary, "--binaries-path", e.bin, "--hub-url", unreachableHub, "run", "-c", cfg)
		cmd.Dir = e.work
		cmd.Env = e.environ
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
			if _, err := os.Stat(busy); err == nil {
				break
			}
			if time.Now().After(deadline) {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				t.Fatalf("the plugin never started its control:\n%s", stderr.String())
			}
		}
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			t.Fatal(err)
		}
		err := cmd.Wait()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != aborted {
			t.Fatalf("pvtr returned %v, want exit %d:\n%s", err, aborted, stderr.String())
		}
		if _, err := os.Stat(busy + ".done"); err != nil {
			t.Errorf("pvtr exited before the plugin finished its control and stopped:\n%s", stderr.String())
		}
		if !strings.Contains(stderr.String(), "interrupted") {
			t.Errorf("stderr does not say the plugin was interrupted:\n%s", stderr.String())
		}
	})

	// Last, because it removes the installed binary. pvtr checks the binary
	// before starting it, so a missing one is a setup problem (BadUsage) with a
	// reinstall hint, not an RPC failure.
	t.Run("run fails when the installed binary is gone", func(t *testing.T) {
		if err := os.Remove(filepath.Join(e.bin, "local", exe(pluginName))); err != nil {
			t.Fatal(err)
		}
		cfg := e.config(t, "json", target{name: "myTarget", vars: map[string]string{"outcome": "pass"}})
		r := e.pvtr(t, "run", "-c", cfg)
		if r.code != badUsage {
			t.Fatalf("want exit %d:\n%s", badUsage, r)
		}
		for _, want := range []string{"refusing to run mytarget", "binary is missing", "reinstall it"} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("stderr does not explain the missing binary (want %q):\n%s", want, r)
			}
		}
	})
}

// newEnv builds pvtr from this checkout into a fresh sandbox.
func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	e := &env{
		binary: filepath.Join(root, exe("pvtr")),
		home:   filepath.Join(root, "home"),
		bin:    filepath.Join(root, "home", "plugins"),
		work:   filepath.Join(root, "work"),
	}
	for _, dir := range []string{e.home, e.work} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e.environ = sandboxEnviron(t, e.home)

	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	e.repo = repo
	build := exec.Command("go", "build", "-o", e.binary, ".")
	build.Dir = repo
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building pvtr: %v\n%s", err, out)
	}
	return e
}

// sandboxEnviron returns the test's environment with HOME moved into the
// sandbox and PVTR_ and XDG_ settings removed, so neither the user's config,
// their stored pvtr data nor their plugins affect a run. Without XDG_ settings
// the config and data directories fall back to the sandbox HOME. Go's module and build caches stay where they are, so
// the generated plugin does not download every dependency again.
func sandboxEnviron(t *testing.T, home string) []string {
	t.Helper()
	keep := map[string]string{}
	for _, name := range []string{"GOMODCACHE", "GOCACHE", "GOPATH"} {
		out, err := exec.Command("go", "env", name).Output()
		if err != nil {
			t.Fatalf("go env %s: %v", name, err)
		}
		keep[name] = strings.TrimSpace(string(out))
	}
	var environ []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if _, pinned := keep[name]; pinned || name == "HOME" || name == "USERPROFILE" || strings.HasPrefix(name, "PVTR_") || strings.HasPrefix(name, "XDG_") {
			continue
		}
		environ = append(environ, kv)
	}
	for name, value := range keep {
		environ = append(environ, name+"="+value)
	}
	return append(environ, "HOME="+home, "USERPROFILE="+home)
}

// generatePlugin generates a plugin from the templates and the test catalog,
// pins its SDK to pvtr's, replaces its placeholder step and loader with the
// fixtures, and builds it.
func generatePlugin(t *testing.T, e *env, templates string) string {
	t.Helper()
	catalog, err := filepath.Abs(filepath.Join("testdata", "catalog.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(e.work, "generated")
	r := e.pvtr(t, "generate-plugin",
		"--source-path", catalog,
		"--local-templates", templates,
		"--service-name", pluginName,
		"--organization", pluginOrg,
		"--output-dir", dir,
	)
	if r.code != testPass {
		t.Fatalf("generate-plugin failed:\n%s", r)
	}

	for fixture, dest := range map[string]string{
		"steps.go":           filepath.Join("evaluation_plans", "reusable_steps", "steps.go"),
		"data_collection.go": filepath.Join("data", "data_collection.go"),
	} {
		mustExist(t, filepath.Join(dir, dest))
		copyFile(t, filepath.Join("testdata", "plugin", fixture), filepath.Join(dir, dest))
	}
	pinModules(t, e, dir)

	plugin := filepath.Join(dir, exe(pluginName))
	build := exec.Command("go", "build", "-o", plugin, ".")
	build.Dir = dir
	build.Env = e.environ
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the generated plugin: %v\n%s", err, out)
	}
	return plugin
}

// pinModules moves the generated plugin from the latest SDK, which
// generate-plugin fetches, to the versions pvtr's go.mod requires. Result
// files, exit codes and error text come from the SDK, so a new SDK release
// would otherwise change what this test sees on unrelated pvtr changes.
func pinModules(t *testing.T, e *env, dir string) {
	t.Helper()
	args := []string{"get"}
	for _, mod := range pinnedModules {
		list := exec.Command("go", "list", "-m", "-f", "{{.Version}}", mod)
		list.Dir = e.repo
		out, err := list.Output()
		if err != nil {
			t.Fatalf("reading pvtr's version of %s: %v", mod, err)
		}
		args = append(args, mod+"@"+strings.TrimSpace(string(out)))
	}
	get := exec.Command("go", args...)
	get.Dir = dir
	get.Env = e.environ
	if out, err := get.CombinedOutput(); err != nil {
		t.Fatalf("pinning the generated plugin to pvtr's modules: %v\n%s", err, out)
	}
}

// pvtr runs pvtr in the sandbox, against the sandbox plugin directory and the
// unreachable hub.
func (e *env) pvtr(t *testing.T, args ...string) result {
	t.Helper()
	return e.run(t, nil, append([]string{"--hub-url", unreachableHub}, args...)...)
}

// run runs pvtr in the sandbox with args as given, so the test decides where
// the hub URL comes from, and with extraEnv (NAME=value entries) added to the
// sandbox's environment.
func (e *env) run(t *testing.T, extraEnv []string, args ...string) result {
	t.Helper()
	cmd := exec.Command(e.binary, append([]string{"--binaries-path", e.bin}, args...)...)
	cmd.Dir = e.work
	cmd.Env = append(slices.Clone(e.environ), extraEnv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	r := result{stdout: stdout.String(), stderr: stderr.String()}
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		r.code = exitErr.ExitCode()
	case err != nil:
		t.Fatalf("running pvtr %v: %v", args, err)
	}
	return r
}

// target is one entry under targets in a run config.
type target struct {
	name          string
	plugin        string
	catalog       string
	applicability []string
	vars          map[string]string
}

// config writes a run config for the targets in a fresh directory and returns
// its path. Its results go to a results directory beside it.
func (e *env) config(t *testing.T, output string, targets ...target) string {
	t.Helper()
	dir, err := os.MkdirTemp(e.work, "run-")
	if err != nil {
		t.Fatal(err)
	}
	type policy struct {
		Catalogs      []string `json:"catalogs"`
		Applicability []string `json:"applicability"`
	}
	type entry struct {
		Plugin string            `json:"plugin"`
		Policy policy            `json:"policy"`
		Vars   map[string]string `json:"vars"`
	}
	entries := map[string]entry{}
	for _, tg := range targets {
		if tg.plugin == "" {
			tg.plugin = installedAs
		}
		if tg.catalog == "" {
			tg.catalog = catalogID
		}
		if tg.applicability == nil {
			tg.applicability = []string{"default"}
		}
		entries[tg.name] = entry{Plugin: tg.plugin, Policy: policy{Catalogs: []string{tg.catalog}, Applicability: tg.applicability}, Vars: tg.vars}
	}
	cfg := map[string]any{
		"loglevel":        "error",
		"write-directory": filepath.Join(dir, "results"),
		"output":          output,
		"targets":         entries,
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// results returns the results directory of the config at path.
func (e *env) results(path string) string {
	return filepath.Join(filepath.Dir(path), "results")
}

// results is the part of a JSON results file the test checks.
type results struct {
	ServiceName string  `json:"service-name"`
	PluginName  string  `json:"plugin-name"`
	Suites      []suite `json:"evaluation-suites"`
}

type suite struct {
	Name               string `json:"name"`
	Result             string `json:"result"`
	CatalogID          string `json:"catalog-id"`
	ControlEvaluations struct {
		Evaluations []struct {
			Name           string          `json:"name"`
			Result         string          `json:"result"`
			AssessmentLogs []assessmentLog `json:"assessment-logs"`
		} `json:"evaluations"`
	} `json:"control-evaluations"`
}

type assessmentLog struct {
	Requirement struct {
		EntryID string `json:"entry-id"`
	} `json:"requirement"`
	Result        string   `json:"result"`
	Message       string   `json:"message"`
	Steps         []string `json:"steps"`
	StepsExecuted int      `json:"steps-executed"`
}

func readResults(t *testing.T, path string) results {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("results file: %v", err)
	}
	var r results
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatalf("results file %s does not parse: %v", path, err)
	}
	return r
}

func (r results) suite(t *testing.T, catalog string) suite {
	t.Helper()
	for _, s := range r.Suites {
		if s.CatalogID == catalog {
			return s
		}
	}
	t.Fatalf("no evaluation suite for catalog %s in results", catalog)
	return suite{}
}

func (s suite) requirement(t *testing.T, id string) assessmentLog {
	t.Helper()
	for _, eval := range s.ControlEvaluations.Evaluations {
		for _, log := range eval.AssessmentLogs {
			if log.Requirement.EntryID == id {
				return log
			}
		}
	}
	t.Fatalf("no assessment log for %s in suite %s", id, s.Name)
	return assessmentLog{}
}

func lineContaining(text, s string) string {
	for line := range strings.Lines(text) {
		if strings.Contains(line, s) {
			return line
		}
	}
	return ""
}

// mustExist fails when the templates no longer generate a file the fixtures
// replace, so a template change shows up as a clear failure here.
func mustExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the templates no longer generate %s, which the test replaces with a fixture: %v", path, err)
	}
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}
