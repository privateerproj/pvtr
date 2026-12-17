package cmd

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/privateerproj/privateer-sdk/command/harness"
)

func (c *CLI) addInstallCmd() {
	installCmd := harness.GetInstallCmd(func() harness.Writer { return c.writer })
	installCmd.Args = installArgs(installCmd.Args)
	installCmd.RunE = c.installRunE(installCmd.RunE)
	c.rootCmd.AddCommand(installCmd)
}

// installRunE ensures --from-config fails cleanly when no config file was
// loaded or reading the config failed, instead of silently returning 0.
func (c *CLI) installRunE(sdkRunE func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		if fromConfig, _ := cmd.Flags().GetBool("from-config"); fromConfig {
			if err := c.requireConfigFile(); err != nil {
				return err
			}
		}
		if sdkRunE == nil {
			return nil
		}
		return sdkRunE(cmd, args)
	}
}

// installArgs rejects asking for more than one install source. The SDK's
// install takes the first of --local, --from-config and a coordinate and
// ignores the rest, so a combined request would install something other than
// what was asked, or nothing, and still succeed.
func installArgs(sdkArgs cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if sdkArgs != nil {
			if err := sdkArgs(cmd, args); err != nil {
				return err
			}
		}
		local, _ := cmd.Flags().GetString("local")
		fromConfig, _ := cmd.Flags().GetBool("from-config")
		if local != "" && fromConfig {
			return errors.New("--local and --from-config cannot be used together")
		}
		if len(args) > 0 && (local != "" || fromConfig) {
			return errors.New("a plugin coordinate cannot be used with --local or --from-config")
		}
		return nil
	}
}
