package docgen

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// testTree is a small command tree with the shapes the renderer handles: a
// group, a runnable leaf with flags and examples, a hidden command and an
// alias.
func testTree() *cobra.Command {
	root := &cobra.Command{Use: "pvtr", Short: "Run checks"}
	root.PersistentFlags().String("hub-url", "https://hub.example", "Hub `URL`")

	cfg := &cobra.Command{Use: "config", Short: "Work with the config file"}
	validate := &cobra.Command{
		Use:     "validate [path]",
		Short:   "Check the config | report problems",
		Aliases: []string{"check"},
		Long: "Check <namespace>/<plugin_id> entries, see https://docs.example/config.\n\n" +
			"Steps:\n  pvtr config validate\n  pvtr run\n\n" +
			"#### Linux:\n\nDone.",
		Example: "  pvtr config validate\n  pvtr config validate ./config.yml",
		Run:     func(*cobra.Command, []string) {},
	}
	validate.Flags().Bool("strict", false, "Fail on warnings")
	hidden := &cobra.Command{Use: "secret", Hidden: true, Run: func(*cobra.Command, []string) {}}
	cfg.AddCommand(validate, hidden)
	root.AddCommand(cfg)
	return root
}

func pageByName(t *testing.T, pages []Page, name string) string {
	t.Helper()
	for _, p := range pages {
		if p.Name == name {
			return string(p.Content)
		}
	}
	t.Fatalf("no page %s", name)
	return ""
}

func TestMarkdownPages_NamesAndOrder(t *testing.T) {
	var names []string
	for _, p := range MarkdownPages(testTree()) {
		names = append(names, p.Name)
	}
	want := []string{IndexFile, "pvtr.md", "pvtr_config.md", "pvtr_config_validate.md"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("pages = %v, want %v", names, want)
	}
}

func TestMarkdownPages_LeafPage(t *testing.T) {
	page := pageByName(t, MarkdownPages(testTree()), "pvtr_config_validate.md")
	for _, want := range []string{
		"# pvtr config validate\n\nCheck the config | report problems.\n",
		"## Usage\n\n```text\npvtr config validate [path] [flags]\n```\n",
		`Check \<namespace\>/\<plugin_id\> entries, see <https://docs.example/config>.`,
		"```text\nSteps:\n  pvtr config validate\n  pvtr run\n```\n",
		"\nLinux:\n",
		"## Aliases\n\n```text\nvalidate, check\n```\n",
		"## Examples\n\n```text\npvtr config validate\npvtr config validate ./config.yml\n```\n",
		"## Flags\n\n```text\n      --strict[=true|false]",
		"## Flags inherited from parent commands\n\n```text\n      --hub-url URL",
		"- [pvtr config](pvtr_config.md): Work with the config file\n",
		"- [Command reference](README.md)\n",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("expected %q in:\n%s", want, page)
		}
	}
	if strings.Contains(page, "####") {
		t.Errorf("a help-text heading became a Markdown heading:\n%s", page)
	}
	if strings.Contains(page, "\t") {
		t.Errorf("the page holds a hard tab:\n%s", page)
	}
	if !strings.HasSuffix(page, "\n") || strings.HasSuffix(page, "\n\n") {
		t.Errorf("expected the page to end with exactly one newline:\n%q", page[len(page)-20:])
	}
}

func TestMarkdownPages_GroupPageListsVisibleChildren(t *testing.T) {
	page := pageByName(t, MarkdownPages(testTree()), "pvtr_config.md")
	if !strings.Contains(page, "## Commands\n\n- [pvtr config validate](pvtr_config_validate.md): Check the config | report problems\n") {
		t.Errorf("expected the validate subcommand listed in:\n%s", page)
	}
	if strings.Contains(page, "secret") {
		t.Errorf("a hidden command was listed:\n%s", page)
	}
	if strings.Contains(page, "## Usage") {
		t.Errorf("a command that cannot run should have no usage line:\n%s", page)
	}
}

func TestMarkdownPages_Index(t *testing.T) {
	index := pageByName(t, MarkdownPages(testTree()), IndexFile)
	for _, want := range []string{
		"# pvtr command reference\n",
		"`make docs`",
		"| [pvtr config validate](pvtr_config_validate.md) | Check the config \\| report problems |\n",
	} {
		if !strings.Contains(index, want) {
			t.Errorf("expected %q in:\n%s", want, index)
		}
	}
	if strings.Contains(index, "secret") {
		t.Errorf("the index lists a hidden command:\n%s", index)
	}
}

