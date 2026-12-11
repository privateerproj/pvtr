package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
)

func runVerifyCLI(t *testing.T, binDir string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	t.Cleanup(viper.Reset)
	viper.Reset()

	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	for _, key := range []string{
		"PVTR_REQUIRE_SIGNED_PLUGINS",
		"PVTR_CONFIG",
		"PVTR_BINARIES_PATH",
		"PVTR_LOGLEVEL",
	} {
		t.Setenv(key, "")
	}
	t.Chdir(t.TempDir())

	var outBuf, errBuf bytes.Buffer
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
	c.rootCmd.SetOut(&outBuf)
	c.rootCmd.SetErr(&errBuf)

	fullArgs := append([]string{"--binaries-path", binDir, "verify"}, args...)
	c.rootCmd.SetArgs(fullArgs)
	code = c.executeWithArgs(fullArgs)
	return code, outBuf.String(), errBuf.String()
}

func assertVerifyFailedStderr(t *testing.T, stderr string) {
	t.Helper()
	if !strings.Contains(stderr, "plugin verification failed") {
		t.Errorf("expected stderr to mention 'plugin verification failed', got:\n%s", stderr)
	}
	if strings.Contains(stderr, "Usage:") {
		t.Errorf("expected usage text to be suppressed on verification failure, got:\n%s", stderr)
	}
}

func TestVerifyCmd_Flags(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addVerifyCmd()

	cmd, _, err := c.rootCmd.Find([]string{"verify"})
	if err != nil {
		t.Fatalf("expected to find verify command: %v", err)
	}
	flag := cmd.Flags().Lookup("json")
	if flag == nil {
		t.Fatal("expected --json flag to be registered on verify")
	}
	if flag.DefValue != "false" {
		t.Errorf("expected --json default to be false, got %q", flag.DefValue)
	}
}

func TestVerifyCmd_EmptyBinariesDir(t *testing.T) {
	binDir := t.TempDir()

	code, stdout, stderr := runVerifyCLI(t, binDir)
	if code != int(command.TestPass) {
		t.Fatalf("expected exit %d, got %d (stderr: %s)", command.TestPass, code, stderr)
	}
	if !strings.Contains(stdout, "No plugins are installed") {
		t.Errorf("expected empty plugins message, got:\n%s", stdout)
	}

	code, stdout, stderr = runVerifyCLI(t, binDir, "--json")
	if code != int(command.TestPass) {
		t.Fatalf("expected exit %d for --json, got %d (stderr: %s)", command.TestPass, code, stderr)
	}
	var results []command.VerifyResult
	if err := json.Unmarshal([]byte(stdout), &results); err != nil {
		t.Fatalf("expected valid JSON array, got error %v:\n%s", err, stdout)
	}
	if len(results) != 0 {
		t.Errorf("expected 0 results, got %d", len(results))
	}
}

func TestVerifyCmd_VerifiedPluginsAndScopedCheck(t *testing.T) {
	binDir := filepath.Join(t.TempDir(), "bin")
	doctorInstall(t, binDir, []manifestPlugin{
		doctorRecorded("acme/a", "1.0.0"),
		doctorRecorded("acme/b", "2.0.0"),
	})

	t.Run("all plugins text output", func(t *testing.T) {
		code, stdout, stderr := runVerifyCLI(t, binDir)
		if code != int(command.TestPass) {
			t.Fatalf("expected exit %d, got %d (stderr: %s)", command.TestPass, code, stderr)
		}
		for _, want := range []string{"acme/a", "acme/b", "2 checked: 2 verified, 0 failed."} {
			if !strings.Contains(stdout, want) {
				t.Errorf("expected output to contain %q, got:\n%s", want, stdout)
			}
		}
	})

	t.Run("all plugins JSON output", func(t *testing.T) {
		code, stdout, stderr := runVerifyCLI(t, binDir, "--json")
		if code != int(command.TestPass) {
			t.Fatalf("expected exit %d, got %d (stderr: %s)", command.TestPass, code, stderr)
		}
		var results []command.VerifyResult
		if err := json.Unmarshal([]byte(stdout), &results); err != nil {
			t.Fatalf("expected valid JSON, got %v:\n%s", err, stdout)
		}
		if len(results) != 2 {
			t.Fatalf("expected 2 results, got %d", len(results))
		}
		for _, r := range results {
			if r.Status != command.VerifyStatusVerified {
				t.Errorf("%s@%s: expected status %q, got %q", r.Name, r.Version, command.VerifyStatusVerified, r.Status)
			}
		}
	})

	t.Run("scoped to single plugin", func(t *testing.T) {
		code, stdout, stderr := runVerifyCLI(t, binDir, "acme/a")
		if code != int(command.TestPass) {
			t.Fatalf("expected exit %d, got %d (stderr: %s)", command.TestPass, code, stderr)
		}
		if !strings.Contains(stdout, "1 checked: 1 verified, 0 failed.") {
			t.Errorf("expected single verified plugin summary, got:\n%s", stdout)
		}
		if strings.Contains(stdout, "acme/b") {
			t.Errorf("did not expect acme/b in scoped output:\n%s", stdout)
		}
	})
}

