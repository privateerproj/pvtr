// Command gendocs writes pvtr's documentation from its commands. `make docs`
// runs it to write the Markdown reference in docs/cli, and the man pages and
// shell completion scripts in manpages/ and completions/, which release
// archives ship. All three are committed, so a release runs none of this.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/privateerproj/pvtr/internal/docgen"
)

func main() {
	out := flag.String("out", "docs/cli", "directory to write the Markdown reference to; empty to skip it")
	man := flag.String("man", "", "directory to write man pages to; empty to skip them")
	completions := flag.String("completions", "", "directory to write shell completion scripts to; empty to skip them")
	flag.Parse()

	if err := run(*out, *man, *completions); err != nil {
		fmt.Fprintf(os.Stderr, "gendocs: %v\n", err)
		os.Exit(1)
	}
}

func run(out, man, completions string) error {
	if out == "" && man == "" && completions == "" {
		return fmt.Errorf("nothing to write: give -out, -man or -completions")
	}
	root := docgen.ReferenceRoot()
	if out != "" {
		if err := docgen.WriteMarkdown(root, out); err != nil {
			return fmt.Errorf("markdown reference: %w", err)
		}
	}
	if man != "" {
		if err := docgen.WriteMan(root, man); err != nil {
			return fmt.Errorf("man pages: %w", err)
		}
	}
	if completions != "" {
		if err := docgen.WriteCompletions(root, completions); err != nil {
			return fmt.Errorf("completions: %w", err)
		}
	}
	return nil
}
