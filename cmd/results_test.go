package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gemara "github.com/gemaraproj/go-gemara"
	"github.com/goccy/go-yaml"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/pluginkit"
	"github.com/privateerproj/privateer-sdk/results"
)

// control builds a gemara control evaluation with one assessment per result.
func control(id, name string, result gemara.Result, assessments ...*gemara.AssessmentLog) *gemara.ControlEvaluation {
	return &gemara.ControlEvaluation{
		Name:           name,
		Result:         result,
		Control:        gemara.EntryMapping{EntryId: id},
		AssessmentLogs: assessments,
	}
}

func assessment(req string, result gemara.Result, message, recommendation string) *gemara.AssessmentLog {
	return &gemara.AssessmentLog{
		Requirement:    gemara.EntryMapping{EntryId: req},
		Result:         result,
		Message:        message,
		Recommendation: recommendation,
	}
}

// sampleOrchestrator is a run with one suite holding a control of each
// interesting result, built from the SDK's own types.
func sampleOrchestrator(target string) *pluginkit.EvaluationOrchestrator {
	return &pluginkit.EvaluationOrchestrator{
		ServiceName:   target,
		PluginName:    "github-repo",
		PluginVersion: "0.2.0",
		Evaluation_Suites: []*pluginkit.EvaluationSuite{{
			Name:      "maturity-1",
			Result:    gemara.Failed,
			CatalogId: "osps-baseline",
			EvaluationLog: gemara.EvaluationLog{
				Result: gemara.Failed,
				Evaluations: []*gemara.ControlEvaluation{
					control("OSPS-AC-01", "Require MFA", gemara.Passed,
						assessment("OSPS-AC-01.01", gemara.Passed, "MFA is required", "")),
					control("OSPS-AC-03", "Protect the default branch", gemara.Failed,
						assessment("OSPS-AC-03.01", gemara.Failed, "branch protection is off", "Enable branch protection"),
						assessment("OSPS-AC-03.02", gemara.Passed, "deletion is blocked", "")),
					control("OSPS-DO-01", "Document usage", gemara.NeedsReview,
						assessment("OSPS-DO-01.01", gemara.NeedsReview, "docs found but not verified", "")),
					control("OSPS-QA-07", "Require review", gemara.NotApplicable),
				},
			},
		}},
	}
}

// writeResultsAs writes orch the way the SDK's WriteResults does for output,
// to <dir>/<target>/<target>.<ext>, and returns the file path.
func writeResultsAs(t *testing.T, dir string, orch *pluginkit.EvaluationOrchestrator, output string) string {
	t.Helper()
	var data []byte
	var err error
	ext := output
	switch output {
	case "yaml":
		data, err = yaml.Marshal(orch)
	case "json":
		data, err = json.Marshal(orch)
	case "gemara":
		logs := make([]gemara.EvaluationLog, 0, len(orch.Evaluation_Suites))
		for _, s := range orch.Evaluation_Suites {
			logs = append(logs, s.EvaluationLog)
		}
		data, err = yaml.Marshal(logs)
		ext = "yaml"
	case "sarif":
		data = []byte(`{"version":"2.1.0","runs":[]}`)
	default:
		t.Fatalf("unknown output %q", output)
	}
	if err != nil {
		t.Fatalf("marshal %s: %v", output, err)
	}
	targetDir := filepath.Join(dir, orch.ServiceName)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(targetDir, orch.ServiceName+"."+ext)
	if err := os.WriteFile(path, data, 0o640); err != nil {
		t.Fatalf("write: %v", err)
	}
	return path
}

