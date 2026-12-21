package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"text/tabwriter"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
)

func newTestCLI(buf *bytes.Buffer, version, commit, buildTime string) *CLI {
	return newTestCLIWithWriter(buf, version, commit, buildTime)
}

// newTestCLIWithWriter builds a CLI whose output goes to w, so tests can
// inject destinations that fail.
func newTestCLIWithWriter(w io.Writer, version, commit, buildTime string) *CLI {
	c := &CLI{
		buildVersion:       version,
		buildGitCommitHash: commit,
		buildTime:          buildTime,
		logger:             hclog.NewNullLogger(),
		writer:             tabwriter.NewWriter(w, 1, 1, 1, ' ', 0),
	}
	c.rootCmd = &cobra.Command{Use: "pvtr"}
	return c
}

func TestEnvCmd_ContainsExpectedFields(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.2.3", "a1b2c3d", "2026-01-01T00:00:00Z")
	c.addEnvCmd()

	envCmd, _, _ := c.rootCmd.Find([]string{"env"})
	if err := envCmd.RunE(envCmd, []string{}); err != nil {
		t.Fatalf("unexpected error executing env command: %v", err)
	}

	output := buf.String()

	expectedFields := []string{
		"Binary:",
		"Config:",
		"Plugins Dir:",
		"Plugins:",
		"Version:",
		"Commit:",
		"Build Time:",
		"Go Version:",
		"OS/Arch:",
	}
	for _, field := range expectedFields {
		if !strings.Contains(output, field) {
			t.Errorf("expected output to contain %q, got:\n%s", field, output)
		}
	}
}

func TestEnvCmd_DisplaysBuildInfo(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "test-version", "e4f5a6b", "2026-02-15T00:00:00Z")
	c.addEnvCmd()

	envCmd, _, _ := c.rootCmd.Find([]string{"env"})
	if err := envCmd.RunE(envCmd, []string{}); err != nil {
		t.Fatalf("unexpected error executing env command: %v", err)
	}

	output := buf.String()

	if !strings.Contains(output, "test-version") {
		t.Errorf("expected output to contain version 'test-version', got:\n%s", output)
	}
	if !strings.Contains(output, "e4f5a6b") {
		t.Errorf("expected output to contain commit 'e4f5a6b', got:\n%s", output)
	}
	if !strings.Contains(output, "2026-02-15T00:00:00Z") {
		t.Errorf("expected output to contain build time, got:\n%s", output)
	}
	if !strings.Contains(output, runtime.Version()) {
		t.Errorf("expected output to contain Go version %q, got:\n%s", runtime.Version(), output)
	}
	expectedArch := runtime.GOOS + "/" + runtime.GOARCH
	if !strings.Contains(output, expectedArch) {
		t.Errorf("expected output to contain OS/Arch %q, got:\n%s", expectedArch, output)
	}
}

func TestEnvCmd_ShowsBinaryPath(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "", "", "")
	c.addEnvCmd()

	envCmd, _, _ := c.rootCmd.Find([]string{"env"})
	if err := envCmd.RunE(envCmd, []string{}); err != nil {
		t.Fatalf("unexpected error executing env command: %v", err)
	}

	output := buf.String()

	execPath, err := os.Executable()
	if err == nil && !strings.Contains(output, execPath) {
		t.Errorf("expected output to contain executable path %q, got:\n%s", execPath, output)
	}
}

func TestDiscoverPluginNames_EmptyDir(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "pvtr-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	result := discoverPluginNames(hclog.NewNullLogger(), tmpDir)
	if result != "none" {
		t.Errorf("expected 'none' for empty dir, got: %s", result)
	}
}

func TestDiscoverPluginNames_NonexistentDir(t *testing.T) {
	result := discoverPluginNames(hclog.NewNullLogger(), "/nonexistent/path")
	if result != "none" {
		t.Errorf("expected 'none' for nonexistent dir, got: %s", result)
	}
}

func TestNewTestCLI_LoggerIsNonNil(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	if c.logger == nil {
		t.Fatal("expected newTestCLI to initialize logger, got nil")
	}
}

