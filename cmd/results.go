package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// defaultResultsDir is where `pvtr run` writes results when write-directory
// is not set (the default of run's --write-directory flag).
const defaultResultsDir = "evaluation_results"

// Result values as the SDK writes them (gemara.Result's string form).
const (
	resultPassed        = "Passed"
	resultFailed        = "Failed"
	resultNeedsReview   = "Needs Review"
	resultNotApplicable = "Not Applicable"
	resultNotRun        = "Not Run"
	resultUnknown       = "Unknown"
)

// resultOrder lists results from worst to best: the order counts and
// details are shown in, and the order used to pick a target's overall result.
var resultOrder = []string{resultFailed, resultUnknown, resultNeedsReview, resultNotRun, resultPassed, resultNotApplicable}

// statusFlagValues maps --status values to the results they show.
var statusFlagValues = map[string][]string{
	"failed":         {resultFailed, resultUnknown},
	"needs-review":   {resultNeedsReview},
	"not-run":        {resultNotRun},
	"passed":         {resultPassed},
	"not-applicable": {resultNotApplicable},
	"all":            resultOrder,
}

// failOnFlagValues maps --fail-on values to the results that fail the command.
var failOnFlagValues = map[string][]string{
	"failed":       {resultFailed, resultUnknown},
	"needs-review": {resultFailed, resultUnknown, resultNeedsReview},
	"none":         nil,
}

// resultsFile mirrors the parts of a results file `pvtr results` reads. It
// matches both formats the SDK writes as YAML or JSON: the orchestrator
// envelope (output yaml or json) and, through Evaluations, a bare gemara
// EvaluationLog (output gemara, which writes a list of them).
type resultsFile struct {
	ServiceName   string         `json:"service-name" yaml:"service-name"`
	PluginName    string         `json:"plugin-name" yaml:"plugin-name"`
	PluginVersion string         `json:"plugin-version" yaml:"plugin-version"`
	Suites        []resultsSuite `json:"evaluation-suites" yaml:"evaluation-suites"`
}

type resultsSuite struct {
	Name           string     `json:"name" yaml:"name"`
	Result         string     `json:"result" yaml:"result"`
	CatalogID      string     `json:"catalog-id" yaml:"catalog-id"`
	CorruptedState bool       `json:"corrupted-state" yaml:"corrupted-state"`
	Log            resultsLog `json:"control-evaluations" yaml:"control-evaluations"`
}

type resultsLog struct {
	Metadata struct {
		ID string `json:"id" yaml:"id"`
	} `json:"metadata" yaml:"metadata"`
	Result      string               `json:"result" yaml:"result"`
	Evaluations []*resultsEvaluation `json:"evaluations" yaml:"evaluations"`
}

type resultsEvaluation struct {
	Name    string `json:"name" yaml:"name"`
	Result  string `json:"result" yaml:"result"`
	Message string `json:"message" yaml:"message"`
	Control struct {
		EntryID string `json:"entry-id" yaml:"entry-id"`
	} `json:"control" yaml:"control"`
	AssessmentLogs []*resultsAssessment `json:"assessment-logs" yaml:"assessment-logs"`
}

type resultsAssessment struct {
	Requirement struct {
		EntryID string `json:"entry-id" yaml:"entry-id"`
	} `json:"requirement" yaml:"requirement"`
	Result         string `json:"result" yaml:"result"`
	Message        string `json:"message" yaml:"message"`
	Recommendation string `json:"recommendation" yaml:"recommendation"`
}

// targetSummary is the summary of one target's results file. The JSON field
// names are the output contract of `pvtr results --json`.
type targetSummary struct {
	Target        string         `json:"target"`
	File          string         `json:"file"`
	Plugin        string         `json:"plugin,omitempty"`
	PluginVersion string         `json:"pluginVersion,omitempty"`
	Result        string         `json:"result"`
	Counts        map[string]int `json:"counts"`
	Suites        []suiteSummary `json:"suites"`
	// Note explains a result file that could not be summarized.
	Note string `json:"note,omitempty"`
}

