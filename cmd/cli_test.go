package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/command/harness"
)

func TestNewCLI_RegistersAllSubcommands(t *testing.T) {
	t.Cleanup(viper.Reset)
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")

	expectedCommands := []string{
		"run",
		"env",
		"init",
		"version",
		"list",
		"search",
		"config",
		"generate-plugin",
		"install",
		"uninstall",
		"verify",
		"outdated",
		"info",
		"publish",
		"login",
		"logout",
		"benchmark",
		"doctor",
		"help",
		"completion",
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
	t.Cleanup(viper.Reset)
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
	if c.logger == nil {
		t.Fatal("expected logger to be non-nil after NewCLI, got nil")
	}
	c.logger.Trace("regression: logger must be safe to call before persistentPreRun")
}

func TestNewCLI_WriterIsNonNil(t *testing.T) {
	t.Cleanup(viper.Reset)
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
	useRunConfig(t)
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
			t.Errorf("runCmd.RunE panicked without persistentPreRun: %v", r)
		}
	}()
	if err := runCmd.RunE(runCmd, []string{}); err != nil {
		t.Errorf("expected nil error from runCmd.RunE, got: %v", err)
	}
}

// The harness flags (hub-url, autoinstall) are registered by the SDK, not by
// this repo, so nothing here fails to compile if the call is dropped — hence
// this check.
func TestNewCLI_RegistersHarnessFlags(t *testing.T) {
	t.Cleanup(viper.Reset)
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

// A run scoped to one target must leave that target's log file to the plugin,
// which opens and truncates it for itself, and still log as JSON when the
// results are JSON.
func TestPersistentPreRun_ScopedRunLeavesTargetLogFileToPlugin(t *testing.T) {
	tmpDir := t.TempDir()
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	viper.Set("target", "mytarget")
	viper.Set("write", true)
	viper.Set("write-directory", tmpDir)
	viper.Set("output", " JSON ")

	runCmd := &cobra.Command{Use: "run"}
	c := &CLI{}

	origStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create stderr pipe: %v", err)
	}
	os.Stderr = w
	defer func() { os.Stderr = origStderr }()

	c.persistentPreRun(runCmd, []string{})
	c.logger.Error("json-check")
	_ = w.Close()
	os.Stderr = origStderr

	var logBuf bytes.Buffer
	if _, err := logBuf.ReadFrom(r); err != nil {
		t.Fatalf("failed to read captured stderr: %v", err)
	}
	_ = r.Close()

	var line map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(logBuf.Bytes()), &line); err != nil || line["@message"] != "json-check" {
		t.Errorf("expected run logger to write JSON to stderr when output is json, got %q", logBuf.String())
	}

	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("expected run not to create anything in the write directory, the plugin's log included; found %s", entries[0].Name())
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
	t.Cleanup(viper.Reset)
	var buf bytes.Buffer
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
	c.rootCmd.SetOut(&buf)
	c.rootCmd.SetErr(&buf)
	c.rootCmd.SetArgs([]string{"--help"})
	c.Execute()

	output := buf.String()
	if !strings.Contains(output, "pvtr is a validation framework") {
		t.Errorf("expected output to contain 'pvtr is a validation framework', got: %s", output)
	}
	if !strings.Contains(output, "Available Commands:") {
		t.Errorf("expected output to contain 'Available Commands:', got: %s", output)
	}
}

func TestExitCodeError(t *testing.T) {
	baseErr := errors.New("bad input")
	wrapped := newBadUsageError(baseErr)

	if wrapped.Error() != "bad input" {
		t.Errorf("expected Error() 'bad input', got %q", wrapped.Error())
	}
	if !errors.Is(wrapped, baseErr) {
		t.Error("expected errors.Is to match wrapped error")
	}

	var extracted *exitCodeError
	if !errors.As(wrapped, &extracted) {
		t.Fatal("expected errors.As to extract *exitCodeError")
	}
	if extracted.ExitCode() != int(command.BadUsage) {
		t.Errorf("expected code %d, got %d", int(command.BadUsage), extracted.ExitCode())
	}
	if extracted.isSilent() {
		t.Error("expected BadUsage error not to be marked silent")
	}

	internalErr := newInternalError("boom: %w", baseErr)
	if !errors.As(internalErr, &extracted) || extracted.ExitCode() != int(command.InternalError) {
		t.Errorf("expected InternalError code %d, got %v", int(command.InternalError), internalErr)
	}
	if !errors.Is(internalErr, baseErr) {
		t.Error("expected newInternalError to wrap underlying error")
	}

	silentErr := newSilentExitError(int(command.NoTests))
	if !errors.As(silentErr, &extracted) || extracted.ExitCode() != int(command.NoTests) {
		t.Errorf("expected NoTests code %d, got %v", int(command.NoTests), silentErr)
	}
	if !extracted.isSilent() {
		t.Error("expected newSilentExitError to be marked silent")
	}
	if silentErr.Error() != "command exited with code 5" {
		t.Errorf("expected fallback Error() message, got %q", silentErr.Error())
	}
	if extracted.Unwrap() != nil {
		t.Errorf("expected nil Unwrap(), got %v", extracted.Unwrap())
	}
}

