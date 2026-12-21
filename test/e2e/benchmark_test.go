package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const benchmarkCatalog = "benchmark-catalog"

// TestBenchmarkPlugin exercises the pvtr subprocess, the SDK's plugin RPC,
// and the SDK's timing instrumentation with one deterministic local fixture.
func TestBenchmarkPlugin(t *testing.T) {
	e := newEnv(t)
	// A bare relative name with a space exercises path resolution and argument
	// passing without adding the work directory to PATH or installing a plugin.
	plugin := exe("benchmark plugin")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", filepath.Join(e.work, plugin), "./test/e2e/testdata/benchmark-plugin")
	build.Dir = e.repo
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building benchmark fixture: %v\n%s", err, out)
	}

	t.Run("full JSON report", func(t *testing.T) {
		passing := benchmarkTarget(t, "passing", "pass")
		unused := benchmarkTarget(t, "unused", "broken")
		cfg := e.config(t, "json", passing, unused)
		out := filepath.Join(t.TempDir(), "benchmark output")
		r := e.pvtr(t, "benchmark", plugin, "-c", cfg, "--target", passing.name, "-w", out, "--json")
		if r.code != testPass {
			t.Fatalf("benchmark failed:\n%s", r)
		}
		dir := filepath.Join(out, passing.name)
		report := checkBenchmarkJSON(t, r, dir, passing.name)
		checkBenchmarkSteps(t, report, "Passed")
		checkBenchmarkEvents(t, passing, "global:passing", "catalog:pass", "observe", "evaluate")
		checkBenchmarkAbsent(t, unused.vars["events"])
		checkBenchmarkAbsent(t, filepath.Join(out, unused.name))
		checkBenchmarkAbsent(t, e.results(cfg))
		log := readResults(t, filepath.Join(dir, passing.name+".json"))
		got := log.suite(t, benchmarkCatalog).requirement(t, "BENCH.1")
		if got.Result != "Passed" || got.StepsExecuted != 2 {
			t.Errorf("assessment result = %q across %d executed steps, want Passed across 2", got.Result, got.StepsExecuted)
		}
		checkBenchmarkAbsent(t, filepath.Join(e.bin, "plugins.json"))
	})

	t.Run("failed assessment still yields a successful benchmark", func(t *testing.T) {
		failing := benchmarkTarget(t, "failing", "fail")
		cfg := e.config(t, "json", failing)
		out := t.TempDir()
		r := e.pvtr(t, "benchmark", plugin, "-c", cfg, "-s", failing.name, "-w", out)
		if r.code != testPass {
			t.Fatalf("benchmark with a failed assessment should succeed:\n%s", r)
		}
		for _, want := range []string{
			"Benchmark: benchmark-fixture (1.0.0) service=failing",
			"exit code 1",
			"results in " + out,
			"API calls reported by payload: 5",
			"SEGMENT",
			"payload retrieval (orchestrator)",
			"payload retrieval (suite:benchmark-catalog)",
			"BENCH.1 step[1]",
		} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("stdout missing %q:\n%s", want, r)
			}
		}
		dir := filepath.Join(out, failing.name)
		report := readBenchmarkReport(t, filepath.Join(dir, "benchmark.json"))
		checkBenchmarkSteps(t, report, "Failed")
		log := readResults(t, filepath.Join(dir, failing.name+".json"))
		if got := log.suite(t, benchmarkCatalog).requirement(t, "BENCH.1").Result; got != "Failed" {
			t.Errorf("assessment result = %q, want Failed", got)
		}
		checkBenchmarkEvents(t, failing, "global:failing", "catalog:fail", "observe", "evaluate")
	})

	t.Run("payload only runs loaders and skips assessment", func(t *testing.T) {
		selected := benchmarkTarget(t, "payload", "fail")
		other := benchmarkTarget(t, "other", "broken")
		cfg := e.config(t, "json", selected, other)
		out := t.TempDir()
		r := e.pvtr(t, "benchmark", plugin, "-c", cfg, "--service", other.name,
			"--target", selected.name, "-w", out, "--payload-only", "--json")
		if r.code != testPass {
			t.Fatalf("payload-only benchmark failed:\n%s", r)
		}
		dir := filepath.Join(out, selected.name)
		report := checkBenchmarkJSON(t, r, dir, selected.name)
		if len(report.Suites) != 0 {
			t.Errorf("payload-only benchmark reported evaluated suites: %+v", report.Suites)
		}
		checkBenchmarkEvents(t, selected, "global:payload", "catalog:fail")
		checkBenchmarkAbsent(t, other.vars["events"])
		checkBenchmarkAbsent(t, filepath.Join(dir, selected.name+".json"))
	})

	t.Run("write disabled still produces timings for the full run", func(t *testing.T) {
		selected := benchmarkTarget(t, "no-results", "pass")
		cfg := e.config(t, "json", selected)
		out := t.TempDir()
		r := e.run(t, []string{"PVTR_WRITE=false"},
			"--hub-url", unreachableHub, "benchmark", plugin, "-c", cfg, "--target", selected.name, "-w", out, "--json")
		if r.code != testPass {
			t.Fatalf("benchmark with write disabled failed:\n%s", r)
		}
		dir := filepath.Join(out, selected.name)
		checkBenchmarkSteps(t, checkBenchmarkJSON(t, r, dir, selected.name), "Passed")
		checkBenchmarkEvents(t, selected, "global:no-results", "catalog:pass", "observe", "evaluate")
		checkBenchmarkAbsent(t, filepath.Join(dir, selected.name+".json"))
		checkBenchmarkAbsent(t, filepath.Join(dir, selected.name+".log"))
	})

	t.Run("a broken rerun cannot reuse the last report", func(t *testing.T) {
		passing := benchmarkTarget(t, "rerun", "pass")
		broken := benchmarkTarget(t, "rerun", "broken")
		passingCfg, brokenCfg := e.config(t, "json", passing), e.config(t, "json", broken)
		out := t.TempDir()
		dir := filepath.Join(out, passing.name)
		reportPath := filepath.Join(dir, "benchmark.json")
		resultPath := filepath.Join(dir, passing.name+".json")
		benchmark := func(cfg string) result {
			return e.pvtr(t, "benchmark", plugin, "-c", cfg, "--target", passing.name, "-w", out, "--json")
		}
		if r := benchmark(passingCfg); r.code != testPass {
			t.Fatalf("initial benchmark failed:\n%s", r)
		}
		checkBenchmarkSteps(t, readBenchmarkReport(t, reportPath), "Passed")
		before, err := os.ReadFile(resultPath)
		if err != nil {
			t.Fatal(err)
		}
		r := benchmark(brokenCfg)
		if r.code == testPass || strings.TrimSpace(r.stdout) != "" ||
			!strings.Contains(r.stderr, "plugin run failed before producing a benchmark report") ||
			!strings.Contains(r.stderr, "fixture could not load the catalog payload") {
			t.Fatalf("benchmark should report the loader failure with no JSON on stdout:\n%s", r)
		}
		checkBenchmarkEvents(t, broken, "global:rerun", "catalog:broken")
		checkBenchmarkAbsent(t, reportPath)
		after, err := os.ReadFile(resultPath)
		if err != nil || !bytes.Equal(before, after) {
			t.Errorf("failed benchmark changed the previous assessment result: %v", err)
		}
		r = benchmark(passingCfg)
		if r.code != testPass {
			t.Fatalf("benchmark after the failure did not recover:\n%s", r)
		}
		checkBenchmarkSteps(t, checkBenchmarkJSON(t, r, dir, passing.name), "Passed")
	})

	t.Run("a blocked report path stops the plugin before loading", func(t *testing.T) {
		selected := benchmarkTarget(t, "blocked", "pass")
		cfg := e.config(t, "json", selected)
		out := t.TempDir()
		dir := filepath.Join(out, selected.name)
		blocked := filepath.Join(dir, "benchmark.json")
		if err := os.MkdirAll(blocked, 0o755); err != nil {
			t.Fatal(err)
		}
		// A nonempty directory cannot be cleared as a stale report.
		marker := filepath.Join(blocked, "keep")
		if err := os.WriteFile(marker, []byte("previous data"), 0o600); err != nil {
			t.Fatal(err)
		}
		r := e.pvtr(t, "benchmark", plugin, "-c", cfg, "--target", selected.name, "-w", out, "--json")
		if r.code == testPass || strings.TrimSpace(r.stdout) != "" ||
			!strings.Contains(r.stderr, "clearing previous benchmark report") || !strings.Contains(r.stderr, blocked) {
			t.Fatalf("benchmark should name the blocked report path:\n%s", r)
		}
		checkBenchmarkAbsent(t, selected.vars["events"])
		checkBenchmarkAbsent(t, filepath.Join(dir, selected.name+".json"))
		if got, err := os.ReadFile(marker); err != nil || string(got) != "previous data" {
			t.Errorf("blocked path's contents changed: %q (%v)", got, err)
		}
	})

	t.Run("default output is isolated to a temporary directory", func(t *testing.T) {
		selected := benchmarkTarget(t, "temporary", "pass")
		cfg := e.config(t, "json", selected)
		// go-plugin also puts its socket under TMPDIR on Unix. Keep the name
		// short enough for sockaddr_un on macOS, where t.TempDir includes
		// the (long) subtest name.
		tmp, err := os.MkdirTemp("", "pvtr-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.RemoveAll(tmp); err != nil {
				t.Error(err)
			}
		})
		r := e.run(t, []string{"TMPDIR=" + tmp, "TMP=" + tmp, "TEMP=" + tmp},
			"--hub-url", unreachableHub, "benchmark", plugin, "-c", cfg, "--target", selected.name, "--json")
		if r.code != testPass {
			t.Fatalf("benchmark without -w failed:\n%s", r)
		}
		entries, err := os.ReadDir(tmp)
		if err != nil || len(entries) != 1 || !entries[0].IsDir() || !strings.HasPrefix(entries[0].Name(), "pvtr-benchmark-") {
			t.Fatalf("expected one benchmark directory in temporary output, got %v (%v)", entries, err)
		}
		dir := filepath.Join(tmp, entries[0].Name(), selected.name)
		checkBenchmarkSteps(t, checkBenchmarkJSON(t, r, dir, selected.name), "Passed")
		checkBenchmarkAbsent(t, e.results(cfg))
	})
}

