// Package docgen writes pvtr's command reference from the live cobra command
// tree, so the reference cannot describe flags or commands pvtr does not have.
package docgen

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// IndexFile is the page that lists every command. GitHub renders README.md
// when someone opens the directory.
const IndexFile = "README.md"

// Page is one generated file: its name inside the output directory and its
// contents.
type Page struct {
	Name    string
	Content []byte
}

// MarkdownPages renders one page per documented command, plus the index. The
// pages are in a stable order and do not depend on the machine they were made
// on, so they can be committed and compared.
func MarkdownPages(root *cobra.Command) []Page {
	cmds := documentedCommands(root)
	pages := make([]Page, 0, len(cmds)+1)
	pages = append(pages, Page{Name: IndexFile, Content: renderIndex(root, cmds)})
	for _, c := range cmds {
		pages = append(pages, Page{Name: pageName(c), Content: renderCommand(c)})
	}
	return pages
}

// WriteMarkdown replaces the reference in dir with the one for root. Only the
// generator's own files are touched: the index and the pages named after root,
// so a page left by a removed or renamed command is deleted and every other
// file is kept.
//
// Before changing anything it refuses a directory it cannot tell is its own,
// one whose index it did not write or that has such pages and no index, and
// one where a file it would write is a link or other special file, which would
// be written through to wherever it points.
func WriteMarkdown(root *cobra.Command, dir string) error {
	if err := makeOutputDir(dir); err != nil {
		return err
	}
	// Listed rather than globbed, so that characters such as * in dir are
	// taken literally.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var stale []string
	for _, entry := range entries {
		if isPageName(root, entry.Name()) && entry.Type().IsRegular() {
			stale = append(stale, filepath.Join(dir, entry.Name()))
		}
	}
	if err := checkIndex(root, dir, len(stale) > 0); err != nil {
		return err
	}
	pages := MarkdownPages(root)
	for _, p := range pages {
		if err := checkWritable(filepath.Join(dir, p.Name)); err != nil {
			return err
		}
	}
	for _, path := range stale {
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	for _, p := range pages {
		if err := os.WriteFile(filepath.Join(dir, p.Name), p.Content, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// checkIndex refuses a directory that does not look like the generator's: the
// index must be one it wrote, and may be absent only when there are no pages.
func checkIndex(root *cobra.Command, dir string, hasPages bool) error {
	index := filepath.Join(dir, IndexFile)
	switch info, err := os.Lstat(index); {
	case errors.Is(err, fs.ErrNotExist):
		if hasPages {
			return fmt.Errorf("%s has %s pages but no %s; choose another directory, or delete the pages", dir, root.Name(), IndexFile)
		}
		return nil
	case err != nil:
		return err
	case !info.Mode().IsRegular():
		return fmt.Errorf("%s is not a regular file; remove it and run again", index)
	}
	data, err := os.ReadFile(index)
	if err != nil {
		return err
	}
	if !bytes.HasPrefix(data, []byte(indexHeading(root))) {
		return fmt.Errorf("%s was not written by the generator; choose another directory", index)
	}
	return nil
}

// isPageName reports whether name is that of a command's page. Together with
// IndexFile these are the files the generator owns.
func isPageName(root *cobra.Command, name string) bool {
	return name == root.Name()+".md" || (strings.HasPrefix(name, root.Name()+"_") && strings.HasSuffix(name, ".md"))
}

// makeOutputDir creates dir for generated files. A link there is refused: a
// committed one would have the files written wherever it points.
func makeOutputDir(dir string) error {
	dir = filepath.Clean(dir)
	switch info, err := os.Lstat(dir); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case info.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("%s is a link; remove it and run again", dir)
	}
	return os.MkdirAll(dir, 0o755)
}

// checkWritable refuses to write over anything but a regular file, since a
// link or other special file would be written through.
func checkWritable(path string) error {
	switch info, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case !info.Mode().IsRegular():
		return fmt.Errorf("%s is not a regular file; remove it and run again", path)
	}
	return nil
}

// indexHeading is the index's first line, by which the generator knows its own.
func indexHeading(root *cobra.Command) string {
	return "# " + root.Name() + " command reference"
}

// documentedCommands walks the tree depth first in cobra's sorted order and
// returns every command a user can run or read help for. Hidden commands and
// cobra's own help command are left out.
func documentedCommands(root *cobra.Command) []*cobra.Command {
	var out []*cobra.Command
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		out = append(out, c)
		for _, child := range visibleChildren(c) {
			walk(child)
		}
	}
	walk(root)
	return out
}

func visibleChildren(c *cobra.Command) []*cobra.Command {
	var out []*cobra.Command
	for _, child := range c.Commands() {
		if child.IsAvailableCommand() || child.IsAdditionalHelpTopicCommand() {
			out = append(out, child)
		}
	}
	return out
}

// pageName is the file for c: its command path joined with underscores, as
// cobra's own generators name them, so "pvtr config validate" is
// pvtr_config_validate.md.
func pageName(c *cobra.Command) string {
	return strings.ReplaceAll(c.CommandPath(), " ", "_") + ".md"
}

func renderIndex(root *cobra.Command, cmds []*cobra.Command) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s\n\n", indexHeading(root))
	b.WriteString(generatedNotice)
	fmt.Fprintf(&b, "Run `%s <command> --help` for the same text in a terminal.\n\n", root.Name())
	b.WriteString("| Command | Description |\n")
	b.WriteString("| --- | --- |\n")
	for _, c := range cmds {
		fmt.Fprintf(&b, "| [%s](%s) | %s |\n", c.CommandPath(), pageName(c), escapeTableCell(c.Short))
	}
	return b.Bytes()
}