func TestWriteResultsReport(t *testing.T) {
	dir := t.TempDir()
	path := writeResultsAs(t, dir, sampleOrchestrator("my-repo"), "yaml")
	report, err := results.Summarize(dir, "")
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}

	var buf bytes.Buffer
	writeResultsReport(&buf, report, statusFlagValues["failed"])

	want := "my-repo: Failed (github-repo 0.2.0)\n" +
		"  file: " + path + "\n" +
		"  suite maturity-1 [osps-baseline]: 1 failed, 1 needs review, 1 passed, 1 not applicable\n" +
		"    Failed OSPS-AC-03 - Protect the default branch\n" +
		"      Failed OSPS-AC-03.01: branch protection is off\n" +
		"        recommendation: Enable branch protection\n" +
		"\n1 target in " + dir + ": 1 failed, 1 needs review, 1 passed, 1 not applicable\n"
	if got := buf.String(); got != want {
		t.Errorf("report:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestWriteResultsReport_StatusAllListsEveryControlWorstFirst(t *testing.T) {
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("t"), "yaml")
	report, err := results.Summarize(dir, "")
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}

	var buf bytes.Buffer
	writeResultsReport(&buf, report, statusFlagValues["all"])
	out := buf.String()

	order := []string{"Failed OSPS-AC-03", "Needs Review OSPS-DO-01", "Passed OSPS-AC-01", "Not Applicable OSPS-QA-07"}
	last := -1
	for _, s := range order {
		i := strings.Index(out, s)
		if i < 0 {
			t.Fatalf("expected %q in output:\n%s", s, out)
		}
		if i < last {
			t.Errorf("expected %q after the previous control, got:\n%s", s, out)
		}
		last = i
	}
}

// runResults runs `pvtr results` with args and returns its output and error.
func runResults(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addResultsCmd()
	c.rootCmd.SetOut(&buf)
	c.rootCmd.SetErr(&buf)
	c.rootCmd.SetArgs(append([]string{"results"}, args...))
	err := c.rootCmd.Execute()
	return buf.String(), err
}

func TestResultsCmd_ExitStatus(t *testing.T) {
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("t"), "yaml")

	// The default gate matches pvtr run: Failed and Needs Review both fail.
	out, err := runResults(t, dir)
	if err == nil || !strings.Contains(err.Error(), "2 controls with a failing result (--fail-on needs-review)") {
		t.Errorf("expected the failed and needs-review controls to fail the command, got %v", err)
	}
	if strings.Contains(out, "Usage:") {
		t.Errorf("expected no usage text on a failing result, got:\n%s", out)
	}

	if _, err := runResults(t, dir, "--fail-on", "none"); err != nil {
		t.Errorf("expected --fail-on none to succeed, got %v", err)
	}
	if _, err := runResults(t, dir, "--fail-on", "failed"); err == nil || !strings.Contains(err.Error(), "1 control with a failing result (--fail-on failed)") {
		t.Errorf("expected --fail-on failed to count 1 control, got %v", err)
	}
}

// needsReviewOnly is a run whose only non-passing control needs review: pvtr
// run exits 1 for it, so pvtr results must too by default.
func needsReviewOnly(target string) *pluginkit.EvaluationOrchestrator {
	orch := sampleOrchestrator(target)
	orch.Evaluation_Suites[0].Result = gemara.NeedsReview
	orch.Evaluation_Suites[0].EvaluationLog.Result = gemara.NeedsReview
	orch.Evaluation_Suites[0].EvaluationLog.Evaluations = []*gemara.ControlEvaluation{
		control("OSPS-AC-01", "Require MFA", gemara.Passed),
		control("OSPS-DO-01", "Document usage", gemara.NeedsReview,
			assessment("OSPS-DO-01.01", gemara.NeedsReview, "docs found but not verified", "")),
	}
	return orch
}

func TestResultsCmd_NeedsReviewFailsByDefault(t *testing.T) {
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	writeResultsAs(t, dir, needsReviewOnly("t"), "yaml")

	out, err := runResults(t, dir)
	if got := exitCodeOf(err); got != int(command.TestFail) {
		t.Fatalf("expected exit %d for a needs-review control, got %d (%v)", command.TestFail, got, err)
	}
	if !strings.Contains(out, "Needs Review OSPS-DO-01") {
		t.Errorf("expected the needs-review control behind the failure to be listed, got:\n%s", out)
	}
	if strings.Contains(out, "OSPS-AC-01 - Require MFA") {
		t.Errorf("expected passed controls to stay out of the default list, got:\n%s", out)
	}

	if _, err := runResults(t, dir, "--fail-on", "failed"); err != nil {
		t.Errorf("expected --fail-on failed to pass a needs-review-only run, got %v", err)
	}
}