func benchmarkTarget(t *testing.T, name, outcome string) target {
	t.Helper()
	return target{name: name, catalog: benchmarkCatalog, vars: map[string]string{
		"events":  filepath.Join(t.TempDir(), "events.log"),
		"outcome": outcome,
	}}
}

// Decode the wire format independently of the SDK so a change to its JSON
// tags cannot also change the consumer in this test.
type benchmarkReport struct {
	Schema        string `json:"schema"`
	PluginName    string `json:"plugin-name"`
	PluginVersion string `json:"plugin-version"`
	ServiceName   string `json:"service-name"`
	Total         int64  `json:"total-duration-ns"`
	Wall          int64  `json:"wall-clock-ns"`
	Calls         *int   `json:"api-calls"`
	Loaders       []struct {
		Scope    string `json:"scope"`
		Function string `json:"func"`
		Duration int64  `json:"duration-ns"`
	} `json:"loaders"`
	Suites []struct {
		Catalog  string `json:"catalog-id"`
		Duration int64  `json:"duration-ns"`
		Steps    []struct {
			Control     string `json:"control-id"`
			Requirement string `json:"requirement-id"`
			Index       *int   `json:"step-index"`
			Function    string `json:"step"`
			Result      string `json:"result"`
			Duration    int64  `json:"duration-ns"`
		} `json:"steps"`
	} `json:"suites"`
}