func TestEscapeText(t *testing.T) {
	cases := map[string]string{
		"plain words":                           "plain words",
		"<namespace>/<plugin_id>":               `\<namespace\>/\<plugin_id\>`,
		"a *star* and [link]":                   `a \*star\* and \[link\]`,
		`back\slash`:                            `back\\slash`,
		"keeps `code` as code":                  "keeps `code` as code",
		"see https://hub.grc.store.":            "see <https://hub.grc.store>.",
		"(https://a.example/x?y=1), then":       "(<https://a.example/x?y=1>), then",
		"two http://a.example http://b.example": "two <http://a.example> <http://b.example>",
	}
	for in, want := range cases {
		if got := escapeText(in); got != want {
			t.Errorf("escapeText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPreformatted(t *testing.T) {
	cases := map[string]bool{
		"A sentence\nthat wraps.":     false,
		"Steps:\n  indented":          true,
		"- a list item":               true,
		"$ pvtr run":                  true,
		"pvtr install acme/plugin":    true,
		"\tsource <(pvtr completion)": true,
		"pvtr run\npvtr list":         true,
		// A wrapped sentence that puts "pvtr" at the start of a later line
		// is still prose, as in pvtr doctor's help.
		"A warning does not stop\npvtr from working.": false,
	}
	for in, want := range cases {
		if got := preformatted(in); got != want {
			t.Errorf("preformatted(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestDedent(t *testing.T) {
	in := "    pvtr run\n      --target x\n\n    pvtr list  "
	want := "pvtr run\n  --target x\n\npvtr list"
	if got := dedent(in); got != want {
		t.Errorf("dedent = %q, want %q", got, want)
	}
	if got := dedent("\tsource x"); got != "source x" {
		t.Errorf("expected a tab dedented, got %q", got)
	}
}

func TestWriteCodeBlock_LengthensFence(t *testing.T) {
	var b bytes.Buffer
	writeCodeBlock(&b, "has ``` inside")
	if got := b.String(); got != "````text\nhas ``` inside\n````\n\n" {
		t.Errorf("got %q", got)
	}
}

func TestSentence(t *testing.T) {
	for in, want := range map[string]string{
		"Run checks":  "Run checks.",
		"Run checks.": "Run checks.",
		"Ready?":      "Ready?",
		"  padded  ":  "padded.",
		"":            "",
	} {
		if got := sentence(in); got != want {
			t.Errorf("sentence(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWriteMarkdown_ReplacesOnlyMarkdown(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cli")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, "pvtr_removed.md")
	keep := filepath.Join(dir, "image.png")
	index := filepath.Join(dir, IndexFile)
	if err := os.WriteFile(index, []byte(indexHeading(testTree())+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{stale, keep} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteMarkdown(testTree(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("a page for a removed command was kept: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("a file the generator does not own was removed: %v", err)
	}
	for _, name := range []string{IndexFile, "pvtr_config_validate.md"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("expected %s written: %v", name, err)
		}
	}
}

// The directory name is not a pattern, and only the generator's pages are its
// to delete.
func TestWriteMarkdown_DeletesOnlyItsOwnPages(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "c*")
	sibling := filepath.Join(parent, "cli")
	for _, d := range []string{dir, sibling, filepath.Join(dir, "pvtr_dir.md")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Skipf("cannot create %q here: %v", d, err)
		}
	}
	keep := []string{filepath.Join(dir, "CONTRIBUTING.md"), filepath.Join(sibling, "pvtr_other.md")}
	for _, f := range keep {
		if err := os.WriteFile(f, []byte("mine"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteMarkdown(testTree(), dir); err != nil {
		t.Fatal(err)
	}
	for _, f := range append(keep, filepath.Join(dir, "pvtr_dir.md")) {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("%s was removed: %v", f, err)
		}
	}
}

func TestWriteMarkdown_RefusesAnIndexItDidNotWrite(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{IndexFile: "# My project\n", "pvtr_notes.md": "mine"}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteMarkdown(testTree(), dir); err == nil {
		t.Fatal("expected a refusal")
	}
	for name, content := range files {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != content {
			t.Errorf("%s changed: %q %v", name, got, err)
		}
	}
}

func TestWriteMarkdown_RefusesPagesWithoutAnIndex(t *testing.T) {
	dir := t.TempDir()
	page := filepath.Join(dir, "pvtr_notes.md")
	if err := os.WriteFile(page, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteMarkdown(testTree(), dir); err == nil {
		t.Fatal("expected a refusal")
	}
	if got, err := os.ReadFile(page); err != nil || string(got) != "mine" {
		t.Errorf("page changed: %q %v", got, err)
	}
}

func TestWriteMarkdown_DoesNotWriteThroughALink(t *testing.T) {
	for _, name := range []string{IndexFile, "pvtr.md"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := WriteMarkdown(testTree(), dir); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(t.TempDir(), "outside.md")
			content := indexHeading(testTree()) + "\nmine\n"
			if err := os.WriteFile(outside, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(dir, name)
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, link); err != nil {
				t.Skipf("cannot create a symlink here: %v", err)
			}
			if err := WriteMarkdown(testTree(), dir); err == nil {
				t.Fatal("expected a refusal")
			}
			if got, err := os.ReadFile(outside); err != nil || string(got) != content {
				t.Errorf("wrote through the link: %q %v", got, err)
			}
		})
	}
}

func TestIsPageName(t *testing.T) {
	for name, want := range map[string]bool{
		"pvtr.md": true, "pvtr_config_validate.md": true,
		IndexFile: false, "NOTES.md": false, "pvtrx.md": false, "pvtr_notes.txt": false,
	} {
		if got := isPageName(testTree(), name); got != want {
			t.Errorf("isPageName(%q) = %t, want %t", name, got, want)
		}
	}
}

func TestWriteMarkdown_RefusesSymlinkOutputDir(t *testing.T) {
	for _, trailing := range []bool{false, true} {
		name := "no trailing separator"
		if trailing {
			name = "with trailing separator"
		}
		t.Run(name, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "outside")
			if err := os.MkdirAll(target, 0o755); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(t.TempDir(), "docs")
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("cannot create a symlink here: %v", err)
			}
			dir := link
			if trailing {
				dir += string(filepath.Separator)
			}
			err := WriteMarkdown(testTree(), dir)
			if err == nil || !strings.Contains(err.Error(), "is a link") {
				t.Fatalf("WriteMarkdown(%q) = %v, want link refusal error", dir, err)
			}
			entries, readErr := os.ReadDir(target)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(entries) != 0 {
				t.Errorf("wrote %d files through symlink into %s", len(entries), target)
			}
		})
	}
}
