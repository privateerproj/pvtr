package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gemara "github.com/gemaraproj/go-gemara"
	"github.com/goccy/go-yaml"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/pluginkit"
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

func TestSummarizeResults_AllFormats(t *testing.T) {
	for _, output := range []string{"yaml", "json", "gemara"} {
		t.Run(output, func(t *testing.T) {
			dir := t.TempDir()
			path := writeResultsAs(t, dir, sampleOrchestrator("my-repo"), output)

			report, err := loadResults(dir, "")
			if err != nil {
				t.Fatalf("loadResults: %v", err)
			}
			if len(report.Targets) != 1 {
				t.Fatalf("expected 1 target, got %d", len(report.Targets))
			}
			got := report.Targets[0]
			if got.Target != "my-repo" || got.File != path || got.Result != resultFailed {
				t.Errorf("unexpected summary: target=%q file=%q result=%q", got.Target, got.File, got.Result)
			}
			want := map[string]int{resultPassed: 1, resultFailed: 1, resultNeedsReview: 1, resultNotApplicable: 1}
			for result, n := range want {
				if got.Counts[result] != n || report.Counts[result] != n {
					t.Errorf("count of %s: target %d, report %d, want %d", result, got.Counts[result], report.Counts[result], n)
				}
			}

			failed := findControl(t, got, "OSPS-AC-03")
			if len(failed.Assessments) != 1 {
				t.Fatalf("expected only the failing assessment to be kept, got %+v", failed.Assessments)
			}
			a := failed.Assessments[0]
			if a.Requirement != "OSPS-AC-03.01" || a.Result != resultFailed ||
				a.Message != "branch protection is off" || a.Recommendation != "Enable branch protection" {
				t.Errorf("unexpected assessment: %+v", a)
			}
		})
	}
}

func TestSummarizeResults_EnvelopeKeepsPluginInfo(t *testing.T) {
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("my-repo"), "yaml")

	report, err := loadResults(dir, "")
	if err != nil {
		t.Fatalf("loadResults: %v", err)
	}
	got := report.Targets[0]
	if got.Plugin != "github-repo" || got.PluginVersion != "0.2.0" {
		t.Errorf("plugin = %q %q", got.Plugin, got.PluginVersion)
	}
	if s := got.Suites[0]; s.Name != "maturity-1" || s.Catalog != "osps-baseline" || s.Result != resultFailed {
		t.Errorf("unexpected suite: %+v", s)
	}
}

func findControl(t *testing.T, summary targetSummary, id string) controlSummary {
	t.Helper()
	for _, s := range summary.Suites {
		for _, c := range s.Controls {
			if c.ID == id {
				return c
			}
		}
	}
	t.Fatalf("control %s not found", id)
	return controlSummary{}
}

