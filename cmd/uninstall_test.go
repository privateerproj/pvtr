package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
)

func runUninstallCLI(t *testing.T, binDir string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	t.Cleanup(viper.Reset)
	viper.Reset()

	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	for _, key := range []string{
		"PVTR_HUB_URL",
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

	fullArgs := append([]string{"--binaries-path", binDir, "uninstall"}, args...)
	c.rootCmd.SetArgs(fullArgs)
	code = c.executeWithArgs(fullArgs)
	return code, outBuf.String(), errBuf.String()
}

func TestUninstallCmd_Shape(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addUninstallCmd()

	cmd, _, err := c.rootCmd.Find([]string{"uninstall"})
	if err != nil {
		t.Fatalf("expected to find uninstall command: %v", err)
	}
	if !strings.Contains(cmd.Short, "Remove") {
		t.Errorf("unexpected short help: %q", cmd.Short)
	}
	if cmd.Flags().Lookup("all") == nil {
		t.Error("expected --all flag")
	}
	if cmd.Flags().Lookup("dry-run") == nil {
		t.Error("expected --dry-run flag")
	}
}

func TestUninstallCmd_NoArgsFails(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addUninstallCmd()

	c.rootCmd.SetArgs([]string{"uninstall"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected uninstall to fail without arguments")
	}
}

func TestUninstallCmd_BadUsage(t *testing.T) {
	binDir := filepath.Join(t.TempDir(), "bin")

	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "missing argument", args: nil},
		{name: "extra positional arg", args: []string{"acme/scanner", "extra"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := runUninstallCLI(t, binDir, tc.args...)
			if code != int(command.BadUsage) {
				t.Fatalf("exit code = %d, want %d (BadUsage); stderr = %s", code, command.BadUsage, stderr)
			}
		})
	}
}

func TestUninstallCmd_NotInstalledExitCode(t *testing.T) {
	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := runUninstallCLI(t, binDir, "acme/missing")
	if code != int(command.BadUsage) {
		t.Fatalf("exit code = %d, want %d (BadUsage); stderr = %s", code, command.BadUsage, stderr)
	}
	if !strings.Contains(stderr, "acme/missing is not installed") {
		t.Errorf("expected not-installed error in stderr, got:\n%s", stderr)
	}
	if _, err := os.Stat(filepath.Join(binDir, pluginManifestFile)); err == nil {
		t.Error("uninstall for missing plugin should not create plugins.json")
	}
}

func TestUninstallCmd_RemovesInstalledPlugin(t *testing.T) {
	binDir := filepath.Join(t.TempDir(), "bin")
	scanner := doctorGrcPlugin("acme/scanner", "1.0.0")
	auditor := doctorGrcPlugin("acme/auditor", "2.0.0")
	doctorInstall(t, binDir, []manifestPlugin{scanner, auditor})

	code, stdout, stderr := runUninstallCLI(t, binDir, "acme/scanner")
	if code != int(command.TestPass) {
		t.Fatalf("exit code = %d, want %d (TestPass); stderr = %s", code, command.TestPass, stderr)
	}
	if !strings.Contains(stdout, "Removed acme/scanner 1.0.0") {
		t.Errorf("expected removal confirmation in stdout, got:\n%s", stdout)
	}
	if _, err := os.Stat(filepath.Join(binDir, scanner.BinaryPath)); !os.IsNotExist(err) {
		t.Errorf("expected scanner binary to be removed, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(binDir, auditor.BinaryPath)); err != nil {
		t.Errorf("expected auditor binary to remain, stat err = %v", err)
	}
	remaining, err := loadManifestPlugins(binDir)
	if err != nil {
		t.Fatalf("loadManifestPlugins failed: %v", err)
	}
	if len(remaining) != 1 || remaining[0].Name != "acme/auditor" {
		t.Errorf("expected only acme/auditor in manifest, got %+v", remaining)
	}
}

func TestUninstallCmd_DryRunLeavesFilesIntact(t *testing.T) {
	binDir := filepath.Join(t.TempDir(), "bin")
	scanner := doctorGrcPlugin("acme/scanner", "1.0.0")
	doctorInstall(t, binDir, []manifestPlugin{scanner})

	manifestPath := filepath.Join(binDir, pluginManifestFile)
	beforeManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runUninstallCLI(t, binDir, "--dry-run", "acme/scanner")
	if code != int(command.TestPass) {
		t.Fatalf("exit code = %d, want %d (TestPass); stderr = %s", code, command.TestPass, stderr)
	}
	if !strings.Contains(stdout, "Would remove acme/scanner 1.0.0") {
		t.Errorf("expected dry-run message in stdout, got:\n%s", stdout)
	}
	if _, err := os.Stat(filepath.Join(binDir, scanner.BinaryPath)); err != nil {
		t.Errorf("dry-run should not remove binary: %v", err)
	}
	afterManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeManifest, afterManifest) {
		t.Errorf("dry-run modified plugins.json:\nbefore: %s\nafter: %s", beforeManifest, afterManifest)
	}
}

