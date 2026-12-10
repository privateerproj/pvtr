package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBuildMatrix(t *testing.T) {
	matrix := buildMatrix(sampleRuns())
	if !slices.Equal(matrix.Targets, []string{"bad", "clean", "worse"}) {
		t.Fatalf("targets = %v", matrix.Targets)
	}
	var order []string
	for _, row := range matrix.Rows {
		order = append(order, row.Control)
		if len(row.Cells) != len(matrix.Targets) {
			t.Errorf("%s has %d cells", row.Control, len(row.Cells))
		}
	}
	// C3 fails in two targets and C1 in one; the rest follow by ID.
	if !slices.Equal(order, []string{"C3", "C1", "C2", "C9"}) {
		t.Errorf("rows = %v", order)
	}
	c3 := matrix.Rows[0]
	if c3.Failing != 2 || c3.Cells[1].Result != "" || c3.Cells[0].Result != outcomeFailed {
		t.Errorf("C3 = %+v", c3)
	}
}

func TestBuildMatrix_KeepsTheWorseResult(t *testing.T) {
	runs := []targetRun{{Target: "a", Controls: []controlOutcome{
		{Control: "C", Catalog: "one", Result: outcomeFailed},
		{Control: "C", Catalog: "two", Result: outcomePassed},
	}}}
	if got := buildMatrix(runs).Rows[0].Cells[0].Result; got != outcomeFailed {
		t.Errorf("result = %s", got)
	}
}

func TestTrendOf(t *testing.T) {
	runs := []targetRun{{Written: testToday, Controls: []controlOutcome{
		{Result: outcomePassed}, {Result: outcomePassed}, {Result: outcomeFailed},
		{Result: outcomeNeedsReview}, {Result: outcomeNotApplicable}, {Result: outcomeNotRun},
	}}}
	got := trendOf("now", runs)
	want := trendPoint{Written: testToday, Source: "now", Targets: 1, Passed: 2, Failed: 1, Review: 1, Other: 2, Score: 50}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if empty := trendOf("x", nil); empty.Score != 0 {
		t.Errorf("score of nothing = %d", empty.Score)
	}
}

func TestReportCommand_MatrixAndHistory(t *testing.T) {
	fixToday(t)
	older, current := t.TempDir(), t.TempDir()
	writeRun(t, older, "repo", "repo.yaml", runFile(false, "C1:Failed", "C2:Failed"))
	writeRun(t, current, "repo", "repo.yaml", runFile(false, "C1:Failed", "C2:Passed"))
	past := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Join(older, "repo", "repo.yaml"), past, past); err != nil {
		t.Fatal(err)
	}

	for _, format := range []string{"markdown", "html"} {
		out, err := runPvtr(t, "report", current, "--format", format, "--matrix", "--history", older)
		if err != nil {
			t.Fatalf("%s: %v\n%s", format, err, out)
		}
		for _, want := range []string{"Control matrix", "Trend", "50%", "0%"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: missing %q", format, want)
			}
		}
		// Oldest first.
		if strings.Index(out, "0%") > strings.LastIndex(out, "50%") {
			t.Errorf("%s: trend not oldest first", format)
		}
	}

	plain, err := runPvtr(t, "report", current, "--format", "markdown")
	if err != nil || strings.Contains(plain, "Control matrix") || strings.Contains(plain, "Trend") {
		t.Errorf("views must be opt-in: %v\n%s", err, plain)
	}
	if _, err := runPvtr(t, "report", current, "--history", t.TempDir()); err == nil || !strings.Contains(err.Error(), "reading history") {
		t.Errorf("empty history: %v", err)
	}
}