type suiteSummary struct {
	Name      string           `json:"name"`
	Catalog   string           `json:"catalog,omitempty"`
	Result    string           `json:"result"`
	Corrupted bool             `json:"corrupted,omitempty"`
	Counts    map[string]int   `json:"counts"`
	Controls  []controlSummary `json:"controls"`
}

type controlSummary struct {
	ID          string              `json:"id"`
	Name        string              `json:"name,omitempty"`
	Result      string              `json:"result"`
	Message     string              `json:"message,omitempty"`
	Assessments []assessmentSummary `json:"assessments,omitempty"`
}

type assessmentSummary struct {
	Requirement    string `json:"requirement"`
	Result         string `json:"result"`
	Message        string `json:"message,omitempty"`
	Recommendation string `json:"recommendation,omitempty"`
}

// resultsReport is everything `pvtr results` prints.
type resultsReport struct {
	Directory string          `json:"directory"`
	Targets   []targetSummary `json:"targets"`
	Counts    map[string]int  `json:"counts"`
}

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

			report, err := loadResults(dir, target)
			if err != nil {
				return err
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

			if n := countResults(report.Counts, failing); n > 0 {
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

// loadResults summarizes every target's results file under dir, or only
// target's when it is set.
func loadResults(dir, target string) (resultsReport, error) {
	report := resultsReport{Directory: dir, Targets: []targetSummary{}, Counts: map[string]int{}}

	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return report, fmt.Errorf("no results directory %s: run pvtr run first, or pass the directory it wrote to", dir)
	}
	if err != nil {
		return report, fmt.Errorf("reading results directory: %w", err)
	}

	found := false
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if target != "" && !strings.EqualFold(name, target) {
			continue
		}
		file, ok, err := findResultsFile(filepath.Join(dir, name), name)
		if err != nil {
			return report, err
		}
		if !ok {
			continue
		}
		found = true
		summary, err := summarizeResultsFile(name, file)
		if err != nil {
			return report, err
		}
		report.Targets = append(report.Targets, summary)
		for result, n := range summary.Counts {
			report.Counts[result] += n
		}
	}

	if !found {
		if target != "" {
			return report, fmt.Errorf("no results for target %q in %s", target, dir)
		}
		return report, fmt.Errorf("no result files in %s: run pvtr run first, or pass the directory it wrote to", dir)
	}
	return report, nil
}

// findResultsFile returns the results file for target in dir: the most
// recently written of <target>.yaml, .yml, .json and .sarif, since the output
// format can change between runs. ok is false when there is none.
func findResultsFile(dir, target string) (path string, ok bool, err error) {
	var newest time.Time
	for _, ext := range []string{".yaml", ".yml", ".json", ".sarif"} {
		candidate := filepath.Join(dir, target+ext)
		info, statErr := os.Stat(candidate)
		if errors.Is(statErr, fs.ErrNotExist) {
			continue
		}
		if statErr != nil {
			return "", false, fmt.Errorf("reading results: %w", statErr)
		}
		if info.IsDir() {
			continue
		}
		if !ok || info.ModTime().After(newest) {
			path, newest, ok = candidate, info.ModTime(), true
		}
	}
	return path, ok, nil
}

// summarizeResultsFile parses one results file and summarizes it.
func summarizeResultsFile(target, path string) (targetSummary, error) {
	summary := targetSummary{Target: target, File: path, Counts: map[string]int{}, Suites: []suiteSummary{}}

	if strings.EqualFold(filepath.Ext(path), ".sarif") {
		summary.Result = resultUnknown
		summary.Note = "SARIF results are not summarized; run with --output yaml or json to use pvtr results"
		return summary, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return summary, fmt.Errorf("reading %s: %w", path, err)
	}
	file, err := parseResultsFile(path, data)
	if err != nil {
		return summary, err
	}

	summary.Plugin = file.PluginName
	summary.PluginVersion = file.PluginVersion
	for _, s := range file.Suites {
		suite := summarizeSuite(s)
		for result, n := range suite.Counts {
			summary.Counts[result] += n
		}
		summary.Suites = append(summary.Suites, suite)
	}
	summary.Result = overallResult(summary.Counts)
	for _, s := range summary.Suites {
		if s.Corrupted {
			// A run that could not undo its changes is never a pass.
			summary.Result = resultFailed
		}
	}
	return summary, nil
}

