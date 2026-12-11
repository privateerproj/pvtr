package cmd

import (
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command/harness"
)

// generatePluginFn is the function used by genPluginCmd to generate a plugin. It's a package-level
// variable so tests can swap it out to avoid actually running plugin generation.
var generatePluginFn = func(c *CLI) int {
	cleanup := c.setupCloseHandler()
	defer cleanup()
	return harness.GeneratePlugin(c.logger)
}

func (c *CLI) addGenPluginCmd() {
	genPluginCmd := &cobra.Command{
		Use:   "generate-plugin",
		Args:  cobra.NoArgs,
		Short: "Generate a new plugin",
		Long: `Generate the source code for a new plugin from a Gemara control catalog.

--source-path, --service-name and --organization are required. If one is
missing, the command exits with status 4.

--source-path is a local file or a URL for the catalog the plugin will assess.
The plugin is written to --output-dir (default generated-plugin/).

Unless --local-templates is set, the plugin templates are cloned from
github.com/privateerproj/plugin-generator-templates into a privateer-templates
folder in the system temp directory, replacing any earlier copy.

After the templates are rendered, it runs go get and go mod tidy in the output
directory to bring the plugin's dependencies up to date.

Exits with status 0 on success, 1 if some templates failed to render, and 3 on
an I/O, fetch or parse error, or if updating the dependencies fails.`,
		Example: `  pvtr generate-plugin -p catalog.yaml -n ECS -g my-org
  pvtr generate-plugin -p catalog.yaml -n ECS -g my-org -o ./my-plugin
  pvtr generate-plugin -p catalog.yaml -n ECS -g my-org --local-templates ./templates`,
		RunE: func(cmd *cobra.Command, args []string) error {
			c.logger.Trace("generate-plugin called")
			exitCode := generatePluginFn(c)
			if exitCode == 0 {
				return nil
			}
			return newSilentExitError(exitCode)
		},
	}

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
