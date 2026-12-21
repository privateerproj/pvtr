package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"sort"
	"strings"

	"github.com/gemaraproj/go-gemara"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/results"
)

// defaultResultsDir is where `pvtr run` writes results when write-directory
// is not set (the default of run's --write-directory flag).
const defaultResultsDir = "evaluation_results"

// The result values the SDK writes, so that the flag values below name them the
// way a run does.
var (
	resultPassed        = gemara.Passed.String()
	resultFailed        = gemara.Failed.String()
	resultNeedsReview   = gemara.NeedsReview.String()
	resultNotApplicable = gemara.NotApplicable.String()
	resultNotRun        = gemara.NotRun.String()
	resultUnknown       = gemara.Unknown.String()
)

// statusFlagValues maps --status values to the results they show.
var statusFlagValues = map[string][]string{
	"failed":         {resultFailed, resultUnknown},
	"needs-review":   {resultNeedsReview},
	"not-run":        {resultNotRun},
	"passed":         {resultPassed},
	"not-applicable": {resultNotApplicable},
	"all":            results.Order(),
}

// failOnFlagValues maps --fail-on values to the results that fail the command.
var failOnFlagValues = map[string][]string{
	"failed":       {resultFailed, resultUnknown},
	"needs-review": {resultFailed, resultUnknown, resultNeedsReview},
	"none":         nil,
}

// resultsHint is added to an error that says nothing was found to summarize.
const resultsHint = "run pvtr run first, or pass the directory it wrote to"

func (c *CLI) addResultsCmd() {
	resultsCmd := &cobra.Command{
		Use:   "results [directory]",
		Args:  cobra.MaximumNArgs(1),
		Short: "Summarize the results of the last run.",
		Long: `Summarize the result files pvtr run wrote: the overall result and the count of
controls by result for each target, then the details of each failed control.

Results are read from the given directory, else from write-directory in the
config, else from ./evaluation_results. Each target's results are expected at
<directory>/<target>/<target>.yaml or .json (output yaml, json or gemara);
SARIF files are listed but not summarized.

The command exits with status 1 when any control failed, so it can gate CI;
use --fail-on to change which results count as a failure.`,
		Example: `  pvtr results
  pvtr results --status all
  pvtr results --target my-repo --fail-on needs-review
  pvtr results ci-results --json`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := viper.GetString("write-directory")
			if dir == "" {
				dir = defaultResultsDir
			}
			if len(args) == 1 {
				dir = args[0]
			}
			target, _ := cmd.Flags().GetString("target")
			status, _ := cmd.Flags().GetString("status")
			failOn, _ := cmd.Flags().GetString("fail-on")
			asJSON, _ := cmd.Flags().GetBool("json")

			show, ok := statusFlagValues[status]
			if !ok {
				return fmt.Errorf("invalid --status %q: use one of %s", status, flagChoices(statusFlagValues))
			}
			failing, ok := failOnFlagValues[failOn]
			if !ok {
				return fmt.Errorf("invalid --fail-on %q: use one of %s", failOn, flagChoices(failOnFlagValues))
			}

			// The SDK reads and summarizes the files; this command only chooses
			// what to show and when to fail.
			report, readErr := results.Summarize(dir, target)
			if len(report.Targets) == 0 {
				return nothingToSummarize(readErr, dir, target)
			}

			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				if err := enc.Encode(report); err != nil {
					return fmt.Errorf("writing JSON: %w", err)
				}
			} else {
				writeResultsReport(out, report, show)
			}

			// A target whose files could not be read is in the report, as
			// Unknown, and the other targets were still summarized.
			if readErr != nil {
				return readErr
			}
			if n := report.Count(failing...); n > 0 {
				return fmt.Errorf("%s with a failing result (--fail-on %s)", countNoun(n, "control"), failOn)
			}
			return nil
		},
	}

	resultsCmd.Flags().String("target", "", "Only summarize this target")
	resultsCmd.Flags().String("status", "failed", "Which controls to list in detail: failed, needs-review, not-run, passed, not-applicable, or all")
	resultsCmd.Flags().String("fail-on", "failed", "Exit with status 1 when a control has this result or worse: failed, needs-review, or none")
	resultsCmd.Flags().Bool("json", false, "Print the full summary as JSON")

	c.rootCmd.AddCommand(resultsCmd)
}

