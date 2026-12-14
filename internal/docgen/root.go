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
// as --binaries-path reads ~/.privateer/bin on every OS.
func PortableDefaults(root *cobra.Command, home string) {
	if home == "" {
		return
	}
	home = filepath.Clean(home)
	rewrite := func(f *pflag.Flag) {
		def := filepath.Clean(f.DefValue)
		if def != home && !strings.HasPrefix(def, home+string(filepath.Separator)) {
			return
		}
		f.DefValue = HomePlaceholder + filepath.ToSlash(strings.TrimPrefix(def, home))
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
