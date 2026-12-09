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
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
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

// WriteMan writes a man page for every documented command into dir, named
// like pvtr.1 and pvtr-config-validate.1. date is printed in each page's
// header; pass the release's commit date so the pages are reproducible.
func WriteMan(root *cobra.Command, dir string, date time.Time) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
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

	return doc.GenManTreeFromOpts(root, doc.GenManTreeOptions{
		Header: &doc.GenManHeader{
			Section: ManSection,
			Date:    &date,
			Source:  "pvtr",
			Manual:  "pvtr manual",
		},
		Path:             dir,
		CommandSeparator: "-",
	})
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

// ParseDate reads a man page date given as YYYY-MM-DD or as an RFC 3339 time,
// such as GoReleaser's {{ .CommitDate }}. An empty string means
// SOURCE_DATE_EPOCH when it is set, for reproducible builds, and today
// otherwise.
func ParseDate(s string) (time.Time, error) {
	if s == "" {
		if epoch := os.Getenv("SOURCE_DATE_EPOCH"); epoch != "" {
			var secs int64
			if _, err := fmt.Sscan(epoch, &secs); err != nil {
				return time.Time{}, fmt.Errorf("SOURCE_DATE_EPOCH %q is not a number of seconds", epoch)
			}
			return time.Unix(secs, 0).UTC(), nil
		}
		return time.Now().UTC(), nil
	}
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return t, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("date %q is neither YYYY-MM-DD nor RFC 3339", s)
	}
	return t.UTC(), nil
}
