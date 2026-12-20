package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests run pvtr verify, the check a CI job makes before pvtr run, on
// plugins installed with install --local. They need neither the network nor a
// templates checkout.

// installStubToVerify installs a file that is not a runnable plugin under
// verifiable(name) and returns the installed binary's path.
func installStubToVerify(t *testing.T, e *env, name string) string {
	t.Helper()
	stub := filepath.Join(t.TempDir(), exe(name))
	if err := os.WriteFile(stub, []byte("not a real plugin\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := e.pvtr(t, "install", "--local", stub); r.code != testPass {
		t.Fatalf("install --local %s failed:\n%s", name, r)
	}
	return filepath.Join(e.bin, "local", exe(name))
}

// verifiable is the name install --local registers a stub under. It is the file
// name, so it keeps the .exe extension on Windows.
func verifiable(name string) string { return "local/" + exe(name) }

// verifyStatuses runs verify --json and returns each plugin's status.
func verifyStatuses(t *testing.T, e *env, args ...string) (result, map[string]string) {
	t.Helper()
	r := e.pvtr(t, append([]string{"verify", "--json"}, args...)...)
	var entries []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &entries); err != nil {
		t.Fatalf("verify --json did not print JSON: %v\n%s", err, r)
	}
	statuses := map[string]string{}
	for _, entry := range entries {
		statuses[entry.Name] = entry.Status
	}
	return r, statuses
}

func TestVerify_Outcomes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func(t *testing.T, binary string)
		status string
		passes bool
	}{
		{name: "an untouched binary", status: "verified", passes: true},
		{
			name: "a changed binary",
			damage: func(t *testing.T, binary string) {
				if err := os.WriteFile(binary, []byte("something else\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			status: "modified",
		},
		{
			name: "a deleted binary",
			damage: func(t *testing.T, binary string) {
				if err := os.Remove(binary); err != nil {
					t.Fatal(err)
				}
			},
			status: "missing",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			binary := installStubToVerify(t, e, "scanner")
			if tc.damage != nil {
				tc.damage(t, binary)
			}

			r, statuses := verifyStatuses(t, e)

			if statuses[verifiable("scanner")] != tc.status {
				t.Errorf("status = %q, want %q:\n%s", statuses[verifiable("scanner")], tc.status, r)
			}
			if passed := r.code == testPass; passed != tc.passes {
				t.Errorf("exit %d, want pass=%t:\n%s", r.code, tc.passes, r)
			}
		})
	}
}

// One bad plugin fails the check without hiding the state of the others.
func TestVerify_NamedPlugins(t *testing.T) {
	e := newEnv(t)
	installStubToVerify(t, e, "scanner")
	broken := installStubToVerify(t, e, "auditor")
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}

	r, statuses := verifyStatuses(t, e)
	if r.code == testPass || statuses[verifiable("scanner")] != "verified" || statuses[verifiable("auditor")] != "missing" {
		t.Errorf("want scanner verified, auditor missing and a failure, got %v:\n%s", statuses, r)
	}

	r, statuses = verifyStatuses(t, e, verifiable("scanner"))
	if r.code != testPass || len(statuses) != 1 {
		t.Errorf("naming the good plugin should check only it, got %v:\n%s", statuses, r)
	}

	r = e.pvtr(t, "verify", "local/absent")
	if r.code == testPass || !strings.Contains(r.stderr, "local/absent is not installed") {
		t.Errorf("a plugin that is not installed should fail:\n%s", r)
	}
}

// A local binary is unsigned, so the policy refuses it even though its digest
// matches.
func TestVerify_RequireSignedRefusesLocalPlugins(t *testing.T) {
	e := newEnv(t)
	installStubToVerify(t, e, "scanner")

	r := e.run(t, []string{"PVTR_REQUIRE_SIGNED_PLUGINS=true"}, "--hub-url", unreachableHub, "verify")

	if r.code == testPass || !strings.Contains(r.stdout, "refused") {
		t.Errorf("want the local plugin refused:\n%s", r)
	}
}

func TestVerify_NothingInstalled(t *testing.T) {
	e := newEnv(t)

	r := e.pvtr(t, "verify")

	if r.code != testPass || !strings.Contains(r.stdout, "No plugins are installed") {
		t.Errorf("an empty plugin directory should pass and say so:\n%s", r)
	}
}
