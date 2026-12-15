package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests run pvtr outdated and pvtr info against fakeHub. Both only read,
// so the installed plugin is a plugins.json entry written by the test: a real
// hub install needs a signed index, which the fake hub does not serve.

// recordHubInstall writes a plugins.json that records version of coordinate as
// installed from grc.store and pinned to signer.
func recordHubInstall(t *testing.T, dir, coordinate, version, signer string) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"plugins": map[string]any{
		coordinate + "@" + version: map[string]string{
			"name":           coordinate,
			"version":        version,
			"coordinate":     coordinate,
			"signerIdentity": signer,
			"binaryPath":     filepath.Join(coordinate, version, "plugin"),
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugins.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHub_Outdated(t *testing.T) {
	e := newEnv(t)

	for _, tc := range []struct {
		name    string
		publish string
		args    []string
		code    int
		status  string
	}{
		{name: "an update is available", publish: "1.3.0", code: testPass, status: "update-available"},
		{name: "an update with --exit-code", publish: "1.3.0", args: []string{"--exit-code"}, code: testFail, status: "update-available"},
		{name: "up to date with --exit-code", publish: "1.2.0", args: []string{"--exit-code"}, code: testPass, status: "up-to-date"},
		{name: "not on the hub", code: testPass, status: "not-found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFakeHub(t)
			if tc.publish != "" {
				h.publish("acme", "scanner", tc.publish, h.indexDigest())
			}
			pe := e.withPluginDir(t)
			recordHubInstall(t, pe.bin, "acme/scanner", "1.2.0", fakeSigner)
			before := snapshot(t, pe.bin)

			r := pe.run(t, nil, append([]string{"--hub-url", h.URL(), "outdated", "--json"}, tc.args...)...)

			if r.code != tc.code {
				t.Errorf("exit %d, want %d:\n%s", r.code, tc.code, r)
			}
			var report []struct {
				Name   string `json:"name"`
				Status string `json:"status"`
			}
			if err := json.Unmarshal([]byte(r.stdout), &report); err != nil {
				t.Fatalf("outdated --json did not print JSON: %v\n%s", err, r)
			}
			if len(report) != 1 || report[0].Name != "acme/scanner" || report[0].Status != tc.status {
				t.Errorf("want acme/scanner %s:\n%s", tc.status, r)
			}
			assertUnchanged(t, pe.bin, before)
		})
	}
}

// A lookup that cannot be made is not the same answer as "up to date".
func TestHub_OutdatedFailures(t *testing.T) {
	e := newEnv(t)

	t.Run("the hub cannot be reached", func(t *testing.T) {
		pe := e.withPluginDir(t)
		recordHubInstall(t, pe.bin, "acme/scanner", "1.2.0", fakeSigner)

		r := pe.pvtr(t, "outdated", "--exit-code")

		if r.code != internalError || !strings.Contains(r.stdout, "check failed") {
			t.Errorf("want exit %d and a failed check:\n%s", internalError, r)
		}
	})

	t.Run("a plugin that is not installed", func(t *testing.T) {
		r := e.withPluginDir(t).pvtr(t, "outdated", "acme/missing")

		if r.code != badUsage || !strings.Contains(r.stderr, "acme/missing is not installed") {
			t.Errorf("want exit %d:\n%s", badUsage, r)
		}
	})
}

func TestHub_Info(t *testing.T) {
	e := newEnv(t)

	t.Run("a published plugin that is not installed", func(t *testing.T) {
		h := newFakeHub(t)
		h.publish("acme", "scanner", "1.3.0", h.indexDigest())

		r := e.withPluginDir(t).run(t, nil, "--hub-url", h.URL(), "info", "acme/scanner")

		if r.code != testPass {
			t.Fatalf("info failed:\n%s", r)
		}
		for _, want := range []string{"Plugin:    acme/scanner", "Latest:    1.3.0", "Not installed. Install it with: pvtr install acme/scanner"} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("expected %q in:\n%s", want, r)
			}
		}
	})

	for _, tc := range []struct {
		name, pinned, want string
	}{
		{"a pin that matches the hub", fakeSigner, "(matches the hub)"},
		{"a pin the hub no longer declares", "https://example.com/old-signer", "Install will enforce your pinned identity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFakeHub(t)
			h.publish("acme", "scanner", "1.3.0", h.indexDigest())
			pe := e.withPluginDir(t)
			recordHubInstall(t, pe.bin, "acme/scanner", "1.2.0", tc.pinned)

			r := pe.run(t, nil, "--hub-url", h.URL(), "info", "acme/scanner")

			if r.code != testPass {
				t.Fatalf("info failed:\n%s", r)
			}
			for _, want := range []string{"Installed: 1.2.0", tc.want, "Update available: pvtr install acme/scanner@1.3.0"} {
				if !strings.Contains(r.stdout, want) {
					t.Errorf("expected %q in:\n%s", want, r)
				}
			}
		})
	}
}

// info has its own exit code for each way it can fail, so a script can tell a
// plugin that does not exist from a hub that is down.
func TestHub_InfoExitCodes(t *testing.T) {
	e := newEnv(t)
	h := newFakeHub(t)

	for _, tc := range []struct {
		name, hub, arg string
		code           int
		want           string
	}{
		{"not published", h.URL(), "acme/missing", testFail, "acme/missing is not published on grc.store"},
		{"a version in the argument", h.URL(), "acme/scanner@1.0.0", badUsage, "takes a plugin, not a version"},
		{"an invalid coordinate", h.URL(), "Not A/plugin", badUsage, "invalid namespace"},
		{"the hub cannot be reached", unreachableHub, "acme/scanner", internalError, "looking up acme/scanner"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := e.withPluginDir(t).run(t, nil, "--hub-url", tc.hub, "info", tc.arg)

			if r.code != tc.code {
				t.Errorf("exit %d, want %d:\n%s", r.code, tc.code, r)
			}
			if !strings.Contains(r.stderr, tc.want) {
				t.Errorf("expected %q in the error:\n%s", tc.want, r)
			}
		})
	}
}
