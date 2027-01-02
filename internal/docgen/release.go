package docgen

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/cobra/doc"
	"github.com/spf13/pflag"
)

// Completion is a shell completion script shipped in a release archive: the
// shell it is for and the file name that shell expects.
type Completion struct {
	Shell string
	File  string
	gen   func(root *cobra.Command, w io.Writer) error
}

// Completions are the scripts a release ships, under completions/ in each
// archive. The file names are the ones each shell, and Homebrew's
// bash_completion, zsh_completion and fish_completion helpers, look for.
var Completions = []Completion{
	{Shell: "bash", File: "pvtr.bash", gen: func(r *cobra.Command, w io.Writer) error { return r.GenBashCompletionV2(w, true) }},
	{Shell: "zsh", File: "_pvtr", gen: func(r *cobra.Command, w io.Writer) error { return r.GenZshCompletion(w) }},
	{Shell: "fish", File: "pvtr.fish", gen: func(r *cobra.Command, w io.Writer) error { return r.GenFishCompletion(w, true) }},
	{Shell: "powershell", File: "pvtr.ps1", gen: func(r *cobra.Command, w io.Writer) error { return r.GenPowerShellCompletionWithDesc(w) }},
}

// WriteCompletions writes every completion script into dir. They are the same
// scripts `pvtr completion <shell>` prints, made ahead of time so a package
// manager can install them without running pvtr.
func WriteCompletions(root *cobra.Command, dir string) error {
	if err := makeOutputDir(dir); err != nil {
		return err
	}
	for _, c := range Completions {
		if err := checkWritable(filepath.Join(dir, c.File)); err != nil {
			return err
		}
	}
	for _, c := range Completions {
		var b bytes.Buffer
		if err := c.gen(root, &b); err != nil {
			return fmt.Errorf("%s completion: %w", c.Shell, err)
		}
		if err := os.WriteFile(filepath.Join(dir, c.File), b.Bytes(), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// ManSection is the man page section pvtr's pages go in: user commands.
const ManSection = "1"

// WriteMan replaces pvtr's man pages in dir with one for every documented
// command, named like pvtr.1 and pvtr-config-validate.1. The headers carry no
// date, so that the committed pages change only when a command does.
func WriteMan(root *cobra.Command, dir string) error {
	if err := makeOutputDir(dir); err != nil {
		return err
	}
	if err := checkManPages(root, dir); err != nil {
		return err
	}
	if err := removeManPages(root, dir); err != nil {
		return err
	}
	// cobra renders help text through a Markdown converter, which would drop
	// <namespace> as an HTML tag and read * or _ as emphasis. Escape it for
	// the man pages only, and put the help text back afterwards so the same
	// tree can still be rendered as the Markdown reference.
	restore := escapeHelpForMan(root)
	defer restore()

	disabled := root.DisableAutoGenTag
	root.DisableAutoGenTag = true
	defer func() { root.DisableAutoGenTag = disabled }()

	// cobra always prints a date, today's when given none. A zero one is
	// recognizable, and is blanked below.
	var none time.Time
	err := doc.GenManTreeFromOpts(root, doc.GenManTreeOptions{
		Header: &doc.GenManHeader{
			Section: ManSection,
			Date:    &none,
			Source:  "pvtr",
			Manual:  "pvtr manual",
		},
		Path:             dir,
		CommandSeparator: "-",
	})
	if err != nil {
		return err
	}
	pages, err := manPages(root, dir)
	if err != nil {
		return err
	}
	dated := []byte(`"` + none.Format("Jan 2006") + `"`)
	for _, page := range pages {
		data, err := os.ReadFile(page)
		if err != nil {
			return err
		}
		if err := os.WriteFile(page, bytes.Replace(data, dated, []byte(`""`), 1), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// checkManPages refuses a directory where a page's name belongs to a link or
// other special file, before anything is removed or written.
func checkManPages(root *cobra.Command, dir string) error {
	for _, c := range documentedCommands(root) {
		name := strings.ReplaceAll(c.CommandPath(), " ", "-") + "." + ManSection
		if err := checkWritable(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

// manPages lists root's man pages in dir: the files WriteMan owns.
func manPages(root *cobra.Command, dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var pages []string
	for _, entry := range entries {
		name := entry.Name()
		owned := name == root.Name()+"."+ManSection ||
			(strings.HasPrefix(name, root.Name()+"-") && strings.HasSuffix(name, "."+ManSection))
		if owned && entry.Type().IsRegular() {
			pages = append(pages, filepath.Join(dir, name))
		}
	}
	return pages, nil
}

// removeManPages deletes the pages of commands that may no longer exist.
func removeManPages(root *cobra.Command, dir string) error {
	pages, err := manPages(root, dir)
	if err != nil {
		return err
	}
	for _, page := range pages {
		if err := os.Remove(page); err != nil {
			return err
		}
	}
	return nil
}

// manEscaper backslash-escapes the Markdown syntax help text uses literally.
// Backticks stay, since help text uses them for code.
var manEscaper = strings.NewReplacer(
	`\`, `\\`,
	`<`, `\<`,
	`>`, `\>`,
	`*`, `\*`,
	`_`, `\_`,
	`[`, `\[`,
	`]`, `\]`,
)

// escapeHelpForMan escapes the usage line, Short, Long and every flag's help
// text in the tree, and returns a function that restores the originals.
func escapeHelpForMan(root *cobra.Command) func() {
	var undo []func()
	seen := map[*pflag.Flag]bool{}
	escapeFlag := func(f *pflag.Flag) {
		if seen[f] {
			return
		}
		seen[f] = true
		usage := f.Usage
		f.Usage = escapeMarkdownProse(usage)
		undo = append(undo, func() { f.Usage = usage })
	}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		use, short, long := c.Use, c.Short, c.Long
		undo = append(undo, func() { c.Use, c.Short, c.Long = use, short, long })
		// The first word of Use is the command's name, which cobra matches
		// arguments against; only the argument summary after it is escaped.
		if name, args, ok := strings.Cut(c.Use, " "); ok {
			c.Use = name + " " + escapeMarkdownProse(args)
		}
		c.Short = escapeMarkdownProse(c.Short)
		c.Long = escapeMarkdownProse(c.Long)
		c.PersistentFlags().VisitAll(escapeFlag)
		c.Flags().VisitAll(escapeFlag)
		for _, child := range c.Commands() {
			walk(child)
		}
	}
	walk(root)
	return func() {
		for _, u := range undo {
			u()
		}
	}
}

// escapeMarkdownProse escapes Markdown syntax in text that a Markdown
// converter will read, leaving code alone: a backslash inside a code span or
// an indented code block is printed as it is, so escaping there would put
// stray backslashes in the page.
func escapeMarkdownProse(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "    ") {
			continue
		}
		parts := strings.Split(line, "`")
		for j := 0; j < len(parts); j += 2 {
			parts[j] = manEscaper.Replace(parts[j])
		}
		lines[i] = strings.Join(parts, "`")
	}
	return strings.Join(lines, "\n")
}
