package cmd

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/command/harness"
	"github.com/privateerproj/pvtr/internal/plancompare"
)

func (c *CLI) addPlanCmd() {
	plan := newConfigPlanCmd()
	plan.AddCommand(newPlanCompareCmd())
	c.rootCmd.AddCommand(plan)
}

func newPlanCompareCmd() *cobra.Command {
	var jsonOutput bool
	var failOn string
	c := &cobra.Command{
		Use:          "compare BASELINE CURRENT",
		Short:        "Compare two saved plan JSON files",
		SilenceUsage: true,
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.ExactArgs(2)(cmd, args); err != nil {
				return planUsageError(err)
			}
			return nil
		},
		Example: "  pvtr plan compare baseline.json current.json\n  pvtr plan compare --fail-on regression baseline.json current.json",
		Long:    "Compare two snapshots saved by pvtr plan --json or two evaluation snapshots. Use - for either input to read stdin. The comparison runs offline and shows changes in targets, catalogs, requirements and their statuses.",
		PersistentPreRun: func(_ *cobra.Command, _ []string) {
			// Saved plans are independent of local configuration and plugins.
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			switch failOn {
			case "none", "change", "regression":
			default:
				return planUsageError(fmt.Errorf("invalid --fail-on value %q, expected none, change or regression", failOn))
			}
			if args[0] == "-" && args[1] == "-" {
				return planUsageError(fmt.Errorf("only one plan can be read from stdin"))
			}
			before, err := readPlanFile(args[0], cmd.InOrStdin())
			if err != nil {
				return planUsageError(fmt.Errorf("baseline: %w", err))
			}
			after, err := readPlanFile(args[1], cmd.InOrStdin())
			if err != nil {
				return planUsageError(fmt.Errorf("current: %w", err))
			}
			if err := plancompare.CheckSources(before, after); err != nil {
				return planUsageError(err)
			}
			report := plancompare.Compare(before, after)
			write := plancompare.WriteText
			if jsonOutput {
				write = plancompare.WriteJSON
			}
			if err := write(cmd.OutOrStdout(), report); err != nil {
				return newInternalError("writing comparison: %w", err)
			}
			if failOn == "change" && len(report.Changes) > 0 {
				return fmt.Errorf("plan comparison found %s", plural(len(report.Changes), "change"))
			}
			if failOn == "regression" && report.Regressions > 0 {
				return fmt.Errorf("plan comparison found %s", plural(report.Regressions, "regression"))
			}
			return nil
		},
	}
	c.Flags().BoolVar(&jsonOutput, "json", false, "Print the comparison as JSON")
	c.Flags().StringVar(&failOn, "fail-on", "none", "Exit with status 1 on change or regression (none, change, regression)")
	return c
}

func planUsageError(err error) error {
	return &harness.ExitCodeError{Code: int(command.BadUsage), Err: err}
}

func readPlanFile(path string, stdin io.Reader) (plancompare.Snapshot, error) {
	if path == "-" {
		return plancompare.Read(stdin)
	}
	f, err := os.Open(path)
	if err != nil {
		return plancompare.Snapshot{}, err
	}
	defer func() { _ = f.Close() }()
	result, err := plancompare.Read(f)
	if err != nil {
		return plancompare.Snapshot{}, fmt.Errorf("%q: %w", path, err)
	}
	return result, nil
}
