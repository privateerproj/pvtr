package cmd

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
)

func TestNewCLI_RegistersAllSubcommands(t *testing.T) {
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")

	expectedCommands := []string{
		"run",
		"env",
		"init",
		"version",
		"list",
		"config",
		"generate-plugin",
		"install",
		"publish",
		"login",
		"logout",
		"benchmark",
		"doctor",
	}

	registered := make(map[string]bool)
	for _, cmd := range c.rootCmd.Commands() {
		registered[cmd.Name()] = true
	}

	for _, name := range expectedCommands {
		if !registered[name] {
			t.Errorf("expected subcommand %q to be registered, but it was not", name)
		}
	}
}

func TestNewCLI_LoggerIsNonNil(t *testing.T) {
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
	if c.logger == nil {
		t.Fatal("expected logger to be non-nil after NewCLI, got nil")
	}
	c.logger.Trace("regression: logger must be safe to call before persistentPreRun")
}

func TestNewCLI_WriterIsNonNil(t *testing.T) {
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
	if c.writer == nil {
		t.Fatal("expected writer to be non-nil after NewCLI, got nil")
	}
	_, err := c.writer.Write([]byte("regression: writer must be safe to call before persistentPreRun"))
	if err != nil {
		t.Fatalf("unexpected error writing to default writer: %v", err)
	}
}
func TestRunCmd_DoesNotPanicWithoutPersistentPreRun(t *testing.T) {
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")

	originalRunFn := runFn
	runFn = func(_ context.Context, _ *CLI) int { return 0 }
	defer func() { runFn = originalRunFn }()

	runCmd, _, err := c.rootCmd.Find([]string{"run"})
	if err != nil {
		t.Fatalf("expected to find 'run' subcommand: %v", err)
	}

	defer func() {
		if r := recover(); r != nil {
			t.Errorf("runCmd.Run panicked without persistentPreRun: %v", r)
		}
	}()
	runCmd.Run(runCmd, []string{})
}

// The harness flags (hub-url, autoinstall) are registered by the SDK, not by
// this repo, so nothing here fails to compile if the call is dropped — hence
// this check.
func TestNewCLI_RegistersHarnessFlags(t *testing.T) {
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")

	for _, name := range []string{"hub-url", "autoinstall"} {
		if c.rootCmd.PersistentFlags().Lookup(name) == nil {
			t.Errorf("expected persistent flag %q to be registered, but it was not", name)
		}
	}
}

func TestPersistentPreRun(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	cfgDir := filepath.Join(tmpHome, ".privateer")
	if err := os.MkdirAll(cfgDir, 0755); err != nil {
		t.Fatalf("failed to create temp config dir: %v", err)
	}
	cfgFile := filepath.Join(cfgDir, "config.yml")
	if err := os.WriteFile(cfgFile, []byte("loglevel: debug\n"), 0644); err != nil {
		t.Fatalf("failed to create temp config file: %v", err)
	}

	c := &CLI{}
	c.persistentPreRun(nil, []string{})

	if c.logger == nil {
		t.Error("expected logger to be initialized after persistentPreRun")
	}
	if c.writer == nil {
		t.Error("expected writer to be initialized after persistentPreRun")
	}
	if val := viper.GetString("loglevel"); val != "debug" {
		t.Errorf("expected config value 'debug' to be loaded by ReadConfig, got %q", val)
	}
}

func TestPersistentPreRun_UsesCmdOutOrStdout(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	var buf bytes.Buffer
	dummyCmd := &cobra.Command{Use: "dummy"}
	dummyCmd.SetOut(&buf)

	c := &CLI{}
	c.persistentPreRun(dummyCmd, []string{})

	if c.writer == nil {
		t.Fatal("expected writer to be initialized after persistentPreRun")
	}

	testMsg := "hello redirected output\n"
	_, err := c.writer.Write([]byte(testMsg))
	if err != nil {
		t.Fatalf("unexpected error writing to c.writer: %v", err)
	}
	if err := c.writer.Flush(); err != nil {
		t.Fatalf("unexpected error flushing c.writer: %v", err)
	}

	if !strings.Contains(buf.String(), "hello redirected output") {
		t.Errorf("expected buffer to receive redirected message, got %q", buf.String())
	}
}

func TestNewCLI_SubcommandHonorsSetOut(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	var buf bytes.Buffer
	c := NewCLI("1.2.3", "a1b2c3d", "2026-01-01T00:00:00Z")
	c.rootCmd.SetOut(&buf)
	c.rootCmd.SetArgs([]string{"version"})

	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("unexpected error executing version: %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "1.2.3") {
		t.Errorf("expected redirected buffer to contain version '1.2.3', got: %q", output)
	}
}


