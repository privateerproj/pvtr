package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/privateerproj/privateer-sdk/command/harness"
	"github.com/spf13/viper"
)

// lockBuffer is a bytes.Buffer that a waiting lock and the test can share.
type lockBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *lockBuffer) waitFor(t *testing.T, text string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(b.String(), text); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("output never said %q: %q", text, b.String())
		}
	}
}

// mustLock locks the targets' outputs, failing if it has to wait long.
func mustLock(t *testing.T, w *lockBuffer, dir string, targets ...string) func() {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	release, err := lockRunOutputs(ctx, w, dir, targets)
	if err != nil {
		t.Fatalf("locking %v: %v", targets, err)
	}
	return release
}

func TestLockRunOutputs_SecondRunWaits(t *testing.T) {
	dir := t.TempDir()
	var quiet, waiting lockBuffer
	releaseFirst := mustLock(t, &quiet, dir, "svc")
	defer mustLock(t, &quiet, dir, "other")() // another target does not wait
	defer mustLock(t, &quiet, t.TempDir(), "svc")()
	if got := quiet.String(); got != "" {
		t.Errorf("unrelated runs printed %q", got)
	}

	locked := make(chan func(), 1)
	go func() {
		release, err := lockRunOutputs(context.Background(), &waiting, dir, []string{"svc"})
		if err != nil {
			t.Errorf("second run: %v", err)
		}
		locked <- release
	}()
	waiting.waitFor(t, "Waiting for another pvtr run")
	select {
	case <-locked:
		t.Fatal("the second run got the results directory while the first held it")
	case <-time.After(4 * runLockRetry):
	}
	releaseFirst()
	select {
	case release := <-locked:
		release()
	case <-time.After(10 * time.Second):
		t.Fatal("the second run never got the results directory")
	}
	if n := strings.Count(waiting.String(), "\n"); n != 1 {
		t.Errorf("want one waiting line, got %d: %q", n, waiting.String())
	}
}

// A run interrupted while it waits gives back what it already holds.
func TestLockRunOutputs_CancelledWhileWaiting(t *testing.T) {
	dir := t.TempDir()
	var out lockBuffer
	defer mustLock(t, &out, dir, "b")()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		release, err := lockRunOutputs(ctx, &out, dir, []string{"a", "b"})
		release()
		done <- err
	}()
	out.waitFor(t, "Waiting for another pvtr run")
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want the cancellation", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the cancelled run is still waiting")
	}
	mustLock(t, &out, dir, "a")()
}

// Two runs listing the same targets in opposite orders both finish.
func TestLockRunOutputs_OppositeOrders(t *testing.T) {
	dir := t.TempDir()
	var out lockBuffer
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, targets := range [][]string{{"a", "b"}, {"b", "a"}} {
		wg.Go(func() {
			for range 20 {
				release, err := lockRunOutputs(ctx, &out, dir, targets)
				release()
				if err != nil {
					t.Errorf("locking %v: %v", targets, err)
					return
				}
			}
		})
	}
	wg.Wait()
}

// Targets that share a directory through a symlink are locked once, so a run
// does not wait for itself, and the alias still keeps another run out.
func TestLockRunOutputs_SharedDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dir, "alias")); err != nil {
		t.Skipf("creating symlink: %v", err)
	}
	var out lockBuffer
	release := mustLock(t, &out, dir, "alias", "real")
	defer release()
	if got := out.String(); got != "" {
		t.Errorf("the run waited for itself: %q", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*runLockRetry)
	defer cancel()
	if _, err := lockRunOutputs(ctx, &out, dir, []string{"alias"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want another run to wait for the shared directory", err)
	}
}

// A directory that cannot be locked is reported and does not stop the run.
func TestLockRunOutputs_CannotLock(t *testing.T) {
	for name, setUp := range map[string]func(t *testing.T, target string){
		"lock file is a directory": func(t *testing.T, target string) {
			if err := os.MkdirAll(filepath.Join(target, runLockFilename), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"directory allows no new files": func(t *testing.T, target string) {
			if runtime.GOOS == "windows" || os.Geteuid() == 0 {
				t.Skip("directory permissions do not stop this user")
			}
			if err := os.Mkdir(target, 0o555); err != nil {
				t.Fatal(err)
			}
		},
		"target is a file": func(t *testing.T, target string) {
			if err := os.WriteFile(target, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			setUp(t, filepath.Join(dir, "svc"))
			var out lockBuffer
			mustLock(t, &out, dir, "svc", "other")()
			if got := out.String(); strings.Count(got, "Warning: ") != 1 || !strings.Contains(got, "svc") {
				t.Errorf("want one warning naming the target, got %q", got)
			}
			if _, err := os.Stat(filepath.Join(dir, "other", runLockFilename)); err != nil {
				t.Errorf("the other target was not locked: %v", err)
			}
		})
	}
}

func TestRunOutputs_Guard(t *testing.T) {
	ready := func() []*harness.PluginPkg {
		return []*harness.PluginPkg{{ServiceTarget: "svc", Requested: true, Installed: true}}
	}
	setUp := func(t *testing.T, write bool) (dir string) {
		viper.Reset()
		t.Cleanup(viper.Reset)
		dir = filepath.Join(t.TempDir(), "results")
		viper.Set("write-directory", dir)
		viper.Set("write", write)
		viper.Set("targets", map[string]any{"svc": map[string]any{"plugin": "a/b"}})
		return dir
	}

	t.Run("holds the outputs until the run ends", func(t *testing.T) {
		dir := setUp(t, true)
		var out lockBuffer
		var outputs runOutputs
		if got := outputs.guard(context.Background(), &out, ready)(); len(got) != 1 {
			t.Fatalf("got %d plugins, want the one requested", len(got))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*runLockRetry)
		defer cancel()
		if _, err := lockRunOutputs(ctx, &out, dir, []string{"svc"}); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want the outputs held during the run", err)
		}
		outputs.close()
		mustLock(t, &out, dir, "svc")()
	})

	t.Run("starts nothing once interrupted", func(t *testing.T) {
		setUp(t, true)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var out lockBuffer
		var outputs runOutputs
		defer outputs.close()
		if got := outputs.guard(ctx, &out, ready)(); len(got) != 0 {
			t.Errorf("got %d plugins to run after an interrupt", len(got))
		}
		if !strings.Contains(out.String(), "Interrupted while waiting") {
			t.Errorf("output does not say why nothing ran: %q", out.String())
		}
	})

	for name, tc := range map[string]struct {
		write   bool
		plugins []*harness.PluginPkg
	}{
		"writes are off":       {write: false, plugins: ready()},
		"nothing is requested": {write: true},
		"a plugin is missing":  {write: true, plugins: []*harness.PluginPkg{{ServiceTarget: "svc", Requested: true}}},
		"a plugin was refused": {write: true, plugins: []*harness.PluginPkg{{ServiceTarget: "svc", Requested: true, Installed: true, Error: errors.New("modified")}}},
	} {
		t.Run("creates nothing when "+name, func(t *testing.T) {
			dir := setUp(t, tc.write)
			var out lockBuffer
			var outputs runOutputs
			defer outputs.close()
			got := outputs.guard(context.Background(), &out, func() []*harness.PluginPkg { return tc.plugins })()
			if len(got) != len(tc.plugins) {
				t.Errorf("got %d plugins, want the SDK to see all %d", len(got), len(tc.plugins))
			}
			if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the results directory was created: %v", err)
			}
		})
	}
}
