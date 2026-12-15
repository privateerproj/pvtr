package docgen

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// releaseRoot builds pvtr's command tree the way the release does.
func releaseRoot(t *testing.T) *cobra.Command {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	return ReferenceRoot()
}

func TestWriteCompletions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "completions")
	if err := WriteCompletions(releaseRoot(t), dir); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(Completions) {
		t.Errorf("expected %d scripts, got %d", len(Completions), len(entries))
	}
	for _, c := range Completions {
		script, err := os.ReadFile(filepath.Join(dir, c.File))
		if err != nil {
			t.Fatalf("%s: %v", c.Shell, err)
		}
		if !bytes.Contains(script, []byte("pvtr")) {
			t.Errorf("%s script does not mention pvtr", c.Shell)
		}
	}
}

// TestWriteCompletions_ScriptsParse runs each shell's own syntax check on its
// script, for the shells installed here.
func TestWriteCompletions_ScriptsParse(t *testing.T) {
	dir := t.TempDir()
	if err := WriteCompletions(releaseRoot(t), dir); err != nil {
		t.Fatal(err)
	}
	checks := map[string]string{"bash": "pvtr.bash", "zsh": "_pvtr", "fish": "pvtr.fish"}
	ran := 0
	for shell, file := range checks {
		path, err := exec.LookPath(shell)
		if err != nil {
			continue
		}
		ran++
		cmd := exec.Command(path, "-n", file)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s -n %s: %v\n%s", shell, file, err, out)
		}
	}
	if ran == 0 {
		t.Skip("no bash, zsh or fish to check the scripts with")
	}
}

func TestWriteMan(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "man")
	if err := WriteMan(releaseRoot(t), dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pvtr.1", "pvtr-install.1", "pvtr-config-validate.1", "pvtr-completion-zsh.1"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("expected %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "pvtr-help.1")); err == nil {
		t.Error("cobra's help command should not get a man page")
	}

	page, err := os.ReadFile(filepath.Join(dir, "pvtr-install.1"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`.TH "PVTR-INSTALL" "1" "" "pvtr" "pvtr manual"`,
		"namespace",
		"plugin_id",
	} {
		if !bytes.Contains(page, []byte(want)) {
			t.Errorf("expected %q in pvtr-install.1:\n%s", want, page)
		}
	}
	if bytes.Contains(page, []byte("Auto generated")) {
		t.Error("the man page carries cobra's generated-on footer, which changes every build")
	}
}

func TestWriteMan_IsReproducible(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if err := WriteMan(releaseRoot(t), a); err != nil {
		t.Fatal(err)
	}
	if err := WriteMan(releaseRoot(t), b); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(a, "*.1"))
	if len(files) == 0 {
		t.Fatal("no man pages written")
	}
	for _, f := range files {
		x, _ := os.ReadFile(f)
		y, err := os.ReadFile(filepath.Join(b, filepath.Base(f)))
		if err != nil || !bytes.Equal(x, y) {
			t.Errorf("%s differs between two runs", filepath.Base(f))
		}
	}
}

// WriteMan escapes help text for the man pages and must put it back, since
// gendocs renders the Markdown reference from the same tree.
func TestWriteMan_RestoresHelpText(t *testing.T) {
	root := releaseRoot(t)
	before := MarkdownPages(root)
	install, _, err := root.Find([]string{"install"})
	if err != nil {
		t.Fatal(err)
	}
	use, long := install.Use, install.Long

	if err := WriteMan(root, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if install.Use != use || install.Long != long {
		t.Errorf("help text was not restored:\nuse  %q\nlong %q", install.Use, install.Long)
	}
	if root.DisableAutoGenTag {
		t.Error("DisableAutoGenTag was left changed")
	}
	after := MarkdownPages(root)
	for i := range before {
		if !bytes.Equal(before[i].Content, after[i].Content) {
			t.Errorf("%s changed after writing the man pages", before[i].Name)
		}
	}
}

func TestEscapeMarkdownProse(t *testing.T) {
	cases := map[string]string{
		"as <namespace>/<plugin_id>[@<version>]": `as \<namespace\>/\<plugin\_id\>\[@\<version\>\]`,
		"run `pvtr <cmd>` first":                 "run `pvtr <cmd>` first",
		"\tsource <(pvtr completion zsh)":        "\tsource <(pvtr completion zsh)",
		"    echo \"x\" >> ~/.zshrc":             "    echo \"x\" >> ~/.zshrc",
		"a *b*\n\tc <d>\ne_f":                    "a \\*b\\*\n\tc <d>\ne\\_f",
	}
	for in, want := range cases {
		if got := escapeMarkdownProse(in); got != want {
			t.Errorf("escapeMarkdownProse(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWriteMan_RemovesOnlyItsOwnStalePages(t *testing.T) {
	dir := t.TempDir()
	stale, keep := filepath.Join(dir, "pvtr-removed.1"), filepath.Join(dir, "other.1")
	for _, f := range []string{stale, keep} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteMan(releaseRoot(t), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("the page of a removed command was kept: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("another program's page was removed: %v", err)
	}
}

func TestReleaseWriters_DoNotWriteThroughALink(t *testing.T) {
	writers := map[string]struct {
		file  string
		write func(string) error
	}{
		"completion": {"pvtr.bash", func(dir string) error { return WriteCompletions(releaseRoot(t), dir) }},
		"man page":   {"pvtr-run.1", func(dir string) error { return WriteMan(releaseRoot(t), dir) }},
	}
	for name, w := range writers {
		for _, linked := range []string{"file", "directory"} {
			t.Run(name+" "+linked, func(t *testing.T) {
				outside, dir := t.TempDir(), filepath.Join(t.TempDir(), "out")
				target := filepath.Join(outside, w.file)
				if err := os.WriteFile(target, []byte("mine"), 0o644); err != nil {
					t.Fatal(err)
				}
				from, to := dir, outside
				if linked == "file" {
					if err := os.Mkdir(dir, 0o755); err != nil {
						t.Fatal(err)
					}
					from, to = filepath.Join(dir, w.file), target
				}
				if err := os.Symlink(to, from); err != nil {
					t.Skipf("cannot create a symlink here: %v", err)
				}
				if err := w.write(dir); err == nil {
					t.Fatal("expected a refusal")
				}
				if got, err := os.ReadFile(target); err != nil || string(got) != "mine" {
					t.Errorf("wrote through the link: %q %v", got, err)
				}
			})
		}
	}
}