func readBenchmarkReport(t *testing.T, path string) benchmarkReport {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading benchmark report: %v", err)
	}
	var report benchmarkReport
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatalf("decoding %s: %v\n%s", path, err, data)
	}
	return report
}

func checkBenchmarkJSON(t *testing.T, r result, dir, name string) benchmarkReport {
	t.Helper()
	var report benchmarkReport
	if err := json.Unmarshal([]byte(r.stdout), &report); err != nil {
		t.Fatalf("stdout should contain one JSON report: %v\n%s", err, r)
	}
	if report.Schema != "privateer-benchmark/v1" || report.PluginName != "benchmark-fixture" ||
		report.PluginVersion != "1.0.0" || report.ServiceName != name {
		t.Errorf("unexpected report identity: schema=%q plugin=%q version=%q service=%q",
			report.Schema, report.PluginName, report.PluginVersion, report.ServiceName)
	}
	// Compare ranges and nesting, never exact timings or a minimum runtime for
	// a fast step. Coarse clock resolution can legitimately yield a zero step.
	if report.Total <= 0 || report.Wall < report.Total {
		t.Errorf("wall time = %d ns and plugin time = %d ns, want wall >= plugin > 0", report.Wall, report.Total)
	}
	if report.Calls == nil || *report.Calls != 5 {
		t.Errorf("want API call total 5 from both payloads:\n%s", r.stdout)
	}
	wantLoaders := []struct{ scope, function string }{
		{"orchestrator", ".loadGlobal"},
		{"suite:" + benchmarkCatalog, ".loadCatalog"},
	}
	if len(report.Loaders) != len(wantLoaders) {
		t.Fatalf("loader timings = %+v, want orchestrator and selected suite", report.Loaders)
	}
	var loaderTime int64
	for i, want := range wantLoaders {
		got := report.Loaders[i]
		if got.Scope != want.scope || !strings.HasSuffix(got.Function, want.function) || got.Duration < 0 {
			t.Errorf("loader %d = %+v, want scope %q and function ending %q", i, got, want.scope, want.function)
		}
		loaderTime += got.Duration
	}
	if loaderTime > report.Total {
		t.Errorf("loader time = %d ns exceeds plugin time %d ns", loaderTime, report.Total)
	}
	disk := readBenchmarkReport(t, filepath.Join(dir, "benchmark.json"))
	// The harness adds wall time to its stdout copy after receiving the RPC reply.
	withoutWall := report
	withoutWall.Wall = 0
	if !reflect.DeepEqual(disk, withoutWall) {
		t.Errorf("on-disk report differs from stdout without wall time:\ndisk: %+v\nstdout: %s", disk, r.stdout)
	}
	return report
}