// nothingToSummarize words the error for a run that left nothing to read, with
// a hint when the reason is that no run has written here.
func nothingToSummarize(err error, dir, target string) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("no results directory %s: %s", dir, resultsHint)
	case err != nil && target == "":
		return fmt.Errorf("%w: %s", err, resultsHint)
	case err != nil:
		return err
	}
	return fmt.Errorf("no results in %s: %s", dir, resultsHint)
}

// formatCounts renders non-zero counts worst first, e.g. "2 failed, 10 passed".
// It returns "no controls" when all are zero.
func formatCounts(counts map[string]int) string {
	var parts []string
	for _, result := range results.Order() {
		if n := counts[result]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, strings.ToLower(result)))
		}
	}
	if len(parts) == 0 {
		return "no controls"
	}
	return strings.Join(parts, ", ")
}

// writeResultsReport prints each target's summary, the details of the
// controls whose result is in show, and a final summary line.
func writeResultsReport(w io.Writer, report results.Report, show []string) {
	for i, t := range report.Targets {
		if i > 0 {
			_, _ = fmt.Fprintln(w)
		}
		header := fmt.Sprintf("%s: %s", t.Target, t.Result)
		if t.Plugin != "" {
			plugin := t.Plugin
			if t.PluginVersion != "" {
				plugin += " " + t.PluginVersion
			}
			header += " (" + plugin + ")"
		}
		_, _ = fmt.Fprintln(w, header)
		_, _ = fmt.Fprintf(w, "  file: %s\n", t.File)
		if t.Note != "" {
			_, _ = fmt.Fprintf(w, "  note: %s\n", t.Note)
			continue
		}

		for _, s := range t.Suites {
			name := s.Name
			if s.Catalog != "" {
				name += " [" + s.Catalog + "]"
			}
			_, _ = fmt.Fprintf(w, "  suite %s: %s\n", name, formatCounts(s.Counts))
			if s.Corrupted {
				_, _ = fmt.Fprintln(w, "    warning: the plugin could not undo its changes; the target may be left modified")
			}
			for _, c := range sortedControls(s.Controls) {
				if !slices.Contains(show, c.Result) {
					continue
				}
				line := fmt.Sprintf("    %s %s", c.Result, c.ID)
				if c.Name != "" && c.Name != c.ID {
					line += " - " + c.Name
				}
				_, _ = fmt.Fprintln(w, line)
				if c.Message != "" {
					_, _ = fmt.Fprintf(w, "      %s\n", c.Message)
				}
				for _, a := range c.Assessments {
					_, _ = fmt.Fprintf(w, "      %s %s: %s\n", a.Result, a.Requirement, a.Message)
					if a.Recommendation != "" {
						_, _ = fmt.Fprintf(w, "        recommendation: %s\n", a.Recommendation)
					}
				}
			}
		}
	}

	_, _ = fmt.Fprintf(w, "\n%s in %s: %s\n", countNoun(len(report.Targets), "target"), report.Directory, formatCounts(report.Counts))
}

// sortedControls orders controls worst result first, then by ID.
func sortedControls(controls []results.Control) []results.Control {
	out := slices.Clone(controls)
	order := results.Order()
	rank := func(result string) int { return slices.Index(order, result) }
	sort.SliceStable(out, func(i, j int) bool {
		if ri, rj := rank(out[i].Result), rank(out[j].Result); ri != rj {
			return ri < rj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// flagChoices lists a flag's accepted values, sorted, for error messages.
func flagChoices[V any](values map[string]V) string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

// countNoun formats n with noun, adding "s" unless n is 1.
func countNoun(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
