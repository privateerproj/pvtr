package cmd

import (
	"github.com/privateerproj/privateer-sdk/command/harness"
)

func (c *CLI) addSearchCmd() {
	c.rootCmd.AddCommand(harness.GetSearchCmd(func() harness.Writer { return c.writer }))
}
