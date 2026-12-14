package cmd

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"

	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
)

func TestGeneratePluginCmd_Flags(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addGenPluginCmd()

	cmd, _, err := c.rootCmd.Find([]string{"generate-plugin"})
	if err != nil {
		t.Fatalf("expected to find generate-plugin command: %v", err)
	}

	tests := []struct {
		name         string
		shorthand    string
		defaultValue string
	}{
		{"source-path", "p", ""},
		{"local-templates", "", ""},
		{"service-name", "n", ""},
		{"organization", "g", ""},
		{"output-dir", "o", "generated-plugin/"},
	}

	for _, tc := range tests {
		flag := cmd.Flags().Lookup(tc.name)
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

func TestGeneratePluginCmd_HelpNamesRequiredFlags(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addGenPluginCmd()

	cmd, _, err := c.rootCmd.Find([]string{"generate-plugin"})
	if err != nil {
		t.Fatalf("expected to find generate-plugin command: %v", err)
	}

	for _, want := range []string{"--source-path", "--service-name", "--organization", "status 4"} {
		if !strings.Contains(cmd.Long, want) {
			t.Errorf("expected help text to mention %q", want)
		}
	}
	if cmd.Example == "" {
		t.Error("expected generate-plugin to have an example")
	}
}

func TestGeneratePluginCmd_ViperBindings(t *testing.T) {
	t.Cleanup(viper.Reset)
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addGenPluginCmd()

	cmd, _, err := c.rootCmd.Find([]string{"generate-plugin"})
	if err != nil {
		t.Fatalf("expected to find generate-plugin command: %v", err)
	}

	if err := cmd.Flags().Set("output-dir", "custom-dir/"); err != nil {
		t.Fatalf("unexpected error setting flag: %v", err)
	}
	if val := viper.GetString("output-dir"); val != "custom-dir/" {
		t.Errorf("expected viper to reflect flag value 'custom-dir/', got %q", val)
	}
}

func TestGeneratePluginCmd_RunSuccess(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	origGeneratePluginFn := generatePluginFn
	defer func() { generatePluginFn = origGeneratePluginFn }()

	called := false
	generatePluginFn = func(c *CLI) int {
		called = true
		return 0
	}

	c := NewCLI("1.0.0", "hash", "date")
	c.rootCmd.SetArgs([]string{"generate-plugin"})
	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("unexpected error executing generate-plugin: %v", err)
	}

	if !called {
		t.Error("expected generatePluginFn to be called")
	}
}

func TestGeneratePluginCmd_NoArgsRejectsPositionalArgs(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	origGeneratePluginFn := generatePluginFn
	defer func() { generatePluginFn = origGeneratePluginFn }()
	generatePluginFn = func(c *CLI) int {
		t.Error("generatePluginFn should not be called when positional args are rejected")
		return 0
	}

	var outBuf, errBuf bytes.Buffer
	c := NewCLI("1.0.0", "hash", "date")
	c.rootCmd.SetOut(&outBuf)
	c.rootCmd.SetErr(&errBuf)
	c.rootCmd.SetArgs([]string{"generate-plugin", "unexpected-arg"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected generate-plugin command with extra positional arguments to fail")
	}
	if !strings.Contains(err.Error(), `unknown command "unexpected-arg" for "pvtr generate-plugin"`) {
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
	c2.rootCmd.SetArgs([]string{"generate-plugin", "unexpected-arg"})
	if code := c2.execute(); code != int(command.BadUsage) {
		t.Errorf("expected execute() BadUsage (%d), got %d", int(command.BadUsage), code)
	}
	if !strings.Contains(errBuf.String(), `unknown command "unexpected-arg" for "pvtr generate-plugin"`) {
		t.Errorf("expected validation error on stderr, got %q", errBuf.String())
	}
	if !strings.Contains(outBuf.String(), "Usage:") {
		t.Errorf("expected usage output on stdout, got %q", outBuf.String())
	}
}

func TestGeneratePluginCmd_ExitCodes(t *testing.T) {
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
			t.Cleanup(viper.Reset)
			origLogWriter := log.Writer()
			t.Cleanup(func() { log.SetOutput(origLogWriter) })

			origGeneratePluginFn := generatePluginFn
			defer func() { generatePluginFn = origGeneratePluginFn }()
			generatePluginFn = func(_ *CLI) int {
				return tc.code
			}

			var outBuf, errBuf bytes.Buffer
			c := NewCLI("1.0.0", "hash", "date")
			c.rootCmd.SetOut(&outBuf)
			c.rootCmd.SetErr(&errBuf)
			c.rootCmd.SetArgs([]string{"generate-plugin"})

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

func TestGeneratePluginCmd_UnknownFlagReturnsBadUsage(t *testing.T) {
	t.Cleanup(viper.Reset)

	var outBuf, errBuf bytes.Buffer
	c := NewCLI("1.0.0", "hash", "date")
	c.rootCmd.SetOut(&outBuf)
	c.rootCmd.SetErr(&errBuf)
	c.rootCmd.SetArgs([]string{"generate-plugin", "--unknown-flag"})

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

func TestGeneratePluginCmd_AllFlagViperBindings(t *testing.T) {
	t.Cleanup(viper.Reset)
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addGenPluginCmd()

	cmd, _, err := c.rootCmd.Find([]string{"generate-plugin"})
	if err != nil {
		t.Fatalf("expected to find generate-plugin command: %v", err)
	}

	cases := []struct {
		flag string
		val  string
	}{
		{"source-path", "catalog.yaml"},
		{"service-name", "ECS"},
		{"organization", "my-org"},
		{"local-templates", "./templates"},
		{"output-dir", "./out-plugin"},
	}

	for _, tc := range cases {
		if err := cmd.Flags().Set(tc.flag, tc.val); err != nil {
			t.Fatalf("setting flag %q: %v", tc.flag, err)
		}
		if got := viper.GetString(tc.flag); got != tc.val {
			t.Errorf("viper.GetString(%q) = %q, want %q", tc.flag, got, tc.val)
		}
	}
}
