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
// The caller is responsible for the environment: a PVTR_ variable that
// changes a default (PVTR_HUB_URL, for one) would change the reference.
func ReferenceRoot() *cobra.Command {
	root := cmd.NewCLI("", "", "").Root()
	root.InitDefaultCompletionCmd()
	initHelpFlags(root)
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

// ClearPVTREnv unsets every PVTR_ variable in this process, so defaults that
// read the environment fall back to their built-in values. The generator calls
// it before ReferenceRoot.
func ClearPVTREnv() {
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "PVTR_") {
			_ = os.Unsetenv(name)
		}
	}
}
