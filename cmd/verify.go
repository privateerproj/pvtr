package cmd

import (
	"github.com/privateerproj/privateer-sdk/command/harness"
)

func (c *CLI) addVerifyCmd() {
	c.rootCmd.AddCommand(harness.GetVerifyCmd(func() harness.Writer { return c.writer }))
}
