package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests run pvtr uninstall on plugins installed with install --local,
// so they need neither the network nor a templates checkout.

// installStubToRemove installs a file that is not a runnable plugin under
// removable(name). install --local only warns that it cannot ask it for
// catalogs.
func installStubToRemove(t *testing.T, e *env, name string) {
	t.Helper()
	stub := filepath.Join(t.TempDir(), exe(name))
	if err := os.WriteFile(stub, []byte("not a real plugin\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := e.pvtr(t, "install", "--local", stub); r.code != testPass {
		t.Fatalf("install --local %s failed:\n%s", name, r)
	}
}

// removable is the name install --local registers a stub under. It is the file
// name, so it keeps the .exe extension on Windows.
func removable(name string) string { return "local/" + exe(name) }

func localBinary(e *env, name string) string {
	return filepath.Join(e.bin, "local", exe(name))
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func TestUninstall_RemovesOnlyTheNamedPlugin(t *testing.T) {
	e := newEnv(t)
	installStubToRemove(t, e, "scanner")
	installStubToRemove(t, e, "auditor")

	r := e.pvtr(t, "uninstall", removable("scanner"))

	if r.code != testPass {
		t.Fatalf("uninstall failed:\n%s", r)
	}
	if !strings.Contains(r.stdout, "Removed "+removable("scanner")+" local") {
		t.Errorf("uninstall did not say what it removed:\n%s", r)
	}
	if exists(t, localBinary(e, "scanner")) {
		t.Error("the removed plugin's binary is still on disk")
	}
	if !exists(t, localBinary(e, "auditor")) {
		t.Error("the other plugin's binary was removed")
	}
	list := e.pvtr(t, "list")
	if strings.Contains(list.stdout, removable("scanner")) || !strings.Contains(list.stdout, removable("auditor")) {
		t.Errorf("list should show only the auditor:\n%s", list)
	}
}

func TestUninstall_DryRunChangesNothing(t *testing.T) {
	e := newEnv(t)
	installStubToRemove(t, e, "scanner")
	before := snapshot(t, e.bin)

	r := e.pvtr(t, "uninstall", "--dry-run", removable("scanner"))

	if r.code != testPass {
		t.Fatalf("uninstall --dry-run failed:\n%s", r)
	}
	if !strings.Contains(r.stdout, "Would remove "+removable("scanner")+" local") {
		t.Errorf("uninstall --dry-run did not say what it would remove:\n%s", r)
	}
	assertUnchanged(t, e.bin, before)
}

func TestUninstall_Refusals(t *testing.T) {
	e := newEnv(t)
	installStubToRemove(t, e, "scanner")

	for _, tc := range []struct {
		name, arg, want string
	}{
		{"a plugin that is not installed", "acme/missing", "acme/missing is not installed"},
		// A --local install is only known as local/<name>.
		{"a local plugin named without local/", "scanner", "scanner is not installed"},
		{"a version that is not installed", removable("scanner") + "@9.9.9", "installed versions: local"},
		{"a missing version after @", removable("scanner") + "@", "invalid plugin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := snapshot(t, e.bin)

			r := e.pvtr(t, "uninstall", tc.arg)

			if r.code == testPass {
				t.Fatalf("uninstall %s succeeded:\n%s", tc.arg, r)
			}
			if !strings.Contains(r.stderr, tc.want) {
				t.Errorf("expected %q in the error:\n%s", tc.want, r)
			}
			assertUnchanged(t, e.bin, before)
		})
	}
}

// A binary that is already gone must not leave the plugin stuck as installed.
func TestUninstall_BinaryAlreadyDeleted(t *testing.T) {
	e := newEnv(t)
	installStubToRemove(t, e, "scanner")
	if err := os.Remove(localBinary(e, "scanner")); err != nil {
		t.Fatal(err)
	}

	r := e.pvtr(t, "uninstall", removable("scanner"))

	if r.code != testPass {
		t.Fatalf("uninstall failed:\n%s", r)
	}
	if list := e.pvtr(t, "list"); strings.Contains(list.stdout, removable("scanner")) {
		t.Errorf("the plugin is still listed:\n%s", list)
	}
}