func TestResultsCmd_DefaultStatusFollowsFailOn(t *testing.T) {
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("t"), "yaml")

	for name, tc := range map[string]struct {
		args             []string
		listed, unlisted []string
	}{
		"default lists failed and needs-review": {nil, []string{"Failed OSPS-AC-03", "Needs Review OSPS-DO-01"}, []string{"Passed OSPS-AC-01"}},
		"--fail-on failed lists failed":         {[]string{"--fail-on", "failed"}, []string{"Failed OSPS-AC-03"}, []string{"Needs Review OSPS-DO-01"}},
		"--fail-on none lists failed":           {[]string{"--fail-on", "none"}, []string{"Failed OSPS-AC-03"}, []string{"Needs Review OSPS-DO-01"}},
		"an explicit --status wins":             {[]string{"--status", "passed"}, []string{"Passed OSPS-AC-01"}, []string{"Failed OSPS-AC-03", "Needs Review OSPS-DO-01"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(viper.Reset)
			out, _ := runResults(t, append([]string{dir}, tc.args...)...)
			for _, s := range tc.listed {
				if !strings.Contains(out, s) {
					t.Errorf("expected %q in the output, got:\n%s", s, out)
				}
			}
			for _, s := range tc.unlisted {
				if strings.Contains(out, s) {
					t.Errorf("expected %q not in the output, got:\n%s", s, out)
				}
			}
		})
	}
}

func TestResultsCmd_PassingRunSucceeds(t *testing.T) {
	t.Cleanup(viper.Reset)
	orch := sampleOrchestrator("t")
	// The suite's own result counts too, so a passing run has a passing suite.
	orch.Evaluation_Suites[0].Result = gemara.Passed
	orch.Evaluation_Suites[0].EvaluationLog.Result = gemara.Passed
	orch.Evaluation_Suites[0].EvaluationLog.Evaluations = []*gemara.ControlEvaluation{control("A", "", gemara.Passed)}
	dir := t.TempDir()
	writeResultsAs(t, dir, orch, "yaml")

	out, err := runResults(t, dir, "--fail-on", "needs-review")
	if err != nil {
		t.Fatalf("expected success, got %v\n%s", err, out)
	}
	if !strings.Contains(out, "t: Passed") {
		t.Errorf("expected a passed target, got:\n%s", out)
	}
}

func TestResultsCmd_DirectoryFromConfig(t *testing.T) {
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("from-config"), "yaml")
	viper.Set("write-directory", dir)

	out, _ := runResults(t, "--fail-on", "none")
	if !strings.Contains(out, "from-config: Failed") {
		t.Errorf("expected results from write-directory, got:\n%s", out)
	}
}

func TestResultsCmd_DefaultDirectory(t *testing.T) {
	t.Cleanup(viper.Reset)
	t.Chdir(t.TempDir())
	writeResultsAs(t, "evaluation_results", sampleOrchestrator("default"), "yaml")

	out, _ := runResults(t, "--fail-on", "none")
	if !strings.Contains(out, "default: Failed") {
		t.Errorf("expected results from ./evaluation_results, got:\n%s", out)
	}
}

func TestResultsCmd_JSON(t *testing.T) {
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("t"), "yaml")

	out, err := runResults(t, dir, "--json", "--fail-on", "none")
	if err != nil {
		t.Fatalf("results --json: %v", err)
	}
	var report results.Report
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, out)
	}
	if report.Directory != dir || len(report.Targets) != 1 || report.Counts[resultFailed] != 1 {
		t.Errorf("unexpected JSON report: %+v", report)
	}
	// JSON always carries every control, regardless of --status.
	if n := len(report.Targets[0].Suites[0].Controls); n != 4 {
		t.Errorf("expected 4 controls in JSON, got %d", n)
	}
}

