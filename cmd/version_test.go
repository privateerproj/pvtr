package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/spf13/viper"
)

// The root command exposes the conventional --version flag and keeps
// `pvtr version` (and its --verbose/--json) for detailed output.
func TestRootCmd_VersionFlag(t *testing.T) {
	t.Cleanup(viper.Reset)
	var buf bytes.Buffer
	c := NewCLI("1.2.3", "a1b2c3d", "2026-01-01T00:00:00Z")
	c.rootCmd.SetOut(&buf)
	c.rootCmd.SetErr(&buf)
	c.rootCmd.SetArgs([]string{"--version"})

	if got := c.executeWithArgs([]string{"--version"}); got != int(command.TestPass) {
		t.Fatalf("execute() = %d, want %d", got, int(command.TestPass))
	}

	const want = "pvtr version 1.2.3\n"
	if got := buf.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestVersionCmd_Default(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.2.3", "a1b2c3d", "2026-01-01T00:00:00Z")
	c.addVersionCmd()

	c.rootCmd.SetArgs([]string{"version"})
	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("unexpected error executing version command: %v", err)
	}

	output := buf.String()

	if !strings.Contains(output, "1.2.3") {
		t.Errorf("expected output to contain version '1.2.3', got:\n%s", output)
	}
	// Non-verbose should only show version, not commit or build time
	if strings.Contains(output, "Commit:") {
		t.Errorf("expected no commit info in non-verbose mode, got:\n%s", output)
	}
}

func TestVersionCmd_Verbose(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "2.0.0", "f1e2d3c", "2026-06-15T12:00:00Z")
	c.addVersionCmd()

	c.rootCmd.SetArgs([]string{"version", "--verbose"})
	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("unexpected error executing version --verbose: %v", err)
	}

	output := buf.String()

	expectedFields := []string{
		"Version:", "2.0.0",
		"Commit:", "f1e2d3c",
		"Build Time:", "2026-06-15T12:00:00Z",
	}
	for _, field := range expectedFields {
		if !strings.Contains(output, field) {
			t.Errorf("expected verbose output to contain %q, got:\n%s", field, output)
		}
	}
}

func TestVersionCmd_NoArgsRejectsPositionalArgs(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.2.3", "a1b2c3d", "2026-01-01T00:00:00Z")
	c.addVersionCmd()

	c.rootCmd.SetArgs([]string{"version", "unexpected-arg"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected version command with extra positional arguments to fail")
	}
	if !strings.Contains(err.Error(), `unknown command "unexpected-arg" for "pvtr version"`) {
		t.Errorf("expected error message to indicate unknown command violation, got: %v", err)
	}
}

// runVersionCmd builds a CLI with the given build metadata, runs
// `pvtr version` with args, and returns what it printed.
func runVersionCmd(t *testing.T, version, commit, buildTime string, args ...string) string {
	t.Helper()
	var buf bytes.Buffer
	c := newTestCLI(&buf, version, commit, buildTime)
	c.addVersionCmd()
	c.rootCmd.SetArgs(append([]string{"version"}, args...))
	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("unexpected error executing version %v: %v", args, err)
	}
	return buf.String()
}

