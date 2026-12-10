package cmd

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// waiverFailOn maps --fail-on to the results the gate looks at.
var waiverFailOn = map[string][]string{
	"failed":       {outcomeFailed, outcomeUnknown},
	"needs-review": {outcomeFailed, outcomeUnknown, outcomeNeedsReview},
}

// waiverNow is replaced in tests.
var waiverNow = func() time.Time { return time.Now().UTC() }

func (c *CLI) addWaiverCmd() {
	waiverCmd := &cobra.Command{
		Use:   "waiver",
		Short: "Accept known findings, with a reason and an expiry date.",
		Long: `Accept known findings for a limited time, so CI fails only on the rest.

Waivers are kept in a YAML file, ./waivers.yml unless --file says otherwise.
Commit it, so that accepting a finding is reviewed like any other change. A
waiver never changes the results pvtr run writes.`,
		Args: cobra.NoArgs,
	}
	waiverCmd.PersistentFlags().StringP("file", "f", defaultWaiverFile, "Waiver file")
	waiverCmd.AddCommand(waiverAddCmd(), waiverListCmd(), waiverRemoveCmd(), waiverPruneCmd(), waiverCheckCmd(), waiverBaselineCmd())
	c.rootCmd.AddCommand(waiverCmd)
}

func waiverAddCmd() *cobra.Command {
	var w waiver
	var days int
	cmd := &cobra.Command{
		Use:   "add",
		Args:  cobra.NoArgs,
		Short: "Add a waiver.",
		Long: `Add a waiver for a control, or for one of its requirements.

Every waiver needs a reason and ends: give --expires or --days.`,
		Example: `  pvtr waiver add --target my-repo --control OSPS-AC-01 --reason "tracked in #12" --days 30
  pvtr waiver add --target '*' --control OSPS-QA-02 --requirement OSPS-QA-02.01 \
    --reason "no releases yet" --expires 2027-01-31 --owner @alice`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, _ := cmd.Flags().GetString("file")
			now := waiverNow()
			switch {
			case cmd.Flags().Changed("days") == (w.Expires != ""):
				return newUsageError("give exactly one of --expires or --days")
			case cmd.Flags().Changed("days"):
				if days < 1 {
					return newUsageError("--days must be at least 1")
				}
				w.Expires = now.AddDate(0, 0, days).Format(waiverDateLayout)
			}
			file, err := loadWaivers(path, true)
			if err != nil {
				return err
			}
			if w.ID == "" {
				w.ID = nextWaiverID(file.Waivers)
			}
			w.Created = now.Format(waiverDateLayout)
			if problems := w.problems(); len(problems) > 0 {
				return newUsageError("invalid waiver: %s", strings.Join(problems, "; "))
			}
			if w.expired(now) {
				return newUsageError("--expires %s is in the past", w.Expires)
			}
			for _, other := range file.Waivers {
				if other.ID == w.ID {
					return fmt.Errorf("id %q is already used", w.ID)
				}
				if !other.expired(now) && strings.EqualFold(other.Target, w.Target) && other.Control == w.Control && other.Requirement == w.Requirement {
					return fmt.Errorf("waiver %s already covers this until %s; remove it first", other.ID, other.Expires)
				}
			}
			file.Waivers = append(file.Waivers, w)
			if err := saveWaivers(path, file); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Added %s to %s: %s on %s until %s\n", w.ID, path, w.Control, w.Target, w.Expires)
			return err
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&w.Target, "target", "", "Target the waiver applies to, or '*' for every target")
	flags.StringVar(&w.Control, "control", "", "Control ID to waive")
	flags.StringVar(&w.Requirement, "requirement", "", "Only waive this assessment requirement of the control")
	flags.StringVar(&w.Reason, "reason", "", "Why the finding is accepted")
	flags.StringVar(&w.Owner, "owner", "", "Who is responsible for it")
	flags.StringVar(&w.ID, "id", "", "ID for the waiver (default: the next W-<n>)")
	flags.StringVar(&w.Expires, "expires", "", "Last day the waiver applies, as YYYY-MM-DD (UTC)")
	flags.IntVar(&days, "days", 0, "Expire this many days from today")
	for _, name := range []string{"target", "control", "reason"} {
		_ = cmd.MarkFlagRequired(name)
	}
	return cmd
}

func waiverListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "list",
		Args:         cobra.NoArgs,
		Short:        "List waivers and when they expire.",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, _ := cmd.Flags().GetString("file")
			asJSON, _ := cmd.Flags().GetBool("json")
			file, err := loadWaivers(path, true)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return encodeIndented(out, append([]waiver{}, file.Waivers...))
			}
			if len(file.Waivers) == 0 {
				_, err := fmt.Fprintf(out, "No waivers in %s\n", path)
				return err
			}
			now := waiverNow()
			table := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
			_, _ = fmt.Fprintln(table, "ID\tTARGET\tCONTROL\tEXPIRES\tSTATE\tREASON")
			for _, w := range file.Waivers {
				state := "active"
				if w.expired(now) {
					state = stateExpired
				}
				control := w.Control
				if w.Requirement != "" {
					control += " (" + w.Requirement + ")"
				}
				_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", printableText(w.ID), printableText(w.Target),
					printableText(control), w.Expires, state, printableText(w.Reason))
			}
			return table.Flush()
		},
	}
	cmd.Flags().Bool("json", false, "Print the waivers as JSON")
	return cmd
}

func waiverRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:          "remove <id>...",
		Args:         cobra.MinimumNArgs(1),
		Short:        "Remove waivers by ID.",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, _ := cmd.Flags().GetString("file")
			file, err := loadWaivers(path, false)
			if err != nil {
				return err
			}
			// Check every ID first, so a typo removes nothing.
			for _, id := range args {
				if !slices.ContainsFunc(file.Waivers, func(w waiver) bool { return w.ID == id }) {
					return fmt.Errorf("no waiver %q in %s", id, path)
				}
			}
			file.Waivers = slices.DeleteFunc(file.Waivers, func(w waiver) bool { return slices.Contains(args, w.ID) })
			if err := saveWaivers(path, file); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Removed %s from %s\n", strings.Join(args, ", "), path)
			return err
		},
	}
}

func waiverPruneCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "prune",
		Args:         cobra.NoArgs,
		Short:        "Remove expired waivers.",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, _ := cmd.Flags().GetString("file")
			dryRun, _ := cmd.Flags().GetBool("dry-run")
			file, err := loadWaivers(path, false)
			if err != nil {
				return err
			}
			now := waiverNow()
			verb := "Removed"
			if dryRun {
				verb = "Would remove"
			}
			var ids []string
			for _, w := range file.Waivers {
				if w.expired(now) {
					ids = append(ids, w.ID)
				}
			}
			if len(ids) == 0 {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "No expired waivers")
				return err
			}
			if !dryRun {
				file.Waivers = slices.DeleteFunc(file.Waivers, func(w waiver) bool { return w.expired(now) })
				if err := saveWaivers(path, file); err != nil {
					return err
				}
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s %s: %s\n", verb, plural(len(ids), "expired waiver"), printableText(strings.Join(ids, ", ")))
			return err
		},
	}
	cmd.Flags().Bool("dry-run", false, "Show what would be removed")
	return cmd
}

func waiverCheckCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "check [directory]",
		Args:  cobra.MaximumNArgs(1),
		Short: "Fail only on findings that no waiver covers.",
		Long: `Read the result files of the last run and apply the waivers to them.

Exits 0 when every finding is waived, 1 when a finding is unwaived or its
waiver has expired, and 3 when the results or the waiver file cannot be read.
A target left in a corrupted state fails the check whatever is waived.

Results are read from the given directory, else write-directory in the config,
else ./evaluation_results.`,
		Example: `  pvtr waiver check
  pvtr waiver check ci-results --fail-on needs-review
  pvtr run; pvtr waiver check --json`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, _ := cmd.Flags().GetString("file")
			target, _ := cmd.Flags().GetString("target")
			failOn, _ := cmd.Flags().GetString("fail-on")
			asJSON, _ := cmd.Flags().GetBool("json")
			warnDays, _ := cmd.Flags().GetInt("warn-days")
			failing, ok := waiverFailOn[failOn]
			if !ok {
				return newUsageError("invalid --fail-on %q: use failed or needs-review", failOn)
			}
			if warnDays < 0 {
				return newUsageError("--warn-days must not be negative")
			}
			maxDays, _ := cmd.Flags().GetInt("max-days")
			// An explicit --file that is missing is a mistake, not "no waivers".
			file, err := loadWaivers(path, !cmd.Flags().Changed("file"))
			if err != nil {
				return newInternalError("%w", err)
			}
			runs, err := readRuns(resultsDirectory(args), target)
			if err != nil {
				return newInternalError("%w", err)
			}
			check := applyWaivers(runs, file.Waivers, failing, waiverNow(), time.Duration(warnDays)*24*time.Hour)

			out := cmd.OutOrStdout()
			if asJSON {
				if err := encodeIndented(out, check); err != nil {
					return err
				}
			} else if err := writeWaiverCheck(out, check); err != nil {
				return err
			}
			if long := tooLong(file.Waivers, waiverNow(), maxDays); len(long) > 0 {
				return fmt.Errorf("check failed: waivers run longer than --max-days %d: %s", maxDays, printableText(strings.Join(long, ", ")))
			}
			if !check.passed() {
				return fmt.Errorf("check failed: %d unwaived, %d expired, %s",
					check.Unwaived, check.Expired, plural(len(check.Corrupted), "corrupted target"))
			}
			return nil
		},
	}
	cmd.Flags().String("target", "", "Only check this target")
	cmd.Flags().String("fail-on", "failed", "Which results need a waiver: failed, or needs-review")
	cmd.Flags().Int("max-days", 0, "Fail when a waiver runs more than this many days from today (0: no limit)")
	cmd.Flags().Int("warn-days", 14, "Warn about waivers in use that expire within this many days")
	cmd.Flags().Bool("json", false, "Print the check as JSON")
	return cmd
}

// writeWaiverCheck prints findings that fail the check first.
func writeWaiverCheck(out io.Writer, check waiverCheck) error {
	var b strings.Builder
	for _, state := range []string{stateUnwaived, stateExpired, stateWaived} {
		for _, f := range check.Findings {
			if f.State != state {
				continue
			}
			fmt.Fprintf(&b, "%-8s  %s  %s  %s", strings.ToUpper(state), printableText(f.Target), printableText(f.Control), f.Result)
			if len(f.Waivers) > 0 {
				fmt.Fprintf(&b, "  [%s]", printableText(strings.Join(f.Waivers, ", ")))
			}
			b.WriteString("\n")
			if state != stateWaived && f.Message != "" {
				fmt.Fprintf(&b, "          %s\n", printableText(f.Message))
			}
			if len(f.Uncovered) > 0 && len(f.Waivers) > 0 {
				fmt.Fprintf(&b, "          not covered: %s\n", printableText(strings.Join(f.Uncovered, ", ")))
			}
		}
	}
	for _, target := range check.Corrupted {
		fmt.Fprintf(&b, "CORRUPTED %s: the run could not undo its changes\n", printableText(target))
	}
	for _, w := range check.Expiring {
		fmt.Fprintf(&b, "Warning: waiver %s expires on %s\n", printableText(w.ID), w.Expires)
	}
	for _, w := range check.Unused {
		fmt.Fprintf(&b, "Note: waiver %s matched nothing; consider removing it\n", printableText(w.ID))
	}
	fmt.Fprintf(&b, "%d unwaived, %d expired, %d waived\n", check.Unwaived, check.Expired, check.Waived)
	_, err := io.WriteString(out, b.String())
	return err
}
