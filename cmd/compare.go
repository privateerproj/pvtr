package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/gemaraproj/go-gemara"
	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"

	"github.com/privateerproj/privateer-sdk/pluginkit"
)

// How a requirement's result moved between the baseline and the current run.
const (
	changeRegressed = "regressed"
	changeImproved  = "improved"
	changeChanged   = "changed"
	changeAdded     = "added"
	changeRemoved   = "removed"
	changeUnchanged = "unchanged"
)

// compareSections is the order the text report lists changes in.
var compareSections = []string{changeRegressed, changeImproved, changeChanged, changeAdded, changeRemoved}

// --fail-on values.
const (
	failOnRegressed = "regressed"
	failOnChanged   = "changed"
	failOnNone      = "none"
)

// resultExtensions are the file extensions pvtr run writes results with, in
// the order a tie on modification time is broken. gemara output is written
// as .yaml.
var resultExtensions = []string{".yaml", ".yml", ".json", ".sarif"}

// requirementResult is one requirement's outcome in one run.
type requirementResult struct {
	Target      string
	Catalog     string
	Control     string
	Requirement string
	Result      gemara.Result
	Message     string
}

// key identifies the same requirement across two runs.
func (r requirementResult) key() string {
	return strings.Join([]string{r.Target, r.Catalog, r.Control, r.Requirement}, "\x00")
}

// runResults is everything read from one side of the comparison.
type runResults struct {
	Path    string
	Targets []string
	Results map[string]requirementResult
	// Notes are things a reader should know about this run that are not a
	// requirement result, such as a suite that left the target corrupted.
	Notes []string
}

// requirementChange is one requirement's entry in the comparison.
type requirementChange struct {
	Change      string `json:"change"`
	Target      string `json:"target"`
	Catalog     string `json:"catalog"`
	Control     string `json:"control"`
	Requirement string `json:"requirement"`
	// Before and After are empty when the requirement is not in that run.
	Before  string `json:"before,omitempty"`
	After   string `json:"after,omitempty"`
	Message string `json:"message,omitempty"`
}

// comparison is the whole report.
type comparison struct {
	Baseline string              `json:"baseline"`
	Current  string              `json:"current"`
	Counts   map[string]int      `json:"counts"`
	Changes  []requirementChange `json:"changes"`
	Notes    []string            `json:"notes"`
}

func (c *CLI) addCompareCmd() {
	compareCmd := &cobra.Command{
		Use:   "compare <baseline> <current>",
		Args:  cobra.ExactArgs(2),
		Short: "Compare two runs' results and list the requirements whose result changed.",
		Long: `Compare the results of two pvtr runs, requirement by requirement, and list what
changed between them. Each argument is a results directory, such as the
write-directory of a run, or a single results file.

A directory holds one folder per target, each with <target>.yaml, .yml or
.json, the way pvtr run writes them; when a target has more than one, the
newest is read. A file can be the yaml or json output (--output yaml or json)
or gemara EvaluationLogs (--output gemara). SARIF cannot be compared.

Requirements are matched by target, catalog, control and requirement id, and
each lands in one of these groups:

  regressed  the result got worse and is now Needs Review, Unknown or Failed,
             or a requirement new in the current run has one of those results
  improved   the result was Needs Review, Unknown or Failed and got better
  changed    another change, such as Passed to Not Applicable
  added      new in the current run, with a result that is not a problem
  removed    in the baseline only

Results are ranked as gemara ranks them when it aggregates: Failed, then
Unknown, Needs Review, Passed, and Not Applicable or Not Run.

Exits with status 1 when a requirement regressed, so the command can gate CI
on new failures against a baseline run. --fail-on changed also fails on any
other difference, and --fail-on none never fails. A results path that cannot
be read exits with status 3.`,
		Example: `  pvtr compare baseline/evaluation_results evaluation_results
  pvtr compare old/my-repo/my-repo.yaml new/my-repo/my-repo.yaml
  pvtr compare --target my-repo --json baseline current`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			failOn, _ := cmd.Flags().GetString("fail-on")
			if failOn != failOnRegressed && failOn != failOnChanged && failOn != failOnNone {
				return fmt.Errorf("unknown --fail-on %q; use regressed, changed or none", failOn)
			}
			target, _ := cmd.Flags().GetString("target")
			asJSON, _ := cmd.Flags().GetBool("json")

			baseline, err := readRunResults(args[0], target)
			if err != nil {
				return &internalError{err: fmt.Errorf("baseline: %w", err)}
			}
			current, err := readRunResults(args[1], target)
			if err != nil {
				return &internalError{err: fmt.Errorf("current: %w", err)}
			}
			cmp := compareRuns(baseline, current)

			if asJSON {
				err = writeComparisonJSON(cmd.OutOrStdout(), cmp)
			} else {
				err = writeComparisonText(cmd.OutOrStdout(), cmp)
			}
			if err != nil {
				return err
			}
			return cmp.failure(failOn)
		},
	}
	compareCmd.Flags().String("fail-on", failOnRegressed, "Exit 1 when: regressed (a requirement got worse), changed (any difference), or none")
	compareCmd.Flags().String("target", "", "Only compare this target")
	compareCmd.Flags().Bool("json", false, "Print the comparison as JSON")
	c.rootCmd.AddCommand(compareCmd)
}

