package docgen

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// clearPVTREnvForTest unsets every PVTR_ variable for the length of the test,
// the way the generator does, and puts them back afterwards.
func clearPVTREnvForTest(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "PVTR_") {
			t.Setenv(name, "")
			_ = os.Unsetenv(name)
		}
	}
}

// referencePages builds the reference the way `make docs` does.
func referencePages(t *testing.T) []Page {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	clearPVTREnvForTest(t)
	return MarkdownPages(ReferenceRoot())
}

func TestReferenceRoot_CoversEveryCommand(t *testing.T) {
	names := map[string]bool{}
	for _, p := range referencePages(t) {
		names[p.Name] = true
	}
	for _, want := range []string{
		IndexFile,
		"pvtr.md",
		"pvtr_run.md",
		"pvtr_install.md",
		"pvtr_config_validate.md",
		"pvtr_completion_bash.md",
	} {
		if !names[want] {
			t.Errorf("expected %s in the reference, got %v", want, names)
		}
	}
	if names["pvtr_help.md"] {
		t.Error("cobra's help command should not get a page")
	}
}

func TestReferenceRoot_HasNoMachinePaths(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || len(home) < 2 {
		t.Skip("no usable home directory")
	}
	for _, p := range referencePages(t) {
		if bytes.Contains(p.Content, []byte(home)) {
			t.Errorf("%s holds this machine's home directory %q", p.Name, home)
		}
	}
	var run []byte
	for _, p := range referencePages(t) {
		if p.Name == "pvtr_run.md" {
			run = p.Content
		}
	}
	if !bytes.Contains(run, []byte(`(default "~/.privateer/bin")`)) {
		t.Errorf("expected the binaries-path default as ~/.privateer/bin in:\n%s", run)
	}
}

// The usage lines must read as --help prints them: cobra adds [flags] once a
// command's inherited flags are merged in, even for a command with none of its
// own.
func TestReferenceRoot_UsageMatchesHelp(t *testing.T) {
	for _, p := range referencePages(t) {
		if p.Name == "pvtr_login.md" && !bytes.Contains(p.Content, []byte("```text\npvtr login [flags]\n```")) {
			t.Errorf("expected the usage line --help prints in:\n%s", p.Content)
		}
	}
}

func TestClearPVTREnv(t *testing.T) {
	t.Setenv("PVTR_HUB_URL", "http://hub.internal.example")
	t.Setenv("PVTR_LOGLEVEL", "trace")
	t.Setenv("NOT_PVTR_KEEP", "yes")
	ClearPVTREnv()
	for _, name := range []string{"PVTR_HUB_URL", "PVTR_LOGLEVEL"} {
		if v, ok := os.LookupEnv(name); ok {
			t.Errorf("%s is still set to %q", name, v)
		}
	}
	if os.Getenv("NOT_PVTR_KEEP") != "yes" {
		t.Error("a variable without the PVTR_ prefix was cleared")
	}
}

func TestPortableDefaults(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "ada")
	root := &cobra.Command{Use: "pvtr"}
	root.PersistentFlags().String("binaries-path", filepath.Join(home, ".privateer", "bin"), "")
	child := &cobra.Command{Use: "run", Run: func(*cobra.Command, []string) {}}
	child.Flags().String("home", home, "")
	child.Flags().String("other", filepath.Join(string(filepath.Separator), "home", "adam", "x"), "")
	child.Flags().String("rel", "evaluation_results", "")
	root.AddCommand(child)

	PortableDefaults(root, home)

	for flag, want := range map[string]string{
		"binaries-path": "~/.privateer/bin",
		"home":          "~",
		"other":         filepath.Join(string(filepath.Separator), "home", "adam", "x"),
		"rel":           "evaluation_results",
	} {
		f := root.PersistentFlags().Lookup(flag)
		if f == nil {
			f = child.Flags().Lookup(flag)
		}
		if f.DefValue != want {
			t.Errorf("--%s default = %q, want %q", flag, f.DefValue, want)
		}
	}
}