func TestCLI_ExecuteExitCodes(t *testing.T) {
	tests := []struct {
		name            string
		args            []string
		runExitCode     int
		addCmd          *cobra.Command
		wantCode        int
		wantErrContain  string
		wantUsageOut    bool
		wantEmptyOutput bool
	}{
		{
			name:            "successful execution",
			args:            []string{"run"},
			runExitCode:     int(command.TestPass),
			wantCode:        int(command.TestPass),
			wantEmptyOutput: true,
		},
		{
			name:            "test failure",
			args:            []string{"run"},
			runExitCode:     int(command.TestFail),
			wantCode:        int(command.TestFail),
			wantEmptyOutput: true,
		},
		{
			name:            "aborted",
			args:            []string{"run"},
			runExitCode:     int(command.Aborted),
			wantCode:        int(command.Aborted),
			wantEmptyOutput: true,
		},
		{
			name:            "internal error",
			args:            []string{"run"},
			runExitCode:     int(command.InternalError),
			wantCode:        int(command.InternalError),
			wantEmptyOutput: true,
		},
		{
			name:            "bad usage from harness",
			args:            []string{"run"},
			runExitCode:     int(command.BadUsage),
			wantCode:        int(command.BadUsage),
			wantEmptyOutput: true,
		},
		{
			name:            "no tests from harness",
			args:            []string{"run"},
			runExitCode:     int(command.NoTests),
			wantCode:        int(command.NoTests),
			wantEmptyOutput: true,
		},
		{
			name:           "unknown flag maps to BadUsage",
			args:           []string{"run", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on run maps to BadUsage",
			args:           []string{"run", "unexpected-arg"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "unexpected-arg" for "pvtr run"`,
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on generate-plugin maps to BadUsage",
			args:           []string{"generate-plugin", "unexpected-arg"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "unexpected-arg" for "pvtr generate-plugin"`,
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on env maps to BadUsage",
			args:           []string{"env", "unexpected-arg"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "unexpected-arg" for "pvtr env"`,
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on version maps to BadUsage",
			args:           []string{"version", "unexpected-arg"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "unexpected-arg" for "pvtr version"`,
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on doctor maps to BadUsage",
			args:           []string{"doctor", "extra"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "extra" for "pvtr doctor"`,
			wantUsageOut:   true,
		},
		{
			name:           "too many positional arguments on init maps to BadUsage",
			args:           []string{"init", "a.yml", "b.yml"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "accepts at most 1 arg(s), received 2",
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on config validate maps to BadUsage",
			args:           []string{"config", "validate", "extra"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "extra" for "pvtr config validate"`,
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on config parent maps to BadUsage",
			args:           []string{"config", "extra"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "extra" for "pvtr config"`,
			wantUsageOut:   true,
		},
		{
			name:           "too many positional arguments on install maps to BadUsage",
			args:           []string{"install", "a", "b"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "accepts at most 1 arg(s), received 2",
			wantUsageOut:   true,
		},
		{
			name:           "coordinate with --local on install maps to BadUsage",
			args:           []string{"install", "acme/scanner", "--local", "./scanner"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "a plugin coordinate cannot be used with --local or --from-config",
			wantUsageOut:   true,
		},
		{
			name:           "coordinate with --from-config on install maps to BadUsage",
			args:           []string{"install", "acme/scanner", "--from-config"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "a plugin coordinate cannot be used with --local or --from-config",
			wantUsageOut:   true,
		},
		{
			name:           "--local with --from-config on install maps to BadUsage",
			args:           []string{"install", "--local", "./scanner", "--from-config"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "--local and --from-config cannot be used together",
			wantUsageOut:   true,
		},
		{
			name:           "missing positional argument on uninstall maps to BadUsage",
			args:           []string{"uninstall"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "accepts 1 arg(s), received 0",
			wantUsageOut:   true,
		},
		{
			name:           "too many positional arguments on uninstall maps to BadUsage",
			args:           []string{"uninstall", "a", "b"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "accepts 1 arg(s), received 2",
			wantUsageOut:   true,
		},
		{
			name:           "missing positional argument on info maps to BadUsage",
			args:           []string{"info"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "accepts 1 arg(s), received 0",
		},
		{
			name:           "too many positional arguments on info maps to BadUsage",
			args:           []string{"info", "a", "b"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "accepts 1 arg(s), received 2",
		},
		{
			name:           "unknown flag on verify maps to BadUsage",
			args:           []string{"verify", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on outdated maps to BadUsage",
			args:           []string{"outdated", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
		},
		{
			name:           "unknown flag on search maps to BadUsage",
			args:           []string{"search", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
		},
		{
			name:           "unknown flag on env maps to BadUsage",
			args:           []string{"env", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on version maps to BadUsage",
			args:           []string{"version", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on doctor maps to BadUsage",
			args:           []string{"doctor", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on init maps to BadUsage",
			args:           []string{"init", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on config validate maps to BadUsage",
			args:           []string{"config", "validate", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on generate-plugin maps to BadUsage",
			args:           []string{"generate-plugin", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on list maps to BadUsage",
			args:           []string{"list", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on install maps to BadUsage",
			args:           []string{"install", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on uninstall maps to BadUsage",
			args:           []string{"uninstall", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on info maps to BadUsage",
			args:           []string{"info", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
		},
		{
			name:           "unknown flag on publish maps to BadUsage",
			args:           []string{"publish", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on login maps to BadUsage",
			args:           []string{"login", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on logout maps to BadUsage",
			args:           []string{"logout", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on benchmark maps to BadUsage",
			args:           []string{"benchmark", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on config maps to BadUsage",
			args:           []string{"config", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
			wantUsageOut:   true,
		},
		{
			name:           "unknown flag on update maps to BadUsage",
			args:           []string{"update", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
		},
		{
			name:           "missing positional argument on benchmark maps to BadUsage",
			args:           []string{"benchmark"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "accepts 1 arg(s), received 0",
			wantUsageOut:   true,
		},
		{
			name:           "too many positional arguments on benchmark maps to BadUsage",
			args:           []string{"benchmark", "a", "b"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "accepts 1 arg(s), received 2",
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on list maps to BadUsage",
			args:           []string{"list", "extra"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "extra" for "pvtr list"`,
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on login maps to BadUsage",
			args:           []string{"login", "extra"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "extra" for "pvtr login"`,
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on logout maps to BadUsage",
			args:           []string{"logout", "extra"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "extra" for "pvtr logout"`,
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on publish maps to BadUsage",
			args:           []string{"publish", "extra"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "extra" for "pvtr publish"`,
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on completion bash maps to BadUsage",
			args:           []string{"completion", "bash", "extra"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "extra" for "pvtr completion bash"`,
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on completion zsh maps to BadUsage",
			args:           []string{"completion", "zsh", "extra"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "extra" for "pvtr completion zsh"`,
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on completion fish maps to BadUsage",
			args:           []string{"completion", "fish", "extra"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "extra" for "pvtr completion fish"`,
			wantUsageOut:   true,
		},
		{
			name:           "unexpected positional argument on completion powershell maps to BadUsage",
			args:           []string{"completion", "powershell", "extra"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "extra" for "pvtr completion powershell"`,
			wantUsageOut:   true,
		},
		{
			name:           "unknown root command maps to BadUsage",
			args:           []string{"foo"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "foo" for "pvtr"`,
			wantUsageOut:   true,
		},
		{
			name:           "unknown root command preserves typo suggestions",
			args:           []string{"doctr"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "Did you mean this?",
			wantUsageOut:   true,
		},
		{
			name:           "mutually exclusive flag group on list maps to BadUsage",
			args:           []string{"list", "--all", "--installed"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "were all set",
			wantUsageOut:   true,
		},
		{
			name: "missing required flag maps to BadUsage",
			args: []string{"reqcmd"},
			addCmd: func() *cobra.Command {
				cmd := &cobra.Command{
					Use: "reqcmd",
					RunE: func(_ *cobra.Command, _ []string) error {
						return nil
					},
				}
				cmd.Flags().String("target", "", "required flag")
				_ = cmd.MarkFlagRequired("target")
				return cmd
			}(),
			wantCode:       int(command.BadUsage),
			wantErrContain: `required flag(s) "target" not set`,
			wantUsageOut:   true,
		},
		{
			name: "SDK ExitCodeError BadUsage propagates code and respects Usage",
			args: []string{"sdk-bad-usage"},
			addCmd: &cobra.Command{
				Use: "sdk-bad-usage",
				RunE: func(_ *cobra.Command, _ []string) error {
					return &harness.ExitCodeError{
						Code: int(command.BadUsage),
						Err:  errors.New("sdk bad usage"),
					}
				},
			},
			wantCode:       int(command.BadUsage),
			wantErrContain: "sdk bad usage",
			wantUsageOut:   true,
		},
		{
			name: "SDK ExitCodeError with SilenceUsage suppresses usage",
			args: []string{"sdk-bad-usage-silent"},
			addCmd: &cobra.Command{
				Use:          "sdk-bad-usage-silent",
				SilenceUsage: true,
				RunE: func(_ *cobra.Command, _ []string) error {
					return &harness.ExitCodeError{
						Code: int(command.BadUsage),
						Err:  errors.New("sdk silent bad usage"),
					}
				},
			},
			wantCode:       int(command.BadUsage),
			wantErrContain: "sdk silent bad usage",
			wantUsageOut:   false,
		},
		{
			name: "SDK ExitCodeError InternalError propagates code 3",
			args: []string{"sdk-internal"},
			addCmd: &cobra.Command{
				Use:          "sdk-internal",
				SilenceUsage: true,
				RunE: func(_ *cobra.Command, _ []string) error {
					return &harness.ExitCodeError{
						Code: int(command.InternalError),
						Err:  errors.New("sdk internal failure"),
					}
				},
			},
			wantCode:       int(command.InternalError),
			wantErrContain: "sdk internal failure",
			wantUsageOut:   false,
		},
		{
			name: "wrapped SDK ExitCodeError propagates code 3",
			args: []string{"sdk-wrapped"},
			addCmd: &cobra.Command{
				Use:          "sdk-wrapped",
				SilenceUsage: true,
				RunE: func(_ *cobra.Command, _ []string) error {
					return fmt.Errorf("outer context: %w", &harness.ExitCodeError{
						Code: int(command.InternalError),
						Err:  errors.New("wrapped sdk failure"),
					})
				},
			},
			wantCode:       int(command.InternalError),
			wantErrContain: "wrapped sdk failure",
			wantUsageOut:   false,
		},
		{
			name: "generic non-typed execution error exits 1",
			args: []string{"failing"},
			addCmd: &cobra.Command{
				Use: "failing",
				RunE: func(_ *cobra.Command, _ []string) error {
					return errors.New("generic failure")
				},
			},
			wantCode:       int(command.TestFail),
			wantErrContain: "generic failure",
		},
		{
			name: "foreign ExitCode error returns TestFail",
			args: []string{"foreign"},
			addCmd: &cobra.Command{
				Use: "foreign",
				RunE: func(_ *cobra.Command, _ []string) error {
					return foreignExitCodeError{code: 255}
				},
			},
			wantCode:       int(command.TestFail),
			wantErrContain: "child exited",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmpHome := t.TempDir()
			t.Setenv("HOME", tmpHome)
			t.Setenv("USERPROFILE", tmpHome)
			t.Setenv("PVTR_LOGLEVEL", "")
			if len(tc.args) > 0 && tc.args[0] == "run" {
				useRunConfig(t)
			}
			t.Cleanup(viper.Reset)
			origLogWriter := log.Writer()
			t.Cleanup(func() { log.SetOutput(origLogWriter) })

			origRunFn := runFn
			defer func() { runFn = origRunFn }()
			runFn = func(_ context.Context, _ *CLI) int {
				return tc.runExitCode
			}

			var outBuf, errBuf bytes.Buffer
			c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
			if tc.addCmd != nil {
				c.rootCmd.AddCommand(tc.addCmd)
				wrapCommandValidation(tc.addCmd)
			}
			c.rootCmd.SetOut(&outBuf)
			c.rootCmd.SetErr(&errBuf)
			c.rootCmd.SetArgs(tc.args)

			gotCode := c.execute()
			if gotCode != tc.wantCode {
				t.Errorf("execute() = %d, want %d (out: %q, err: %q)", gotCode, tc.wantCode, outBuf.String(), errBuf.String())
			}

			if tc.wantEmptyOutput {
				if outBuf.Len() != 0 {
					t.Errorf("expected empty stdout, got %q", outBuf.String())
				}
				if errBuf.Len() != 0 {
					t.Errorf("expected empty stderr, got %q", errBuf.String())
				}
			}
			if tc.wantErrContain != "" && !strings.Contains(errBuf.String(), tc.wantErrContain) {
				t.Errorf("expected stderr to contain %q, got %q", tc.wantErrContain, errBuf.String())
			}
			if tc.wantUsageOut {
				if !strings.Contains(outBuf.String(), "Usage:") {
					t.Errorf("expected stdout to contain usage output, got %q", outBuf.String())
				}
			} else if strings.Contains(outBuf.String(), "Usage:") || strings.Contains(errBuf.String(), "Usage:") {
				t.Errorf("expected no usage output, got out=%q err=%q", outBuf.String(), errBuf.String())
			}
		})
	}

	t.Run("version success returns TestPass", func(t *testing.T) {
		var buf bytes.Buffer
		c := newTestCLI(&buf, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.addVersionCmd()
		c.rootCmd.SetArgs([]string{"version"})
		if got := c.execute(); got != int(command.TestPass) {
			t.Errorf("expected exit code %d, got %d", int(command.TestPass), got)
		}
	})

	t.Run("version output failure returns InternalError", func(t *testing.T) {
		var errBuf bytes.Buffer
		c := newTestCLIWithWriter(&failingWriter{}, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetErr(&errBuf)
		c.addVersionCmd()
		c.rootCmd.SetArgs([]string{"version"})
		if got := c.execute(); got != int(command.InternalError) {
			t.Errorf("expected exit code %d, got %d", int(command.InternalError), got)
		}
		if !strings.Contains(errBuf.String(), "writing version output") {
			t.Errorf("expected stderr to contain error, got %q", errBuf.String())
		}
	})

	t.Run("env output failure returns InternalError", func(t *testing.T) {
		isolateEnvCmdConfig(t)
		var errBuf bytes.Buffer
		c := newTestCLIWithWriter(&failingWriter{}, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetErr(&errBuf)
		c.addEnvCmd()
		c.rootCmd.SetArgs([]string{"env"})
		if got := c.execute(); got != int(command.InternalError) {
			t.Errorf("expected exit code %d, got %d", int(command.InternalError), got)
		}
		if !strings.Contains(errBuf.String(), "writing env output") {
			t.Errorf("expected stderr to contain error, got %q", errBuf.String())
		}
	})

	t.Run("doctor output failure returns InternalError", func(t *testing.T) {
		doctorEnv(t)
		var errBuf bytes.Buffer
		c := newTestCLIWithWriter(&failingWriter{}, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetErr(&errBuf)
		c.addDoctorCmd()
		c.rootCmd.SetArgs([]string{"doctor", "--offline"})
		if got := c.execute(); got != int(command.InternalError) {
			t.Errorf("expected exit code %d, got %d", int(command.InternalError), got)
		}
		if !strings.Contains(errBuf.String(), "writing doctor output") {
			t.Errorf("expected stderr to contain error, got %q", errBuf.String())
		}
	})

	t.Run("config validate output failure returns InternalError", func(t *testing.T) {
		loadConfig(t, "targets:\n  a:\n    plugin: acme/a\n"+validPolicy,
			pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))
		var errBuf bytes.Buffer
		c := newTestCLIWithWriter(io.Discard, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetOut(&failingWriter{})
		c.rootCmd.SetErr(&errBuf)
		c.addConfigCmd()
		c.rootCmd.SetArgs([]string{"config", "validate"})
		if got := c.execute(); got != int(command.InternalError) {
			t.Errorf("expected exit code %d, got %d", int(command.InternalError), got)
		}
		if !strings.Contains(errBuf.String(), "writing validation report") {
			t.Errorf("expected stderr to contain error, got %q", errBuf.String())
		}
	})

	t.Run("init output failure returns InternalError", func(t *testing.T) {
		t.Chdir(t.TempDir())
		t.Cleanup(viper.Reset)
		var errBuf bytes.Buffer
		c := newTestCLIWithWriter(&failingWriter{}, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetOut(&failingWriter{})
		c.rootCmd.SetErr(&errBuf)
		c.addInitCmd()
		c.rootCmd.SetArgs([]string{"init", initStdoutPath, "-p", "a/x"})
		if got := c.execute(); got != int(command.InternalError) {
			t.Errorf("expected exit code %d, got %d", int(command.InternalError), got)
		}
		if !strings.Contains(errBuf.String(), "writing config") {
			t.Errorf("expected stderr to contain error, got %q", errBuf.String())
		}
	})

	t.Run("bare root command displays help and returns TestPass", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		t.Setenv("USERPROFILE", tmpHome)
		t.Setenv("PVTR_LOGLEVEL", "")
		t.Cleanup(viper.Reset)
		origLogWriter := log.Writer()
		t.Cleanup(func() { log.SetOutput(origLogWriter) })

		var outBuf, errBuf bytes.Buffer
		c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetOut(&outBuf)
		c.rootCmd.SetErr(&errBuf)
		c.rootCmd.SetArgs([]string{})

		if got := c.execute(); got != int(command.TestPass) {
			t.Errorf("execute() = %d, want %d (out=%q err=%q)", got, int(command.TestPass), outBuf.String(), errBuf.String())
		}
		if !strings.Contains(outBuf.String(), "Available Commands:") {
			t.Errorf("expected help output on stdout, got %q", outBuf.String())
		}
		if errBuf.Len() != 0 {
			t.Errorf("expected empty stderr, got %q", errBuf.String())
		}
	})

	t.Run("config parent command displays help and returns TestPass", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		t.Setenv("USERPROFILE", tmpHome)
		t.Setenv("PVTR_LOGLEVEL", "")
		t.Cleanup(viper.Reset)
		origLogWriter := log.Writer()
		t.Cleanup(func() { log.SetOutput(origLogWriter) })

		var outBuf, errBuf bytes.Buffer
		c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetOut(&outBuf)
		c.rootCmd.SetErr(&errBuf)
		c.rootCmd.SetArgs([]string{"config"})

		if got := c.execute(); got != int(command.TestPass) {
			t.Errorf("execute() = %d, want %d (out=%q err=%q)", got, int(command.TestPass), outBuf.String(), errBuf.String())
		}
		if !strings.Contains(outBuf.String(), "Usage:") {
			t.Errorf("expected help output on stdout, got %q", outBuf.String())
		}
		if errBuf.Len() != 0 {
			t.Errorf("expected empty stderr, got %q", errBuf.String())
		}
	})

	t.Run("bare completion command displays help and returns TestPass", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		t.Setenv("USERPROFILE", tmpHome)
		t.Setenv("PVTR_LOGLEVEL", "")
		t.Cleanup(viper.Reset)
		origLogWriter := log.Writer()
		t.Cleanup(func() { log.SetOutput(origLogWriter) })

		var outBuf, errBuf bytes.Buffer
		c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetOut(&outBuf)
		c.rootCmd.SetErr(&errBuf)
		c.rootCmd.SetArgs([]string{"completion"})

		if got := c.execute(); got != int(command.TestPass) {
			t.Errorf("execute() = %d, want %d (out=%q err=%q)", got, int(command.TestPass), outBuf.String(), errBuf.String())
		}
		if !strings.Contains(outBuf.String(), "Available Commands:") {
			t.Errorf("expected completion help on stdout, got %q", outBuf.String())
		}
		if errBuf.Len() != 0 {
			t.Errorf("expected empty stderr, got %q", errBuf.String())
		}
	})

	captureStdout := func(t *testing.T, fn func() int) (int, string) {
		t.Helper()
		origStdout := os.Stdout
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe() failed: %v", err)
		}
		os.Stdout = w
		restored := false
		restore := func() {
			if !restored {
				os.Stdout = origStdout
				restored = true
			}
		}
		t.Cleanup(func() {
			restore()
			_ = w.Close()
			_ = r.Close()
		})

		done := make(chan string, 1)
		go func() {
			var buf bytes.Buffer
			_, _ = io.Copy(&buf, r)
			done <- buf.String()
		}()

		code := fn()
		_ = w.Close()
		restore()
		out := <-done
		_ = r.Close()
		return code, out
	}

	for _, shellCase := range []struct {
		args           []string
		wantContains   []string
		wantNotContain string
	}{
		{
			args:           []string{"completion", "bash"},
			wantContains:   []string{"__start_pvtr", " __complete "},
			wantNotContain: "__completeNoDesc",
		},
		{
			args:           []string{"completion", "bash", "--no-descriptions"},
			wantContains:   []string{"__start_pvtr", " __completeNoDesc "},
			wantNotContain: " __complete ",
		},
		{args: []string{"completion", "zsh"}, wantContains: []string{"#compdef pvtr"}},
		{args: []string{"completion", "fish"}, wantContains: []string{"complete -c pvtr"}},
		{args: []string{"completion", "powershell"}, wantContains: []string{"Register-ArgumentCompleter"}},
	} {
		t.Run("successful "+strings.Join(shellCase.args, " "), func(t *testing.T) {
			tmpHome := t.TempDir()
			t.Setenv("HOME", tmpHome)
			t.Setenv("USERPROFILE", tmpHome)
			t.Setenv("PVTR_LOGLEVEL", "")
			t.Cleanup(viper.Reset)
			origLogWriter := log.Writer()
			t.Cleanup(func() { log.SetOutput(origLogWriter) })

			var errBuf bytes.Buffer
			got, stdout := captureStdout(t, func() int {
				c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
				c.rootCmd.SetErr(&errBuf)
				c.rootCmd.SetArgs(shellCase.args)
				return c.execute()
			})
			if got != int(command.TestPass) {
				t.Errorf("execute() = %d, want %d (out=%q err=%q)", got, int(command.TestPass), stdout, errBuf.String())
			}
			for _, want := range shellCase.wantContains {
				if !strings.Contains(stdout, want) {
					t.Errorf("expected stdout to contain %q, got %q", want, stdout)
				}
			}
			if shellCase.wantNotContain != "" && strings.Contains(stdout, shellCase.wantNotContain) {
				t.Errorf("expected stdout not to contain %q, got %q", shellCase.wantNotContain, stdout)
			}
			if errBuf.Len() != 0 {
				t.Errorf("expected empty stderr, got %q", errBuf.String())
			}
		})
	}

	t.Run("bare help command displays help and returns TestPass", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		t.Setenv("USERPROFILE", tmpHome)
		t.Setenv("PVTR_LOGLEVEL", "")
		t.Cleanup(viper.Reset)
		origLogWriter := log.Writer()
		t.Cleanup(func() { log.SetOutput(origLogWriter) })

		var outBuf, errBuf bytes.Buffer
		c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetOut(&outBuf)
		c.rootCmd.SetErr(&errBuf)
		c.rootCmd.SetArgs([]string{"help"})

		if got := c.execute(); got != int(command.TestPass) {
			t.Errorf("execute() = %d, want %d (out=%q err=%q)", got, int(command.TestPass), outBuf.String(), errBuf.String())
		}
		if !strings.Contains(outBuf.String(), "Available Commands:") {
			t.Errorf("expected help output on stdout, got %q", outBuf.String())
		}
		if errBuf.Len() != 0 {
			t.Errorf("expected empty stderr, got %q", errBuf.String())
		}
	})

	t.Run("help for existing subcommand displays subcommand help and returns TestPass", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		t.Setenv("USERPROFILE", tmpHome)
		t.Setenv("PVTR_LOGLEVEL", "")
		t.Cleanup(viper.Reset)
		origLogWriter := log.Writer()
		t.Cleanup(func() { log.SetOutput(origLogWriter) })

		var outBuf, errBuf bytes.Buffer
		c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetOut(&outBuf)
		c.rootCmd.SetErr(&errBuf)
		c.rootCmd.SetArgs([]string{"help", "version"})

		if got := c.execute(); got != int(command.TestPass) {
			t.Errorf("execute() = %d, want %d (out=%q err=%q)", got, int(command.TestPass), outBuf.String(), errBuf.String())
		}
		if !strings.Contains(outBuf.String(), "pvtr version [flags]") {
			t.Errorf("expected version help output on stdout, got %q", outBuf.String())
		}
		if errBuf.Len() != 0 {
			t.Errorf("expected empty stderr, got %q", errBuf.String())
		}
	})

	// An unknown shell or help topic must fail with nothing on stdout, so
	// `pvtr completion zhs > _pvtr` does not save the help text as a script.
	for _, badCase := range []struct {
		args           []string
		wantErrContain string
	}{
		{args: []string{"completion", "ksh"}, wantErrContain: `unknown command "ksh" for "pvtr completion"`},
		{args: []string{"completion", "zhs"}, wantErrContain: `unknown command "zhs" for "pvtr completion"`},
		{args: []string{"help", "nosuch"}, wantErrContain: `unknown command "nosuch" for "pvtr"`},
		{args: []string{"help", "doctr"}, wantErrContain: "Did you mean this?"},
		{args: []string{"help", "config", "nosuch"}, wantErrContain: `unknown command "nosuch" for "pvtr config"`},
	} {
		t.Run(strings.Join(badCase.args, " ")+" maps to BadUsage", func(t *testing.T) {
			tmpHome := t.TempDir()
			t.Setenv("HOME", tmpHome)
			t.Setenv("USERPROFILE", tmpHome)
			t.Setenv("PVTR_LOGLEVEL", "")
			t.Cleanup(viper.Reset)
			origLogWriter := log.Writer()
			t.Cleanup(func() { log.SetOutput(origLogWriter) })

			var errBuf bytes.Buffer
			got, stdout := captureStdout(t, func() int {
				c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
				c.rootCmd.SetErr(&errBuf)
				c.rootCmd.SetArgs(badCase.args)
				return c.execute()
			})
			if got != int(command.BadUsage) {
				t.Errorf("execute() = %d, want %d (out=%q err=%q)", got, int(command.BadUsage), stdout, errBuf.String())
			}
			if !strings.Contains(errBuf.String(), badCase.wantErrContain) {
				t.Errorf("expected stderr to contain %q, got %q", badCase.wantErrContain, errBuf.String())
			}
			if stdout != "" {
				t.Errorf("expected empty stdout, got %q", stdout)
			}
		})
	}

	t.Run("completion without a shell displays help and returns TestPass", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		t.Setenv("USERPROFILE", tmpHome)
		t.Setenv("PVTR_LOGLEVEL", "")
		t.Cleanup(viper.Reset)
		origLogWriter := log.Writer()
		t.Cleanup(func() { log.SetOutput(origLogWriter) })

		var outBuf, errBuf bytes.Buffer
		c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetOut(&outBuf)
		c.rootCmd.SetErr(&errBuf)
		c.rootCmd.SetArgs([]string{"completion"})

		if got := c.execute(); got != int(command.TestPass) {
			t.Errorf("execute() = %d, want %d (out=%q err=%q)", got, int(command.TestPass), outBuf.String(), errBuf.String())
		}
		if !strings.Contains(outBuf.String(), "Available Commands:") || !strings.Contains(outBuf.String(), "powershell") {
			t.Errorf("expected completion help on stdout, got %q", outBuf.String())
		}
		if errBuf.Len() != 0 {
			t.Errorf("expected empty stderr, got %q", errBuf.String())
		}
	})

	t.Run("help for a nested command displays its help and returns TestPass", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		t.Setenv("USERPROFILE", tmpHome)
		t.Setenv("PVTR_LOGLEVEL", "")
		t.Cleanup(viper.Reset)
		origLogWriter := log.Writer()
		t.Cleanup(func() { log.SetOutput(origLogWriter) })

		var outBuf, errBuf bytes.Buffer
		c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetOut(&outBuf)
		c.rootCmd.SetErr(&errBuf)
		c.rootCmd.SetArgs([]string{"help", "completion", "bash"})

		if got := c.execute(); got != int(command.TestPass) {
			t.Errorf("execute() = %d, want %d (out=%q err=%q)", got, int(command.TestPass), outBuf.String(), errBuf.String())
		}
		if !strings.Contains(outBuf.String(), "pvtr completion bash") {
			t.Errorf("expected completion bash help on stdout, got %q", outBuf.String())
		}
		if errBuf.Len() != 0 {
			t.Errorf("expected empty stderr, got %q", errBuf.String())
		}
	})
}

func TestWrapCommandValidation_PreservesPreRunHooksAndOrder(t *testing.T) {
	setupCLI := func(t *testing.T, sub *cobra.Command) (*CLI, *bytes.Buffer, *bytes.Buffer) {
		t.Helper()
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		t.Setenv("USERPROFILE", tmpHome)
		t.Setenv("PVTR_LOGLEVEL", "")
		t.Cleanup(viper.Reset)
		origLogWriter := log.Writer()
		t.Cleanup(func() { log.SetOutput(origLogWriter) })

		var outBuf, errBuf bytes.Buffer
		c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.AddCommand(sub)
		wrapCommandValidation(sub)
		c.rootCmd.SetOut(&outBuf)
		c.rootCmd.SetErr(&errBuf)
		return c, &outBuf, &errBuf
	}

	t.Run("preserves PreRun order and still validates required flags", func(t *testing.T) {
		newWithPreRun := func(order *[]string) *cobra.Command {
			cmd := &cobra.Command{
				Use: "with-prerun",
				PreRun: func(_ *cobra.Command, _ []string) {
					*order = append(*order, "PreRun")
				},
				RunE: func(_ *cobra.Command, _ []string) error {
					*order = append(*order, "RunE")
					return nil
				},
			}
			cmd.Flags().String("target", "", "required flag")
			_ = cmd.MarkFlagRequired("target")
			return cmd
		}

		var order []string
		c, outBuf, errBuf := setupCLI(t, newWithPreRun(&order))
		c.rootCmd.SetArgs([]string{"with-prerun", "--target", "ok"})
		if code := c.execute(); code != int(command.TestPass) {
			t.Fatalf("execute() = %d, want %d (out=%q err=%q)", code, int(command.TestPass), outBuf.String(), errBuf.String())
		}
		if strings.Join(order, ",") != "PreRun,RunE" {
			t.Errorf("execution order = %v, want [PreRun RunE]", order)
		}

		order = nil
		c2, outBuf2, errBuf2 := setupCLI(t, newWithPreRun(&order))
		c2.rootCmd.SetArgs([]string{"with-prerun"})
		if code := c2.execute(); code != int(command.BadUsage) {
			t.Fatalf("missing flag execute() = %d, want %d (out=%q err=%q)", code, int(command.BadUsage), outBuf2.String(), errBuf2.String())
		}
		if strings.Join(order, ",") != "PreRun" {
			t.Errorf("expected PreRun to run before ValidateRequiredFlags, got order %v", order)
		}
		if !strings.Contains(errBuf2.String(), `required flag(s) "target" not set`) {
			t.Errorf("expected required flag error on stderr, got %q", errBuf2.String())
		}
		if !strings.Contains(outBuf2.String(), "Usage:") {
			t.Errorf("expected usage output on stdout, got %q", outBuf2.String())
		}
	})

	t.Run("preserves PreRunE order and propagates non-BadUsage errors", func(t *testing.T) {
		var order []string
		shouldFail := false
		sub := &cobra.Command{
			Use: "with-prerune",
			PreRunE: func(_ *cobra.Command, _ []string) error {
				order = append(order, "PreRunE")
				if shouldFail {
					return errors.New("hook failed")
				}
				return nil
			},
			RunE: func(_ *cobra.Command, _ []string) error {
				order = append(order, "RunE")
				return nil
			},
		}

		c, outBuf, errBuf := setupCLI(t, sub)
		c.rootCmd.SetArgs([]string{"with-prerune"})
		if code := c.execute(); code != int(command.TestPass) {
			t.Fatalf("success execute() = %d, want %d (out=%q err=%q)", code, int(command.TestPass), outBuf.String(), errBuf.String())
		}
		if strings.Join(order, ",") != "PreRunE,RunE" {
			t.Errorf("execution order = %v, want [PreRunE RunE]", order)
		}

		order = nil
		shouldFail = true
		outBuf.Reset()
		errBuf.Reset()
		c.rootCmd.SetArgs([]string{"with-prerune"})
		if code := c.execute(); code != int(command.TestFail) {
			t.Fatalf("execute() = %d, want %d (out=%q err=%q)", code, int(command.TestFail), outBuf.String(), errBuf.String())
		}
		if strings.Join(order, ",") != "PreRunE" {
			t.Errorf("execution order = %v, want [PreRunE]", order)
		}
		if !strings.Contains(errBuf.String(), "hook failed") {
			t.Errorf("expected hook error on stderr, got %q", errBuf.String())
		}
		if strings.Contains(outBuf.String(), "Usage:") || strings.Contains(errBuf.String(), "Usage:") {
			t.Errorf("expected no usage output for generic hook error, got out=%q err=%q", outBuf.String(), errBuf.String())
		}
	})

	t.Run("propagates SDK ExitCodeError from PreRunE", func(t *testing.T) {
		sub := &cobra.Command{
			Use:          "with-prerune-sdk",
			SilenceUsage: true,
			PreRunE: func(_ *cobra.Command, _ []string) error {
				return &harness.ExitCodeError{
					Code: int(command.InternalError),
					Err:  errors.New("sdk prerun failure"),
				}
			},
			RunE: func(_ *cobra.Command, _ []string) error {
				return nil
			},
		}

		c, outBuf, errBuf := setupCLI(t, sub)
		c.rootCmd.SetArgs([]string{"with-prerune-sdk"})
		if code := c.execute(); code != int(command.InternalError) {
			t.Fatalf("execute() = %d, want %d (out=%q err=%q)", code, int(command.InternalError), outBuf.String(), errBuf.String())
		}
		if !strings.Contains(errBuf.String(), "sdk prerun failure") {
			t.Errorf("expected SDK PreRunE error on stderr, got %q", errBuf.String())
		}
		if strings.Contains(outBuf.String(), "Usage:") || strings.Contains(errBuf.String(), "Usage:") {
			t.Errorf("expected no usage output when SilenceUsage is true, got out=%q err=%q", outBuf.String(), errBuf.String())
		}
	})
}

func TestBadUsageArgs_PreservesSDKExitCodeError(t *testing.T) {
	sdkErr := &harness.ExitCodeError{
		Code: int(command.InternalError),
		Err:  errors.New("sdk validator internal failure"),
	}
	wrapped := badUsageArgs(func(_ *cobra.Command, _ []string) error {
		return sdkErr
	})

	err := wrapped(&cobra.Command{Use: "dummy"}, nil)
	if !errors.Is(err, sdkErr) {
		t.Fatalf("expected original error to be preserved, got %v", err)
	}
	var exitErr *exitCodeError
	if errors.As(err, &exitErr) {
		t.Errorf("expected SDK ExitCodeError not to be re-wrapped as exitCodeError, got %+v", exitErr)
	}
	if code := harness.ExitCode(err); code != int(command.InternalError) {
		t.Errorf("harness.ExitCode(err) = %d, want %d", code, int(command.InternalError))
	}
}

func TestCLI_ReuseDoesNotLeakSilenceFlags(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	useRunConfig(t)
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	origRunFn := runFn
	defer func() { runFn = origRunFn }()
	runCode := int(command.TestFail)
	runFn = func(_ context.Context, _ *CLI) int {
		return runCode
	}

	origGenFn := generatePluginFn
	defer func() { generatePluginFn = origGenFn }()
	genCode := int(command.InternalError)
	generatePluginFn = func(_ *CLI) int {
		return genCode
	}

	assertReuse := func(name, subcmd string, failCode int, setSuccess func()) {
		t.Helper()
		c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
		var outBuf, errBuf bytes.Buffer
		c.rootCmd.SetOut(&outBuf)
		c.rootCmd.SetErr(&errBuf)

		c.rootCmd.SetArgs([]string{subcmd})
		if code := c.execute(); code != failCode {
			t.Fatalf("%s first run: got exit code %d, want %d", name, code, failCode)
		}
		if outBuf.Len() != 0 || errBuf.Len() != 0 {
			t.Fatalf("%s first run: expected empty out/err, got out=%q err=%q", name, outBuf.String(), errBuf.String())
		}

		outBuf.Reset()
		errBuf.Reset()
		c.rootCmd.SetArgs([]string{subcmd, "--unknown-flag"})
		if code := c.execute(); code != int(command.BadUsage) {
			t.Fatalf("%s (--unknown-flag): got exit code %d, want %d", name, code, int(command.BadUsage))
		}
		if !strings.Contains(errBuf.String(), "unknown flag: --unknown-flag") {
			t.Errorf("%s (--unknown-flag): expected error on stderr, got %q", name, errBuf.String())
		}
		if !strings.Contains(outBuf.String(), "Usage:") {
			t.Errorf("%s (--unknown-flag): expected usage on stdout, got out=%q err=%q", name, outBuf.String(), errBuf.String())
		}

		outBuf.Reset()
		errBuf.Reset()
		c.rootCmd.SetArgs([]string{subcmd, "unexpected-arg"})
		if code := c.execute(); code != int(command.BadUsage) {
			t.Fatalf("%s (unexpected-arg): got exit code %d, want %d", name, code, int(command.BadUsage))
		}
		wantMsg := `unknown command "unexpected-arg" for "pvtr ` + subcmd + `"`
		if !strings.Contains(errBuf.String(), wantMsg) {
			t.Errorf("%s (unexpected-arg): expected %q on stderr, got %q", name, wantMsg, errBuf.String())
		}
		if !strings.Contains(outBuf.String(), "Usage:") {
			t.Errorf("%s (unexpected-arg): expected usage on stdout, got out=%q err=%q", name, outBuf.String(), errBuf.String())
		}

		outBuf.Reset()
		errBuf.Reset()
		setSuccess()
		c.rootCmd.SetArgs([]string{subcmd})
		if code := c.execute(); code != int(command.TestPass) {
			t.Fatalf("%s success run: got exit code %d, want %d", name, code, int(command.TestPass))
		}
		if outBuf.Len() != 0 || errBuf.Len() != 0 {
			t.Errorf("%s success run: expected empty out/err, got out=%q err=%q", name, outBuf.String(), errBuf.String())
		}
	}

	assertReuse("run", "run", int(command.TestFail), func() { runCode = int(command.TestPass) })
	assertReuse("generate-plugin", "generate-plugin", int(command.InternalError), func() { genCode = int(command.TestPass) })
}

type cliTestContextKey struct{}

func TestExecuteWithContext_PropagatesContext(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	useRunConfig(t)
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	var buf bytes.Buffer
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
	c.rootCmd.SetOut(&buf)
	c.rootCmd.SetErr(&buf)
	c.rootCmd.SetArgs([]string{"run"})

	origRunFn := runFn
	defer func() { runFn = origRunFn }()

	var receivedCtx context.Context
	runFn = func(ctx context.Context, c *CLI) int {
		receivedCtx = ctx
		return 0
	}

	ctx := context.WithValue(context.Background(), cliTestContextKey{}, "cli-context-val")
	if code := c.executeWithContext(ctx); code != int(command.TestPass) {
		t.Fatalf("expected executeWithContext() to return %d (TestPass), got %d", int(command.TestPass), code)
	}

	if receivedCtx == nil {
		t.Fatal("expected runFn to receive context from ExecuteContext, got nil")
	}
	if val, ok := receivedCtx.Value(cliTestContextKey{}).(string); !ok || val != "cli-context-val" {
		t.Errorf("expected context value 'cli-context-val', got %v", val)
	}
}

func TestSignalContext_CancelsOnSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SIGINT self-signaling is not supported on Windows")
	}

	ctx, stop := signalContext()
	defer stop()

	p, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatalf("failed to find current process: %v", err)
	}
	if err := p.Signal(syscall.SIGINT); err != nil {
		t.Fatalf("failed to send SIGINT: %v", err)
	}

	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("expected signalContext to cancel on SIGINT")
	}
}

func TestShouldUseSignalContext(t *testing.T) {
	t.Cleanup(viper.Reset)
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")

	tests := []struct {
		name string
		args []string
		want bool
	}{
		{
			name: "benchmark directly",
			args: []string{"benchmark", "myplugin"},
			want: false,
		},
		{
			name: "benchmark after short config flag",
			args: []string{"-c", "cfg.yml", "benchmark", "myplugin"},
			want: false,
		},
		{
			name: "benchmark after long loglevel flag",
			args: []string{"--loglevel", "debug", "benchmark", "myplugin"},
			want: false,
		},
		{
			name: "run command uses signal context",
			args: []string{"run"},
			want: true,
		},
		{
			name: "list after config flag uses signal context",
			args: []string{"-c", "cfg.yml", "list"},
			want: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := c.shouldUseSignalContext(tc.args); got != tc.want {
				t.Errorf("shouldUseSignalContext(%v) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}

func TestExecute_CanceledReturnsAborted(t *testing.T) {
	setupIsolatedEnv := func(t *testing.T) {
		t.Helper()
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		t.Setenv("USERPROFILE", tmpHome)
		t.Setenv("PVTR_LOGLEVEL", "")
		t.Cleanup(viper.Reset)
		origLogWriter := log.Writer()
		t.Cleanup(func() { log.SetOutput(origLogWriter) })
	}

	t.Run("signal context canceled returns Aborted and leaves stdout/stderr empty", func(t *testing.T) {
		setupIsolatedEnv(t)
		var outBuf, errBuf bytes.Buffer
		c := newTestCLI(&outBuf, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SilenceErrors = true
		c.rootCmd.SilenceUsage = true
		c.rootCmd.PersistentPreRun = c.persistentPreRun
		c.rootCmd.SetOut(&outBuf)
		c.rootCmd.SetErr(&errBuf)
		c.rootCmd.AddCommand(&cobra.Command{
			Use: "cancel-nil",
			RunE: func(_ *cobra.Command, _ []string) error {
				return context.Canceled
			},
		})
		c.rootCmd.SetArgs([]string{"cancel-nil"})

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if code := c.executeWithContext(ctx); code != int(command.Aborted) {
			t.Errorf("expected executeWithContext() to return %d (Aborted) when ctx is canceled, got %d", int(command.Aborted), code)
		}
		if outBuf.String() != "" {
			t.Errorf("expected empty stdout/usage on signal cancel, got %q", outBuf.String())
		}
		if errBuf.String() != "" {
			t.Errorf("expected empty stderr on signal cancel, got %q", errBuf.String())
		}
	})

	t.Run("generic runtime error prints Error line without usage", func(t *testing.T) {
		setupIsolatedEnv(t)
		var outBuf, errBuf bytes.Buffer
		c := newTestCLI(&outBuf, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SilenceErrors = true
		c.rootCmd.SilenceUsage = true
		c.rootCmd.PersistentPreRun = c.persistentPreRun
		c.rootCmd.SetOut(&outBuf)
		c.rootCmd.SetErr(&errBuf)
		c.rootCmd.AddCommand(&cobra.Command{
			Use: "boom-cmd",
			RunE: func(_ *cobra.Command, _ []string) error {
				return errors.New("boom")
			},
		})
		c.rootCmd.SetArgs([]string{"boom-cmd"})

		if code := c.executeWithContext(context.Background()); code != int(command.TestFail) {
			t.Errorf("expected executeWithContext() to return %d (TestFail), got %d", int(command.TestFail), code)
		}
		if outBuf.String() != "" {
			t.Errorf("expected no usage on runtime error, got %q", outBuf.String())
		}
		if got := errBuf.String(); got != "Error: boom\n" {
			t.Errorf("expected stderr %q, got %q", "Error: boom\n", got)
		}
	})

	t.Run("unrelated context.Canceled error with live ctx returns TestFail", func(t *testing.T) {
		setupIsolatedEnv(t)
		var outBuf, errBuf bytes.Buffer
		c := newTestCLI(&outBuf, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SilenceErrors = true
		c.rootCmd.SilenceUsage = true
		c.rootCmd.PersistentPreRun = c.persistentPreRun
		c.rootCmd.SetOut(&outBuf)
		c.rootCmd.SetErr(&errBuf)
		c.rootCmd.AddCommand(&cobra.Command{
			Use: "cancel-err",
			RunE: func(_ *cobra.Command, _ []string) error {
				return context.Canceled
			},
		})
		c.rootCmd.SetArgs([]string{"cancel-err"})

		if code := c.executeWithContext(context.Background()); code != int(command.TestFail) {
			t.Errorf("expected executeWithContext() to return %d (TestFail) for unrelated context.Canceled, got %d", int(command.TestFail), code)
		}
		if outBuf.String() != "" {
			t.Errorf("expected no usage on runtime error, got %q", outBuf.String())
		}
	})

	t.Run("flag parse error keeps Error before Usage", func(t *testing.T) {
		setupIsolatedEnv(t)
		var combined bytes.Buffer
		c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
		c.rootCmd.SetOut(&combined)
		c.rootCmd.SetErr(&combined)
		c.rootCmd.SetArgs([]string{"list", "--bogus"})

		if code := c.executeWithContext(context.Background()); code != int(command.BadUsage) {
			t.Errorf("expected executeWithContext() to return %d (BadUsage), got %d", int(command.BadUsage), code)
		}
		out := combined.String()
		errIdx := strings.Index(out, "Error: unknown flag: --bogus")
		usageIdx := strings.Index(out, "Usage:")
		if errIdx < 0 {
			t.Fatalf("expected output to contain Error line, got %q", out)
		}
		if usageIdx < 0 {
			t.Fatalf("expected output to contain Usage block, got %q", out)
		}
		if errIdx >= usageIdx {
			t.Errorf("expected Error: (at %d) to appear before Usage: (at %d), got %q", errIdx, usageIdx, out)
		}
		if count := strings.Count(out, "Error:"); count != 1 {
			t.Errorf("expected Error: to appear once, got %d in %q", count, out)
		}
	})
}

func TestSetupCloseHandler_CleanupIdempotent(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "abc123", "2026-01-01T00:00:00Z")
	cleanup := c.setupCloseHandler()
	if cleanup == nil {
		t.Fatal("expected cleanup function to be non-nil")
	}

	// Calling cleanup stops signal notifications and closes the done channel.
	cleanup()

	// Calling cleanup a second time must be safe and idempotent (no panic on closed channel).
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("unexpected panic on second cleanup call: %v", r)
		}
	}()
	cleanup()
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

func TestNewCLI_CommandNamesAndAliasesAreUnique(t *testing.T) {
	t.Cleanup(viper.Reset)
	c := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")

	// Cobra runs the first command whose name or alias matches, so a repeated
	// name silently makes one of the commands unreachable (see #489).
	owners := make(map[string]string)
	for _, cmd := range c.rootCmd.Commands() {
		for _, name := range append([]string{cmd.Name()}, cmd.Aliases...) {
			if owner, ok := owners[name]; ok {
				t.Errorf("%q is used by both %q and %q", name, owner, cmd.Name())
			}
			owners[name] = cmd.Name()
		}
	}
}