// failure returns the error that makes the command exit 1 under failOn, or
// nil.
func (c comparison) failure(failOn string) error {
	switch failOn {
	case failOnNone:
		return nil
	case failOnChanged:
		n := 0
		for _, section := range compareSections {
			n += c.Counts[section]
		}
		if n > 0 {
			return fmt.Errorf("%s changed", plural(n, "requirement"))
		}
		return nil
	}
	if n := c.Counts[changeRegressed]; n > 0 {
		return fmt.Errorf("%s regressed", plural(n, "requirement"))
	}
	return nil
}

// readRunResults reads one side of the comparison from a results file or a
// results directory. When target is set, only that target is kept.
func readRunResults(path, target string) (runResults, error) {
	run := runResults{Path: path, Results: map[string]requirementResult{}}
	info, err := os.Stat(path)
	if err != nil {
		return run, err
	}
	files := []targetFile{{path: path}}
	if info.IsDir() {
		files, err = findResultFiles(path)
		if err != nil {
			return run, err
		}
		if len(files) == 0 {
			return run, fmt.Errorf("no results files in %s; expected <target>/<target>.yaml or .json", path)
		}
	}

	seen := map[string]bool{}
	for _, f := range files {
		if target != "" && f.target != "" && !strings.EqualFold(f.target, target) {
			continue
		}
		results, notes, err := readResultsFile(f)
		if err != nil {
			return run, err
		}
		run.Notes = append(run.Notes, notes...)
		for _, r := range results {
			if target != "" && !strings.EqualFold(r.Target, target) {
				continue
			}
			if !seen[r.Target] {
				seen[r.Target] = true
				run.Targets = append(run.Targets, r.Target)
			}
			if prev, ok := run.Results[r.key()]; ok {
				// The same requirement twice in one run counts at its worse
				// result, the way gemara aggregates.
				r.Result = gemara.UpdateAggregateResult(prev.Result, r.Result)
				if r.Result == prev.Result {
					r.Message = prev.Message
				}
			}
			run.Results[r.key()] = r
		}
	}
	if target != "" && len(run.Targets) == 0 {
		return run, fmt.Errorf("no results for target %q in %s", target, path)
	}
	sort.Strings(run.Targets)
	return run, nil
}

// targetFile is a results file, and the target its folder names, if any.
type targetFile struct {
	path   string
	target string
}

// findResultFiles lists the results file of each target folder in dir, the
// layout pvtr run writes: <dir>/<target>/<target>.<ext>. When a folder has
// more than one, the newest is read, since the output format can change
// between runs. A dir that is itself a target folder is read the same way.
func findResultFiles(dir string) ([]targetFile, error) {
	if f, ok, err := newestResultFile(dir); err != nil || ok {
		return []targetFile{f}, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []targetFile
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		f, ok, err := newestResultFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		if ok {
			files = append(files, f)
		}
	}
	return files, nil
}

// newestResultFile returns the newest <name>.<ext> in the target folder dir,
// where name is the folder's own name.
func newestResultFile(dir string) (targetFile, bool, error) {
	name := filepath.Base(dir)
	var best targetFile
	var bestTime int64
	found := false
	for _, ext := range resultExtensions {
		path := filepath.Join(dir, name+ext)
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return best, false, err
		}
		if info.IsDir() {
			continue
		}
		if mod := info.ModTime().UnixNano(); !found || mod > bestTime {
			best, bestTime, found = targetFile{path: path, target: name}, mod, true
		}
	}
	return best, found, nil
}