func TestDefaultBinariesPath(t *testing.T) {
	path := defaultBinariesPath()
	if path == "" {
		t.Fatal("expected defaultBinariesPath to return a non-empty path")
	}
	expectedSuffix := filepath.Join(".privateer", "bin")
	if !strings.HasSuffix(path, expectedSuffix) {
		t.Errorf("expected path to end in %q, got %q", expectedSuffix, path)
	}
}

func TestExecute(t *testing.T) {
	var buf bytes.Buffer
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
	c.rootCmd.SetOut(&buf)
	c.rootCmd.SetErr(&buf)
	c.rootCmd.SetArgs([]string{"--help"})
	c.Execute()

	output := buf.String()
	if !strings.Contains(output, "pvtr root command") {
		t.Errorf("expected output to contain 'pvtr root command', got: %s", output)
	}
	if !strings.Contains(output, "Available Commands:") {
		t.Errorf("expected output to contain 'Available Commands:', got: %s", output)
	}
}

func TestDefaultBinariesPath_NoHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", "")
	} else {
		t.Setenv("HOME", "")
	}
	path := defaultBinariesPath()
	expected := filepath.Join(".", ".privateer", "bin")
	if path != expected {
		t.Errorf("expected fallback %q, got %q", expected, path)
	}
}

func TestCLI_ExecuteExitCodes(t *testing.T) {
	t.Run("success returns TestPass", func(t *testing.T) {
		var buf bytes.Buffer
		c := newTestCLI(&buf, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.addVersionCmd()
		c.rootCmd.SetArgs([]string{"version"})
		if got := c.execute(); got != int(command.TestPass) {
			t.Errorf("expected exit code %d, got %d", int(command.TestPass), got)
		}
	})

	t.Run("generic error returns TestFail", func(t *testing.T) {
		var buf bytes.Buffer
		c := newTestCLI(&buf, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetErr(&bytes.Buffer{})
		c.rootCmd.AddCommand(&cobra.Command{
			Use: "fail",
			RunE: func(_ *cobra.Command, _ []string) error {
				return errors.New("boom")
			},
		})
		c.rootCmd.SetArgs([]string{"fail"})
		if got := c.execute(); got != int(command.TestFail) {
			t.Errorf("expected exit code %d, got %d", int(command.TestFail), got)
		}
	})

	t.Run("version output failure returns InternalError", func(t *testing.T) {
		c := newTestCLIWithWriter(&failingWriter{}, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetErr(&bytes.Buffer{})
		c.addVersionCmd()
		c.rootCmd.SetArgs([]string{"version"})
		if got := c.execute(); got != int(command.InternalError) {
			t.Errorf("expected exit code %d, got %d", int(command.InternalError), got)
		}
	})

	t.Run("env output failure returns InternalError", func(t *testing.T) {
		isolateEnvCmdConfig(t)
		c := newTestCLIWithWriter(&failingWriter{}, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetErr(&bytes.Buffer{})
		c.addEnvCmd()
		c.rootCmd.SetArgs([]string{"env"})
		if got := c.execute(); got != int(command.InternalError) {
			t.Errorf("expected exit code %d, got %d", int(command.InternalError), got)
		}
	})

	t.Run("foreign ExitCode error returns TestFail", func(t *testing.T) {
		var buf bytes.Buffer
		c := newTestCLI(&buf, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetErr(&bytes.Buffer{})
		c.rootCmd.AddCommand(&cobra.Command{
			Use: "foreign",
			RunE: func(_ *cobra.Command, _ []string) error {
				return foreignExitCodeError{code: 255}
			},
		})
		c.rootCmd.SetArgs([]string{"foreign"})
		if got := c.execute(); got != int(command.TestFail) {
			t.Errorf("expected exit code %d, got %d", int(command.TestFail), got)
		}
	})
}

type foreignExitCodeError struct{ code int }

func (e foreignExitCodeError) Error() string { return "child exited" }
func (e foreignExitCodeError) ExitCode() int { return e.code }

func TestCLI_RootHasEveryCommand(t *testing.T) {
	t.Cleanup(viper.Reset)
	root := NewCLI("", "", "").Root()
	if root == nil || root.Name() != "pvtr" {
		t.Fatalf("expected the pvtr root command, got %v", root)
	}
	for _, name := range []string{"run", "install", "list", "config"} {
		if c, _, err := root.Find([]string{name}); err != nil || c.Name() != name {
			t.Errorf("expected %s under the root, got %v, %v", name, c, err)
		}
	}
}