func TestResultsCmd_InvalidFlags(t *testing.T) {
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("t"), "yaml")

	for flag, want := range map[string]string{
		"--status":  "invalid --status \"bogus\": use one of all, failed, needs-review, not-applicable, not-run, passed",
		"--fail-on": "invalid --fail-on \"bogus\": use one of failed, needs-review, none",
	} {
		if _, err := runResults(t, dir, flag, "bogus"); err == nil || err.Error() != want {
			t.Errorf("%s bogus: got %v, want %q", flag, err, want)
		}
	}
	if _, err := runResults(t, "a", "b"); err == nil {
		t.Error("expected an error for two directories")
	}
}

func TestFormatCounts(t *testing.T) {
	if got := formatCounts(map[string]int{}); got != "no controls" {
		t.Errorf("got %q", got)
	}
	got := formatCounts(map[string]int{resultPassed: 3, resultFailed: 1, resultNotRun: 0})
	if got != "1 failed, 3 passed" {
		t.Errorf("got %q", got)
	}
}

func TestCountNoun(t *testing.T) {
	for n, want := range map[int]string{0: "0 targets", 1: "1 target", 2: "2 targets"} {
		if got := countNoun(n, "target"); got != want {
			t.Errorf("countNoun(%d) = %q, want %q", n, got, want)
		}
	}
}

// A SARIF file has no control results, and neither does a target whose plugin
// logged a run but wrote no results. The SDK lists such a target with a note and
// counts it once as Unknown, which the default --fail-on counts as a failure,
// but no control failed: this is a usage problem and exits 4 with a message that
// names the target, whatever --fail-on is.
func TestResultsCmd_TargetWithNoResultsToSummarizeExitsBadUsage(t *testing.T) {
	sarif := t.TempDir()
	writeResultsAs(t, sarif, sampleOrchestrator("sarif-target"), "sarif")

	logOnly := t.TempDir()
	mustWrite(t, filepath.Join(logOnly, "no-results", "no-results.log"), "started\n")

	mixed := t.TempDir()
	writeResultsAs(t, mixed, sampleOrchestrator("failing"), "yaml")
	writeResultsAs(t, mixed, sampleOrchestrator("sarif-target"), "sarif")

	for name, tc := range map[string]struct {
		args   []string
		target string // named in the error
		listed string // in the printed report
	}{
		"a SARIF file":                     {[]string{sarif}, "sarif-target", "sarif-target: Unknown"},
		"a SARIF file with --fail-on none": {[]string{sarif, "--fail-on", "none"}, "sarif-target", "sarif-target: Unknown"},
		"a run that wrote no results":      {[]string{logOnly}, "no-results", "no-results: Unknown"},
		"a SARIF file beside a failure":    {[]string{mixed}, "sarif-target", "failing: Failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(viper.Reset)
			out, err := runResults(t, tc.args...)
			if got := exitCodeOf(err); got != int(command.BadUsage) {
				t.Fatalf("exit code = %d (%v), want %d\n%s", got, err, command.BadUsage, out)
			}
			if !strings.Contains(err.Error(), tc.target) || !strings.Contains(err.Error(), "no results to summarize") {
				t.Errorf("error %q does not name the target %q and say it has no results to summarize", err, tc.target)
			}
			if strings.Contains(err.Error(), "failing result") {
				t.Errorf("error %q claims a control failed, but none did", err)
			}
			if !strings.Contains(out, tc.listed) {
				t.Errorf("expected %q in the report, got:\n%s", tc.listed, out)
			}
		})
	}
}

