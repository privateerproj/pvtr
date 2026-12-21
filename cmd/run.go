package cmd

import (
	"context"
	"errors"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/command/harness"
)

// runFn is the function used by runCmd to execute plugins. It's a package-level
// variable so tests can swap it out to avoid actually running plugins.
//
// It installs no signal handler of its own. ctx is cancelled on the first
// SIGINT or SIGTERM, and harness.Run then starts no more plugins and asks the
// running ones to revert their changes and stop. Exiting on the signal instead
// would leave those plugins running with their changes in place.
var runFn = func(ctx context.Context, c *CLI) int {
	if ctx == nil {
		ctx = context.Background()
	}
	return harness.Run(ctx, c.writer, c.logger, harness.GetPlugins)
}

func (c *CLI) addRunCmd() {
	runCmd := &cobra.Command{
		Use:   "run",
		Short: "Run plugins that have been specified in the config.",
		Long: `Run every target in the config with the plugin it names.

pvtr reads the file passed with -c, or ./config.yml, or ~/.privateer/config.yml.
Results are written to evaluation_results/<target>/ (change it with -w), with the run log next to them.

pvtr logs at error level by default, so a run where every check passes prints nothing.
Use -l info to see each check as it runs.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c.logger.Trace("run called")
			if c.configErr != nil {
				return newBadUsageErrorNoUsage(c.configErr)
			}
			// With no config file there are no targets, and the SDK would
			// report `no plugins were requested in config ""` and exit with
			// NoTests, as though a config had been read and was empty.
			if viper.ConfigFileUsed() == "" {
				return newBadUsageErrorNoUsage(errors.New(noConfigFileMessage + "; pvtr init writes a starter one"))
			}
			if err := preflightRunOutputs(); err != nil {
				return err
			}
			exitCode := runFn(cmd.Context(), c)
			if exitCode == 0 {
				return nil
			}
			return newSilentExitError(exitCode)
		},
	}
	// Execution-specific flags (output, write-directory, etc.) live on the run
	// command rather than the shared root, so their shorthands (e.g. -o) do not
	// collide with sibling subcommands like generate-plugin's --output-dir.
	command.SetRunFlags(runCmd)
	c.rootCmd.AddCommand(runCmd)
}
