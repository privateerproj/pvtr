package cmd

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
)

type runContextKey struct{}

func TestRunCmd_Flags(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addRunCmd()

	cmd, _, err := c.rootCmd.Find([]string{"run"})
	if err != nil {
		t.Fatalf("expected to find run command: %v", err)
	}

	tests := []struct {
		name         string
		shorthand    string
		defaultValue string
	}{
		{"write-directory", "w", "evaluation_results"},
		{"service", "s", ""},
		{"target", "", ""},
		{"test-suites", "t", "default"},
		{"silent", "", "false"},
		{"write", "", "true"},
		{"output", "o", "yaml"},
		{"include-payload", "", "false"},
		{"concurrency", "", "1"},
	}

	for _, tc := range tests {
		flag := cmd.PersistentFlags().Lookup(tc.name)
		if flag == nil {
			t.Errorf("expected flag %q to be registered", tc.name)
			continue
		}
		if flag.Shorthand != tc.shorthand {
			t.Errorf("flag %q: expected shorthand %q, got %q", tc.name, tc.shorthand, flag.Shorthand)
		}
		if flag.DefValue != tc.defaultValue {
			t.Errorf("flag %q: expected default value %q, got %q", tc.name, tc.defaultValue, flag.DefValue)
		}
	}
}

func TestRunCmd_ViperBindings(t *testing.T) {
	t.Cleanup(viper.Reset)
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addRunCmd()

	cmd, _, err := c.rootCmd.Find([]string{"run"})
	if err != nil {
		t.Fatalf("expected to find run command: %v", err)
	}

	if err := cmd.PersistentFlags().Set("output", "json"); err != nil {
		t.Fatalf("unexpected error setting flag: %v", err)
	}
	if val := viper.GetString("output"); val != "json" {
		t.Errorf("expected viper to reflect flag value 'json', got %q", val)
	}
}

func TestRunCmd_RunSuccess(t *testing.T) {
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

	called := false
	runFn = func(ctx context.Context, c *CLI) int {
		called = true
		return 0
	}

	c := NewCLI("1.0.0", "hash", "date")
	c.rootCmd.SetArgs([]string{"run"})
	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("unexpected error executing run: %v", err)
	}

	if !called {
		t.Error("expected runFn to be called")
	}
}

func TestRunCmd_PropagatesContext(t *testing.T) {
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

	ctx := context.WithValue(context.Background(), runContextKey{}, "test-marker")
	var receivedCtx context.Context

	runFn = func(ctx context.Context, c *CLI) int {
		receivedCtx = ctx
		return 0
	}

	c := NewCLI("1.0.0", "hash", "date")
	c.rootCmd.SetArgs([]string{"run"})
	if err := c.rootCmd.ExecuteContext(ctx); err != nil {
		t.Fatalf("unexpected error executing run with context: %v", err)
	}

	if receivedCtx == nil {
		t.Fatal("expected runFn to receive non-nil context")
	}
	if val, ok := receivedCtx.Value(runContextKey{}).(string); !ok || val != "test-marker" {
		t.Errorf("expected context value 'test-marker', got %v", val)
	}
}

func TestRunCmd_NoArgsRejectsPositionalArgs(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	origRunFn := runFn
	defer func() { runFn = origRunFn }()
	runFn = func(context.Context, *CLI) int {
		t.Error("runFn should not be called when positional args are rejected")
		return 0
	}

	var outBuf, errBuf bytes.Buffer
	c := NewCLI("1.0.0", "hash", "date")
	c.rootCmd.SetOut(&outBuf)
	c.rootCmd.SetErr(&errBuf)
	c.rootCmd.SetArgs([]string{"run", "unexpected-arg"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected run command with extra positional arguments to fail")
	}
	if !strings.Contains(err.Error(), `unknown command "unexpected-arg" for "pvtr run"`) {
		t.Errorf("expected error message to indicate unknown command violation, got: %v", err)
	}
	var exitErr *exitCodeError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != int(command.BadUsage) {
		t.Errorf("expected BadUsage exit code %d, got err: %v", int(command.BadUsage), err)
	}

	outBuf.Reset()
	errBuf.Reset()
	c2 := NewCLI("1.0.0", "hash", "date")
	c2.rootCmd.SetOut(&outBuf)
	c2.rootCmd.SetErr(&errBuf)
	c2.rootCmd.SetArgs([]string{"run", "unexpected-arg"})
	if code := c2.execute(); code != int(command.BadUsage) {
		t.Errorf("expected execute() BadUsage (%d), got %d", int(command.BadUsage), code)
	}
	if !strings.Contains(errBuf.String(), `unknown command "unexpected-arg" for "pvtr run"`) {
		t.Errorf("expected validation error on stderr, got %q", errBuf.String())
	}
	if !strings.Contains(outBuf.String(), "Usage:") {
		t.Errorf("expected usage output on stdout, got %q", outBuf.String())
	}
}

func TestRunCmd_ExitCodes(t *testing.T) {
	tests := []struct {
		name string
		code int
	}{
		{name: "test pass", code: int(command.TestPass)},
		{name: "test failure", code: int(command.TestFail)},
		{name: "aborted", code: int(command.Aborted)},
		{name: "internal error", code: int(command.InternalError)},
		{name: "bad usage", code: int(command.BadUsage)},
		{name: "no tests", code: int(command.NoTests)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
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
			runFn = func(_ context.Context, _ *CLI) int {
				return tc.code
			}

			var outBuf, errBuf bytes.Buffer
			c := NewCLI("1.0.0", "hash", "date")
			c.rootCmd.SetOut(&outBuf)
			c.rootCmd.SetErr(&errBuf)
			c.rootCmd.SetArgs([]string{"run"})

			gotCode := c.execute()
			if gotCode != tc.code {
				t.Errorf("execute() = %d, want %d", gotCode, tc.code)
			}
			if outBuf.Len() != 0 {
				t.Errorf("expected empty stdout, got %q", outBuf.String())
			}
			if errBuf.Len() != 0 {
				t.Errorf("expected empty stderr, got %q", errBuf.String())
			}
		})
	}
}