// --target reaches the SDK: only that target is summarized.
func TestResultsCmd_TargetFilter(t *testing.T) {
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("one"), "yaml")
	writeResultsAs(t, dir, sampleOrchestrator("two"), "yaml")

	out, err := runResults(t, dir, "--target", "TWO", "--fail-on", "none")
	if err != nil {
		t.Fatalf("results: %v", err)
	}
	if !strings.Contains(out, "two: Failed") || strings.Contains(out, "one: Failed") {
		t.Errorf("expected only target two, got:\n%s", out)
	}

	_, err = runResults(t, dir, "--target", "nope")
	if err == nil || !strings.Contains(err.Error(), `no results for target "nope"`) {
		t.Errorf("expected an error naming the missing target, got %v", err)
	}
}

// Nothing to read says so, and points at running pvtr first.
func TestResultsCmd_NothingToReadHasAHint(t *testing.T) {
	t.Cleanup(viper.Reset)
	empty := t.TempDir()

	_, err := runResults(t, filepath.Join(empty, "missing"))
	if err == nil || !strings.Contains(err.Error(), "no results directory") || !strings.Contains(err.Error(), "run pvtr run first") {
		t.Errorf("missing directory: got %v", err)
	}
	_, err = runResults(t, empty)
	if err == nil || !strings.Contains(err.Error(), "run pvtr run first") {
		t.Errorf("empty directory: got %v", err)
	}
}

// A target whose results cannot be read is still listed, and the other targets
// are still summarized, but the command fails: a CI gate must not pass on a
// result file it could not read.
func TestResultsCmd_UnreadableTargetIsListedAndFails(t *testing.T) {
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("good"), "yaml")
	mustWrite(t, filepath.Join(dir, "bad", "bad.yaml"), "evaluation-suites: [unclosed")

	out, err := runResults(t, dir, "--fail-on", "none")
	if err == nil {
		t.Errorf("expected an error for the unreadable result file, output:\n%s", out)
	}
	if !strings.Contains(out, "good: Failed") || !strings.Contains(out, "bad: Unknown") {
		t.Errorf("expected both targets listed, got:\n%s", out)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
}

// exitCodeOf is the process exit code pvtr would use for err.
func exitCodeOf(err error) int {
	if err == nil {
		return int(command.TestPass)
	}
	var exitErr *exitCodeError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return int(command.TestFail)
}

// The exit codes are pvtr run's, so a CI gate can tell a failed control from a
// mistake in the command or a run that checked nothing.
func TestResultsCmd_ExitCodes(t *testing.T) {
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("t"), "yaml")

	empty := sampleOrchestrator("empty")
	empty.Evaluation_Suites = nil
	noSuites := t.TempDir()
	writeResultsAs(t, noSuites, empty, "yaml")

	unreadable := t.TempDir()
	writeResultsAs(t, unreadable, sampleOrchestrator("good"), "yaml")
	mustWrite(t, filepath.Join(unreadable, "bad", "bad.yaml"), "evaluation-suites: [unclosed")

	for name, tc := range map[string]struct {
		args []string
		want int
	}{
		"a failed control":                        {[]string{dir}, int(command.TestFail)},
		"a failed control with fail-on failed":    {[]string{dir, "--fail-on", "failed"}, int(command.TestFail)},
		"a control worse than needs-review":       {[]string{dir, "--fail-on", "needs-review"}, int(command.TestFail)},
		"nothing fails with none":                 {[]string{dir, "--fail-on", "none"}, int(command.TestPass)},
		"invalid --status":                        {[]string{dir, "--status", "bogus"}, int(command.BadUsage)},
		"invalid --fail-on":                       {[]string{dir, "--fail-on", "bogus"}, int(command.BadUsage)},
		"missing directory":                       {[]string{filepath.Join(dir, "missing")}, int(command.BadUsage)},
		"directory with no results":               {[]string{t.TempDir()}, int(command.BadUsage)},
		"target that has no results":              {[]string{dir, "--target", "nope"}, int(command.BadUsage)},
		"an unreadable result file":               {[]string{unreadable, "--fail-on", "none"}, int(command.BadUsage)},
		"a run that evaluated nothing":            {[]string{noSuites}, int(command.NoTests)},
		"nothing evaluated, fail-on needs-review": {[]string{noSuites, "--fail-on", "needs-review"}, int(command.NoTests)},
		"nothing evaluated, fail-on none":         {[]string{noSuites, "--fail-on", "none"}, int(command.TestPass)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(viper.Reset)
			out, err := runResults(t, tc.args...)
			if got := exitCodeOf(err); got != tc.want {
				t.Errorf("exit code = %d (%v), want %d\n%s", got, err, tc.want, out)
			}
		})
	}
}

