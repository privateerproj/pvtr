package e2e

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestRunPluginVerification exercises pvtr config validate and pvtr run's
// plugin-verification gates against a real compiled SDK plugin binary. The
// fixture writes a marker file only if its loader actually starts, proving
// refused plugins are never executed.
func TestRunPluginVerification(t *testing.T) {
	e := newEnv(t)
	buildDir := t.TempDir()
	built := filepath.Join(buildDir, exe("verify-fixture"))
	build := exec.Command("go", "build", "-o", built, "./test/e2e/testdata/output-plugin")
	build.Dir = e.repo
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building verify fixture: %v\n%s", err, out)
	}

	installCopy := func(t *testing.T, env *env, name string) (pluginName, installedPath string) {
		t.Helper()
		data, err := os.ReadFile(built)
		if err != nil {
			t.Fatalf("reading verify fixture: %v", err)
		}
		src := filepath.Join(t.TempDir(), exe(name))
		if err := os.WriteFile(src, data, 0o755); err != nil {
			t.Fatalf("writing fixture copy %s: %v", name, err)
		}
		if r := env.pvtr(t, "install", "--local", src); r.code != testPass {
			t.Fatalf("install --local %s failed:\n%s", name, r)
		}
		return "local/" + filepath.Base(src), filepath.Join(env.bin, "local", filepath.Base(src))
	}
	// The installer runs the installed binary to read its catalog manifest.
	// Replace its inode instead of opening it for writing: Linux returns
	// ETXTBSY if the binary is still executing when this test tampers with it.
	tamperInstalled := func(t *testing.T, path string, data []byte) {
		t.Helper()
		f, err := os.CreateTemp(filepath.Dir(path), ".tampered-*")
		if err != nil {
			t.Fatalf("creating tampered binary: %v", err)
		}
		t.Cleanup(func() { _ = os.Remove(f.Name()) })
		if _, err := f.Write(data); err != nil {
			t.Fatalf("writing tampered binary: %v", err)
		}
		if err := f.Chmod(0o755); err != nil {
			t.Fatalf("chmod tampered binary: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("closing tampered binary: %v", err)
		}
		if runtime.GOOS == "windows" {
			if err := os.Remove(path); err != nil {
				t.Fatalf("removing installed binary: %v", err)
			}
		}
		if err := os.Rename(f.Name(), path); err != nil {
			t.Fatalf("replacing installed binary: %v", err)
		}
	}

	newTarget := func(t *testing.T, name, plugin string) (target, string) {
		t.Helper()
		marker := filepath.Join(t.TempDir(), "loaded")
		return target{
			name: name, plugin: plugin, catalog: "output-catalog",
			vars: map[string]string{"marker": marker},
		}, marker
	}

	assertMarkerAbsent := func(t *testing.T, marker string) {
		t.Helper()
		if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("refused plugin started unexpectedly (marker %s): %v", marker, err)
		}
	}

	assertMarkerEquals := func(t *testing.T, marker, want string) {
		t.Helper()
		got, err := os.ReadFile(marker)
		if err != nil || string(got) != want {
			t.Errorf("loader marker = %q (%v), want %q", got, err, want)
		}
	}

	t.Run("intact local plugin validates and runs", func(t *testing.T) {
		env := newEnv(t)
		plugin, _ := installCopy(t, env, "intact")
		scanner, marker := newTarget(t, "scanner", plugin)
		cfg := env.config(t, "json", scanner)

		if r := env.pvtr(t, "config", "validate", "-c", cfg); r.code != testPass {
			t.Fatalf("intact plugin should validate:\n%s", r)
		}
		if r := env.pvtr(t, "run", "-c", cfg); r.code != testPass {
			t.Fatalf("intact plugin should run:\n%s", r)
		}
		assertMarkerEquals(t, marker, "scanner")
	})

	t.Run("tampered binary is refused before execution", func(t *testing.T) {
		env := newEnv(t)
		plugin, installed := installCopy(t, env, "tampered")
		data, err := os.ReadFile(installed)
		if err != nil {
			t.Fatalf("reading installed binary: %v", err)
		}
		tamperInstalled(t, installed, append(data, '\n'))

		scanner, marker := newTarget(t, "scanner", plugin)
		cfg := env.config(t, "json", scanner)

		if r := env.pvtr(t, "config", "validate", "-c", cfg); r.code != testFail || !strings.Contains(r.stdout, "does not match the digest recorded at install") {
			t.Errorf("validate should report digest mismatch:\n%s", r)
		}
		if r := env.pvtr(t, "run", "-c", cfg); r.code != badUsage || !strings.Contains(r.stderr, "refusing to run") || !strings.Contains(r.stderr, "does not match the digest recorded at install") {
			t.Errorf("run should refuse tampered binary with exit %d:\n%s", badUsage, r)
		}
		assertMarkerAbsent(t, marker)
	})

	t.Run("unsigned local plugin is refused under require-signed-plugins", func(t *testing.T) {
		env := newEnv(t)
		plugin, _ := installCopy(t, env, "unsigned")
		scanner, marker := newTarget(t, "scanner", plugin)
		cfg := env.config(t, "json", scanner)
		signedEnv := []string{"PVTR_REQUIRE_SIGNED_PLUGINS=true"}

		if r := env.run(t, signedEnv, "--hub-url", unreachableHub, "config", "validate", "-c", cfg); r.code != testFail || !strings.Contains(r.stdout, "is not signed") {
			t.Errorf("validate should refuse unsigned local plugin:\n%s", r)
		}
		if r := env.run(t, signedEnv, "--hub-url", unreachableHub, "run", "-c", cfg); r.code != badUsage || !strings.Contains(r.stderr, "refusing to run") || !strings.Contains(r.stderr, "is not signed") {
			t.Errorf("run should refuse unsigned local plugin with exit %d:\n%s", badUsage, r)
		}
		assertMarkerAbsent(t, marker)
	})

	t.Run("unreadable binary with recorded digest is refused before execution", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("requires Unix file permissions")
		}
		env := newEnv(t)
		plugin, installed := installCopy(t, env, "unreadable")
		if err := os.Chmod(installed, 0o111); err != nil {
			t.Fatalf("chmod installed binary: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(installed, 0o755) })

		scanner, marker := newTarget(t, "scanner", plugin)
		cfg := env.config(t, "json", scanner)

		if r := env.pvtr(t, "config", "validate", "-c", cfg); r.code != testFail || !strings.Contains(r.stdout, "cannot read the binary") {
			t.Errorf("validate should report unreadable binary:\n%s", r)
		}
		if r := env.pvtr(t, "run", "-c", cfg); r.code != badUsage || !strings.Contains(r.stderr, "refusing to run") {
			t.Errorf("run should refuse unreadable binary with exit %d:\n%s", badUsage, r)
		}
		assertMarkerAbsent(t, marker)
	})

	t.Run("tampered unselected target does not block a healthy selected target", func(t *testing.T) {
		env := newEnv(t)
		healthyPlugin, _ := installCopy(t, env, "healthy")
		tamperedPlugin, tamperedPath := installCopy(t, env, "tampered")
		tamperInstalled(t, tamperedPath, []byte("tampered\n"))
		healthy, healthyMarker := newTarget(t, "healthy", healthyPlugin)
		tampered, tamperedMarker := newTarget(t, "tampered", tamperedPlugin)
		cfg := env.config(t, "json", healthy, tampered)

		if r := env.pvtr(t, "run", "-c", cfg, "--target", "healthy"); r.code != testPass {
			t.Fatalf("selected healthy target should run:\n%s", r)
		}
		assertMarkerEquals(t, healthyMarker, "healthy")
		assertMarkerAbsent(t, tamperedMarker)

		if r := env.pvtr(t, "run", "-c", cfg); r.code != badUsage || !strings.Contains(r.stderr, "does not match the digest recorded at install") {
			t.Errorf("unscoped run should refuse tampered target with exit %d:\n%s", badUsage, r)
		}
		assertMarkerAbsent(t, tamperedMarker)
	})
}
