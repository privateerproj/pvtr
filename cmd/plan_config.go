package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/config"
	"github.com/privateerproj/pvtr/internal/plancompare"
)

func newConfigPlanCmd() *cobra.Command {
	var target string
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:          "plan",
		Short:        "Preview configured assessment targets and requested policy",
		Long:         "Show the plugin, version selection, requested catalogs and applicability for each target. Checks local plugin availability without executing or installing anything.",
		Example:      "  pvtr plan --target my-repo\n  pvtr plan --json > plan.json",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		// The root's pre-run can set up assessment logging. A configuration
		// plan only needs the config loaded.
		PersistentPreRun: func(_ *cobra.Command, _ []string) {
			command.ReadConfig()
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			plans, err := buildConfigPlans(validationTarget(target))
			if err != nil {
				return planUsageError(err)
			}
			if err := writeConfigPlans(cmd.OutOrStdout(), plans, jsonOutput); err != nil {
				return newInternalError("writing plan: %w", err)
			}
			for _, plan := range plans {
				if plan.Plan.Error != "" {
					return planUsageError(fmt.Errorf("one or more targets have planning errors; see the plan"))
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&target, "target", "", "Only preview this target")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Print the plan snapshot as JSON")
	return cmd
}

func buildConfigPlans(selected string) ([]plancompare.TargetPlan, error) {
	report := validationReport{ConfigFile: viper.ConfigFileUsed()}
	if !checkConfigFile(&report) {
		return nil, fmt.Errorf("%s", report.Findings[0].Message)
	}
	key, targets := targetsInConfig(&report)
	names := slices.Sorted(maps.Keys(targets))
	if len(names) == 0 {
		return nil, fmt.Errorf("no targets are defined; add at least one under 'targets'")
	}
	if selected != "" {
		i := slices.IndexFunc(names, func(name string) bool { return strings.EqualFold(name, selected) })
		if i < 0 {
			return nil, fmt.Errorf("target %q is not in the config; it has: %s", selected, strings.Join(names, ", "))
		}
		names = names[i : i+1]
	}
	plans := make([]plancompare.TargetPlan, 0, len(names))
	for _, name := range names {
		plans = append(plans, configPlanForTarget(key, name))
	}
	return plans, nil
}

func configPlanForTarget(key, name string) plancompare.TargetPlan {
	plugin := config.GetServicePlugin(name)
	version := config.GetServiceVersion(name)
	plan := &plancompare.Plan{
		Target: name, PluginVersion: version,
		Requested:     append([]string{}, targetPolicyValues(key, name, "catalogs")...),
		Applicability: append([]string{}, targetPolicyValues(key, name, "applicability")...),
	}
	// Reuse config validate's local checks and its autoinstall interpretation.
	// The planner never includes target vars or any part of an installed binary.
	// Each plan is its own report, so a top-level placeholder this target
	// uses is reported here even when another target's plan reported it.
	report := validationReport{}
	checkTarget(&report, key, name, map[string]bool{})
	var messages []string
	for _, finding := range report.Findings {
		if finding.Severity == severityError {
			messages = append(messages, finding.Message)
		} else {
			plan.Warnings = append(plan.Warnings, finding.Message)
		}
	}
	plan.Error = strings.Join(messages, "\n")
	return plancompare.TargetPlan{
		Target: name, Plugin: plugin, Source: plancompare.ConfigurationSource, Plan: plan,
	}
}

func writeConfigPlans(w io.Writer, plans []plancompare.TargetPlan, jsonOutput bool) error {
	if jsonOutput {
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")
		return encoder.Encode(plans)
	}
	for i, target := range plans {
		if i > 0 {
			if _, err := fmt.Fprintln(w); err != nil {
				return err
			}
		}
		version := target.Plan.PluginVersion
		if version == "" {
			version = "latest installed"
		}
		if _, err := fmt.Fprintf(w, "Target: %s\nPlugin: %s (%s)\nRequested catalogs: %s\nApplicability: %s\n",
			target.Target, target.Plugin, version, strings.Join(target.Plan.Requested, ", "),
			strings.Join(target.Plan.Applicability, ", ")); err != nil {
			return err
		}
		for _, warning := range target.Plan.Warnings {
			if _, err := fmt.Fprintf(w, "Warning: %s\n", warning); err != nil {
				return err
			}
		}
		if target.Plan.Error != "" {
			for _, line := range strings.Split(target.Plan.Error, "\n") {
				if _, err := fmt.Fprintf(w, "Error: %s\n", line); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
