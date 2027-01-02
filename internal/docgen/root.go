package docgen

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/privateerproj/pvtr/cmd"
)

// HomePlaceholder stands in for the user's home directory in flag defaults,
// so the reference reads the same whoever generates it.
const HomePlaceholder = "~"

// ReferenceRoot builds pvtr's command tree as a user sees it: every command
// registered, the completion command cobra adds when pvtr starts, and each
// command's --help flag set up as cobra sets it up before running. Flag
// defaults that hold the home directory are rewritten with HomePlaceholder.
//
// PVTR_ variables and config files do not change the tree: they are read only
// when a command runs. HOME does, through the --binaries-path default, which
// is why it is rewritten.
func ReferenceRoot() *cobra.Command {
	// Cobra adds --version only to a command with a version, and every built
	// pvtr has one. The pages do not print its value.
	root := cmd.NewCLI("edge", "", "").Root()
	root.InitDefaultCompletionCmd()
	initHelpFlags(root)
	root.InitDefaultVersionFlag()
	if home, err := os.UserHomeDir(); err == nil {
		PortableDefaults(root, home)
	}
	return root
}

// initHelpFlags sets up each command's --help flag, as cobra does for the
// command it runs. That also merges the flags a command inherits into its own
// flag set, which is what makes `pvtr login --help` print "pvtr login [flags]",
// so the reference's usage lines match what --help prints.
func initHelpFlags(c *cobra.Command) {
	c.InitDefaultHelpFlag()
	for _, child := range c.Commands() {
		initHelpFlags(child)
	}
}

// PortableDefaults rewrites every flag default in the tree under home to
// start with HomePlaceholder instead, with forward slashes, so a default such
// as --binaries-path reads ~/.privateer/bin on every OS. That includes a home
// that is a filesystem root, such as / for a user with no home directory in a
// container, where every absolute default is under it.
func PortableDefaults(root *cobra.Command, home string) {
	if home == "" {
		return
	}
	home = filepath.Clean(home)
	rewrite := func(f *pflag.Flag) {
		// Rel fails for a relative default, such as evaluation_results, and
		// starts with .. for one outside home.
		rel, err := filepath.Rel(home, filepath.Clean(f.DefValue))
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return
		}
		if rel == "." {
			f.DefValue = HomePlaceholder
			return
		}
		f.DefValue = HomePlaceholder + "/" + filepath.ToSlash(rel)
	}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		c.PersistentFlags().VisitAll(rewrite)
		c.Flags().VisitAll(rewrite)
		for _, child := range c.Commands() {
			walk(child)
		}
	}
	walk(root)
}
