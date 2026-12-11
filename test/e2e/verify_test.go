package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVerify_LocalPlugin checks `pvtr verify` end to end on a real local
// plugin install: passing on a clean install, refusing unsigned installs under
// --require-signed-plugins, and failing when the installed binary is modified
// or removed. It needs neither the network nor a templates checkout.
func TestVerify_LocalPlugin(t *testing.T) {
	e := newEnv(t)

	fixtureName := exe("verify-fixture")
	fixtureSrc := filepath.Join(e.work, fixtureName)
	if err := os.WriteFile(fixtureSrc, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("writing fixture binary: %v", err)
	}

	installFixture := func(t *testing.T, target *env) (installedName, installedBin string) {
		t.Helper()
		r := target.pvtr(t, "install", "--local", fixtureSrc)
		if r.code != testPass {
			t.Fatalf("install --local failed:\n%s", r)
		}
		return "local/" + fixtureName, filepath.Join(target.bin, "local", fixtureName)
	}

	assertVerifyFailedStderr := func(t *testing.T, r result) {
		t.Helper()
		if !strings.Contains(r.stderr, "plugin verification failed") {
			t.Errorf("expected stderr to mention 'plugin verification failed':\n%s", r)
		}
		if strings.Contains(r.stderr, "Usage:") {
			t.Errorf("expected usage text to be suppressed on verification failure:\n%s", r)
		}
	}

	installedName, _ := installFixture(t, e)

	t.Run("passes on a clean install", func(t *testing.T) {
		r := e.pvtr(t, "verify")
		if r.code != testPass {
			t.Fatalf("verify failed:\n%s", r)
		}
		for _, want := range []string{installedName, "verified", "1 checked: 1 verified, 0 failed."} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("expected %q in verify output:\n%s", want, r)
			}
		}
	})

	t.Run("outputs JSON with matching recorded and actual digests", func(t *testing.T) {
		r := e.pvtr(t, "verify", installedName, "--json")
		if r.code != testPass {
			t.Fatalf("verify --json failed:\n%s", r)
		}
		var results []struct {
			Name           string `json:"name"`
			Version        string `json:"version"`
			Status         string `json:"status"`
			RecordedDigest string `json:"recordedDigest"`
			ActualDigest   string `json:"actualDigest"`
		}
		if err := json.Unmarshal([]byte(r.stdout), &results); err != nil {
			t.Fatalf("verify --json did not parse: %v\n%s", err, r)
		}
		if len(results) != 1 {
			t.Fatalf("expected 1 verify result, got %d:\n%s", len(results), r)
		}
		got := results[0]
		if got.Name != installedName || got.Version != "local" || got.Status != "verified" {
			t.Errorf("unexpected verify result: %+v", got)
		}
		if got.RecordedDigest == "" || got.RecordedDigest != got.ActualDigest {
			t.Errorf("expected matching non-empty digests, got recorded=%q actual=%q", got.RecordedDigest, got.ActualDigest)
		}
	})

	t.Run("refuses unsigned install when require-signed-plugins is set", func(t *testing.T) {
		r := e.pvtr(t, "verify", "--require-signed-plugins")
		if r.code != testFail {
			t.Fatalf("want exit %d:\n%s", testFail, r)
		}
		assertVerifyFailedStderr(t, r)
		if !strings.Contains(r.stdout, "refused") {
			t.Errorf("expected refused status in output:\n%s", r)
		}
	})

	t.Run("fails when the installed binary is modified", func(t *testing.T) {
		sub := e.withPluginDir(t)
		_, installedBin := installFixture(t, sub)
		if err := os.WriteFile(installedBin, []byte("#!/bin/sh\necho tampered\n"), 0o755); err != nil {
			t.Fatalf("modifying installed binary: %v", err)
		}
		r := sub.pvtr(t, "verify")
		if r.code != testFail {
			t.Fatalf("want exit %d:\n%s", testFail, r)
		}
		assertVerifyFailedStderr(t, r)
		if !strings.Contains(r.stdout, "modified") {
			t.Errorf("expected modified status in output:\n%s", r)
		}
	})

	t.Run("fails when the installed binary is removed", func(t *testing.T) {
		sub := e.withPluginDir(t)
		_, installedBin := installFixture(t, sub)
		if err := os.Remove(installedBin); err != nil {
			t.Fatalf("removing installed binary: %v", err)
		}
		r := sub.pvtr(t, "verify")
		if r.code != testFail {
			t.Fatalf("want exit %d:\n%s", testFail, r)
		}
		assertVerifyFailedStderr(t, r)
		if !strings.Contains(r.stdout, "missing") {
			t.Errorf("expected missing status in output:\n%s", r)
		}
	})
}
