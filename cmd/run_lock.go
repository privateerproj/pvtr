package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/gofrs/flock"

	"github.com/privateerproj/privateer-sdk/command/harness"
	"github.com/privateerproj/privateer-sdk/utils"
)

const (
	// runLockFilename is the lock a run holds in each target's results
	// directory. The file stays after the run: removing it would let one run
	// lock the old file while another locks a new one.
	runLockFilename = ".run.lock"
	runLockRetry    = 50 * time.Millisecond
)

// lockRunOutputs keeps other pvtr runs out of the results directories of
// targets until release is called. Every run writes a target's log and results
// to the same two paths, so without this two runs at once mix their logs, and
// the one that ends last replaces the other's results.
//
// It waits for a run that holds one of the directories, saying so on w, until
// ctx is done; err is then ctx's error. A directory that cannot be locked, for
// example because it does not allow new files or its file system has no locks,
// is reported on w and used without one, since the run itself may still work.
func lockRunOutputs(ctx context.Context, w io.Writer, dir string, targets []string) (release func(), err error) {
	var held []*flock.Flock
	release = func() {
		for _, lock := range held {
			_ = lock.Close()
		}
	}
	dirs, problems := runOutputDirs(dir, targets)
	for _, problem := range problems {
		warnUnlockedRun(w, problem)
	}
	for _, target := range dirs {
		lock, err := lockRunOutput(ctx, w, target)
		if ctx.Err() != nil {
			if lock != nil {
				_ = lock.Close()
			}
			release()
			return func() {}, ctx.Err()
		}
		if err != nil {
			warnUnlockedRun(w, err)
			continue
		}
		held = append(held, lock)
	}
	return release, nil
}

func warnUnlockedRun(w io.Writer, err error) {
	_, _ = fmt.Fprintf(w, "Warning: %v; another pvtr run writing there at the same time would overwrite these results\n", err)
}

// runOutputDirs creates the targets' results directories, as the run would, and
// returns each one once, sorted by its real path. Two targets can share a
// directory through a symlink, and locking it twice would make the run wait for
// itself. The order is the same in every run, so two runs that share several
// directories cannot each hold one the other is waiting for.
func runOutputDirs(dir string, targets []string) (dirs []string, problems []error) {
	for _, target := range targets {
		path := filepath.Join(dir, target)
		if err := os.MkdirAll(path, utils.DirPermissions); err != nil {
			problems = append(problems, fmt.Errorf("cannot create %s to lock it: %w", path, err))
			continue
		}
		real, err := filepath.EvalSymlinks(path)
		if err == nil {
			real, err = filepath.Abs(real)
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("cannot resolve %s to lock it: %w", path, err))
			continue
		}
		dirs = append(dirs, real)
	}
	slices.Sort(dirs)
	return slices.Compact(dirs), problems
}

// lockRunOutput locks one results directory, waiting for a run that holds it.
func lockRunOutput(ctx context.Context, w io.Writer, dir string) (*flock.Flock, error) {
	path := filepath.Join(dir, runLockFilename)
	// Opening a named pipe would wait for another process to open it too.
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("cannot lock %s: %s is not a regular file", dir, runLockFilename)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("cannot lock %s: %w", dir, err)
	}
	lock := flock.New(path, flock.SetPermissions(0o644))
	locked, err := lock.TryLock()
	if err == nil && !locked {
		_, _ = fmt.Fprintf(w, "Waiting for another pvtr run that is writing to %s\n", dir)
		_, err = lock.TryLockContext(ctx, runLockRetry)
	}
	if err != nil {
		_ = lock.Close()
		return nil, fmt.Errorf("cannot lock %s: %w", dir, err)
	}
	return lock, nil
}

// runOutputs holds the results directories of one run.
type runOutputs struct {
	release func()
}

// guard wraps getPlugins, which the SDK calls once autoinstall is done and just
// before it starts the plugins, so that the outputs are locked from there. A
// run that stops earlier, or that the SDK is about to refuse because a plugin
// is missing or failed its check, waits for nobody and creates no directory.
//
// It returns no plugins, so that nothing runs, if ctx ends during the wait.
func (o *runOutputs) guard(ctx context.Context, w io.Writer, getPlugins func() []*harness.PluginPkg) func() []*harness.PluginPkg {
	return func() []*harness.PluginPkg {
		plugins := getPlugins()
		targets := selectedRunOutputTargets()
		if !runWritesEnabled() || !runWillStart(plugins, targets) {
			return plugins
		}
		release, err := lockRunOutputs(ctx, w, writeDirectory(), targets)
		if err != nil {
			_, _ = fmt.Fprintln(w, "Interrupted while waiting; no plugin was started")
			return nil
		}
		o.release = release
		return plugins
	}
}

// close releases the outputs, if the run got as far as locking them.
func (o *runOutputs) close() {
	if o.release != nil {
		o.release()
	}
}

// runWillStart reports whether every plugin the targets need can be started,
// which the SDK requires before it starts any.
func runWillStart(plugins []*harness.PluginPkg, targets []string) bool {
	for _, plugin := range plugins {
		if plugin.Requested && slices.Contains(targets, plugin.ServiceTarget) && (!plugin.Installed || plugin.Error != nil) {
			return false
		}
	}
	return len(plugins) > 0
}
