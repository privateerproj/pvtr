package docgen

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// referencePages builds the reference the way `make docs` does.
func referencePages(t *testing.T) []Page {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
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

// Variables pvtr reads when it runs must not leak into the reference.
func TestReferenceRoot_IgnoresPVTREnv(t *testing.T) {
	render := func() []byte {
		var all []byte
		for _, p := range referencePages(t) {
			all = append(all, p.Content...)
		}
		return all
	}
	want := render()
	for _, name := range []string{"PVTR_HUB_URL", "PVTR_LOGLEVEL", "PVTR_BINARIES_PATH", "PVTR_OUTPUT"} {
		t.Setenv(name, "from-the-environment")
	}
	if !bytes.Equal(render(), want) {
		t.Error("a PVTR_ variable changed the reference")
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

// A user with no home directory, as in a container run with --user, gets a
// filesystem root as home, which every absolute default is under.
func TestPortableDefaults_RootHome(t *testing.T) {
	home := filepath.VolumeName(os.TempDir()) + string(filepath.Separator)
	root := &cobra.Command{Use: "pvtr"}
	root.PersistentFlags().String("binaries-path", filepath.Join(home, ".privateer", "bin"), "")
	root.PersistentFlags().String("home", home, "")
	root.PersistentFlags().String("rel", "evaluation_results", "")
	root.PersistentFlags().String("url", "https://hub.grc.store", "")

	PortableDefaults(root, home)

	for flag, want := range map[string]string{
		"binaries-path": "~/.privateer/bin",
		"home":          "~",
		"rel":           "evaluation_results",
		"url":           "https://hub.grc.store",
	} {
		if got := root.PersistentFlags().Lookup(flag).DefValue; got != want {
			t.Errorf("--%s default = %q, want %q", flag, got, want)
		}
	}
}

// The real binary always has a version, so its root help lists --version.
func TestReferenceRoot_HasTheVersionFlag(t *testing.T) {
	for _, p := range referencePages(t) {
		if p.Name == "pvtr.md" && !bytes.Contains(p.Content, []byte("--version")) {
			t.Errorf("--version is missing from:\n%s", p.Content)
		}
	}
}
