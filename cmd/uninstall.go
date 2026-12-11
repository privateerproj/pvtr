package cmd

import (
	"github.com/privateerproj/privateer-sdk/command/harness"
)

func (c *CLI) addUninstallCmd() {
	c.rootCmd.AddCommand(harness.GetUninstallCmd(func() harness.Writer { return c.writer }))
}
