package cmd

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func TestNewCLI_RegistersAllSubcommands(t *testing.T) {
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")

	expectedCommands := []string{
		"run",
		"env",
		"version",
		"list",
		"generate-plugin",
		"install",
		"publish",
		"login",
		"logout",
		"benchmark",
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
	if c.logger.GetLevel() != hclog.Debug {
		t.Errorf("expected logger level debug, got %v", c.logger.GetLevel())
	}
	if val := viper.GetString("loglevel"); val != "debug" {
		t.Errorf("expected config value 'debug' to be loaded by ReadConfig, got %q", val)
	}
}

func TestPersistentPreRun_EnvVarWithoutConfig(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "debug")
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	c := &CLI{}
	c.persistentPreRun(nil, []string{})

	if c.logger == nil {
		t.Fatal("expected logger to be initialized after persistentPreRun")
	}
	if c.logger.GetLevel() != hclog.Debug {
		t.Errorf("expected logger level debug from PVTR_LOGLEVEL without config file, got %v", c.logger.GetLevel())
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

func TestPersistentPreRun_NonRunSkipsTargetLogFileAndJSON(t *testing.T) {
	tmpDir := t.TempDir()
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	viper.Set("target", "mytarget")
	viper.Set("write", true)
	viper.Set("write-directory", tmpDir)
	viper.Set("output", "json")

	envCmd := &cobra.Command{Use: "env"}
	c := &CLI{}

	origStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create stderr pipe: %v", err)
	}
	os.Stderr = w
	defer func() { os.Stderr = origStderr }()

	c.persistentPreRun(envCmd, []string{})

	if c.logger == nil {
		_ = w.Close()
		t.Fatal("expected logger to be initialized after persistentPreRun")
	}

	c.logger.Error("non-json-check")
	_ = w.Close()
	os.Stderr = origStderr

	var logBuf bytes.Buffer
	if _, err := logBuf.ReadFrom(r); err != nil {
		t.Fatalf("failed to read captured stderr: %v", err)
	}
	_ = r.Close()

	logOut := strings.TrimSpace(logBuf.String())
	if !strings.Contains(logOut, "non-json-check") {
		t.Errorf("expected captured log output to contain 'non-json-check', got %q", logOut)
	}
	if strings.HasPrefix(logOut, "{") {
		t.Errorf("expected non-run command logger not to emit JSON, got %q", logOut)
	}

	logFilePath := filepath.Join(tmpDir, "mytarget", "mytarget.log")
	if _, err := os.Stat(logFilePath); !os.IsNotExist(err) {
		t.Errorf("expected non-run command not to create target log file %s, but it exists", logFilePath)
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
		t.Skip("HOME environment variable is not used on Windows")
	}
	t.Setenv("HOME", "")
	path := defaultBinariesPath()
	expected := filepath.Join(".", ".privateer", "bin")
	if path != expected {
		t.Errorf("expected fallback %q, got %q", expected, path)
	}
}
