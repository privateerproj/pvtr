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
	t.Cleanup(viper.Reset)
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

func TestExitCodeError(t *testing.T) {
	baseErr := errors.New("bad input")
	wrapped := &exitCodeError{code: int(command.BadUsage), err: baseErr}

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
	if extracted.code != int(command.BadUsage) {
		t.Errorf("expected code %d, got %d", int(command.BadUsage), extracted.code)
	}

	codeOnly := &exitCodeError{code: int(command.InternalError)}
	if codeOnly.Error() != "command exited with code 3" {
		t.Errorf("expected fallback Error() message, got %q", codeOnly.Error())
	}
	if codeOnly.Unwrap() != nil {
		t.Errorf("expected nil Unwrap(), got %v", codeOnly.Unwrap())
	}
}

func TestCLI_ExecuteExitCodes(t *testing.T) {
	tests := []struct {
		name           string
		args           []string
		runExitCode    int
		addGenericErr  bool
		wantCode       int
		wantErrContain string
		wantEmptyErr   bool
	}{
		{
			name:         "successful execution",
			args:         []string{"run"},
			runExitCode:  int(command.TestPass),
			wantCode:     int(command.TestPass),
			wantEmptyErr: true,
		},
		{
			name:         "test failure",
			args:         []string{"run"},
			runExitCode:  int(command.TestFail),
			wantCode:     int(command.TestFail),
			wantEmptyErr: true,
		},
		{
			name:         "aborted",
			args:         []string{"run"},
			runExitCode:  int(command.Aborted),
			wantCode:     int(command.Aborted),
			wantEmptyErr: true,
		},
		{
			name:         "internal error",
			args:         []string{"run"},
			runExitCode:  int(command.InternalError),
			wantCode:     int(command.InternalError),
			wantEmptyErr: true,
		},
		{
			name:         "bad usage from harness",
			args:         []string{"run"},
			runExitCode:  int(command.BadUsage),
			wantCode:     int(command.BadUsage),
			wantEmptyErr: true,
		},
		{
			name:         "no tests from harness",
			args:         []string{"run"},
			runExitCode:  int(command.NoTests),
			wantCode:     int(command.NoTests),
			wantEmptyErr: true,
		},
		{
			name:           "unknown flag maps to BadUsage",
			args:           []string{"run", "--unknown-flag"},
			wantCode:       int(command.BadUsage),
			wantErrContain: "unknown flag: --unknown-flag",
		},
		{
			name:           "unexpected positional argument on run maps to BadUsage",
			args:           []string{"run", "unexpected-arg"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "unexpected-arg" for "pvtr run"`,
		},
		{
			name:           "unexpected positional argument on env maps to BadUsage",
			args:           []string{"env", "unexpected-arg"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "unexpected-arg" for "pvtr env"`,
		},
		{
			name:           "unexpected positional argument on version maps to BadUsage",
			args:           []string{"version", "unexpected-arg"},
			wantCode:       int(command.BadUsage),
			wantErrContain: `unknown command "unexpected-arg" for "pvtr version"`,
		},
		{
			name:           "generic non-typed execution error exits 1",
			args:           []string{"failing"},
			addGenericErr:  true,
			wantCode:       int(command.TestFail),
			wantErrContain: "generic failure",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmpHome := t.TempDir()
			t.Setenv("HOME", tmpHome)
			t.Setenv("USERPROFILE", tmpHome)
			t.Setenv("PVTR_LOGLEVEL", "")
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
			if tc.addGenericErr {
				c.rootCmd.AddCommand(&cobra.Command{
					Use: "failing",
					RunE: func(_ *cobra.Command, _ []string) error {
						return errors.New("generic failure")
					},
				})
			}
			c.rootCmd.SetOut(&outBuf)
			c.rootCmd.SetErr(&errBuf)
			c.rootCmd.SetArgs(tc.args)

			gotCode := c.execute()
			if gotCode != tc.wantCode {
				t.Errorf("execute() = %d, want %d (stderr: %q)", gotCode, tc.wantCode, errBuf.String())
			}

			if tc.wantEmptyErr && errBuf.Len() != 0 {
				t.Errorf("expected empty stderr for harness exit code, got %q", errBuf.String())
			}
			if tc.wantErrContain != "" && !strings.Contains(errBuf.String(), tc.wantErrContain) {
				t.Errorf("expected stderr to contain %q, got %q", tc.wantErrContain, errBuf.String())
			}
		})
	}
}

