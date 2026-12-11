package cmd

import (
	"github.com/privateerproj/privateer-sdk/command/harness"
)

func (c *CLI) addOutdatedCmd() {
	c.rootCmd.AddCommand(harness.GetOutdatedCmd(func() harness.Writer { return c.writer }))
}