func TestRunCmd_UnknownFlagReturnsBadUsage(t *testing.T) {
	t.Cleanup(viper.Reset)

	var outBuf, errBuf bytes.Buffer
	c := NewCLI("1.0.0", "hash", "date")
	c.rootCmd.SetOut(&outBuf)
	c.rootCmd.SetErr(&errBuf)
	c.rootCmd.SetArgs([]string{"run", "--unknown-flag"})

	gotCode := c.execute()
	if gotCode != int(command.BadUsage) {
		t.Errorf("expected BadUsage exit code %d, got %d", int(command.BadUsage), gotCode)
	}
	if !strings.Contains(errBuf.String(), "unknown flag: --unknown-flag") {
		t.Errorf("expected unknown flag message on stderr, got: %q", errBuf.String())
	}
	if !strings.Contains(outBuf.String(), "Usage:") {
		t.Errorf("expected usage output on stdout, got: %q", outBuf.String())
	}
}

func TestRunCmd_HelpExplainsConfigAndResults(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	t.Setenv("PVTR_CONFIG", "")
	t.Cleanup(viper.Reset)

	origRunFn := runFn
	defer func() { runFn = origRunFn }()
	runFn = func(context.Context, *CLI) int {
		t.Error("runFn should not be called for --help")
		return 0
	}

	var outBuf bytes.Buffer
	c := NewCLI("1.0.0", "hash", "date")
	c.rootCmd.SetOut(&outBuf)
	c.rootCmd.SetErr(&outBuf)
	c.rootCmd.SetArgs([]string{"run", "--help"})
	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("run --help returned an error: %v", err)
	}

	output := outBuf.String()
	for _, want := range []string{"reads the file passed with -c", "evaluation_results/<target>/", "-l info"} {
		if !strings.Contains(output, want) {
			t.Errorf("expected run help to mention %q, got: %s", want, output)
		}
	}
}

func TestRunCmd_MissingExplicitConfigReturnsBadUsage(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	t.Setenv("PVTR_CONFIG", "")
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	origRunFn := runFn
	defer func() { runFn = origRunFn }()
	runFn = func(context.Context, *CLI) int {
		t.Error("runFn should not be called when explicit --config does not exist")
		return 0
	}

	missingPath := filepath.Join(t.TempDir(), "missing.yml")
	var outBuf, errBuf bytes.Buffer
	c := NewCLI("1.0.0", "hash", "date")
	c.rootCmd.SetOut(&outBuf)
	c.rootCmd.SetErr(&errBuf)
	c.rootCmd.SetArgs([]string{"run", "--config", missingPath})

	gotCode := c.execute()
	if gotCode != int(command.BadUsage) {
		t.Errorf("expected BadUsage exit code %d, got %d", int(command.BadUsage), gotCode)
	}
	if !strings.Contains(errBuf.String(), missingPath) {
		t.Errorf("expected error on stderr to mention %q, got: %q", missingPath, errBuf.String())
	}
	if strings.Contains(outBuf.String(), "Usage:") {
		t.Errorf("expected no usage dump on config error, got: %q", outBuf.String())
	}
}

