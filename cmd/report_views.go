package cmd

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"time"
)

// This file builds the views of a report that look across targets and runs.

// reportMatrix is every control against every target, for seeing where a fix
// is needed across a fleet.
type reportMatrix struct {
	Targets []string    `json:"targets"`
	Rows    []matrixRow `json:"rows"`
}

type matrixRow struct {
	Control string `json:"control"`
	Name    string `json:"name,omitempty"`
	// Cells line up with Targets. An empty result means the control was not
	// part of that target's run.
	Cells   []matrixCell `json:"cells"`
	Failing int          `json:"failing"`
}

type matrixCell struct {
	Result string `json:"result,omitempty"`
}

// buildMatrix lists controls failing in the most targets first. A control two
// catalogs share shows the worse of its results.
func buildMatrix(runs []targetRun) *reportMatrix {
	matrix := &reportMatrix{}
	for _, run := range runs {
		matrix.Targets = append(matrix.Targets, run.Target)
	}
	slices.Sort(matrix.Targets)
	results := map[string]map[string]string{}
	names := map[string]string{}
	for _, run := range runs {
		for _, c := range run.Controls {
			if results[c.Control] == nil {
				results[c.Control], names[c.Control] = map[string]string{}, c.Name
			}
			previous, seen := results[c.Control][run.Target]
			if !seen || outcomeRank(c.Result) < outcomeRank(previous) {
				results[c.Control][run.Target] = c.Result
			}
		}
	}
	for _, control := range slices.Sorted(maps.Keys(results)) {
		row := matrixRow{Control: control, Name: names[control]}
		for _, target := range matrix.Targets {
			result := results[control][target]
			if result == outcomeFailed || result == outcomeUnknown {
				row.Failing++
			}
			row.Cells = append(row.Cells, matrixCell{Result: result})
		}
		matrix.Rows = append(matrix.Rows, row)
	}
	slices.SortStableFunc(matrix.Rows, func(a, b matrixRow) int { return cmp.Compare(b.Failing, a.Failing) })
	return matrix
}

// trendPoint summarizes one run in a trend.
type trendPoint struct {
	Written time.Time `json:"written"`
	Source  string    `json:"source"`
	Targets int       `json:"targets"`
	Passed  int       `json:"passed"`
	Failed  int       `json:"failed"`
	Review  int       `json:"needsReview"`
	Other   int       `json:"other"`
	// Score is the share of passed controls among those with a verdict.
	Score int `json:"passedPercent"`
}

func trendOf(source string, runs []targetRun) trendPoint {
	point := trendPoint{Source: source, Targets: len(runs)}
	for _, run := range runs {
		if run.Written.After(point.Written) {
			point.Written = run.Written
		}
		for _, c := range run.Controls {
			switch c.Result {
			case outcomePassed:
				point.Passed++
			case outcomeFailed, outcomeUnknown:
				point.Failed++
			case outcomeNeedsReview:
				point.Review++
			default:
				point.Other++
			}
		}
	}
	// Not Run and Not Applicable carry no verdict, so they do not move the score.
	if judged := point.Passed + point.Failed + point.Review; judged > 0 {
		point.Score = point.Passed * 100 / judged
	}
	return point
}

// buildTrend reads each earlier results directory and returns one point for it
// and one for the current runs, oldest first.
func buildTrend(history []string, current string, runs []targetRun, target string) ([]trendPoint, error) {
	if len(history) == 0 {
		return nil, nil
	}
	points := []trendPoint{trendOf(current, runs)}
	for _, dir := range history {
		earlier, err := readRuns(dir, target)
		if err != nil {
			return nil, fmt.Errorf("reading history: %w", err)
		}
		points = append(points, trendOf(dir, earlier))
	}
	slices.SortStableFunc(points, func(a, b trendPoint) int { return a.Written.Compare(b.Written) })
	return points, nil
}
