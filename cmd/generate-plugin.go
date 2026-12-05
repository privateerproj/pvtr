package cmd

import (
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command/harness"
)

// generatePluginFn is the function used by genPluginCmd to generate a plugin. It's a package-level
// variable so tests can swap it out to avoid actually running plugin generation.
var generatePluginFn = func(c *CLI) int {
	c.setupCloseHandler()
	return harness.GeneratePlugin(c.logger)
}

func (c *CLI) addGenPluginCmd() {
	genPluginCmd := &cobra.Command{
		Use:   "generate-plugin",
		Args:  noArgsBadUsage,
		Short: "Generate a new plugin",
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = false
			cmd.SilenceErrors = false
			c.logger.Trace("generate-plugin called")
			exitCode := generatePluginFn(c)
			if exitCode == 0 {
				return nil
			}
			// The harness already logged/reported the failure; suppress Cobra's
			// duplicate error line and usage dump while preserving pre-RunE errors.
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			return &exitCodeError{code: exitCode, silent: true}
		},
	}
	resetSilenceBeforeValidation(genPluginCmd)

	genPluginCmd.Flags().StringP("source-path", "p", "", "The source file to generate the plugin from")
	genPluginCmd.Flags().StringP("local-templates", "", "", "Path to a directory to use instead of downloading the latest templates")
	genPluginCmd.Flags().StringP("service-name", "n", "", "The name of the service (e.g. 'ECS, AKS, GCS')")
	genPluginCmd.Flags().StringP("organization", "g", "", "The GitHub organization for the plugin (e.g. 'privateerproj')")
	genPluginCmd.Flags().StringP("output-dir", "o", "generated-plugin/", "Pathname for the generated plugin")

	_ = viper.BindPFlag("source-path", genPluginCmd.Flags().Lookup("source-path"))
	_ = viper.BindPFlag("local-templates", genPluginCmd.Flags().Lookup("local-templates"))
	_ = viper.BindPFlag("service-name", genPluginCmd.Flags().Lookup("service-name"))
	_ = viper.BindPFlag("organization", genPluginCmd.Flags().Lookup("organization"))
	_ = viper.BindPFlag("output-dir", genPluginCmd.Flags().Lookup("output-dir"))

	c.rootCmd.AddCommand(genPluginCmd)
}
