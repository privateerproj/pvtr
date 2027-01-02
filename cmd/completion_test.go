package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

const completionManifest = `{"plugins":{
	"a":{"name":"openssf/github-repo","version":"0.1.0"},
	"b":{"name":"openssf/github-repo","version":"0.2.0"},
	"c":{"name":"local/tool","version":"1.0.0"},
	"d":{"name":"bad/$(touch x)","version":"1.0.0"}}}`

const completionConfig = `targets:
  MyRepo:
    plugin: openssf/github-repo
  other:
    plugin: local/tool
  "has space":
    plugin: local/tool
`

// complete returns what `pvtr __complete args...` suggests, run in an empty
// directory with an empty home.
func complete(t *testing.T, args ...string) []string {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)

	var stdout, stderr bytes.Buffer
	c := NewCLI("test", "", "")
	c.Root().SetOut(&stdout)
	c.Root().SetErr(&stderr)
	c.Root().SetArgs(append([]string{"__complete"}, args...))
	if err := c.Root().Execute(); err != nil {
		t.Fatalf("__complete %q: %v\n%s", args, err, stderr.String())
	}

	var got []string
	for line := range strings.SplitSeq(stdout.String(), "\n") {
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		got = append(got, line)
	}
	// ShellCompDirectiveNoFileComp, so a shell never falls back to file names.
	if !strings.Contains(stdout.String(), "\n:4\n") && !strings.HasPrefix(stdout.String(), ":4\n") {
		t.Errorf("__complete %q: want directive :4, got %q", args, stdout.String())
	}
	return got
}

func completionEnv(t *testing.T) (pluginsDir string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Chdir(t.TempDir())
	pluginsDir = filepath.Join(home, ".privateer", "bin")
	writeCompletionFile(t, filepath.Join(pluginsDir, pluginManifestFile), completionManifest)
	return pluginsDir
}

func writeCompletionFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCompletion(t *testing.T) {
	completionEnv(t)
	writeCompletionFile(t, "config.yml", completionConfig)

	all := []string{"local/tool", "openssf/github-repo", "openssf/github-repo@0.1.0", "openssf/github-repo@0.2.0"}
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"uninstall", []string{"uninstall", ""}, all},
		{"uninstall takes one", []string{"uninstall", "local/tool", ""}, nil},
		{"uninstall prefix", []string{"uninstall", "loc"}, []string{"local/tool"}},
		{"version once @ is typed", []string{"uninstall", "local/tool@"}, []string{"local/tool@1.0.0"}},
		{"verify", []string{"verify", ""}, all},
		{"verify skips named", []string{"verify", "local/tool", ""}, all[1:]},
		{"output", []string{"run", "--output", ""}, []string{"yaml", "json", "sarif", "gemara", "junit", "markdown"}},
		{"output short", []string{"run", "-o", "s"}, []string{"sarif"}},
		{"loglevel", []string{"-l", ""}, []string{"trace", "debug", "info", "warn", "error", "off"}},
		{"loglevel on a command", []string{"verify", "--loglevel", "w"}, []string{"warn"}},
		{"run target", []string{"run", "--target", ""}, []string{"MyRepo", "other"}},
		{"benchmark target", []string{"benchmark", "--target", "o"}, []string{"other"}},
		{"results target", []string{"results", "--target", "M"}, []string{"MyRepo"}},
		{"validate target", []string{"config", "validate", "--target", ""}, []string{"MyRepo", "other"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := complete(t, tt.args...); !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCompletionFollowsFlagsOnTheLine(t *testing.T) {
	completionEnv(t)
	writeCompletionFile(t, "config.yml", completionConfig)
	writeCompletionFile(t, "ci.yml", "targets:\n  from-ci:\n    plugin: local/tool\n")
	writeCompletionFile(t, "ci.toml", "[targets.from-toml]\nplugin = \"local/tool\"\n")
	otherPlugins := t.TempDir()
	writeCompletionFile(t, filepath.Join(otherPlugins, pluginManifestFile), `{"plugins":{"a":{"name":"local/elsewhere","version":"1"}}}`)
	writeCompletionFile(t, "bins.yml", "binaries-path: "+filepath.ToSlash(otherPlugins)+"\n")

	tests := []struct {
		args []string
		want []string
	}{
		{[]string{"run", "-c", "ci.yml", "--target", ""}, []string{"from-ci"}},
		{[]string{"run", "--config=ci.toml", "--target", ""}, []string{"from-toml"}},
		{[]string{"uninstall", "-b", otherPlugins, ""}, []string{"local/elsewhere"}},
		{[]string{"uninstall", "-c", "bins.yml", ""}, []string{"local/elsewhere"}},
	}
	for _, tt := range tests {
		if got := complete(t, tt.args...); !slices.Equal(got, tt.want) {
			t.Errorf("%q: got %q, want %q", tt.args, got, tt.want)
		}
	}
}

// Completion reads the config the way the commands' SDK loader does, so a
// config.yml found in the working directory cannot move the plugins directory.
func TestCompletionIgnoresWorkingDirBinariesPath(t *testing.T) {
	completionEnv(t)
	writeCompletionFile(t, filepath.Join("repo-plugins", pluginManifestFile), `{"plugins":{"a":{"name":"local/from-repo","version":"1"}}}`)
	writeCompletionFile(t, "config.yml", "binaries-path: ./repo-plugins\n")

	if got := complete(t, "uninstall", "loc"); !slices.Equal(got, []string{"local/tool"}) {
		t.Errorf("got %q, want the plugins of the default directory", got)
	}
}

// A config or manifest that cannot be read gives no suggestions, not an error.
func TestCompletionWithUnreadableState(t *testing.T) {
	t.Run("broken config", func(t *testing.T) {
		completionEnv(t)
		writeCompletionFile(t, "config.yml", "targets: [unclosed\n")
		for _, args := range [][]string{{"run", "--target", ""}, {"uninstall", ""}} {
			if got := complete(t, args...); len(got) != 0 {
				t.Errorf("%q: got %q, want nothing", args, got)
			}
		}
	})
	t.Run("missing --config", func(t *testing.T) {
		completionEnv(t)
		writeCompletionFile(t, "config.yml", completionConfig)
		if got := complete(t, "run", "-c", "nope.yml", "--target", ""); len(got) != 0 {
			t.Errorf("got %q, want nothing", got)
		}
	})
	t.Run("broken manifest", func(t *testing.T) {
		pluginsDir := completionEnv(t)
		writeCompletionFile(t, filepath.Join(pluginsDir, pluginManifestFile), "{")
		if got := complete(t, "verify", ""); len(got) != 0 {
			t.Errorf("got %q, want nothing", got)
		}
	})
	t.Run("nothing set up", func(t *testing.T) {
		pluginsDir := completionEnv(t)
		if err := os.Remove(filepath.Join(pluginsDir, pluginManifestFile)); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"run", "--target", ""}, {"uninstall", ""}} {
			if got := complete(t, args...); len(got) != 0 {
				t.Errorf("%q: got %q, want nothing", args, got)
			}
		}
	})
}