func writeManifest(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "plugins.json"), []byte(content), 0644); err != nil {
		t.Fatalf("failed to write manifest: %v", err)
	}
}

func TestDiscoverPluginNames_ReadsManifest(t *testing.T) {
	tmpDir := t.TempDir()
	// A grc.store install lives at a nested path; top level holds only the
	// coordinate folder and the manifest (the layout from issue #348).
	nested := filepath.Join(tmpDir, "local", "myplugin", "local")
	if err := os.MkdirAll(nested, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nested, "myplugin"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	writeManifest(t, tmpDir, `{"plugins":{
		"local/myplugin@local":{"name":"local/myplugin","version":"local","binaryPath":"local/myplugin/local/myplugin"},
		"ossf/pvtr-github-repo-scanner@v0.2.0":{"name":"ossf/pvtr-github-repo-scanner","version":"v0.2.0","binaryPath":"github-repo"}
	}}`)

	result := discoverPluginNames(hclog.NewNullLogger(), tmpDir)
	// github-repo is named in the manifest and was not written, so it is missing.
	want := "local/myplugin@local, ossf/pvtr-github-repo-scanner@v0.2.0 (missing)"
	if result != want {
		t.Errorf("got %q, want %q", result, want)
	}
	if strings.Contains(result, "plugins.json") {
		t.Errorf("manifest file must not be listed as a plugin, got: %s", result)
	}
}

func TestDiscoverPluginNames_LegacyArrayManifest(t *testing.T) {
	tmpDir := t.TempDir()
	writeManifest(t, tmpDir, `{"plugins":[{"name":"b/two","version":"v2"},{"name":"a/one","version":"v1"}]}`)

	result := discoverPluginNames(hclog.NewNullLogger(), tmpDir)
	if want := "a/one@v1, b/two@v2"; result != want {
		t.Errorf("got %q, want %q", result, want)
	}
}

func TestDiscoverPluginNames_EmptyManifest(t *testing.T) {
	tmpDir := t.TempDir()
	writeManifest(t, tmpDir, `{"plugins":{}}`)

	if result := discoverPluginNames(hclog.NewNullLogger(), tmpDir); result != "none" {
		t.Errorf("expected 'none' for empty manifest, got: %s", result)
	}
}

func TestDiscoverPluginNames_IgnoresLooseFilesWithoutManifest(t *testing.T) {
	tmpDir := t.TempDir()
	for _, name := range []string{"pvtr", "my-plugin"} {
		if err := os.WriteFile(filepath.Join(tmpDir, name), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatalf("failed to create file %s: %v", name, err)
		}
	}

	if result := discoverPluginNames(hclog.NewNullLogger(), tmpDir); result != "none" {
		t.Errorf("expected 'none' without a manifest, got: %s", result)
	}
}

func TestDiscoverPluginNames_MalformedManifest(t *testing.T) {
	tmpDir := t.TempDir()
	writeManifest(t, tmpDir, `not json`)

	if result := discoverPluginNames(hclog.NewNullLogger(), tmpDir); result != "none" {
		t.Errorf("expected 'none' for malformed manifest, got: %s", result)
	}
}

func TestEnvCmd_ConfigStatusFound(t *testing.T) {
	t.Cleanup(viper.Reset)
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.yml")
	if err := os.WriteFile(cfgPath, []byte("key: value\n"), 0644); err != nil {
		t.Fatalf("failed to create temp config file: %v", err)
	}
	viper.SetConfigFile(cfgPath)

	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addEnvCmd()

	envCmd, _, _ := c.rootCmd.Find([]string{"env"})
	if err := envCmd.RunE(envCmd, []string{}); err != nil {
		t.Fatalf("unexpected error executing env command: %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "(found)") {
		t.Errorf("expected output to contain '(found)', got:\n%s", output)
	}
	if !strings.Contains(output, cfgPath) {
		t.Errorf("expected output to contain config path %q, got:\n%s", cfgPath, output)
	}
}

func TestEnvCmd_ConfigStatusNotFound(t *testing.T) {
	t.Cleanup(viper.Reset)
	nonExistentPath := filepath.Join(t.TempDir(), "nonexistent.yml")
	viper.SetConfigFile(nonExistentPath)

	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addEnvCmd()

	envCmd, _, _ := c.rootCmd.Find([]string{"env"})
	if err := envCmd.RunE(envCmd, []string{}); err != nil {
		t.Fatalf("unexpected error executing env command: %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "(not found)") {
		t.Errorf("expected output to contain '(not found)', got:\n%s", output)
	}
	if !strings.Contains(output, nonExistentPath) {
		t.Errorf("expected output to contain config path %q, got:\n%s", nonExistentPath, output)
	}
}

func TestEnvCmd_ConfigStatusInvalid(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	t.Setenv("PVTR_LOGLEVEL", "")
	t.Setenv("PVTR_CONFIG", "")
	t.Cleanup(viper.Reset)
	origLogWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(origLogWriter) })

	badPath := filepath.Join(t.TempDir(), "bad.yml")
	if err := os.WriteFile(badPath, []byte("services: [unclosed\n"), 0644); err != nil {
		t.Fatalf("failed to write bad config: %v", err)
	}

	var buf bytes.Buffer
	c := NewCLI("1.0.0", "hash", "date")
	c.rootCmd.SetOut(&buf)
	c.rootCmd.SetErr(&buf)
	c.rootCmd.SetArgs([]string{"env", "--config", badPath})

	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("unexpected error executing env command: %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "(invalid)") {
		t.Errorf("expected output to contain '(invalid)', got:\n%s", output)
	}
	if !strings.Contains(output, badPath) {
		t.Errorf("expected output to contain config path %q, got:\n%s", badPath, output)
	}
}

func TestDiscoverPluginNames_EntryWithoutVersion(t *testing.T) {
	tmpDir := t.TempDir()
	writeManifest(t, tmpDir, `{"plugins":{"a/one@":{"name":"a/one"},"b/two@v2":{"name":"b/two","version":"v2"}}}`)

	result := discoverPluginNames(hclog.NewNullLogger(), tmpDir)
	if want := "a/one, b/two@v2"; result != want {
		t.Errorf("got %q, want %q", result, want)
	}
}

func TestDiscoverPluginNames_SkipsEmptyName(t *testing.T) {
	tmpDir := t.TempDir()
	writeManifest(t, tmpDir, `{"plugins":[{"name":"","version":"v1"},{"name":"a/one","version":"v1"}]}`)

	result := discoverPluginNames(hclog.NewNullLogger(), tmpDir)
	if want := "a/one@v1"; result != want {
		t.Errorf("got %q, want %q", result, want)
	}
}

func TestDiscoverPluginNames_DeDuplicates(t *testing.T) {
	tmpDir := t.TempDir()
	// The legacy array format can carry the same name+version twice.
	writeManifest(t, tmpDir, `{"plugins":[{"name":"a/one","version":"v1"},{"name":"a/one","version":"v1"},{"name":"a/one","version":"v2"}]}`)

	result := discoverPluginNames(hclog.NewNullLogger(), tmpDir)
	if want := "a/one@v1, a/one@v2"; result != want {
		t.Errorf("got %q, want %q", result, want)
	}
}

func TestDiscoverPluginNames_UnreadableManifest(t *testing.T) {
	tmpDir := t.TempDir()
	// A directory where the manifest should be makes ReadFile fail with an
	// error other than "not exist", regardless of the user running the test.
	if err := os.Mkdir(filepath.Join(tmpDir, "plugins.json"), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	logger := &errorCountLogger{}
	if result := discoverPluginNames(logger, tmpDir); result != "none" {
		t.Errorf("expected 'none' for unreadable manifest, got: %s", result)
	}
	if logger.errors != 1 {
		t.Errorf("expected 1 Error call for an unreadable manifest, got %d", logger.errors)
	}
}

func TestDiscoverPluginNames_MissingManifestLogsNothing(t *testing.T) {
	logger := &errorCountLogger{}
	if result := discoverPluginNames(logger, t.TempDir()); result != "none" {
		t.Errorf("expected 'none' without a manifest, got: %s", result)
	}
	if logger.errors != 0 {
		t.Errorf("expected no Error calls for a missing manifest, got %d", logger.errors)
	}
}

func TestDiscoverPluginNames_WrongFieldTypeMatchesSDK(t *testing.T) {
	tmpDir := t.TempDir()
	// The SDK types binaryPath as a string, so it refuses this manifest; env
	// must not list a plugin that list and run cannot see.
	writeManifest(t, tmpDir, `{"plugins":{"org/plugin@1.0.0":{"name":"org/plugin","version":"1.0.0","binaryPath":123}}}`)

	logger := &errorCountLogger{}
	if result := discoverPluginNames(logger, tmpDir); result != "none" {
		t.Errorf("expected 'none' for a manifest the SDK rejects, got: %s", result)
	}
	if logger.errors != 1 {
		t.Errorf("expected 1 Error call, got %d", logger.errors)
	}
}

// errorCountLogger counts Error calls so tests can tell a reported read error
// from a silently missing manifest.
type errorCountLogger struct{ errors int }

func (l *errorCountLogger) Error(string, ...interface{}) { l.errors++ }

func TestEnvCmd_NoArgsRejectsPositionalArgs(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.2.3", "a1b2c3d", "2026-01-01T00:00:00Z")
	c.addEnvCmd()

	c.rootCmd.SetArgs([]string{"env", "unexpected-arg"})
	err := c.rootCmd.Execute()
	if err == nil {
		t.Fatal("expected env command with extra positional arguments to fail")
	}
	if !strings.Contains(err.Error(), `unknown command "unexpected-arg" for "pvtr env"`) {
		t.Errorf("expected error message to indicate unknown command violation, got: %v", err)
	}
}

// isolateEnvCmdConfig points env at an empty plugins directory and no config
// file so its output does not depend on the developer's machine.
func isolateEnvCmdConfig(t *testing.T) string {
	t.Helper()
	t.Cleanup(viper.Reset)
	viper.Reset()
	pluginsDir := t.TempDir()
	viper.Set("binaries-path", pluginsDir)
	return pluginsDir
}

func TestEnvCmd_ExactOutput(t *testing.T) {
	pluginsDir := isolateEnvCmdConfig(t)

	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.2.3", "a1b2c3d", "2026-01-01T00:00:00Z")
	c.logger = hclog.NewNullLogger()
	c.addEnvCmd()

	c.rootCmd.SetArgs([]string{"env"})
	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("unexpected error executing env command: %v", err)
	}

	binaryPath, err := os.Executable()
	if err != nil {
		binaryPath = "unknown"
	}
	// The longest label, "Plugins Dir:", is 12 characters; the tabwriter pads
	// every label to that width plus one space.
	var want strings.Builder
	for _, row := range [][2]string{
		{"Binary:", binaryPath},
		{"Config:", "none"},
		{"Plugins Dir:", pluginsDir},
		{"Plugins:", "none"},
		{"Version:", "1.2.3"},
		{"Commit:", "a1b2c3d"},
		{"Build Time:", "2026-01-01T00:00:00Z"},
		{"Go Version:", runtime.Version()},
		{"OS/Arch:", runtime.GOOS + "/" + runtime.GOARCH},
	} {
		fmt.Fprintf(&want, "%-13s%s\n", row[0], row[1])
	}
	if got := buf.String(); got != want.String() {
		t.Errorf("unexpected output:\ngot:\n%s\nwant:\n%s", got, want.String())
	}
}

func TestEnvCmd_OutputFailureReturnsError(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		limit int
	}{
		{name: "no bytes accepted", args: []string{"env"}},
		{name: "partial write", args: []string{"env"}, limit: 40},
		{name: "json/no bytes accepted", args: []string{"env", "--json"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateEnvCmdConfig(t)

			c := newTestCLIWithWriter(&failingWriter{limit: tt.limit}, "1.2.3", "a1b2c3d", "2026-01-01T00:00:00Z")
			c.addEnvCmd()

			var stderr bytes.Buffer
			c.rootCmd.SetErr(&stderr)
			c.rootCmd.SetArgs(tt.args)

			err := c.rootCmd.Execute()
			if !errors.Is(err, errWriteFailed) {
				t.Fatalf("expected error wrapping %v, got %v", errWriteFailed, err)
			}
			if !strings.Contains(err.Error(), "writing env output") {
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

// runEnvJSON runs `pvtr <args...>` against a fresh CLI, checks the output is
// valid JSON, and returns both the raw text and the decoded value.
func runEnvJSON(t *testing.T, args ...string) (string, envInfo) {
	t.Helper()
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.2.3", "a1b2c3d", "2026-01-01T00:00:00Z")
	c.logger = hclog.NewNullLogger()
	c.addEnvCmd()

	c.rootCmd.SetArgs(args)
	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("unexpected error executing %v: %v", args, err)
	}

	var info envInfo
	if err := json.Unmarshal(buf.Bytes(), &info); err != nil {
		t.Fatalf("%v did not print valid JSON: %v\n%s", args, err, buf.String())
	}
	return buf.String(), info
}

func TestEnvCmd_JSON(t *testing.T) {
	t.Cleanup(viper.Reset)
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.yml")
	if err := os.WriteFile(cfgPath, []byte("key: value\n"), 0644); err != nil {
		t.Fatalf("failed to create temp config file: %v", err)
	}
	viper.SetConfigFile(cfgPath)
	pluginsDir := t.TempDir()
	writeManifest(t, pluginsDir, `{"plugins":{
		"b/two@v2":{"name":"b/two","version":"v2","binaryPath":"b/two"},
		"a/one@v1":{"name":"a/one","version":"v1","binaryPath":"a/one"}
	}}`)
	viper.Set("binaries-path", pluginsDir)
	for _, rel := range []string{"a/one", "b/two"} {
		full := filepath.Join(pluginsDir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o755); err != nil {
			t.Fatalf("write binary: %v", err)
		}
	}

	_, got := runEnvJSON(t, "env", "--json")

	binary, err := os.Executable()
	if err != nil {
		binary = "unknown"
	}
	want := envInfo{
		Binary:     binary,
		Config:     envConfig{Path: cfgPath, Status: configStatusFound},
		PluginsDir: pluginsDir,
		Plugins:    []pluginInfo{{Name: "a/one", Version: "v1"}, {Name: "b/two", Version: "v2"}},
		Version:    "1.2.3",
		Commit:     "a1b2c3d",
		BuildTime:  "2026-01-01T00:00:00Z",
		GoVersion:  runtime.Version(),
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
	}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("unexpected env JSON:\ngot:  %s\nwant: %s", gotJSON, wantJSON)
	}
}

func TestEnvCmd_JSONKeys(t *testing.T) {
	t.Cleanup(viper.Reset)
	raw, _ := runEnvJSON(t, "env", "--json")

	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	// These names are the output contract scripts depend on.
	want := []string{"binary", "config", "pluginsDir", "plugins", "version", "commit", "buildTime", "goVersion", "os", "arch"}
	for _, key := range want {
		if _, ok := got[key]; !ok {
			t.Errorf("expected key %q in env JSON, got: %s", key, raw)
		}
	}
	if len(got) != len(want) {
		t.Errorf("expected exactly %d keys, got %d: %s", len(want), len(got), raw)
	}
}

// An explicitly empty binaries-path (an empty -b flag or binaries-path: "")
// leaves viper empty, and install, run, list and doctor all then use the home
// default. env must report and scan that same directory, not "".
func TestEnvCmd_PluginsDirFallsBackWhenEmpty(t *testing.T) {
	t.Cleanup(viper.Reset)
	viper.Set("binaries-path", "")

	_, got := runEnvJSON(t, "env", "--json")

	if want := defaultBinariesPath(); got.PluginsDir != want {
		t.Errorf("PluginsDir = %q, want %q", got.PluginsDir, want)
	}
}

func TestEnvCmd_JSONNoConfigNoPlugins(t *testing.T) {
	t.Cleanup(viper.Reset)
	viper.Set("binaries-path", t.TempDir())

	raw, got := runEnvJSON(t, "env", "--json")

	if got.Config != (envConfig{Status: configStatusNone}) {
		t.Errorf("expected config status none with an empty path, got %+v", got.Config)
	}
	// An empty list must encode as [] rather than null, so `jq '.plugins[]'`
	// and similar work without a null check.
	if !strings.Contains(raw, `"plugins": []`) {
		t.Errorf("expected an empty plugins array, got:\n%s", raw)
	}
}

func TestEnvCmd_JSONConfigNotFound(t *testing.T) {
	t.Cleanup(viper.Reset)
	missing := filepath.Join(t.TempDir(), "nonexistent.yml")
	viper.SetConfigFile(missing)

	_, got := runEnvJSON(t, "env", "--json")

	want := envConfig{Path: missing, Status: configStatusNotFound}
	if got.Config != want {
		t.Errorf("got config %+v, want %+v", got.Config, want)
	}
}

func TestEnvCmd_JSONMalformedManifestIsStillValidJSON(t *testing.T) {
	t.Cleanup(viper.Reset)
	pluginsDir := t.TempDir()
	writeManifest(t, pluginsDir, `not json`)
	viper.Set("binaries-path", pluginsDir)

	raw, got := runEnvJSON(t, "env", "--json")

	if len(got.Plugins) != 0 || !strings.Contains(raw, `"plugins": []`) {
		t.Errorf("expected an empty plugins array for a malformed manifest, got:\n%s", raw)
	}
}

func TestEnvCmd_RunOutputSettingDoesNotSwitchToJSON(t *testing.T) {
	// `output` (PVTR_OUTPUT, config.yml, run -o) picks the format of run
	// results; it must not change how env prints.
	t.Cleanup(viper.Reset)
	viper.Set("output", "json")

	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.2.3", "a1b2c3d", "t")
	c.addEnvCmd()
	c.rootCmd.SetArgs([]string{"env"})
	if err := c.rootCmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.HasPrefix(buf.String(), "Binary:") {
		t.Errorf("expected the text table, got:\n%s", buf.String())
	}
}

func TestWriteEnvText(t *testing.T) {
	info := envInfo{
		Binary:     "/usr/local/bin/pvtr",
		Config:     envConfig{Path: "/home/me/config.yml", Status: configStatusFound},
		PluginsDir: "/home/me/.privateer/bin",
		Plugins:    []pluginInfo{{Name: "a/one", Version: "v1"}, {Name: "b/two"}},
		Version:    "1.2.3",
		Commit:     "a1b2c3d",
		BuildTime:  "2026-01-01T00:00:00Z",
		GoVersion:  "go1.27.4",
		OS:         "linux",
		Arch:       "amd64",
	}
	want := `Binary:      /usr/local/bin/pvtr
Config:      /home/me/config.yml (found)
Plugins Dir: /home/me/.privateer/bin
Plugins:     a/one@v1, b/two
Version:     1.2.3
Commit:      a1b2c3d
Build Time:  2026-01-01T00:00:00Z
Go Version:  go1.27.4
OS/Arch:     linux/amd64
`
	var buf bytes.Buffer
	if err := writeEnvText(newTestCLI(&buf, "", "", "").writer, info); err != nil {
		t.Fatalf("writeEnvText returned error: %v", err)
	}
	if got := buf.String(); got != want {
		t.Errorf("text output changed:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestWriteEnvText_NoConfigNoPlugins(t *testing.T) {
	var buf bytes.Buffer
	info := envInfo{Config: envConfig{Status: configStatusNone}, Plugins: []pluginInfo{}}
	if err := writeEnvText(newTestCLI(&buf, "", "", "").writer, info); err != nil {
		t.Fatalf("writeEnvText returned error: %v", err)
	}
	for _, line := range []string{"Config:      none\n", "Plugins:     none\n"} {
		if !strings.Contains(buf.String(), line) {
			t.Errorf("expected line %q, got:\n%s", line, buf.String())
		}
	}
}

func TestDiscoverPlugins_SortsAndDeDuplicates(t *testing.T) {
	tmpDir := t.TempDir()
	writeManifest(t, tmpDir, `{"plugins":[
		{"name":"b/two","version":"v2"},
		{"name":"a/one","version":"v2"},
		{"name":"","version":"v9"},
		{"name":"a/one","version":"v1"},
		{"name":"a/one","version":"v1"}
	]}`)

	got := discoverPlugins(hclog.NewNullLogger(), tmpDir)
	want := []pluginInfo{
		{Name: "a/one", Version: "v1"},
		{Name: "a/one", Version: "v2"},
		{Name: "b/two", Version: "v2"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("plugin %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestDiscoverPlugins_SortsByNameThenVersion(t *testing.T) {
	tmpDir := t.TempDir()
	// '-' and '.' sort before '@', so comparing joined "name@version" strings
	// would put foo-bar and foo.baz ahead of foo.
	writeManifest(t, tmpDir, `{"plugins":[
		{"name":"foo-bar","version":"v1"},
		{"name":"foo","version":"v2"},
		{"name":"foo.baz","version":"v1"},
		{"name":"foo","version":"v1"}
	]}`)

	got := discoverPlugins(hclog.NewNullLogger(), tmpDir)
	want := []pluginInfo{
		{Name: "foo", Version: "v1"},
		{Name: "foo", Version: "v2"},
		{Name: "foo-bar", Version: "v1"},
		{Name: "foo.baz", Version: "v1"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("plugin %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
	if text := discoverPluginNames(hclog.NewNullLogger(), tmpDir); text != "foo@v1, foo@v2, foo-bar@v1, foo.baz@v1" {
		t.Errorf("text output follows the same order, got %q", text)
	}
}

func TestDiscoverPlugins_NeverNil(t *testing.T) {
	tmpDir := t.TempDir()
	writeManifest(t, tmpDir, `not json`)

	cases := map[string]string{
		"missing manifest":   t.TempDir(),
		"malformed manifest": tmpDir,
	}
	for name, dir := range cases {
		t.Run(name, func(t *testing.T) {
			if got := discoverPlugins(hclog.NewNullLogger(), dir); got == nil {
				t.Error("expected an empty, non-nil slice")
			}
		})
	}
}

func TestPluginInfo_String(t *testing.T) {
	if got := (pluginInfo{Name: "a/one", Version: "v1"}).String(); got != "a/one@v1" {
		t.Errorf("got %q, want %q", got, "a/one@v1")
	}
	if got := (pluginInfo{Name: "a/one"}).String(); got != "a/one" {
		t.Errorf("got %q, want %q", got, "a/one")
	}
	if got := (pluginInfo{Name: "a/one", Version: "v1", Missing: true}).String(); got != "a/one@v1 (missing)" {
		t.Errorf("got %q, want %q", got, "a/one@v1 (missing)")
	}
}

func TestDiscoverPlugins_MissingBinary(t *testing.T) {
	t.Run("deleted file is still listed and marked missing", func(t *testing.T) {
		dir := t.TempDir()
		present := filepath.Join(dir, "one")
		if err := os.WriteFile(present, []byte("x"), 0o755); err != nil {
			t.Fatalf("write: %v", err)
		}
		writeManifest(t, dir, `{"plugins":{
			"a/one@v1":{"name":"a/one","version":"v1","binaryPath":"one"},
			"b/two@v2":{"name":"b/two","version":"v2","binaryPath":"two"}
		}}`)

		got := discoverPlugins(hclog.NewNullLogger(), dir)
		want := []pluginInfo{
			{Name: "a/one", Version: "v1"},
			{Name: "b/two", Version: "v2", Missing: true},
		}
		if len(got) != len(want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("plugin %d: got %+v, want %+v", i, got[i], want[i])
			}
		}
		if text := discoverPluginNames(hclog.NewNullLogger(), dir); text != "a/one@v1, b/two@v2 (missing)" {
			t.Errorf("got %q", text)
		}
	})

	t.Run("no binaryPath stays listed", func(t *testing.T) {
		dir := t.TempDir()
		writeManifest(t, dir, `{"plugins":[{"name":"a/one","version":"v1"}]}`)
		got := discoverPlugins(hclog.NewNullLogger(), dir)
		if len(got) != 1 || got[0].Missing {
			t.Fatalf("got %+v, want one plugin that is not missing", got)
		}
	})

	t.Run("directory is not the binary", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "one"), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		writeManifest(t, dir, `{"plugins":{"a/one@v1":{"name":"a/one","version":"v1","binaryPath":"one"}}}`)
		got := discoverPlugins(hclog.NewNullLogger(), dir)
		if len(got) != 1 || !got[0].Missing {
			t.Fatalf("got %+v, want the directory marked missing", got)
		}
	})

	t.Run("parent path is a file", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "one"), []byte("x"), 0o755); err != nil {
			t.Fatalf("write: %v", err)
		}
		writeManifest(t, dir, `{"plugins":{"a/one@v1":{"name":"a/one","version":"v1","binaryPath":"one/plugin"}}}`)
		got := discoverPlugins(hclog.NewNullLogger(), dir)
		if len(got) != 1 || !got[0].Missing {
			t.Fatalf("got %+v, want a file-parent path marked missing", got)
		}
	})

	t.Run("a path outside the plugins directory is missing", func(t *testing.T) {
		dir := t.TempDir()
		abs := filepath.Join(t.TempDir(), "plugin")
		if err := os.WriteFile(abs, []byte("x"), 0o755); err != nil {
			t.Fatalf("write: %v", err)
		}
		quoted, err := json.Marshal(abs)
		if err != nil {
			t.Fatalf("marshal path: %v", err)
		}
		writeManifest(t, dir, `{"plugins":{
			"a/one@v1":{"name":"a/one","version":"v1","binaryPath":`+string(quoted)+`}
		}}`)
		got := discoverPlugins(hclog.NewNullLogger(), dir)
		if len(got) != 1 || !got[0].Missing {
			t.Fatalf("got %+v, want the absolute path marked missing even though the file exists", got)
		}
	})

	t.Run("the last duplicate wins", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "one"), []byte("x"), 0o755); err != nil {
			t.Fatalf("write: %v", err)
		}
		writeManifest(t, dir, `{"plugins":[
			{"name":"a/one","version":"v1","binaryPath":"gone"},
			{"name":"a/one","version":"v1","binaryPath":"one"},
			{"name":"b/two","version":"v2","binaryPath":"one"},
			{"name":"b/two","version":"v2","binaryPath":"gone"}
		]}`)
		got := discoverPlugins(hclog.NewNullLogger(), dir)
		want := []pluginInfo{
			{Name: "a/one", Version: "v1"},
			{Name: "b/two", Version: "v2", Missing: true},
		}
		if len(got) != len(want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("plugin %d: got %+v, want %+v", i, got[i], want[i])
			}
		}
	})
}

func TestWriteEnvText_SanitizesControlCharacters(t *testing.T) {
	var buf bytes.Buffer
	w := tabwriter.NewWriter(&buf, 1, 1, 1, ' ', 0)
	info := envInfo{
		Binary:     "/usr/local/bin/pvtr\x1b[2J",
		Config:     envConfig{Path: "/tmp/cfg\x1b[31m\nPlugins:\tevil.yml", Status: configStatusFound},
		PluginsDir: "/tmp/plugins\t\x07",
		Plugins:    []pluginInfo{{Name: "acme/evil\x1b[2J\nBinary:\t/fake", Version: "1.0.0\r"}},
		Version:    "1.0.0\x1b[0m",
		Commit:     "abc\n",
		BuildTime:  "now\t",
		GoVersion:  "go1.27\x1b[0m",
		OS:         "linux\n",
		Arch:       "amd64\r",
	}

	if err := writeEnvText(w, info); err != nil {
		t.Fatalf("writeEnvText: %v", err)
	}

	out := buf.String()
	if strings.ContainsAny(out, "\x1b\x07\r") {
		t.Errorf("env output kept control bytes: %q", out)
	}
	// Exactly the 9 expected rows should appear; injected newlines must not forge extra lines.
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 9 {
		t.Errorf("got %d lines, want 9 (forged newline leaked):\n%s", len(lines), out)
	}
}