func checkBenchmarkSteps(t *testing.T, report benchmarkReport, lastResult string) {
	t.Helper()
	if len(report.Suites) != 1 || report.Suites[0].Catalog != benchmarkCatalog {
		t.Fatalf("benchmark suites = %+v, want only %s", report.Suites, benchmarkCatalog)
	}
	suite := report.Suites[0]
	wantSteps := []struct{ function, result string }{{".observe", "Passed"}, {".evaluate", lastResult}}
	if len(suite.Steps) != len(wantSteps) {
		t.Fatalf("benchmark steps = %+v, want only the two applicable steps", suite.Steps)
	}
	var stepTime int64
	for i, want := range wantSteps {
		got := suite.Steps[i]
		if got.Control != "BENCH" || got.Requirement != "BENCH.1" || got.Index == nil || *got.Index != i ||
			!strings.HasSuffix(got.Function, want.function) || got.Result != want.result || got.Duration < 0 {
			index := "missing"
			if got.Index != nil {
				index = fmt.Sprint(*got.Index)
			}
			t.Errorf("step %d = %+v (index %s), want BENCH.1 %s %s", i, got, index, want.function, want.result)
		}
		stepTime += got.Duration
	}
	if stepTime > suite.Duration || suite.Duration > report.Total {
		t.Errorf("want steps <= suite <= plugin duration, got %d, %d, %d ns", stepTime, suite.Duration, report.Total)
	}
}

func checkBenchmarkEvents(t *testing.T, target target, events ...string) {
	t.Helper()
	got, err := os.ReadFile(target.vars["events"])
	want := strings.Join(events, "\n") + "\n"
	if err != nil || string(got) != want {
		t.Errorf("plugin events = %q (%v), want %q", got, err, want)
	}
}

func checkBenchmarkAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("want %s absent, stat returned %v", path, err)
	}
}
