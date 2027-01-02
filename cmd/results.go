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

	"github.com/privateerproj/privateer-sdk/results"
)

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
controls by result for each target, then the details of each control that
fails the --fail-on gate.

Results are read from the given directory, else from write-directory in the
config, else from ./evaluation_results. Each target's results are expected at
<directory>/<target>/<target>.yaml or .json (output yaml, json or gemara);
SARIF files are listed but not summarized.

The exit status is the one pvtr run uses, so a CI gate can tell the outcomes
apart: 1 when a control has a result --fail-on counts as a failure; 4 for an
invalid --status or --fail-on, a results directory or target that is missing,
a result file that cannot be read, or a target with no results to summarize
(a SARIF file, or a run that wrote none); 5 when the results show nothing was
evaluated (every control or suite Not Run), which --fail-on none turns off.`,
		Example: `  pvtr results
  pvtr results --status all
  pvtr results --target my-repo --fail-on failed
  pvtr results ci-results --json`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Read from where pvtr run wrote, which write-directory can leave empty
			// in the config file: the SDK then picks a timestamped directory.
			dir := writeDirectory()
			dirGiven := len(args) == 1
			if dirGiven {
				dir = args[0]
			}
			target, _ := cmd.Flags().GetString("target")
			status, _ := cmd.Flags().GetString("status")
			failOn, _ := cmd.Flags().GetString("fail-on")
			asJSON, _ := cmd.Flags().GetBool("json")

			failing, ok := failOnFlagValues[failOn]
			if !ok {
				return newBadUsageErrorNoUsage(fmt.Errorf("invalid --fail-on %q: use one of %s", failOn, flagChoices(failOnFlagValues)))
			}
			// Without --status, list the controls that fail the gate, so an exit
			// status of 1 always comes with the controls behind it. --fail-on
			// none fails on nothing, so it lists the failed controls.
			show := failing
			if status != "" {
				show, ok = statusFlagValues[status]
				if !ok {
					return newBadUsageErrorNoUsage(fmt.Errorf("invalid --status %q: use one of %s", status, flagChoices(statusFlagValues)))
				}
			} else if show == nil {
				show = statusFlagValues["failed"]
			}

			// The SDK reads and summarizes the files; this command only chooses
			// what to show and when to fail.
			report, readErr := results.Summarize(dir, target)
			if len(report.Targets) == 0 {
				return newBadUsageErrorNoUsage(nothingToSummarize(readErr, dir, target, dirGiven))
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

			// The exit status follows pvtr run's order of severity: BadUsage,
			// InternalError, then TestFail, then NoTests.
			//
			// A target whose files could not be read is in the report, as
			// Unknown, and the other targets were still summarized. The error
			// can quote the file, so it is cleaned before it is printed.
			if readErr != nil {
				return newBadUsageErrorNoUsage(errors.New(printableText(readErr.Error())))
			}
			// A target the SDK lists with a note and no suites has no control
			// results to summarize: a SARIF file, or a plugin that logged a run
			// but wrote no results. The SDK counts it once as Unknown, which the
			// default --fail-on counts as a failure, but no control failed, so
			// it is a usage problem and not a failed gate, whatever --fail-on is.
			if unsummarized := unsummarizedTargets(report); len(unsummarized) > 0 {
				return newBadUsageErrorNoUsage(fmt.Errorf("%s with no results to summarize: %s",
					countNoun(len(unsummarized), "target"), strings.Join(unsummarized, "; ")))
			}
			// A suite whose plugin could not revert its changes left the target
			// in a corrupted state, which pvtr run exits InternalError (3) for
			// even when every control passed.
			if corrupted := corruptedTargets(report); len(corrupted) > 0 {
				return newInternalError("%s left in a corrupted state: %s",
					countNoun(len(corrupted), "target"), strings.Join(corrupted, ", "))
			}
			if n := report.Count(failing...); n > 0 {
				return fmt.Errorf("%s with a failing result (--fail-on %s)", countNoun(n, "control"), failOn)
			}
			// A result file with no suites reports Not Run with no findings, which
			// is not a pass: nothing was checked. --fail-on none opts out.
			if n := notRunTargets(report); n > 0 && failing != nil {
				return newNoTestsError("%s evaluated nothing, so there is no passing result (--fail-on %s)", countNoun(n, "target"), failOn)
			}
			return nil
		},
	}

	resultsCmd.Flags().String("target", "", "Only summarize this target")
	resultsCmd.Flags().String("status", "", "Which controls to list in detail: failed, needs-review, not-run, passed, not-applicable, or all (default: the controls --fail-on counts)")
	resultsCmd.Flags().String("fail-on", "needs-review", "Exit with status 1 when a control has this result or worse: needs-review, failed, or none")
	resultsCmd.Flags().Bool("json", false, "Print the full summary as JSON")

	c.rootCmd.AddCommand(resultsCmd)
}

// unsummarizedTargets describes each target the SDK listed with a note and no
// suites, as "<target>: <note>". The text comes from the results directory, so
// it is cleaned for the terminal.
func unsummarizedTargets(report results.Report) []string {
	var out []string
	for _, t := range report.Targets {
		if t.Note != "" && len(t.Suites) == 0 {
			out = append(out, fmt.Sprintf("%s: %s", printableText(t.Target), printableText(t.Note)))
		}
	}
	return out
}

// corruptedTargets returns the target names (cleaned for the terminal) that
// have at least one suite which left the target in a corrupted state.
func corruptedTargets(report results.Report) []string {
	var out []string
	for _, t := range report.Targets {
		for _, s := range t.Suites {
			if s.Corrupted {
				out = append(out, printableText(t.Target))
				break
			}
		}
	}
	return out
}

// notRunTargets counts the targets whose results show nothing was evaluated.
func notRunTargets(report results.Report) int {
	n := 0
	for _, t := range report.Targets {
		if t.Result == resultNotRun {
			n++
		}
	}
	return n
}

// nothingToSummarize words the error for a run that left nothing to read, with
// a hint when the reason is that no run has written here.
func nothingToSummarize(err error, dir, target string, dirGiven bool) error {
	switch {
	case errors.Is(err, fs.ErrNotExist) && !dirGiven && writeDirectoryEmptyInConfig():
		// The plugins took the time of their own start for the directory name,
		// so it cannot be found from here.
		return fmt.Errorf("write-directory is empty in the config file, so pvtr run wrote to a directory named for the time of the run under %s: pass that directory", sdkEmptyWriteDirectoryName())
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("no results directory %s: %s", printableText(dir), resultsHint)
	case err != nil && target == "":
		return fmt.Errorf("%s: %s", printableText(err.Error()), resultsHint)
	case err != nil:
		return errors.New(printableText(err.Error()))
	}
	return fmt.Errorf("no results in %s: %s", printableText(dir), resultsHint)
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
		header := fmt.Sprintf("%s: %s", printableText(t.Target), t.Result)
		if t.Plugin != "" {
			plugin := printableText(t.Plugin)
			if t.PluginVersion != "" {
				plugin += " " + printableText(t.PluginVersion)
			}
			header += " (" + plugin + ")"
		}
		_, _ = fmt.Fprintln(w, header)
		_, _ = fmt.Fprintf(w, "  file: %s\n", printableText(t.File))
		if t.Note != "" {
			_, _ = fmt.Fprintf(w, "  note: %s\n", printableText(t.Note))
			continue
		}

		for _, s := range t.Suites {
			name := printableText(s.Name)
			if s.Catalog != "" {
				name += " [" + printableText(s.Catalog) + "]"
			}
			_, _ = fmt.Fprintf(w, "  suite %s: %s\n", name, formatCounts(s.Counts))
			if s.Corrupted {
				_, _ = fmt.Fprintln(w, "    warning: the plugin could not undo its changes; the target may be left modified")
			}
			for _, c := range sortedControls(s.Controls) {
				if !slices.Contains(show, c.Result) {
					continue
				}
				line := fmt.Sprintf("    %s %s", c.Result, printableText(c.ID))
				if c.Name != "" && c.Name != c.ID {
					line += " - " + printableText(c.Name)
				}
				_, _ = fmt.Fprintln(w, line)
				if c.Message != "" {
					_, _ = fmt.Fprintf(w, "      %s\n", printableText(c.Message))
				}
				for _, a := range c.Assessments {
					_, _ = fmt.Fprintf(w, "      %s %s: %s\n", a.Result, printableText(a.Requirement), printableText(a.Message))
					if a.Recommendation != "" {
						_, _ = fmt.Fprintf(w, "        recommendation: %s\n", printableText(a.Recommendation))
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
