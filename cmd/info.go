package cmd

import (
	"github.com/privateerproj/privateer-sdk/command/harness"
)

func (c *CLI) addInfoCmd() {
	c.rootCmd.AddCommand(harness.GetInfoCmd(func() harness.Writer { return c.writer }))
}