func TestRunCmd_MalformedConfigReturnsBadUsage(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	t.Setenv("PVTR_CONFIG", "")
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	origRunFn := runFn
	defer func() { runFn = origRunFn }()
	runFn = func(context.Context, *CLI) int {
		t.Error("runFn should not be called when config YAML is malformed")
		return 0
	}

	badPath := filepath.Join(t.TempDir(), "bad.yml")
	if err := os.WriteFile(badPath, []byte("services: [unclosed\n"), 0644); err != nil {
		t.Fatalf("failed to write bad config: %v", err)
	}

	var outBuf, errBuf bytes.Buffer
	c := NewCLI("1.0.0", "hash", "date")
	c.rootCmd.SetOut(&outBuf)
	c.rootCmd.SetErr(&errBuf)
	c.rootCmd.SetArgs([]string{"run", "--config", badPath})

	gotCode := c.execute()
	if gotCode != int(command.BadUsage) {
		t.Errorf("expected BadUsage exit code %d, got %d", int(command.BadUsage), gotCode)
	}
	if !strings.Contains(errBuf.String(), badPath) {
		t.Errorf("expected error on stderr to include config path %q, got: %q", badPath, errBuf.String())
	}
	if strings.Contains(outBuf.String(), "Usage:") {
		t.Errorf("expected no usage dump on config error, got: %q", outBuf.String())
	}
}

func TestRunCmd_MalformedDefaultConfigReturnsBadUsage(t *testing.T) {
	tmpHome := t.TempDir()
	tmpWork := t.TempDir()
	t.Chdir(tmpWork)
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	t.Setenv("PVTR_CONFIG", "")
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	origRunFn := runFn
	defer func() { runFn = origRunFn }()
	runFn = func(context.Context, *CLI) int {
		t.Error("runFn should not be called when default config.yml is malformed")
		return 0
	}

	badPath := filepath.Join(tmpWork, "config.yml")
	if err := os.WriteFile(badPath, []byte("targets: [unclosed\n"), 0644); err != nil {
		t.Fatalf("failed to write bad config.yml: %v", err)
	}

	var outBuf, errBuf bytes.Buffer
	c := NewCLI("1.0.0", "hash", "date")
	c.rootCmd.SetOut(&outBuf)
	c.rootCmd.SetErr(&errBuf)
	c.rootCmd.SetArgs([]string{"run"})

	gotCode := c.execute()
	if gotCode != int(command.BadUsage) {
		t.Errorf("expected BadUsage exit code %d, got %d", int(command.BadUsage), gotCode)
	}
	if !strings.Contains(errBuf.String(), "config.yml") {
		t.Errorf("expected error on stderr to include config.yml path, got: %q", errBuf.String())
	}
	if strings.Contains(outBuf.String(), "Usage:") {
		t.Errorf("expected no usage dump on config error, got: %q", outBuf.String())
	}
}

// useRunConfig gives pvtr run a config file to read, one with no targets in a
// temporary working directory, for tests that replace runFn and so never get
// as far as the targets.
func useRunConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")
	if err := os.WriteFile(path, []byte("targets: {}\n"), 0o600); err != nil {
		t.Fatalf("failed to write config.yml: %v", err)
	}
	t.Chdir(dir)
	// For tests that call RunE directly, without persistentPreRun to find it.
	viper.SetConfigFile(path)
	t.Cleanup(viper.Reset)
}

func TestRunCmd_NoConfigFileReturnsBadUsage(t *testing.T) {
	tmpHome := t.TempDir()
	t.Chdir(t.TempDir())
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	t.Setenv("PVTR_CONFIG", "")
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	origRunFn := runFn
	defer func() { runFn = origRunFn }()
	runFn = func(context.Context, *CLI) int {
		t.Error("runFn should not be called when there is no config file")
		return int(command.NoTests)
	}

	var outBuf, errBuf bytes.Buffer
	c := NewCLI("1.0.0", "hash", "date")
	c.rootCmd.SetOut(&outBuf)
	c.rootCmd.SetErr(&errBuf)
	c.rootCmd.SetArgs([]string{"run"})

	if got, want := c.execute(), int(command.BadUsage); got != want {
		t.Errorf("execute() = %d, want %d (BadUsage)", got, want)
	}
	for _, want := range []string{noConfigFileMessage, "pvtr init"} {
		if !strings.Contains(errBuf.String(), want) {
			t.Errorf("expected stderr to contain %q, got: %q", want, errBuf.String())
		}
	}
	if strings.Contains(errBuf.String(), `config ""`) {
		t.Errorf("expected no empty config path on stderr, got: %q", errBuf.String())
	}
	if strings.Contains(outBuf.String(), "Usage:") {
		t.Errorf("expected no usage dump, got: %q", outBuf.String())
	}
}