// parseResultsFile decodes data as the orchestrator envelope, or as the list
// of gemara EvaluationLogs that output gemara writes.
func parseResultsFile(path string, data []byte) (resultsFile, error) {
	var file resultsFile
	if strings.EqualFold(filepath.Ext(path), ".json") {
		if err := json.Unmarshal(data, &file); err != nil {
			return file, fmt.Errorf("parsing %s: %w", path, err)
		}
		return file, nil
	}

	var logs []resultsLog
	if err := yaml.Unmarshal(data, &logs); err == nil && len(logs) > 0 {
		for _, l := range logs {
			file.Suites = append(file.Suites, resultsSuite{Name: l.Metadata.ID, Result: l.Result, Log: l})
		}
		return file, nil
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return file, fmt.Errorf("parsing %s: %w", path, err)
	}
	return file, nil
}

// summarizeSuite counts the suite's controls by result and keeps each
// control's assessments that did not pass.
func summarizeSuite(s resultsSuite) suiteSummary {
	suite := suiteSummary{
		Name:      s.Name,
		Catalog:   s.CatalogID,
		Result:    normalizeResult(s.Result),
		Corrupted: s.CorruptedState,
		Counts:    map[string]int{},
		Controls:  []controlSummary{},
	}
	for _, e := range s.Log.Evaluations {
		if e == nil {
			continue
		}
		control := controlSummary{
			ID:      e.Control.EntryID,
			Name:    e.Name,
			Result:  normalizeResult(e.Result),
			Message: e.Message,
		}
		if control.ID == "" {
			control.ID = e.Name
		}
		for _, a := range e.AssessmentLogs {
			if a == nil {
				continue
			}
			result := normalizeResult(a.Result)
			if result == resultPassed || result == resultNotApplicable {
				continue
			}
			control.Assessments = append(control.Assessments, assessmentSummary{
				Requirement:    a.Requirement.EntryID,
				Result:         result,
				Message:        a.Message,
				Recommendation: a.Recommendation,
			})
		}
		suite.Counts[control.Result]++
		suite.Controls = append(suite.Controls, control)
	}
	return suite
}

// normalizeResult maps a result string to a known result, treating anything
// unrecognized (including an empty value) as Unknown.
func normalizeResult(result string) string {
	if slices.Contains(resultOrder, result) {
		return result
	}
	return resultUnknown
}

// overallResult is the worst result with a non-zero count, or Not Run when
// nothing was evaluated. Not Applicable alone counts as passed.
func overallResult(counts map[string]int) string {
	for _, result := range resultOrder {
		if counts[result] > 0 {
			if result == resultNotApplicable {
				return resultPassed
			}
			return result
		}
	}
	return resultNotRun
}

// countResults sums counts over results.
func countResults(counts map[string]int, results []string) int {
	n := 0
	for _, r := range results {
		n += counts[r]
	}
	return n
}

// formatCounts renders non-zero counts in resultOrder, e.g.
// "2 failed, 10 passed". It returns "no controls" when all are zero.
func formatCounts(counts map[string]int) string {
	var parts []string
	for _, result := range resultOrder {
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
func writeResultsReport(w io.Writer, report resultsReport, show []string) {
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
func sortedControls(controls []controlSummary) []controlSummary {
	out := slices.Clone(controls)
	rank := func(result string) int { return slices.Index(resultOrder, result) }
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