// A failed control wins over a run that also evaluated nothing in another
// target, as in pvtr run: the more severe outcome decides.
func TestResultsCmd_FailedControlOutranksNothingEvaluated(t *testing.T) {
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("failing"), "yaml")
	empty := sampleOrchestrator("empty")
	empty.Evaluation_Suites = nil
	writeResultsAs(t, dir, empty, "yaml")

	_, err := runResults(t, dir)
	if got := exitCodeOf(err); got != int(command.TestFail) {
		t.Errorf("exit code = %d (%v), want %d", got, err, command.TestFail)
	}
}

// Text from a result file is written to a terminal, so an escape sequence in it
// must not reach the output: it could rewrite or hide the result line.
func TestWriteResultsReport_DropsControlCharactersFromFileText(t *testing.T) {
	const esc = "\x1b"
	report := results.Report{
		Directory: "dir",
		Counts:    map[string]int{resultFailed: 1},
		Targets: []results.Target{{
			Target: "t" + esc + "[2J", File: "f" + esc + "[31m", Plugin: "p" + esc + "c", PluginVersion: "1" + esc + "0",
			Result: resultFailed, Counts: map[string]int{resultFailed: 1},
			Suites: []results.Suite{{
				Name: "s" + esc + "[2K", Catalog: "c" + esc + "x", Result: resultFailed,
				Counts: map[string]int{resultFailed: 1},
				Controls: []results.Control{{
					ID: "ID" + esc + "1", Name: "name" + esc + "[1A", Result: resultFailed,
					Message: "message" + esc + "[8m\r\nhidden",
					Assessments: []results.Assessment{{
						Requirement: "R" + esc + "1", Result: resultFailed,
						Message: "assessment" + esc + "[2J", Recommendation: "fix" + esc + "[0m it",
					}},
				}},
			}},
		}, {
			Target: "noted", File: "n", Result: resultUnknown, Note: "note" + esc + "[2J",
			Counts: map[string]int{resultUnknown: 1},
		}},
	}

	var buf bytes.Buffer
	writeResultsReport(&buf, report, statusFlagValues["all"])
	out := buf.String()

	if strings.ContainsAny(out, esc+"\r") {
		t.Errorf("output holds a control character:\n%q", out)
	}
	for _, want := range []string{"[2J", "message[8m", "assessment[2J", "fix[0m it", "note[2J"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lost the visible text %q:\n%s", want, out)
		}
	}
}

// An error that quotes the result file is cleaned as well.
func TestResultsCmd_ErrorTextHasNoControlCharacters(t *testing.T) {
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("good"), "yaml")
	mustWrite(t, filepath.Join(dir, "bad", "bad.yaml"), "evaluation-suites: [\x1b[2Junclosed")

	_, err := runResults(t, dir, "--fail-on", "none")
	if err == nil {
		t.Fatal("expected an error for the unreadable result file")
	}
	if strings.ContainsAny(err.Error(), "\x1b\r") {
		t.Errorf("error holds a control character: %q", err)
	}
}

