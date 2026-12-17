package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/spf13/viper"
)

// An empty write-directory in the config file reaches each plugin as
// PVTR_WRITE_DIRECTORY="". The plugin ignores an empty variable, reads the
// empty value from the config file, and privateer-sdk then writes under
// ~/.privateer/logs/<time of the run>. These tests check that doctor, config
// validate and the run preflight look where the plugins write.

// emptyWriteDirectoryHome sets an empty home directory for the SDK's default
// write path and returns the parent of that path's timestamped directories.
func emptyWriteDirectoryHome(t *testing.T) (home, logs string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home, filepath.Join(home, ".privateer", "logs")
}

// blockPrivateerDir puts a file where the SDK needs <home>/.privateer to be a
// directory, so the plugins cannot write there.
func blockPrivateerDir(t *testing.T, home string) string {
	t.Helper()
	blocked := filepath.Join(home, ".privateer")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	return blocked
}

// writeEvaluationResultsFile puts a file named evaluation_results in a new
// working directory, which blocks only a run that writes to the default.
func writeEvaluationResultsFile(t *testing.T) {
	t.Helper()
	cwd := t.TempDir()
	t.Chdir(cwd)
	if err := os.WriteFile(filepath.Join(cwd, "evaluation_results"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestWriteDirectory_ResolvesLikeThePlugins(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})
	for _, tc := range []struct {
		name   string
		config string // the write-directory line, if any
		env    string // PVTR_WRITE_DIRECTORY, if set
		want   string // "<logs>" is the SDK's default path
	}{
		{name: "empty in the config", config: `write-directory: ""`, want: "<logs>"},
		{name: "empty in the config with a different key case", config: `Write-Directory: ""`, want: "<logs>"},
		{name: "null in the config", config: "write-directory:", want: "evaluation_results"},
		{name: "a value that is not a string reads as empty", config: "write-directory: []", want: "<logs>"},
		{name: "set in the config", config: "write-directory: out", want: "out"},
		{name: "environment overrides an empty config value", config: `write-directory: ""`, env: "from-env", want: "from-env"},
		{name: "empty environment leaves the empty config value", config: `write-directory: ""`, env: "<empty>", want: "<logs>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, logs := emptyWriteDirectoryHome(t)
			switch tc.env {
			case "":
			case "<empty>":
				t.Setenv("PVTR_WRITE_DIRECTORY", "")
			default:
				t.Setenv("PVTR_WRITE_DIRECTORY", tc.env)
			}
			loadConfig(t, tc.config+"\n"+runOutputTarget, plugins)
			// Drop loadConfig's test default: a run's default comes from the
			// run command's flag, which config validate and doctor do not have.
			viper.SetDefault("write-directory", "")

			got := writeDirectory()
			if tc.want == "<logs>" {
				if filepath.Dir(got) != logs {
					t.Errorf("writeDirectory() = %q, want a directory in %s", got, logs)
				}
				// The SDK names it after the local time, without the colons
				// that Windows does not allow in a file name.
				if _, err := time.Parse("2006-01-02T150405Z0700", filepath.Base(got)); err != nil {
					t.Errorf("writeDirectory() = %q, want the SDK's timestamp layout: %v", got, err)
				}
				return
			}
			if got != tc.want {
				t.Errorf("writeDirectory() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestValidateConfig_EmptyWriteDirectory(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})
	empty := `write-directory: ""` + "\n" + runOutputTarget

	t.Run("warns where the results go", func(t *testing.T) {
		_, logs := emptyWriteDirectoryHome(t)
		loadConfig(t, empty, plugins)
		report := validateConfig("")
		expectFinding(t, report, severityWarning, "write-directory", "pvtr run writes results to "+filepath.Join(logs, "<time of the run>"))
		if n := report.count(severityError); n != 0 {
			t.Errorf("got %d error(s), want none:\n%s", n, messages(report))
		}
	})
	t.Run("reports the directory the plugins cannot write to", func(t *testing.T) {
		home, _ := emptyWriteDirectoryHome(t)
		blocked := blockPrivateerDir(t, home)
		loadConfig(t, empty, plugins)
		expectFinding(t, validateConfig(""), severityError, "write-directory", blocked+" is not a directory")
	})
	t.Run("does not check evaluation_results", func(t *testing.T) {
		emptyWriteDirectoryHome(t)
		writeEvaluationResultsFile(t)
		loadConfig(t, empty, plugins)
		report := validateConfig("")
		if n := report.count(severityError); n != 0 {
			t.Errorf("got %d error(s), want none:\n%s", n, messages(report))
		}
	})
	t.Run("no warning when PVTR_WRITE_DIRECTORY overrides it", func(t *testing.T) {
		emptyWriteDirectoryHome(t)
		t.Setenv("PVTR_WRITE_DIRECTORY", t.TempDir())
		loadConfig(t, empty, plugins)
		expectNoFindings(t, validateConfig(""))
	})
	t.Run("no warning with write off", func(t *testing.T) {
		emptyWriteDirectoryHome(t)
		loadConfig(t, "write: false\n"+empty, plugins)
		expectNoFindings(t, validateConfig(""))
	})
	t.Run("no warning for a null value", func(t *testing.T) {
		emptyWriteDirectoryHome(t)
		loadConfig(t, "write-directory:\n"+runOutputTarget, plugins)
		expectNoFindings(t, validateConfig(""))
	})
}

func TestDoctorCheckWriteDirectory_EmptyInConfig(t *testing.T) {
	t.Run("names the directory the plugins write to", func(t *testing.T) {
		_, logs := emptyWriteDirectoryHome(t)
		loadConfig(t, `write-directory: ""`+"\n"+runOutputTarget, t.TempDir())
		expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorOK, filepath.Join(logs, "<time of the run>")+" (created on the first run)")
	})
	t.Run("fails when the plugins cannot write there", func(t *testing.T) {
		home, _ := emptyWriteDirectoryHome(t)
		blocked := blockPrivateerDir(t, home)
		loadConfig(t, `write-directory: ""`+"\n"+runOutputTarget, t.TempDir())
		expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorFail, blocked+" is not a directory")
	})
}

func TestRunPreflight_EmptyWriteDirectory(t *testing.T) {
	const empty = `write-directory: ""`
	for _, tc := range []struct {
		name string
		args []string
		// setup returns the config's write-directory line and, for a run
		// that must stop, text the error has to contain.
		setup       func(t *testing.T, home string) (configLine, want string)
		wantFailure bool
	}{
		{
			name: "stops before a plugin crashes on the SDK's directory",
			setup: func(t *testing.T, home string) (string, string) {
				return empty, blockPrivateerDir(t, home) + " is not a directory"
			},
			wantFailure: true,
		},
		{
			name: "runs when only evaluation_results is blocked",
			setup: func(t *testing.T, _ string) (string, string) {
				writeEvaluationResultsFile(t)
				return empty, ""
			},
		},
		{
			name: "a write-directory flag replaces the empty value",
			args: []string{"-w", "<fresh>"},
			setup: func(t *testing.T, home string) (string, string) {
				blockPrivateerDir(t, home)
				return empty, ""
			},
		},
		{
			name: "an empty flag leaves the config value to the plugins",
			args: []string{"-w", ""},
			setup: func(t *testing.T, _ string) (string, string) {
				blocked := filepath.Join(t.TempDir(), "results")
				if err := os.WriteFile(blocked, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				return fmt.Sprintf("write-directory: %q", blocked), blocked + " is not a directory"
			},
			wantFailure: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, _ := emptyWriteDirectoryHome(t)
			configLine, want := tc.setup(t, home)
			configPath := filepath.Join(t.TempDir(), "config.yml")
			writeRunOutputTest(t, configPath, configLine+"\n"+runOutputTarget)
			args := []string{"run", "-c", configPath}
			for _, arg := range tc.args {
				if arg == "<fresh>" {
					arg = filepath.Join(t.TempDir(), "fresh")
				}
				args = append(args, arg)
			}
			code, calls, stderr := runWithOutputSpy(t, args...)
			if tc.wantFailure {
				if code != int(command.InternalError) || calls != 0 || !strings.Contains(stderr, want) {
					t.Errorf("expected a preflight error containing %q before running, got exit %d, %d run calls and %q", want, code, calls, stderr)
				}
			} else if code != 0 || calls != 1 {
				t.Errorf("expected the run to start, got exit %d, %d run calls and %q", code, calls, stderr)
			}
		})
	}
}

func TestWriteDirectory_EmptyInJSONConfig(t *testing.T) {
	_, logs := emptyWriteDirectoryHome(t)
	t.Cleanup(viper.Reset)
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"write-directory": "", "targets": {}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	viper.Set("config", path)
	command.ReadConfig()
	if got := writeDirectory(); filepath.Dir(got) != logs {
		t.Errorf("writeDirectory() = %q, want a directory in %s", got, logs)
	}
}

// Without a home directory the SDK's default path is empty, so the plugins
// write their target directories into the working directory.
func TestWriteDirectory_EmptyWithoutHome(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if _, err := os.UserHomeDir(); err == nil {
		t.Skip("this platform finds a home directory without HOME or USERPROFILE")
	}
	loadConfig(t, `write-directory: ""`+"\n"+runOutputTarget, pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))
	if got := writeDirectory(); got != "." {
		t.Errorf("writeDirectory() = %q, want %q", got, ".")
	}
	expectFinding(t, validateConfig(""), severityWarning, "write-directory", "pvtr run writes results to the working directory, not evaluation_results")
	expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorOK, "the working directory")
}