// readResultsFile parses one results file in any of the formats pvtr run
// writes, except SARIF.
func readResultsFile(f targetFile) ([]requirementResult, []string, error) {
	if strings.EqualFold(filepath.Ext(f.path), ".sarif") {
		return nil, nil, fmt.Errorf("%s is SARIF, which cannot be compared; rerun with --output yaml or json", f.path)
	}
	data, err := os.ReadFile(f.path)
	if err != nil {
		return nil, nil, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, nil, fmt.Errorf("%s is empty", f.path)
	}

	// gemara output is a list of EvaluationLogs; yaml and json output is
	// the orchestrator, a single object with evaluation-suites.
	if isList(trimmed) {
		var logs []gemara.EvaluationLog
		if err := yaml.Unmarshal(data, &logs); err != nil {
			return nil, nil, fmt.Errorf("cannot parse %s as gemara EvaluationLogs: %w", f.path, err)
		}
		return fromEvaluationLogs(logs, f.target), nil, nil
	}
	var orchestrator pluginkit.EvaluationOrchestrator
	if err := yaml.Unmarshal(data, &orchestrator); err != nil {
		return nil, nil, fmt.Errorf("cannot parse %s as pvtr results: %w", f.path, err)
	}
	if orchestrator.Evaluation_Suites == nil {
		return nil, nil, fmt.Errorf("%s has no evaluation-suites; is it a pvtr results file?", f.path)
	}
	return fromOrchestrator(orchestrator, f.target)
}

// isList reports whether a YAML or JSON document is a list at the top level.
func isList(doc []byte) bool {
	if doc[0] == '[' {
		return true
	}
	for line := range bytes.Lines(doc) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '#' || bytes.Equal(line, []byte("---")) {
			continue
		}
		return bytes.HasPrefix(line, []byte("- ")) || bytes.Equal(line, []byte("-"))
	}
	return false
}

// fromOrchestrator flattens yaml or json results into one entry per
// requirement. The target is the run's service name, or the folder's name
// when the file has none.
func fromOrchestrator(o pluginkit.EvaluationOrchestrator, folder string) ([]requirementResult, []string, error) {
	target := o.ServiceName
	if target == "" {
		target = folder
	}
	var results []requirementResult
	var notes []string
	for _, suite := range o.Evaluation_Suites {
		if suite == nil {
			continue
		}
		if suite.CorruptedState {
			notes = append(notes, fmt.Sprintf("%s: catalog %s left the target in a corrupted state", target, suite.CatalogId))
		}
		results = append(results, fromEvaluationLog(suite.EvaluationLog, target, suite.CatalogId)...)
	}
	return results, notes, nil
}

// fromEvaluationLogs flattens gemara output. Each log names its target; the
// catalog is the reference id the SDK gives each control.
func fromEvaluationLogs(logs []gemara.EvaluationLog, folder string) []requirementResult {
	var results []requirementResult
	for _, log := range logs {
		target := log.Target.Name
		if target == "" {
			target = log.Target.Id
		}
		if target == "" {
			target = folder
		}
		results = append(results, fromEvaluationLog(log, target, "")...)
	}
	return results
}

// fromEvaluationLog flattens one log. catalog is used when a control does
// not name its catalog.
func fromEvaluationLog(log gemara.EvaluationLog, target, catalog string) []requirementResult {
	var results []requirementResult
	for _, eval := range log.Evaluations {
		if eval == nil {
			continue
		}
		cat := eval.Control.ReferenceId
		if cat == "" {
			cat = catalog
		}
		control := eval.Control.EntryId
		if control == "" {
			control = eval.Name
		}
		for _, a := range eval.AssessmentLogs {
			if a == nil {
				continue
			}
			results = append(results, requirementResult{
				Target:      target,
				Catalog:     cat,
				Control:     control,
				Requirement: a.Requirement.EntryId,
				Result:      a.Result,
				Message:     a.Message,
			})
		}
	}
	return results
}

// severity ranks a result the way gemara.UpdateAggregateResult does when it
// keeps the more severe of two results. Not Applicable and Not Run are not
// problems and rank together.
func severity(r gemara.Result) int {
	switch r {
	case gemara.Failed:
		return 4
	case gemara.Unknown:
		return 3
	case gemara.NeedsReview:
		return 2
	case gemara.Passed:
		return 1
	}
	return 0
}

// isProblem reports whether a result needs attention.
func isProblem(r gemara.Result) bool {
	return severity(r) >= severity(gemara.NeedsReview)
}