func TestCLI_ReuseDoesNotLeakSilenceFlags(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	origRunFn := runFn
	defer func() { runFn = origRunFn }()
	runFn = func(_ context.Context, _ *CLI) int {
		return int(command.TestFail)
	}

	origGenFn := generatePluginFn
	defer func() { generatePluginFn = origGenFn }()
	generatePluginFn = func(_ *CLI) int {
		return int(command.InternalError)
	}

	// 1. Reuse via c.execute() on run.
	c1 := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
	var outBuf, errBuf bytes.Buffer
	c1.rootCmd.SetOut(&outBuf)
	c1.rootCmd.SetErr(&errBuf)

	c1.rootCmd.SetArgs([]string{"run"})
	if code := c1.execute(); code != int(command.TestFail) {
		t.Fatalf("first run: got exit code %d, want %d", code, int(command.TestFail))
	}
	if errBuf.Len() != 0 {
		t.Fatalf("first run: expected empty stderr, got %q", errBuf.String())
	}

	errBuf.Reset()
	outBuf.Reset()
	c1.rootCmd.SetArgs([]string{"run", "--unknown-flag"})
	if code := c1.execute(); code != int(command.BadUsage) {
		t.Fatalf("second run (--unknown-flag): got exit code %d, want %d", code, int(command.BadUsage))
	}
	if !strings.Contains(errBuf.String(), "unknown flag: --unknown-flag") {
		t.Errorf("second run (--unknown-flag): expected error on stderr, got %q", errBuf.String())
	}
	if !strings.Contains(outBuf.String(), "Usage:") && !strings.Contains(errBuf.String(), "Usage:") {
		t.Errorf("second run (--unknown-flag): expected usage output, got out=%q err=%q", outBuf.String(), errBuf.String())
	}

	errBuf.Reset()
	outBuf.Reset()
	c1.rootCmd.SetArgs([]string{"run", "unexpected-arg"})
	if code := c1.execute(); code != int(command.BadUsage) {
		t.Fatalf("third run (unexpected-arg): got exit code %d, want %d", code, int(command.BadUsage))
	}
	if !strings.Contains(errBuf.String(), `unknown command "unexpected-arg" for "pvtr run"`) {
		t.Errorf("third run (unexpected-arg): expected error on stderr, got %q", errBuf.String())
	}

	// 2. Reuse via direct c.rootCmd.Execute() on generate-plugin.
	c2 := NewCLI("1.0.0", "abc123", "2026-01-01T00:00:00Z")
	outBuf.Reset()
	errBuf.Reset()
	c2.rootCmd.SetOut(&outBuf)
	c2.rootCmd.SetErr(&errBuf)

	c2.rootCmd.SetArgs([]string{"generate-plugin"})
	if err := c2.rootCmd.Execute(); err == nil {
		t.Fatal("first generate-plugin: expected error, got nil")
	}
	if errBuf.Len() != 0 {
		t.Fatalf("first generate-plugin: expected empty stderr, got %q", errBuf.String())
	}

	errBuf.Reset()
	outBuf.Reset()
	c2.rootCmd.SetArgs([]string{"generate-plugin", "--unknown-flag"})
	if err := c2.rootCmd.Execute(); err == nil {
		t.Fatal("second generate-plugin (--unknown-flag): expected error, got nil")
	} else {
		var exitErr *exitCodeError
		if !errors.As(err, &exitErr) || exitErr.code != int(command.BadUsage) {
			t.Fatalf("second generate-plugin (--unknown-flag): expected BadUsage, got %v", err)
		}
	}
	if !strings.Contains(errBuf.String(), "unknown flag: --unknown-flag") {
		t.Errorf("second generate-plugin (--unknown-flag): expected error on stderr, got %q", errBuf.String())
	}
	if !strings.Contains(outBuf.String(), "Usage:") && !strings.Contains(errBuf.String(), "Usage:") {
		t.Errorf("second generate-plugin (--unknown-flag): expected usage output, got out=%q err=%q", outBuf.String(), errBuf.String())
	}

	errBuf.Reset()
	outBuf.Reset()
	c2.rootCmd.SetArgs([]string{"generate-plugin", "unexpected-arg"})
	if err := c2.rootCmd.Execute(); err == nil {
		t.Fatal("third generate-plugin (unexpected-arg): expected error, got nil")
	} else {
		var exitErr *exitCodeError
		if !errors.As(err, &exitErr) || exitErr.code != int(command.BadUsage) {
			t.Fatalf("third generate-plugin (unexpected-arg): expected BadUsage, got %v", err)
		}
	}
	if !strings.Contains(errBuf.String(), `unknown command "unexpected-arg" for "pvtr generate-plugin"`) {
		t.Errorf("third generate-plugin (unexpected-arg): expected error on stderr, got %q", errBuf.String())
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
