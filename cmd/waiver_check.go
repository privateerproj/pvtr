package cmd

import (
	"slices"
	"time"
)

// States of a finding once waivers are applied.
const (
	stateUnwaived = "unwaived"
	stateWaived   = "waived"
	stateExpired  = "expired"
)

// waiverFinding is one control that needs attention, and what covers it.
type waiverFinding struct {
	controlOutcome
	State   string   `json:"state"`
	Waivers []string `json:"waivers,omitempty"`
	// Uncovered lists the failing requirements no waiver covers, when waivers
	// cover only some of the control.
	Uncovered []string `json:"uncovered,omitempty"`
}

// waiverCheck is the outcome of `pvtr waiver check`. Its JSON field names are
// the output contract of --json.
type waiverCheck struct {
	Findings []waiverFinding `json:"findings"`
	// Unused are live waivers that cover nothing failing in the targets that
	// were checked, so they can probably be removed.
	Unused []waiver `json:"unused,omitempty"`
	// Expiring are waivers in use that end within the warning window.
	Expiring  []waiver `json:"expiring,omitempty"`
	Corrupted []string `json:"corruptedTargets,omitempty"`
	Unwaived  int      `json:"unwaived"`
	Waived    int      `json:"waived"`
	Expired   int      `json:"expired"`
}

// passed reports whether the gate passes. A corrupted target never does: a
// waiver accepts a finding, not a run that could not undo its changes.
func (c waiverCheck) passed() bool {
	return c.Unwaived == 0 && c.Expired == 0 && len(c.Corrupted) == 0
}

// applyWaivers classifies every control whose result is in failing.
func applyWaivers(runs []targetRun, waivers []waiver, failing []string, now time.Time, warn time.Duration) waiverCheck {
	check := waiverCheck{Findings: []waiverFinding{}}
	used := map[string]bool{}
	for _, run := range runs {
		if run.Corrupted {
			check.Corrupted = append(check.Corrupted, run.Target)
		}
		for _, control := range run.Controls {
			if !slices.Contains(failing, control.Result) {
				continue
			}
			finding := classify(control, waivers, failing, now)
			for _, id := range finding.Waivers {
				used[id] = true
			}
			switch finding.State {
			case stateWaived:
				check.Waived++
			case stateExpired:
				check.Expired++
			default:
				check.Unwaived++
			}
			check.Findings = append(check.Findings, finding)
		}
	}
	for _, w := range waivers {
		switch {
		case used[w.ID]:
			if end, err := w.expiry(); err == nil && !w.expired(now) && end.Sub(now) <= warn {
				check.Expiring = append(check.Expiring, w)
			}
		case !w.expired(now) && checkedTarget(runs, w.Target):
			check.Unused = append(check.Unused, w)
		}
	}
	return check
}

// checkedTarget reports whether the waiver's target was part of this check. A
// waiver for a target that was not run is not "unused".
func checkedTarget(runs []targetRun, target string) bool {
	return slices.ContainsFunc(runs, func(r targetRun) bool {
		return waiver{Target: target}.covers(r.Target, "")
	})
}

// classify decides whether a failing control is waived. A waiver without a
// requirement covers the whole control. Waivers naming requirements cover it
// only when between them they cover every failing requirement.
func classify(control controlOutcome, waivers []waiver, failing []string, now time.Time) waiverFinding {
	var live, dead []waiver
	for _, w := range waivers {
		if !w.covers(control.Target, control.Control) {
			continue
		}
		if w.expired(now) {
			dead = append(dead, w)
		} else {
			live = append(live, w)
		}
	}
	covered, ids, uncovered := coverage(control, live, failing)
	if covered {
		return waiverFinding{controlOutcome: control, State: stateWaived, Waivers: ids}
	}
	if all, allIDs, _ := coverage(control, append(slices.Clone(live), dead...), failing); all {
		return waiverFinding{controlOutcome: control, State: stateExpired, Waivers: allIDs}
	}
	return waiverFinding{controlOutcome: control, State: stateUnwaived, Waivers: ids, Uncovered: uncovered}
}

func coverage(control controlOutcome, waivers []waiver, failing []string) (covered bool, ids, uncovered []string) {
	for _, w := range waivers {
		if w.Requirement == "" {
			return true, []string{w.ID}, nil
		}
	}
	needed := 0
	for _, a := range control.Assessments {
		if !slices.Contains(failing, a.Result) {
			continue
		}
		needed++
		i := slices.IndexFunc(waivers, func(w waiver) bool { return w.Requirement == a.Requirement })
		if i < 0 {
			uncovered = append(uncovered, a.Requirement)
		} else if !slices.Contains(ids, waivers[i].ID) {
			ids = append(ids, waivers[i].ID)
		}
	}
	// A failing control with no failing requirement has nothing a requirement
	// waiver can cover.
	return needed > 0 && len(uncovered) == 0, ids, uncovered
}
