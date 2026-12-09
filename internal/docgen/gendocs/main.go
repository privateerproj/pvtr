// Command gendocs writes pvtr's Markdown command reference. Run it through
// `make docs`, which writes docs/cli.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/privateerproj/pvtr/internal/docgen"
)

func main() {
	out := flag.String("out", "docs/cli", "directory to write the Markdown reference to")
	flag.Parse()

	docgen.ClearPVTREnv()
	if err := docgen.WriteMarkdown(docgen.ReferenceRoot(), *out); err != nil {
		fmt.Fprintf(os.Stderr, "gendocs: %v\n", err)
		os.Exit(1)
	}
}
