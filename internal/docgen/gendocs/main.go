// Command gendocs writes pvtr's documentation from its commands. `make docs`
// runs it to write the Markdown reference in docs/cli; the release runs it to
// write the man pages and shell completion scripts each archive ships.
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
	date := flag.String("date", "", "date for the man page headers, YYYY-MM-DD or RFC 3339 (default: SOURCE_DATE_EPOCH, else today)")
	flag.Parse()

	if err := run(*out, *man, *completions, *date); err != nil {
		fmt.Fprintf(os.Stderr, "gendocs: %v\n", err)
		os.Exit(1)
	}
}

func run(out, man, completions, date string) error {
	if out == "" && man == "" && completions == "" {
		return fmt.Errorf("nothing to write: give -out, -man or -completions")
	}
	manDate, err := docgen.ParseDate(date)
	if err != nil {
		return err
	}

	docgen.ClearPVTREnv()
	root := docgen.ReferenceRoot()
	if out != "" {
		if err := docgen.WriteMarkdown(root, out); err != nil {
			return fmt.Errorf("markdown reference: %w", err)
		}
	}
	if man != "" {
		if err := docgen.WriteMan(root, man, manDate); err != nil {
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
