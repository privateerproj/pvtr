package cmd

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/command/harness"
)

// runFn is the function used by runCmd to execute plugins. It's a package-level
// variable so tests can swap it out to avoid actually running plugins.
var runFn = func(ctx context.Context, c *CLI) int {
	if ctx == nil {
		ctx = context.Background()
	}
	c.setupCloseHandler()
	return harness.Run(ctx, c.writer, c.logger, harness.GetPlugins)
}

func (c *CLI) addRunCmd() {
	runCmd := &cobra.Command{
		Use:   "run",
		Short: "Run plugins that have been specified in the config.",
		Long: `
When everything is battoned down, it is time to run forth.`,
		Args: noArgsBadUsage,
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = false
			cmd.SilenceErrors = false
			c.logger.Trace("run called")
			exitCode := runFn(cmd.Context(), c)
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
	resetSilenceBeforeValidation(runCmd)
	// Execution-specific flags (output, write-directory, etc.) live on the run
	// command rather than the shared root, so their shorthands (e.g. -o) do not
	// collide with sibling subcommands like generate-plugin's --output-dir.
	command.SetRunFlags(runCmd)
	c.rootCmd.AddCommand(runCmd)
}