// generatedNotice tells a reader not to edit the pages by hand. It is plain
// text rather than an HTML comment so it passes markdownlint's no-HTML rule.
const generatedNotice = "These pages are generated from pvtr's commands by `make docs`. " +
	"Edit the command's help text in `cmd/`, not these files.\n\n"

func renderCommand(c *cobra.Command) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "# %s\n\n", c.CommandPath())
	if c.Short != "" {
		fmt.Fprintf(&b, "%s\n\n", escapeText(sentence(c.Short)))
	}
	if c.Runnable() {
		b.WriteString("## Usage\n\n")
		writeCodeBlock(&b, c.UseLine())
	}
	if long := strings.TrimSpace(c.Long); long != "" {
		b.WriteString("## Description\n\n")
		writeParagraphs(&b, long)
	}
	if len(c.Aliases) > 0 {
		b.WriteString("## Aliases\n\n")
		writeCodeBlock(&b, strings.Join(append([]string{c.Name()}, c.Aliases...), ", "))
	}
	if ex := strings.TrimRight(c.Example, " \n"); ex != "" {
		b.WriteString("## Examples\n\n")
		writeCodeBlock(&b, dedent(ex))
	}
	if children := visibleChildren(c); len(children) > 0 {
		b.WriteString("## Commands\n\n")
		for _, child := range children {
			fmt.Fprintf(&b, "- [%s](%s): %s\n", child.CommandPath(), pageName(child), escapeText(child.Short))
		}
		b.WriteString("\n")
	}
	if usage := flagUsages(c.NonInheritedFlags()); usage != "" {
		b.WriteString("## Flags\n\n")
		writeCodeBlock(&b, usage)
	}
	if usage := flagUsages(c.InheritedFlags()); usage != "" {
		b.WriteString("## Flags inherited from parent commands\n\n")
		writeCodeBlock(&b, usage)
	}
	if c.HasParent() {
		b.WriteString("## See also\n\n")
		p := c.Parent()
		fmt.Fprintf(&b, "- [%s](%s): %s\n", p.CommandPath(), pageName(p), escapeText(p.Short))
		fmt.Fprintf(&b, "- [Command reference](%s)\n\n", IndexFile)
	}
	return append(bytes.TrimRight(b.Bytes(), "\n"), '\n')
}

// flagUsages is pflag's own help listing, the text --help prints, with the
// trailing newline dropped.
func flagUsages(fs *pflag.FlagSet) string {
	return strings.TrimRight(fs.FlagUsages(), "\n")
}