func TestVerifyCmd_ModifiedAndMissingFail(t *testing.T) {
	t.Run("modified binary fails", func(t *testing.T) {
		binDir := filepath.Join(t.TempDir(), "bin")
		p := doctorRecorded("acme/a", "1.0.0")
		doctorInstall(t, binDir, []manifestPlugin{p})
		if err := os.WriteFile(filepath.Join(binDir, p.BinaryPath), []byte("#!/bin/sh\necho tampered\n"), 0o755); err != nil {
			t.Fatalf("rewrite binary: %v", err)
		}

		code, stdout, stderr := runVerifyCLI(t, binDir, "--json")
		if code != int(command.TestFail) {
			t.Fatalf("expected exit %d, got %d", command.TestFail, code)
		}
		assertVerifyFailedStderr(t, stderr)
		var results []command.VerifyResult
		if err := json.Unmarshal([]byte(stdout), &results); err != nil {
			t.Fatalf("expected valid JSON, got %v:\n%s", err, stdout)
		}
		if len(results) != 1 || results[0].Status != command.VerifyStatusModified {
			t.Errorf("expected 1 modified result, got %+v", results)
		}
	})

	t.Run("missing binary fails", func(t *testing.T) {
		binDir := filepath.Join(t.TempDir(), "bin")
		p := doctorRecorded("acme/a", "1.0.0")
		doctorInstall(t, binDir, []manifestPlugin{p}, p.BinaryPath)

		code, stdout, stderr := runVerifyCLI(t, binDir, "--json")
		if code != int(command.TestFail) {
			t.Fatalf("expected exit %d, got %d", command.TestFail, code)
		}
		assertVerifyFailedStderr(t, stderr)
		var results []command.VerifyResult
		if err := json.Unmarshal([]byte(stdout), &results); err != nil {
			t.Fatalf("expected valid JSON, got %v:\n%s", err, stdout)
		}
		if len(results) != 1 || results[0].Status != command.VerifyStatusMissing {
			t.Errorf("expected 1 missing result, got %+v", results)
		}
	})
}

func TestVerifyCmd_UnrecordedAndRequireSigned(t *testing.T) {
	binDir := filepath.Join(t.TempDir(), "bin")
	doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/old", "0.9.0")})

	code, stdout, stderr := runVerifyCLI(t, binDir)
	if code != int(command.TestPass) {
		t.Fatalf("expected unrecorded digest to pass without require-signed-plugins, got exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout, "1 unrecorded, 0 failed.") {
		t.Errorf("expected unrecorded summary, got:\n%s", stdout)
	}

	code, stdout, stderr = runVerifyCLI(t, binDir, "--require-signed-plugins", "--json")
	if code != int(command.TestFail) {
		t.Fatalf("expected exit %d with --require-signed-plugins, got %d", command.TestFail, code)
	}
	assertVerifyFailedStderr(t, stderr)
	var results []command.VerifyResult
	if err := json.Unmarshal([]byte(stdout), &results); err != nil {
		t.Fatalf("expected valid JSON, got %v:\n%s", err, stdout)
	}
	if len(results) != 1 || results[0].Status != command.VerifyStatusRefused {
		t.Errorf("expected 1 refused result, got %+v", results)
	}
}

func TestVerifyCmd_UnknownPluginAndBadFlag(t *testing.T) {
	binDir := filepath.Join(t.TempDir(), "bin")

	code, _, stderr := runVerifyCLI(t, binDir, "acme/not-installed")
	if code != int(command.TestFail) {
		t.Fatalf("expected exit %d for uninstalled plugin, got %d (stderr: %s)", command.TestFail, code, stderr)
	}
	if !strings.Contains(stderr, "is not installed") {
		t.Errorf("expected error to mention 'is not installed', got: %s", stderr)
	}
	if strings.Contains(stderr, "Usage:") {
		t.Errorf("expected usage text to be suppressed for uninstalled plugin, got:\n%s", stderr)
	}

	code, stdout, stderr := runVerifyCLI(t, binDir, "--unknown-flag")
	if code != int(command.BadUsage) {
		t.Errorf("expected exit %d for unknown flag, got %d", command.BadUsage, code)
	}
	if !strings.Contains(stderr, "unknown flag") {
		t.Errorf("expected stderr to mention 'unknown flag', got:\n%s", stderr)
	}
	if !strings.Contains(stdout, "Usage:") {
		t.Errorf("expected usage output on bad flag, got stdout:\n%s", stdout)
	}
}