func TestUninstallCmd_MultiVersionAndAll(t *testing.T) {
	t.Run("requires version or --all when multiple versions are installed", func(t *testing.T) {
		binDir := filepath.Join(t.TempDir(), "bin")
		v1 := doctorGrcPlugin("acme/scanner", "1.0.0")
		v2 := doctorGrcPlugin("acme/scanner", "1.1.0")
		doctorInstall(t, binDir, []manifestPlugin{v1, v2})

		code, _, stderr := runUninstallCLI(t, binDir, "acme/scanner")
		if code == int(command.TestPass) {
			t.Fatalf("expected failure when multiple versions are installed without @version or --all")
		}
		if !strings.Contains(stderr, "1.0.0") || !strings.Contains(stderr, "1.1.0") {
			t.Errorf("expected installed versions in error, got:\n%s", stderr)
		}
		remaining, err := loadManifestPlugins(binDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(remaining) != 2 {
			t.Errorf("expected both versions to remain, got %d", len(remaining))
		}
	})

	t.Run("removes single pinned version", func(t *testing.T) {
		binDir := filepath.Join(t.TempDir(), "bin")
		v1 := doctorGrcPlugin("acme/scanner", "1.0.0")
		v2 := doctorGrcPlugin("acme/scanner", "1.1.0")
		doctorInstall(t, binDir, []manifestPlugin{v1, v2})

		code, stdout, stderr := runUninstallCLI(t, binDir, "acme/scanner@1.0.0")
		if code != int(command.TestPass) {
			t.Fatalf("exit code = %d, want %d (TestPass); stderr = %s", code, command.TestPass, stderr)
		}
		if !strings.Contains(stdout, "Removed acme/scanner 1.0.0") {
			t.Errorf("expected removal of 1.0.0 in stdout, got:\n%s", stdout)
		}
		remaining, err := loadManifestPlugins(binDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(remaining) != 1 || remaining[0].Version != "1.1.0" {
			t.Errorf("expected only 1.1.0 to remain, got %+v", remaining)
		}
	})

	t.Run("--all removes every installed version", func(t *testing.T) {
		binDir := filepath.Join(t.TempDir(), "bin")
		v1 := doctorGrcPlugin("acme/scanner", "1.0.0")
		v2 := doctorGrcPlugin("acme/scanner", "1.1.0")
		doctorInstall(t, binDir, []manifestPlugin{v1, v2})

		code, stdout, stderr := runUninstallCLI(t, binDir, "--all", "acme/scanner")
		if code != int(command.TestPass) {
			t.Fatalf("exit code = %d, want %d (TestPass); stderr = %s", code, command.TestPass, stderr)
		}
		if !strings.Contains(stdout, "1.0.0") || !strings.Contains(stdout, "1.1.0") {
			t.Errorf("expected both versions in removal output, got:\n%s", stdout)
		}
		remaining, err := loadManifestPlugins(binDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(remaining) != 0 {
			t.Errorf("expected 0 remaining plugins, got %+v", remaining)
		}
		for _, p := range []manifestPlugin{v1, v2} {
			if _, err := os.Stat(filepath.Join(binDir, p.BinaryPath)); !os.IsNotExist(err) {
				t.Errorf("expected binary %s to be removed, stat err = %v", p.BinaryPath, err)
			}
		}
	})
}