func TestSummarizeResults_OverallResult(t *testing.T) {
	tests := map[string]struct {
		controls []*gemara.ControlEvaluation
		want     string
	}{
		"all passed":           {[]*gemara.ControlEvaluation{control("A", "", gemara.Passed), control("B", "", gemara.NotApplicable)}, resultPassed},
		"only not applicable":  {[]*gemara.ControlEvaluation{control("A", "", gemara.NotApplicable)}, resultPassed},
		"needs review":         {[]*gemara.ControlEvaluation{control("A", "", gemara.Passed), control("B", "", gemara.NeedsReview)}, resultNeedsReview},
		"unknown beats review": {[]*gemara.ControlEvaluation{control("A", "", gemara.Unknown), control("B", "", gemara.NeedsReview)}, resultUnknown},
		"nothing evaluated":    {nil, resultNotRun},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			orch := sampleOrchestrator("t")
			orch.Evaluation_Suites[0].EvaluationLog.Evaluations = tt.controls
			dir := t.TempDir()
			writeResultsAs(t, dir, orch, "yaml")

			report, err := loadResults(dir, "")
			if err != nil {
				t.Fatalf("loadResults: %v", err)
			}
			if got := report.Targets[0].Result; got != tt.want {
				t.Errorf("result = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSummarizeResults_CorruptedStateFails(t *testing.T) {
	orch := sampleOrchestrator("t")
	orch.Evaluation_Suites[0].EvaluationLog.Evaluations = []*gemara.ControlEvaluation{control("A", "", gemara.Passed)}
	orch.Evaluation_Suites[0].CorruptedState = true
	dir := t.TempDir()
	writeResultsAs(t, dir, orch, "json")

	report, err := loadResults(dir, "")
	if err != nil {
		t.Fatalf("loadResults: %v", err)
	}
	if got := report.Targets[0]; got.Result != resultFailed || !got.Suites[0].Corrupted {
		t.Errorf("expected a corrupted run to fail, got result=%q corrupted=%v", got.Result, got.Suites[0].Corrupted)
	}

	var buf bytes.Buffer
	writeResultsReport(&buf, report, statusFlagValues["failed"])
	if !strings.Contains(buf.String(), "could not undo its changes") {
		t.Errorf("expected a corrupted-state warning, got:\n%s", buf.String())
	}
}

func TestLoadResults_PicksNewestFile(t *testing.T) {
	dir := t.TempDir()
	orch := sampleOrchestrator("t")
	oldPath := writeResultsAs(t, dir, orch, "yaml")
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(oldPath, past, past); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	orch.PluginVersion = "0.3.0"
	newPath := writeResultsAs(t, dir, orch, "json")

	report, err := loadResults(dir, "")
	if err != nil {
		t.Fatalf("loadResults: %v", err)
	}
	if got := report.Targets[0]; got.File != newPath || got.PluginVersion != "0.3.0" {
		t.Errorf("expected the newer JSON file, got %q (version %q)", got.File, got.PluginVersion)
	}
}

func TestLoadResults_SARIFIsListedNotSummarized(t *testing.T) {
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("t"), "sarif")

	report, err := loadResults(dir, "")
	if err != nil {
		t.Fatalf("loadResults: %v", err)
	}
	got := report.Targets[0]
	if got.Result != resultUnknown || !strings.Contains(got.Note, "SARIF") || len(got.Suites) != 0 {
		t.Errorf("unexpected SARIF summary: %+v", got)
	}
}

func TestLoadResults_IgnoresOtherFiles(t *testing.T) {
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("real"), "yaml")
	// A loose file, a target with only a log, and a stray file in a target dir.
	mustWrite(t, filepath.Join(dir, "overview.log"), "log")
	mustWrite(t, filepath.Join(dir, "logs-only", "logs-only.log"), "log")
	mustWrite(t, filepath.Join(dir, "real", "notes.yaml"), "not: results")

	report, err := loadResults(dir, "")
	if err != nil {
		t.Fatalf("loadResults: %v", err)
	}
	if len(report.Targets) != 1 || report.Targets[0].Target != "real" {
		t.Errorf("expected only target real, got %+v", report.Targets)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func TestLoadResults_TargetFilter(t *testing.T) {
	dir := t.TempDir()
	writeResultsAs(t, dir, sampleOrchestrator("alpha"), "yaml")
	writeResultsAs(t, dir, sampleOrchestrator("beta"), "yaml")

	report, err := loadResults(dir, "BETA")
	if err != nil {
		t.Fatalf("loadResults: %v", err)
	}
	if len(report.Targets) != 1 || report.Targets[0].Target != "beta" {
		t.Errorf("expected only beta, got %+v", report.Targets)
	}

	if _, err := loadResults(dir, "gamma"); err == nil || !strings.Contains(err.Error(), `no results for target "gamma"`) {
		t.Errorf("expected an unknown-target error, got %v", err)
	}
}

func TestLoadResults_Errors(t *testing.T) {
	malformed := t.TempDir()
	mustWrite(t, filepath.Join(malformed, "t", "t.json"), "{not json")
	badYAML := t.TempDir()
	mustWrite(t, filepath.Join(badYAML, "t", "t.yaml"), "evaluation-suites: [\n")

	cases := map[string]struct {
		dir  string
		want string
	}{
		"missing dir":    {filepath.Join(t.TempDir(), "missing"), "no results directory"},
		"empty dir":      {t.TempDir(), "no result files"},
		"malformed json": {malformed, "parsing"},
		"malformed yaml": {badYAML, "parsing"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := loadResults(tc.dir, ""); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("expected an error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestWriteResultsReport(t *testing.T) {
	dir := t.TempDir()
	path := writeResultsAs(t, dir, sampleOrchestrator("my-repo"), "yaml")
	report, err := loadResults(dir, "")
	if err != nil {
		t.Fatalf("loadResults: %v", err)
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
	report, err := loadResults(dir, "")
	if err != nil {
		t.Fatalf("loadResults: %v", err)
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

	out, err := runResults(t, dir)
	if err == nil || !strings.Contains(err.Error(), "1 control with a failing result (--fail-on failed)") {
		t.Errorf("expected the failed control to fail the command, got %v", err)
	}
	if strings.Contains(out, "Usage:") {
		t.Errorf("expected no usage text on a failing result, got:\n%s", out)
	}

	if _, err := runResults(t, dir, "--fail-on", "none"); err != nil {
		t.Errorf("expected --fail-on none to succeed, got %v", err)
	}
	if _, err := runResults(t, dir, "--fail-on", "needs-review"); err == nil || !strings.Contains(err.Error(), "2 controls") {
		t.Errorf("expected --fail-on needs-review to count 2 controls, got %v", err)
	}
}

func TestResultsCmd_PassingRunSucceeds(t *testing.T) {
	t.Cleanup(viper.Reset)
	orch := sampleOrchestrator("t")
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
	writeResultsAs(t, defaultResultsDir, sampleOrchestrator("default"), "yaml")

	out, _ := runResults(t, "--fail-on", "none")
	if !strings.Contains(out, "default: Failed") {
		t.Errorf("expected results from ./%s, got:\n%s", defaultResultsDir, out)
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
	var report resultsReport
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

func TestNormalizeResult(t *testing.T) {
	for in, want := range map[string]string{
		"Passed": resultPassed, "Needs Review": resultNeedsReview, "": resultUnknown, "passed": resultUnknown, "Bogus": resultUnknown,
	} {
		if got := normalizeResult(in); got != want {
			t.Errorf("normalizeResult(%q) = %q, want %q", in, got, want)
		}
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