// When the config leaves write-directory empty, the plugins write to a directory
// named for the time of the run, which cannot be found from here. Say so rather
// than read an older ./evaluation_results that could pass the gate.
func TestResultsCmd_EmptyWriteDirectoryInConfigIsNotGuessed(t *testing.T) {
	t.Cleanup(viper.Reset)
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	writeResultsAs(t, "evaluation_results", sampleOrchestrator("stale"), "yaml") // an older run

	cfg := filepath.Join(t.TempDir(), "config.yml")
	mustWrite(t, cfg, "write-directory: \"\"\n")
	viper.SetConfigFile(cfg)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}

	out, err := runResults(t, "--fail-on", "none")
	if err == nil || exitCodeOf(err) != int(command.BadUsage) {
		t.Fatalf("expected a BadUsage error, got %v\n%s", err, out)
	}
	if !strings.Contains(err.Error(), "write-directory is empty in the config file") || strings.Contains(out, "stale") {
		t.Errorf("expected the empty write-directory explained and the stale results left unread, got %q\n%s", err, out)
	}

	// Naming the directory works.
	if _, err := runResults(t, "evaluation_results", "--fail-on", "none"); err != nil {
		t.Errorf("an explicit directory was refused: %v", err)
	}
}

// TestResultsCmd_DefaultGateMatchesRun keeps the default gate of pvtr results
// in step with pvtr run. Both read the same results, and a CI job may gate on
// either, so for each result a suite can have, pvtr results with no flags must
// exit with the code the SDK gives pvtr run for it. A result the two disagree
// on fails here, not in someone's CI.
func TestResultsCmd_DefaultGateMatchesRun(t *testing.T) {
	for _, result := range []gemara.Result{gemara.Passed, gemara.Failed, gemara.NeedsReview, gemara.Unknown, gemara.NotApplicable} {
		t.Run(result.String(), func(t *testing.T) {
			t.Cleanup(viper.Reset)
			orch := sampleOrchestrator("t")
			orch.Evaluation_Suites[0].Result = result
			orch.Evaluation_Suites[0].EvaluationLog.Result = result
			orch.Evaluation_Suites[0].EvaluationLog.Evaluations = []*gemara.ControlEvaluation{control("C-01", "control", result)}
			dir := t.TempDir()
			writeResultsAs(t, dir, orch, "yaml")

			want := pluginkit.ExitCodeFor(orch, nil)
			_, err := runResults(t, dir)
			if got := exitCodeOf(err); got != want {
				t.Errorf("a %s suite: pvtr run exits %d but pvtr results exits %d (%v)", result, want, got, err)
			}
		})
	}
}

func TestResultsCmd_CorruptedSuiteExitsInternalError(t *testing.T) {
	t.Run("all-passing corrupted suite fails with InternalError", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		orch := sampleOrchestrator("t")
		orch.Evaluation_Suites[0].CorruptedState = true
		dir := t.TempDir()
		writeResultsAs(t, dir, orch, "yaml")

		out, err := runResults(t, dir)
		if err == nil || exitCodeOf(err) != int(command.InternalError) {
			t.Fatalf("expected InternalError (%d), got %v (code %d)\n%s", command.InternalError, err, exitCodeOf(err), out)
		}
		if !strings.Contains(err.Error(), "1 target left in a corrupted state: t") {
			t.Errorf("error = %q, want corrupted target message", err.Error())
		}
		if !strings.Contains(out, "warning: the plugin could not undo its changes") {
			t.Errorf("expected corrupted-state warning in output:\n%s", out)
		}
	})

	t.Run("corrupted suite still fails with --fail-on none and --json", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		orch := sampleOrchestrator("t")
		orch.Evaluation_Suites[0].CorruptedState = true
		dir := t.TempDir()
		writeResultsAs(t, dir, orch, "yaml")

		out, err := runResults(t, dir, "--fail-on", "none", "--json")
		if err == nil || exitCodeOf(err) != int(command.InternalError) {
			t.Fatalf("expected InternalError (%d), got %v (code %d)\n%s", command.InternalError, err, exitCodeOf(err), out)
		}
		if !strings.Contains(out, `"corrupted": true`) {
			t.Errorf("expected JSON output to include corrupted flag:\n%s", out)
		}
	})
}
