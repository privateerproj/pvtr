package e2e

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const aborted = 2

// overlapTimeout bounds every wait in this file.
const overlapTimeout = 30 * time.Second

// startedRun is a pvtr run going on in the background.
type startedRun struct {
	cmd    *exec.Cmd
	stderr string // path of the file it writes stderr to
}

// startRun starts pvtr run with the config and returns without waiting for it.
func (e *env) startRun(t *testing.T, cfg string) *startedRun {
	t.Helper()
	// A file, not a buffer: Wait would otherwise also wait for a plugin that
	// outlives a killed pvtr and still holds the pipe.
	f, err := os.CreateTemp(t.TempDir(), "stderr-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	cmd := exec.Command(e.binary, "--binaries-path", e.bin, "--hub-url", unreachableHub, "run", "-c", cfg)
	cmd.Dir, cmd.Env, cmd.Stderr = e.work, slices.Clone(e.environ), f
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return &startedRun{cmd: cmd, stderr: f.Name()}
}

// wait waits for the run to end and returns its exit code.
func (r *startedRun) wait(t *testing.T) int {
	t.Helper()
	timer := time.AfterFunc(overlapTimeout, func() { _ = r.cmd.Process.Kill() })
	defer timer.Stop()
	err := r.cmd.Wait()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	return r.cmd.ProcessState.ExitCode()
}

func (r *startedRun) output(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(r.stderr)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(overlapTimeout); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s never happened", what)
		}
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Overlapping runs of one target must not mix: each file comes from one run,
// and what is left on disk belongs to the run that started last.
func TestRunOverlap(t *testing.T) {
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
	// newRun returns a config for target name writing to dir, and the file its
	// plugin creates once it has started.
	newRun := func(t *testing.T, dir, name string, vars map[string]string) (cfg, started string) {
		t.Helper()
		started = filepath.Join(t.TempDir(), "started")
		all := map[string]string{"marker": started}
		for k, v := range vars {
			all[k] = v
		}
		cfg = e.config(t, "json", target{name: name, plugin: "local/" + filepath.Base(plugin), catalog: "output-catalog", vars: all})
		data, err := os.ReadFile(cfg)
		if err != nil {
			t.Fatal(err)
		}
		// The config's own results directory is a fresh one; share dir instead.
		shared := strings.Replace(string(data), filepath.ToSlash(e.results(cfg)), filepath.ToSlash(dir), 1)
		if runtime.GOOS == "windows" {
			shared = strings.Replace(string(data), strings.ReplaceAll(e.results(cfg), `\`, `\\`), filepath.ToSlash(dir), 1)
		}
		if shared == string(data) {
			t.Fatalf("config does not name its results directory:\n%s", data)
		}
		if err := os.WriteFile(cfg, []byte(shared), 0o600); err != nil {
			t.Fatal(err)
		}
		return cfg, started
	}
	// holdingRun starts a passing run that goes on until finish is called.
	holdingRun := func(t *testing.T, dir string) (run *startedRun, finish func()) {
		t.Helper()
		release := filepath.Join(t.TempDir(), "release")
		cfg, started := newRun(t, dir, "svc", map[string]string{"hold_until": release})
		run = e.startRun(t, cfg)
		finish = func() { _ = os.WriteFile(release, nil, 0o600) }
		t.Cleanup(finish)
		eventually(t, "the first run starting its plugin", func() bool { return fileExists(started) })
		return run, finish
	}
	waiting := func(t *testing.T, run *startedRun) func() bool {
		return func() bool { return strings.Contains(run.output(t), "Waiting for another pvtr run") }
	}

	t.Run("a failed run is not replaced by an older pass", func(t *testing.T) {
		dir := t.TempDir()
		first, finish := holdingRun(t, dir)
		cfg, started := newRun(t, dir, "svc", map[string]string{"fail_with": "the later check failed"})
		second := e.startRun(t, cfg)
		eventually(t, "the second run waiting", waiting(t, second))
		if fileExists(started) {
			t.Error("the second run started its plugin while the first was still going")
		}

		finish()
		if code := first.wait(t); code != testPass {
			t.Errorf("first run exit = %d, want %d:\n%s", code, testPass, first.output(t))
		}
		if code := second.wait(t); code != testFail {
			t.Errorf("second run exit = %d, want %d:\n%s", code, testFail, second.output(t))
		}
		s := readResults(t, filepath.Join(dir, "svc", "svc.json")).suite(t, "output-catalog")
		if s.Result != "Failed" {
			t.Errorf("results say %q, want Failed from the run started last", s.Result)
		}
		log, err := os.ReadFile(filepath.Join(dir, "svc", "svc.log"))
		if err != nil || !strings.Contains(string(log), "the later check failed") {
			t.Errorf("the log lost the failure (%v):\n%s", err, log)
		}
	})

	t.Run("another target does not wait", func(t *testing.T) {
		dir := t.TempDir()
		first, finish := holdingRun(t, dir)
		cfg, _ := newRun(t, dir, "other", nil)
		other := e.startRun(t, cfg)
		if code := other.wait(t); code != testPass {
			t.Errorf("other target exit = %d, want %d:\n%s", code, testPass, other.output(t))
		}
		if waiting(t, other)() {
			t.Error("a run of another target waited")
		}
		finish()
		if code := first.wait(t); code != testPass {
			t.Errorf("first run exit = %d, want %d", code, testPass)
		}
	})

	t.Run("a killed run does not block the next one", func(t *testing.T) {
		dir := t.TempDir()
		first, finish := holdingRun(t, dir)
		if err := first.cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		first.wait(t)
		finish()
		cfg, _ := newRun(t, dir, "svc", nil)
		if next := e.startRun(t, cfg); next.wait(t) != testPass {
			t.Errorf("the next run failed:\n%s", next.output(t))
		}
	})

	t.Run("an interrupt ends the wait", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows cannot send an interrupt to another process")
		}
		dir := t.TempDir()
		first, finish := holdingRun(t, dir)
		cfg, started := newRun(t, dir, "svc", map[string]string{"fail_with": "never runs"})
		second := e.startRun(t, cfg)
		eventually(t, "the second run waiting", waiting(t, second))
		if err := second.cmd.Process.Signal(os.Interrupt); err != nil {
			t.Fatal(err)
		}
		if code := second.wait(t); code != aborted {
			t.Errorf("interrupted run exit = %d, want %d:\n%s", code, aborted, second.output(t))
		}
		if fileExists(started) {
			t.Error("the interrupted run started its plugin")
		}
		finish()
		if code := first.wait(t); code != testPass {
			t.Errorf("first run exit = %d, want %d", code, testPass)
		}
		if s := readResults(t, filepath.Join(dir, "svc", "svc.json")).suite(t, "output-catalog"); s.Result != "Passed" {
			t.Errorf("results say %q, want Passed from the first run", s.Result)
		}
	})
}
