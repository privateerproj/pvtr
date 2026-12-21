package cmd

import (
	"github.com/privateerproj/privateer-sdk/command/harness"
)

func (c *CLI) addUpdateCmd() {
	c.rootCmd.AddCommand(harness.GetUpdateCmd(func() harness.Writer { return c.writer }))
}
