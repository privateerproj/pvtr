package cmd

import (
	"bytes"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/privateerproj/privateer-sdk/utils"
	"github.com/spf13/cobra"
)

// reportStatuses maps --status values to the results listed.
var reportStatuses = map[string][]string{
	"failed":         {outcomeFailed, outcomeUnknown},
	"needs-review":   {outcomeNeedsReview},
	"not-run":        {outcomeNotRun},
	"passed":         {outcomePassed},
	"not-applicable": {outcomeNotApplicable},
}

// reportExtensions picks a format from the --output file name.
var reportExtensions = map[string]string{
	".html": "html", ".htm": "html", ".md": "markdown", ".markdown": "markdown", ".csv": "csv", ".json": "json",
}

func (c *CLI) addReportCmd() {
	cmd := &cobra.Command{
		Use:   "report [directory]",
		Args:  cobra.MaximumNArgs(1),
		Short: "Write a report from the results of the last run.",
		Long: `Write a report from the result files pvtr run wrote, as one self-contained HTML
page, Markdown, CSV or JSON.

The format follows --output's extension unless --format is given, and is HTML
otherwise. Without --output the report is printed. With --waivers, findings
covered by a waiver are marked.

A report describes a run; it does not gate it. The command exits 0 whatever the
results are. Use pvtr waiver check to fail a build.`,
		Example: `  pvtr report -o report.html
  pvtr report ci-results --format markdown >> "$GITHUB_STEP_SUMMARY"
  pvtr report -o findings.csv --status failed --status needs-review
  pvtr report -o report.html --waivers waivers.yml`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			output, _ := cmd.Flags().GetString("output")
			format, _ := cmd.Flags().GetString("format")
			target, _ := cmd.Flags().GetString("target")
			title, _ := cmd.Flags().GetString("title")
			statuses, _ := cmd.Flags().GetStringSlice("status")
			waiverPath, _ := cmd.Flags().GetString("waivers")

			format, err := reportFormat(format, output)
			if err != nil {
				return newBadUsageError(err)
			}
			opts := reportOptions{title: title, now: waiverNow()}
			for _, status := range statuses {
				results, ok := reportStatuses[status]
				if !ok {
					return newUsageError("invalid --status %q: use one of %s", status, strings.Join(slices.Sorted(maps.Keys(reportStatuses)), ", "))
				}
				opts.only = append(opts.only, results...)
			}
			if waiverPath != "" {
				file, err := loadWaivers(waiverPath, false)
				if err != nil {
					return newInternalError("%w", err)
				}
				opts.waivers = file.Waivers
			}
			runs, err := readRuns(resultsDirectory(args), target)
			if err != nil {
				return newInternalError("%w", err)
			}

			opts.matrix, _ = cmd.Flags().GetBool("matrix")
			history, _ := cmd.Flags().GetStringSlice("history")
			opts.trend, err = buildTrend(history, resultsDirectory(args), runs, target)
			if err != nil {
				return newInternalError("%w", err)
			}

			var buf bytes.Buffer
			if err := reportRenderers[format](&buf, buildReport(runs, opts)); err != nil {
				return newInternalError("%w", err)
			}
			if output == "" {
				_, err := cmd.OutOrStdout().Write(buf.Bytes())
				return err
			}
			// Findings can quote the evaluated target, so keep the file private.
			if err := utils.WriteFileAtomic(output, buf.Bytes(), 0o600); err != nil {
				return newInternalError("writing report: %w", err)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Wrote %s report of %s to %s\n", format, plural(len(runs), "target"), output)
			return err
		},
	}
	flags := cmd.Flags()
	flags.StringP("output", "o", "", "File to write (default: standard output)")
	flags.String("format", "", "html, markdown, csv or json (default: from --output, else html)")
	flags.String("target", "", "Only report this target")
	flags.String("title", "pvtr evaluation report", "Report title")
	flags.StringSlice("status", nil, "Only list controls with this result: failed, needs-review, not-run, passed or not-applicable (repeatable; counts still cover all)")
	flags.String("waivers", "", "Waiver file to mark accepted findings with")
	flags.Bool("matrix", false, "Add a table of every control against every target")
	flags.StringSlice("history", nil, "Earlier results directory to show a trend with (repeatable)")
	c.rootCmd.AddCommand(cmd)
}

// reportFormat is the explicit --format, else the one --output's extension
// names, else HTML.
func reportFormat(format, output string) (string, error) {
	if format == "" {
		ext := strings.ToLower(filepath.Ext(output))
		if ext == "" {
			return "html", nil
		}
		known, ok := reportExtensions[ext]
		if !ok {
			return "", fmt.Errorf("cannot tell the format from %q: pass --format", output)
		}
		return known, nil
	}
	if _, ok := reportRenderers[format]; !ok {
		return "", fmt.Errorf("invalid --format %q: use one of %s", format, strings.Join(slices.Sorted(maps.Keys(reportRenderers)), ", "))
	}
	return format, nil
}
