package cmd

import (
	"fmt"
	"log"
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
		Args:  cobra.NoArgs,
		Short: "Display version details.",
		Long: `Display the version, git commit hash, and build timestamp of this pvtr build. Use the --verbose flag to see all details.

Use --json to print all details as a JSON object for scripts and CI; --json always includes every field, so --verbose has no effect with it.`,
		Run: func(cmd *cobra.Command, args []string) {
			info := versionInfo{
				Version:   c.buildVersion,
				Commit:    c.buildGitCommitHash,
				BuildTime: c.buildTime,
			}

			asJSON, err := cmd.Flags().GetBool("json")
			if err != nil {
				log.Printf("Error reading json flag: %v", err)
			}
			if asJSON {
				if err := writeJSON(c.writer, info); err != nil {
					log.Printf("Error writing JSON output: %v", err)
				}
				return
			}

			verbose, err := cmd.Flags().GetBool("verbose")
			if err != nil {
				log.Printf("Error reading verbose flag: %v", err)
			}
			if err := writeVersionText(c.writer, info, verbose); err != nil {
				log.Printf("Error flushing writer: %v", err)
			}
		},
	}

	versionCmd.Flags().BoolP("verbose", "v", false, "Display full version details including commit and build time")
	versionCmd.Flags().Bool("json", false, "Print the version details as JSON")

	c.rootCmd.AddCommand(versionCmd)
}

// writeVersionText renders info for humans: the bare version, or with verbose
// an aligned table of every field. It flushes w.
func writeVersionText(w *tabwriter.Writer, info versionInfo, verbose bool) error {
	if verbose {
		_, _ = fmt.Fprintf(w, "Version:\t%s\n", info.Version)
		_, _ = fmt.Fprintf(w, "Commit:\t%s\n", info.Commit)
		_, _ = fmt.Fprintf(w, "Build Time:\t%s\n", info.BuildTime)
	} else {
		_, _ = fmt.Fprintf(w, "%s\n", info.Version)
	}
	return w.Flush()
}
