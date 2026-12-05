package cmd

import (
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

// versionInfo is what `pvtr version --json` prints. The JSON field names match
// the ones `pvtr env --json` uses for the same values.
type versionInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildTime string `json:"buildTime"`
}

func (c *CLI) addVersionCmd() {
	versionCmd := &cobra.Command{
		Use:   "version",
		Args:  badUsageArgs(cobra.NoArgs),
		Short: "Display version details.",
		Long: `Display the version, git commit hash, and build timestamp of this pvtr build. Use the --verbose flag to see all details.

Use --json to print all details as a JSON object for scripts and CI; --json always includes every field, so --verbose has no effect with it.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			info := versionInfo{
				Version:   c.buildVersion,
				Commit:    c.buildGitCommitHash,
				BuildTime: c.buildTime,
			}

			asJSON, err := cmd.Flags().GetBool("json")
			if err != nil {
				return fmt.Errorf("reading json flag: %w", err)
			}

			if asJSON {
				err = writeJSON(c.writer, info)
			} else {
				var verbose bool
				verbose, err = cmd.Flags().GetBool("verbose")
				if err != nil {
					return fmt.Errorf("reading verbose flag: %w", err)
				}
				err = writeVersionText(c.writer, info, verbose)
			}
			if err != nil {
				// The command was invoked correctly; only the output destination
				// failed, so report the error without printing usage help.
				cmd.SilenceUsage = true
				return newInternalError("writing version output: %w", err)
			}
			return nil
		},
	}

	versionCmd.Flags().BoolP("verbose", "v", false, "Display full version details including commit and build time")
	versionCmd.Flags().Bool("json", false, "Print the version details as JSON")

	c.rootCmd.AddCommand(versionCmd)
}

// writeVersionText renders info for humans: the bare version, or with verbose
// an aligned table of every field. It flushes w and returns any write or flush error.
func writeVersionText(w *tabwriter.Writer, info versionInfo, verbose bool) error {
	if verbose {
		return writeOutput(w,
			fmt.Sprintf("Version:\t%s\n", info.Version),
			fmt.Sprintf("Commit:\t%s\n", info.Commit),
			fmt.Sprintf("Build Time:\t%s\n", info.BuildTime),
		)
	}
	return writeOutput(w, fmt.Sprintf("%s\n", info.Version))
}
