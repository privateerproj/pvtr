package cmd

import (
	"cmp"
	"slices"
	"time"
)

// reportModel is everything a report shows, independent of its format. The
// JSON field names are the output contract of --format json.
type reportModel struct {
	Title     string          `json:"title"`
	Generated time.Time       `json:"generated"`
	Overall   string          `json:"overall"`
	Totals    []outcomeCount  `json:"totals"`
	Targets   []reportTarget  `json:"targets"`
	Common    []commonFinding `json:"common,omitempty"`
	Matrix    *reportMatrix   `json:"matrix,omitempty"`
	Trend     []trendPoint    `json:"trend,omitempty"`
}

type outcomeCount struct {
	Result string `json:"result"`
	Count  int    `json:"count"`
}

type reportTarget struct {
	Name          string          `json:"name"`
	Plugin        string          `json:"plugin,omitempty"`
	PluginVersion string          `json:"pluginVersion,omitempty"`
	Written       time.Time       `json:"written"`
	Overall       string          `json:"overall"`
	Corrupted     bool            `json:"corrupted,omitempty"`
	Counts        []outcomeCount  `json:"counts"`
	Controls      []reportControl `json:"controls"`
}

type reportControl struct {
	controlOutcome
	// Waived is "waived" or "expired" when a waiver file was applied and
	// names this control.
	Waived  string   `json:"waiverState,omitempty"`
	Waivers []string `json:"waivers,omitempty"`
}

// commonFinding is a control that fails in more than one target: usually the
// cheapest thing to fix.
type commonFinding struct {
	Control string   `json:"control"`
	Name    string   `json:"name,omitempty"`
	Targets []string `json:"targets"`
}

// reportOptions selects what a report contains.
type reportOptions struct {
	title   string
	now     time.Time
	only    []string // results to list; counts always cover everything
	waivers []waiver
	matrix  bool
	trend   []trendPoint
}

func buildReport(runs []targetRun, opts reportOptions) reportModel {
	model := reportModel{Title: opts.title, Generated: opts.now, Targets: []reportTarget{}, Trend: opts.trend}
	if opts.matrix {
		model.Matrix = buildMatrix(runs)
	}
	totals := map[string]int{}
	failingIn := map[string]*commonFinding{}
	for _, run := range runs {
		target := reportTarget{
			Name: run.Target, Plugin: run.Plugin, PluginVersion: run.PluginVersion,
			Written: run.Written, Corrupted: run.Corrupted, Controls: []reportControl{},
		}
		counts := map[string]int{}
		for _, control := range run.Controls {
			counts[control.Result]++
			totals[control.Result]++
			failing := control.Result == outcomeFailed || control.Result == outcomeUnknown
			if failing {
				common := failingIn[control.Control]
				if common == nil {
					common = &commonFinding{Control: control.Control, Name: control.Name}
					failingIn[control.Control] = common
				}
				if !slices.Contains(common.Targets, run.Target) {
					common.Targets = append(common.Targets, run.Target)
				}
			}
			if len(opts.only) > 0 && !slices.Contains(opts.only, control.Result) {
				continue
			}
			entry := reportControl{controlOutcome: control}
			if failing || control.Result == outcomeNeedsReview {
				found := classify(control, opts.waivers, []string{outcomeFailed, outcomeUnknown, control.Result}, opts.now)
				if found.State != stateUnwaived {
					entry.Waived, entry.Waivers = found.State, found.Waivers
				}
			}
			target.Controls = append(target.Controls, entry)
		}
		slices.SortStableFunc(target.Controls, func(a, b reportControl) int {
			return cmp.Or(cmp.Compare(outcomeRank(a.Result), outcomeRank(b.Result)), cmp.Compare(a.Control, b.Control))
		})
		target.Counts = orderedCounts(counts)
		target.Overall = worstOutcome(counts, run.Corrupted)
		model.Targets = append(model.Targets, target)
	}

	// Worst targets first, so the page opens on what needs attention.
	slices.SortStableFunc(model.Targets, func(a, b reportTarget) int {
		return cmp.Or(cmp.Compare(outcomeRank(a.Overall), outcomeRank(b.Overall)), cmp.Compare(a.Name, b.Name))
	})
	model.Totals = orderedCounts(totals)
	model.Overall = outcomeNotRun
	if len(model.Targets) > 0 {
		model.Overall = model.Targets[0].Overall
	}
	for _, common := range failingIn {
		if len(common.Targets) > 1 {
			slices.Sort(common.Targets)
			model.Common = append(model.Common, *common)
		}
	}
	slices.SortFunc(model.Common, func(a, b commonFinding) int {
		return cmp.Or(cmp.Compare(len(b.Targets), len(a.Targets)), cmp.Compare(a.Control, b.Control))
	})
	return model
}

func outcomeRank(result string) int {
	return slices.Index(outcomeOrder, result)
}

// orderedCounts lists every result, worst first, including zeros, so tables
// have the same columns for every target.
func orderedCounts(counts map[string]int) []outcomeCount {
	ordered := make([]outcomeCount, 0, len(outcomeOrder))
	for _, result := range outcomeOrder {
		ordered = append(ordered, outcomeCount{Result: result, Count: counts[result]})
	}
	return ordered
}

// worstOutcome is the worst result counted. A corrupted target has failed, and
// Not Applicable alone counts as passed.
func worstOutcome(counts map[string]int, corrupted bool) string {
	if corrupted {
		return outcomeFailed
	}
	for _, result := range outcomeOrder {
		if counts[result] == 0 {
			continue
		}
		if result == outcomeNotApplicable {
			return outcomePassed
		}
		return result
	}
	return outcomeNotRun
}
