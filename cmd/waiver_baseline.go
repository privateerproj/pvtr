package cmd

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// baselineOptions is what `pvtr waiver baseline` records on each waiver.
type baselineOptions struct {
	reason  string
	owner   string
	expires string
	// perRequirement writes one waiver per failing requirement, so a new
	// failure elsewhere in the same control is still reported.
	perRequirement bool
}

// baselineWaivers returns the waivers needed to cover every finding of check
// that is not already waived. Expired findings are left alone: renewing an
// accepted risk should be a decision about that one waiver, not a side effect.
func baselineWaivers(check waiverCheck, existing []waiver, failing []string, now time.Time, opts baselineOptions) []waiver {
	all := slices.Clone(existing)
	var added []waiver
	add := func(f waiverFinding, requirement string) {
		w := waiver{
			ID: nextWaiverID(all), Target: f.Target, Control: f.Control, Requirement: requirement,
			Reason: opts.reason, Owner: opts.owner, Created: now.Format(waiverDateLayout), Expires: opts.expires,
		}
		// One control can appear under two catalogs; one waiver covers both.
		if slices.ContainsFunc(all, func(o waiver) bool {
			return !o.expired(now) && o.Target == w.Target && o.Control == w.Control && o.Requirement == w.Requirement
		}) {
			return
		}
		all, added = append(all, w), append(added, w)
	}
	for _, f := range check.Findings {
		if f.State != stateUnwaived {
			continue
		}
		var requirements []string
		if opts.perRequirement {
			requirements = f.Uncovered
		}
		if len(requirements) == 0 {
			add(f, "")
			continue
		}
		for _, r := range requirements {
			add(f, r)
		}
	}
	return added
}

func waiverBaselineCmd() *cobra.Command {
	var opts baselineOptions
	var days int
	cmd := &cobra.Command{
		Use:   "baseline [directory]",
		Args:  cobra.MaximumNArgs(1),
		Short: "Waive every finding of the last run that is not waived yet.",
		Long: `Add a waiver for every unwaived finding of the last run, so a project that
already has failures can start gating CI on new ones.

Review the file before committing it. With --per-requirement each failing
requirement gets its own waiver, so a requirement that starts failing later in
the same control is still reported.

Findings whose waiver expired are not renewed.`,
		Example: `  pvtr waiver baseline --reason "existing findings" --days 90 --dry-run
  pvtr waiver baseline --reason "existing findings" --days 90 --per-requirement`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, _ := cmd.Flags().GetString("file")
			target, _ := cmd.Flags().GetString("target")
			failOn, _ := cmd.Flags().GetString("fail-on")
			dryRun, _ := cmd.Flags().GetBool("dry-run")
			failing, ok := waiverFailOn[failOn]
			if !ok {
				return newUsageError("invalid --fail-on %q: use failed or needs-review", failOn)
			}
			if days < 1 {
				return newUsageError("--days must be at least 1")
			}
			if strings.TrimSpace(opts.reason) == "" {
				return newUsageError("--reason must not be empty")
			}
			now := waiverNow()
			opts.expires = now.AddDate(0, 0, days).Format(waiverDateLayout)

			file, err := loadWaivers(path, true)
			if err != nil {
				return err
			}
			runs, err := readRuns(resultsDirectory(args), target)
			if err != nil {
				return newInternalError("%w", err)
			}
			for _, run := range runs {
				if run.Corrupted {
					return fmt.Errorf("target %s was left in a corrupted state; fix it and run again before taking a baseline", printableText(run.Target))
				}
			}
			check := applyWaivers(runs, file.Waivers, failing, now, 0)
			added := baselineWaivers(check, file.Waivers, failing, now, opts)

			out := cmd.OutOrStdout()
			if len(added) == 0 {
				_, err := fmt.Fprintf(out, "Nothing to add: %d waived, %d expired\n", check.Waived, check.Expired)
				return err
			}
			for _, w := range added {
				_, _ = fmt.Fprintf(out, "%s  %s  %s %s\n", w.ID, printableText(w.Target), printableText(w.Control), printableText(w.Requirement))
			}
			if dryRun {
				_, err := fmt.Fprintf(out, "Would add %s to %s, expiring %s\n", plural(len(added), "waiver"), path, opts.expires)
				return err
			}
			file.Waivers = append(file.Waivers, added...)
			if err := saveWaivers(path, file); err != nil {
				return err
			}
			_, err = fmt.Fprintf(out, "Added %s to %s, expiring %s\n", plural(len(added), "waiver"), path, opts.expires)
			return err
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&opts.reason, "reason", "", "Why the findings are accepted")
	flags.StringVar(&opts.owner, "owner", "", "Who is responsible for them")
	flags.IntVar(&days, "days", 0, "Expire this many days from today")
	flags.BoolVar(&opts.perRequirement, "per-requirement", false, "One waiver per failing requirement")
	flags.String("target", "", "Only take a baseline of this target")
	flags.String("fail-on", "failed", "Which results need a waiver: failed, or needs-review")
	flags.Bool("dry-run", false, "Show what would be added")
	_ = cmd.MarkFlagRequired("reason")
	_ = cmd.MarkFlagRequired("days")
	return cmd
}

// tooLong returns the live waivers that run more than maxDays past today, so a
// policy on how long a risk may be accepted can be enforced in CI.
func tooLong(waivers []waiver, now time.Time, maxDays int) []string {
	if maxDays <= 0 {
		return nil
	}
	limit := now.AddDate(0, 0, maxDays).Format(waiverDateLayout)
	var ids []string
	for _, w := range waivers {
		// Dates in this layout sort as text.
		if !w.expired(now) && w.Expires > limit {
			ids = append(ids, w.ID)
		}
	}
	return ids
}