// writeCodeBlock writes s as a fenced text block. Help text is plain text, so
// it is fenced as text rather than as a language; the fence is lengthened if
// s itself holds a run of backticks.
func writeCodeBlock(b *bytes.Buffer, s string) {
	fence := "```"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	fmt.Fprintf(b, "%stext\n%s\n%s\n\n", fence, s, fence)
}

// writeParagraphs writes help text that was written for a terminal. Blank
// lines separate paragraphs. A paragraph whose lines are indented or start
// like a list or a command is kept as a text block, so its line breaks and
// alignment survive; anything else is joined into one Markdown paragraph.
func writeParagraphs(b *bytes.Buffer, text string) {
	for _, para := range splitParagraphs(text) {
		if preformatted(para) {
			writeCodeBlock(b, dedent(para))
			continue
		}
		lines := strings.Split(para, "\n")
		for i := range lines {
			// A terminal shows "#### Linux:" as it is; in Markdown it would be
			// a heading out of step with the page's own, so it stays text.
			lines[i] = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(lines[i]), "#"))
		}
		fmt.Fprintf(b, "%s\n\n", escapeText(strings.Join(lines, " ")))
	}
}

func splitParagraphs(text string) []string {
	var out []string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.Join(cur, "\n"))
			cur = nil
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		cur = append(cur, strings.TrimRight(line, " \t"))
	}
	flush()
	return out
}

// preformatted reports whether a help paragraph depends on its line breaks:
// any indented line or list item, or a paragraph that opens like a shell
// prompt or a pvtr invocation. Only the opening line is checked for those two,
// because a wrapped sentence can carry "pvtr" to the start of a later line, as
// in "...does not stop\npvtr from working".
func preformatted(para string) bool {
	lines := strings.Split(para, "\n")
	for _, prefix := range []string{"$ ", "pvtr "} {
		if strings.HasPrefix(lines[0], prefix) {
			return true
		}
	}
	for _, line := range lines {
		if line != strings.TrimLeft(line, " \t") {
			return true
		}
		for _, prefix := range []string{"- ", "* "} {
			if strings.HasPrefix(line, prefix) {
				return true
			}
		}
	}
	return false
}

// dedent removes the indentation every non-blank line shares, and turns tabs
// into spaces so markdownlint's no-hard-tabs rule holds inside code blocks.
func dedent(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\t", "    "), "\n")
	common := -1
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		n := len(line) - len(strings.TrimLeft(line, " "))
		if common < 0 || n < common {
			common = n
		}
	}
	for i, line := range lines {
		if len(line) >= common && common > 0 {
			lines[i] = line[common:]
		}
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return strings.Join(lines, "\n")
}

// sentence ends s with a full stop, as the first line of each page reads as
// prose rather than as a menu entry.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") {
		return s
	}
	return s + "."
}

// textEscaper escapes the characters help text uses literally but Markdown
// would read as syntax: <namespace> would be an HTML tag, and * or [ ] could
// start emphasis or a link. Backticks are kept, since help text uses them to
// mark code.
var textEscaper = strings.NewReplacer(
	`\`, `\\`,
	`<`, `\<`,
	`>`, `\>`,
	`*`, `\*`,
	`[`, `\[`,
	`]`, `\]`,
)

// urlPattern finds web addresses in help text. Trailing punctuation that ends
// the sentence is not part of the address.
var urlPattern = regexp.MustCompile(`https?://[^\s<>()]*[^\s<>().,;:!?'"]`)

// escapeText escapes Markdown syntax in help text and wraps each web address
// in angle brackets, which Markdown shows as a link and markdownlint accepts.
func escapeText(s string) string {
	var b strings.Builder
	last := 0
	for _, loc := range urlPattern.FindAllStringIndex(s, -1) {
		b.WriteString(textEscaper.Replace(s[last:loc[0]]))
		b.WriteString("<" + s[loc[0]:loc[1]] + ">")
		last = loc[1]
	}
	b.WriteString(textEscaper.Replace(s[last:]))
	return b.String()
}

func escapeTableCell(s string) string {
	return strings.ReplaceAll(escapeText(s), "|", `\|`)
}
