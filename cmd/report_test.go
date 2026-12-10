package cmd

import (
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/privateerproj/privateer-sdk/command"
)

func sampleRuns() []targetRun {
	control := func(target, id, result, message string) controlOutcome {
		return controlOutcome{Target: target, Control: id, Name: id + " name", Result: result, Message: message}
	}
	return []targetRun{
		{Target: "clean", Controls: []controlOutcome{
			control("clean", "C1", outcomePassed, "ok"),
			control("clean", "C9", outcomeNotApplicable, "n/a"),
		}},
		{Target: "bad", Controls: []controlOutcome{
			control("bad", "C2", outcomePassed, "ok"),
			control("bad", "C3", outcomeFailed, "no MFA"),
			control("bad", "C1", outcomeFailed, "no review"),
		}},
		{Target: "worse", Controls: []controlOutcome{control("worse", "C3", outcomeFailed, "no MFA")}},
	}
}

func TestBuildReport(t *testing.T) {
	model := buildReport(sampleRuns(), reportOptions{title: "t", now: testToday})

	var names []string
	for _, target := range model.Targets {
		names = append(names, target.Name)
	}
	if !slices.Equal(names, []string{"bad", "worse", "clean"}) {
		t.Errorf("targets worst first: %v", names)
	}
	if model.Overall != outcomeFailed || model.Targets[2].Overall != outcomePassed {
		t.Errorf("overall = %s, clean = %s", model.Overall, model.Targets[2].Overall)
	}
	var controls []string
	for _, c := range model.Targets[0].Controls {
		controls = append(controls, c.Control)
	}
	if !slices.Equal(controls, []string{"C1", "C3", "C2"}) {
		t.Errorf("controls sorted by result then id: %v", controls)
	}
	if len(model.Common) != 1 || model.Common[0].Control != "C3" || !slices.Equal(model.Common[0].Targets, []string{"bad", "worse"}) {
		t.Errorf("common = %+v", model.Common)
	}
}

func TestBuildReport_StatusFiltersListNotCounts(t *testing.T) {
	model := buildReport(sampleRuns(), reportOptions{now: testToday, only: []string{outcomeFailed}})
	for _, target := range model.Targets {
		for _, c := range target.Controls {
			if c.Result != outcomeFailed {
				t.Errorf("%s lists %s with result %s", target.Name, c.Control, c.Result)
			}
		}
	}
	for _, total := range model.Totals {
		if total.Result == outcomePassed && total.Count != 2 {
			t.Errorf("passed total = %d, want 2", total.Count)
		}
	}
}

func TestBuildReport_MarksWaivedFindings(t *testing.T) {
	model := buildReport(sampleRuns(), reportOptions{now: testToday, waivers: []waiver{
		{ID: "W-1", Target: "bad", Control: "C3", Expires: "2027-01-01"},
		{ID: "W-2", Target: "bad", Control: "C1", Expires: "2026-01-01"},
		{ID: "W-3", Target: "bad", Control: "C2", Expires: "2027-01-01"},
	}})
	got := map[string]string{}
	for _, c := range model.Targets[0].Controls {
		got[c.Control] = c.Waived
	}
	want := map[string]string{"C1": stateExpired, "C3": stateWaived, "C2": ""}
	for control, state := range want {
		if got[control] != state {
			t.Errorf("%s: state = %q, want %q", control, got[control], state)
		}
	}
}