// classify returns how a requirement moved from before to after.
func classify(before, after gemara.Result) string {
	switch {
	case before == after:
		return changeUnchanged
	case severity(after) > severity(before) && isProblem(after):
		return changeRegressed
	case severity(after) < severity(before) && isProblem(before):
		return changeImproved
	}
	return changeChanged
}

// compareRuns matches the requirements of two runs and classifies each.
func compareRuns(baseline, current runResults) comparison {
	cmp := comparison{
		Baseline: baseline.Path,
		Current:  current.Path,
		Counts:   map[string]int{},
		Changes:  []requirementChange{},
		Notes:    []string{},
	}
	for _, n := range baseline.Notes {
		cmp.Notes = append(cmp.Notes, "baseline: "+n)
	}
	for _, n := range current.Notes {
		cmp.Notes = append(cmp.Notes, "current: "+n)
	}

	for key, after := range current.Results {
		change := requirementChange{
			Target: after.Target, Catalog: after.Catalog, Control: after.Control, Requirement: after.Requirement,
			After: after.Result.String(), Message: after.Message,
		}
		before, ok := baseline.Results[key]
		switch {
		case !ok && isProblem(after.Result):
			change.Change = changeRegressed
		case !ok:
			change.Change = changeAdded
		default:
			change.Before = before.Result.String()
			change.Change = classify(before.Result, after.Result)
		}
		cmp.Counts[change.Change]++
		if change.Change != changeUnchanged {
			cmp.Changes = append(cmp.Changes, change)
		}
	}
	for key, before := range baseline.Results {
		if _, ok := current.Results[key]; ok {
			continue
		}
		cmp.Counts[changeRemoved]++
		cmp.Changes = append(cmp.Changes, requirementChange{
			Change: changeRemoved, Target: before.Target, Catalog: before.Catalog, Control: before.Control,
			Requirement: before.Requirement, Before: before.Result.String(), Message: before.Message,
		})
	}

	order := map[string]int{}
	for i, s := range compareSections {
		order[s] = i
	}
	sort.Slice(cmp.Changes, func(i, j int) bool {
		a, b := cmp.Changes[i], cmp.Changes[j]
		if a.Change != b.Change {
			return order[a.Change] < order[b.Change]
		}
		return strings.Join([]string{a.Target, a.Catalog, a.Control, a.Requirement}, "\x00") <
			strings.Join([]string{b.Target, b.Catalog, b.Control, b.Requirement}, "\x00")
	})
	return cmp
}

// writeComparisonText prints the changes grouped by kind, worst first, then
// the notes and a summary line.
func writeComparisonText(w io.Writer, cmp comparison) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintf(tw, "Baseline: %s\nCurrent:  %s\n", cmp.Baseline, cmp.Current)
	for _, section := range compareSections {
		if cmp.Counts[section] == 0 {
			continue
		}
		_, _ = fmt.Fprintf(tw, "\n%s (%d)\n", sectionTitle(section), cmp.Counts[section])
		for _, ch := range cmp.Changes {
			if ch.Change != section {
				continue
			}
			move := orAbsent(ch.Before) + " -> " + orAbsent(ch.After)
			_, _ = fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\t%s\n", ch.Target, ch.Catalog, ch.Control, ch.Requirement, move, oneLine(ch.Message))
		}
	}
	if len(cmp.Notes) > 0 {
		_, _ = fmt.Fprintf(tw, "\nNotes\n")
		for _, n := range cmp.Notes {
			_, _ = fmt.Fprintf(tw, "  %s\n", n)
		}
	}
	parts := make([]string, 0, len(compareSections)+1)
	for _, section := range append(append([]string{}, compareSections...), changeUnchanged) {
		parts = append(parts, fmt.Sprintf("%d %s", cmp.Counts[section], section))
	}
	_, _ = fmt.Fprintf(tw, "\n%s.\n", strings.Join(parts, ", "))
	return tw.Flush()
}

func sectionTitle(s string) string {
	return strings.ToUpper(s[:1]) + s[1:]
}

func orAbsent(result string) string {
	if result == "" {
		return "(absent)"
	}
	return result
}

// oneLine keeps a multi-line message on its row.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// writeComparisonJSON prints the comparison as indented JSON.
func writeComparisonJSON(w io.Writer, cmp comparison) error {
	for _, section := range append(append([]string{}, compareSections...), changeUnchanged) {
		if _, ok := cmp.Counts[section]; !ok {
			cmp.Counts[section] = 0
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(cmp)
}