func TestVersionCmd_JSON(t *testing.T) {
	output := runVersionCmd(t, "2.0.0", "f1e2d3c", "2026-06-15T12:00:00Z", "--json")

	var got versionInfo
	if err := json.Unmarshal([]byte(output), &got); err != nil {
		t.Fatalf("version --json did not print valid JSON: %v\n%s", err, output)
	}
	want := versionInfo{Version: "2.0.0", Commit: "f1e2d3c", BuildTime: "2026-06-15T12:00:00Z"}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestVersionCmd_JSONIgnoresVerbose(t *testing.T) {
	plain := runVersionCmd(t, "2.0.0", "f1e2d3c", "t", "--json")
	verbose := runVersionCmd(t, "2.0.0", "f1e2d3c", "t", "--json", "--verbose")

	if plain != verbose {
		t.Errorf("expected --verbose to have no effect with --json:\n--json:\n%s\n--json --verbose:\n%s", plain, verbose)
	}
}

func TestVersionCmd_JSONKeepsEmptyFields(t *testing.T) {
	output := runVersionCmd(t, "edge", "", "", "--json")

	var got map[string]any
	if err := json.Unmarshal([]byte(output), &got); err != nil {
		t.Fatalf("version --json did not print valid JSON: %v\n%s", err, output)
	}
	// Scripts should be able to rely on every key being present, even when
	// the build did not record a commit or build time.
	for _, key := range []string{"version", "commit", "buildTime"} {
		if _, ok := got[key]; !ok {
			t.Errorf("expected key %q in JSON output, got: %s", key, output)
		}
	}
	if len(got) != 3 {
		t.Errorf("expected exactly 3 keys, got %d: %s", len(got), output)
	}
}

func TestVersionCmd_RunOutputSettingDoesNotSwitchToJSON(t *testing.T) {
	// `output` (PVTR_OUTPUT, config.yml, run -o) picks the format of run
	// results; it must not change how version prints.
	t.Cleanup(viper.Reset)
	viper.Set("output", "json")

	if got := runVersionCmd(t, "1.2.3", "a1b2c3d", "t"); got != "1.2.3\n" {
		t.Errorf("expected plain version output, got: %q", got)
	}
}

func TestWriteVersionText(t *testing.T) {
	info := versionInfo{Version: "1.2.3", Commit: "abc", BuildTime: "now"}
	tests := []struct {
		name    string
		verbose bool
		want    string
	}{
		{"plain", false, "1.2.3\n"},
		{"verbose", true, "Version:    1.2.3\nCommit:     abc\nBuild Time: now\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			w := newTestCLI(&buf, "", "", "").writer
			if err := writeVersionText(w, info, tt.verbose); err != nil {
				t.Fatalf("writeVersionText returned error: %v", err)
			}
			if got := buf.String(); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestVersionCmd_ExactOutput(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "default",
			args: []string{"version"},
			want: "2.0.0\n",
		},
		{
			name: "verbose",
			args: []string{"version", "--verbose"},
			want: "Version:    2.0.0\n" +
				"Commit:     f1e2d3c\n" +
				"Build Time: 2026-06-15T12:00:00Z\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			c := newTestCLI(&buf, "2.0.0", "f1e2d3c", "2026-06-15T12:00:00Z")
			c.addVersionCmd()

			c.rootCmd.SetArgs(tt.args)
			if err := c.rootCmd.Execute(); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := buf.String(); got != tt.want {
				t.Errorf("unexpected output:\ngot:  %q\nwant: %q", got, tt.want)
			}
		})
	}
}

func TestVersionCmd_OutputFailureReturnsError(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		limit int
	}{
		{name: "default/no bytes accepted", args: []string{"version"}},
		{name: "default/partial write", args: []string{"version"}, limit: 2},
		{name: "verbose/no bytes accepted", args: []string{"version", "--verbose"}},
		{name: "verbose/partial write", args: []string{"version", "--verbose"}, limit: 20},
		{name: "json/no bytes accepted", args: []string{"version", "--json"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestCLIWithWriter(&failingWriter{limit: tt.limit}, "2.0.0", "f1e2d3c", "2026-06-15T12:00:00Z")
			c.addVersionCmd()

			var stderr bytes.Buffer
			c.rootCmd.SetErr(&stderr)
			c.rootCmd.SetArgs(tt.args)

			err := c.rootCmd.Execute()
			if !errors.Is(err, errWriteFailed) {
				t.Fatalf("expected error wrapping %v, got %v", errWriteFailed, err)
			}
			if !strings.Contains(err.Error(), "writing version output") {
				t.Errorf("expected error to name the failed output, got: %v", err)
			}
			if !strings.Contains(stderr.String(), errWriteFailed.Error()) {
				t.Errorf("expected the failure to be reported on stderr, got:\n%s", stderr.String())
			}
			if strings.Contains(stderr.String(), "Usage:") {
				t.Errorf("expected no usage help for an output failure, got:\n%s", stderr.String())
			}
			var ie *exitCodeError
			if !errors.As(err, &ie) || ie.ExitCode() != int(command.InternalError) {
				t.Errorf("expected InternalError exit code (%d), got err: %v", int(command.InternalError), err)
			}
		})
	}
}