func TestWorstOutcome(t *testing.T) {
	for name, tc := range map[string]struct {
		counts    map[string]int
		corrupted bool
		want      string
	}{
		"nothing":        {want: outcomeNotRun},
		"not applicable": {counts: map[string]int{outcomeNotApplicable: 1}, want: outcomePassed},
		"corrupted":      {counts: map[string]int{outcomePassed: 1}, corrupted: true, want: outcomeFailed},
		"review":         {counts: map[string]int{outcomePassed: 1, outcomeNeedsReview: 1}, want: outcomeNeedsReview},
	} {
		if got := worstOutcome(tc.counts, tc.corrupted); got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
}

// Messages quote the evaluated target, so no format may let them act.
func TestReportFormats_HostileText(t *testing.T) {
	const hostile = "=HYPERLINK(1)<script>alert(1)</script>|[x](y)\n# heading"
	runs := []targetRun{{Target: `t"><script>`, Controls: []controlOutcome{
		{Control: "<img src=x>", Result: outcomeFailed, Message: hostile},
	}}}
	model := buildReport(runs, reportOptions{title: "<b>", now: testToday})
	render := func(format string) string {
		var b strings.Builder
		if err := reportRenderers[format](&b, model); err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		return b.String()
	}

	html := render("html")
	for _, bad := range []string{"<script>alert", "<img src=x>", `t"><script>`, "<b>"} {
		if strings.Contains(html, bad) {
			t.Errorf("html contains %q", bad)
		}
	}
	markdown := render("markdown")
	for _, bad := range []string{"<script>", "[x](y)", "\n# heading"} {
		if strings.Contains(markdown, bad) {
			t.Errorf("markdown contains %q", bad)
		}
	}
	rows, err := csv.NewReader(strings.NewReader(render("csv"))).ReadAll()
	if err != nil || len(rows) != 2 {
		t.Fatalf("csv: %v %v", err, rows)
	}
	if !strings.HasPrefix(rows[1][7], "'=") {
		t.Errorf("formula not neutralized: %q", rows[1][7])
	}
}

func TestRenderCSV_OneRowPerRequirement(t *testing.T) {
	runs := []targetRun{{Target: "a", Controls: []controlOutcome{{Control: "C", Result: outcomeFailed, Assessments: []requirementIn{
		{Requirement: "C.1", Result: outcomeFailed}, {Requirement: "C.2", Result: outcomePassed},
	}}}}}
	var b strings.Builder
	if err := renderCSVReport(&b, buildReport(runs, reportOptions{now: testToday})); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(b.String())).ReadAll()
	if err != nil || len(rows) != 3 || rows[1][5] != "C.1" || rows[2][5] != "C.2" {
		t.Errorf("rows = %v (%v)", rows, err)
	}
}

func TestReportFormat(t *testing.T) {
	for _, tc := range []struct {
		format, output, want string
		fails                bool
	}{
		{want: "html"},
		{output: "r.MD", want: "markdown"},
		{output: "r.csv", want: "csv"},
		{output: "r", want: "html"},
		{output: "r.pdf", fails: true},
		{output: "r.pdf", format: "json", want: "json"},
		{format: "xml", fails: true},
	} {
		got, err := reportFormat(tc.format, tc.output)
		if got != tc.want || (err != nil) != tc.fails {
			t.Errorf("reportFormat(%q, %q) = %q, %v", tc.format, tc.output, got, err)
		}
	}
}

func TestReportCommand(t *testing.T) {
	fixToday(t)
	dir := t.TempDir()
	writeRun(t, dir, "repo", "repo.yaml", runFile(false, "C1:Failed", "C2:Passed"))
	writeRun(t, dir, "other", "other.yaml", runFile(false, "C1:Passed"))
	output := filepath.Join(t.TempDir(), "report.html")

	if out, err := runPvtr(t, "report", dir, "-o", output); err != nil || !strings.Contains(out, "2 targets") {
		t.Fatalf("report: %v\n%s", err, out)
	}
	page, err := os.ReadFile(output)
	if err != nil || !strings.HasPrefix(string(page), "<!DOCTYPE html>") || !strings.Contains(string(page), "why C1") {
		t.Fatalf("page: %v", err)
	}

	out, err := runPvtr(t, "report", dir, "--format", "json", "--target", "repo", "--title", "Nightly")
	var model reportModel
	if err != nil || json.Unmarshal([]byte(out), &model) != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if model.Title != "Nightly" || len(model.Targets) != 1 || len(model.Targets[0].Controls) != 2 {
		t.Errorf("model = %+v", model)
	}

	if _, err := runPvtr(t, "report", t.TempDir()); exitCodeOf(err) != int(command.InternalError) {
		t.Errorf("empty results: %v", err)
	}
	if _, err := runPvtr(t, "report", dir, "--waivers", filepath.Join(dir, "none.yml")); exitCodeOf(err) != int(command.InternalError) {
		t.Errorf("missing waivers: %v", err)
	}
	if _, err := runPvtr(t, "report", dir, "--status", "bad"); err == nil || !strings.Contains(err.Error(), "invalid --status") {
		t.Errorf("bad status: %v", err)
	}
}
