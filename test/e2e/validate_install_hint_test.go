package e2e

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestValidateInstallHintUsesBinariesPath follows the install command
// pvtr config validate suggests for a plugin missing from a non-default
// --binaries-path, and checks the plugin then validates there.
func TestValidateInstallHintUsesBinariesPath(t *testing.T) {
	e := newEnv(t)
	plugin := filepath.Join(e.work, exe("output-fixture"))
	build := exec.Command("go", "build", "-o", plugin, "./test/e2e/testdata/output-plugin")
	build.Dir = e.repo
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building output fixture: %v\n%s", err, out)
	}
	cfg := e.config(t, "yaml", target{
		name: "scanner", plugin: "local/" + filepath.Base(plugin), catalog: "output-catalog",
		vars: map[string]string{"marker": filepath.Join(t.TempDir(), "loaded")},
	})
	plugins := filepath.Join(e.work, "my plugins")

	// e.run always passes the sandbox's own --binaries-path, so run pvtr
	// directly with exactly the arguments a user would type.
	pvtr := func(t *testing.T, args ...string) result {
		t.Helper()
		cmd := exec.Command(e.binary, append([]string{"--hub-url", unreachableHub}, args...)...)
		cmd.Dir = e.work
		cmd.Env = slices.Clone(e.environ)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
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

	r := pvtr(t, "--binaries-path", plugins, "config", "validate", "-c", cfg)
	want := "pvtr install --local <path-to-binary> --binaries-path '" + plugins + "' (the file must be named"
	if r.code != testFail || !strings.Contains(r.stdout, want) {
		t.Fatalf("validate should fail and suggest %q:\n%s", want, r)
	}

	// The command validate suggests, with the placeholder filled in.
	if r := pvtr(t, "install", "--local", plugin, "--binaries-path", plugins); r.code != testPass {
		t.Fatalf("suggested install failed:\n%s", r)
	}
	if r := pvtr(t, "--binaries-path", plugins, "config", "validate", "-c", cfg); r.code != testPass {
		t.Fatalf("validate should pass once the suggested install ran:\n%s", r)
	}

	// validate -c checks the default directory, while ./config.yml, which a
	// plain pvtr install reads, names another one. The hint names the
	// default directory so the install lands where validate looks.
	t.Run("the default directory with --config", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(e.work, "config.yml"), []byte("binaries-path: main-plugins\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		def := filepath.Join(e.home, ".privateer", "bin")
		r := pvtr(t, "config", "validate", "-c", cfg)
		if r.code != testFail || !strings.Contains(r.stdout, "is not installed in "+def) {
			t.Fatalf("validate should check the default directory and fail:\n%s", r)
		}
		if !strings.Contains(r.stdout, "--local <path-to-binary> --binaries-path "+def+" (the file") &&
			!strings.Contains(r.stdout, "--local <path-to-binary> --binaries-path '"+def+"' (the file") {
			t.Fatalf("validate should name the default directory in its hint:\n%s", r)
		}
		if r := pvtr(t, "install", "--local", plugin, "--binaries-path", def); r.code != testPass {
			t.Fatalf("suggested install failed:\n%s", r)
		}
		if r := pvtr(t, "config", "validate", "-c", cfg); r.code != testPass {
			t.Fatalf("validate should pass once the suggested install ran:\n%s", r)
		}
	})
}
