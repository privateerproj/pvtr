package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command/harness"
	"github.com/privateerproj/privateer-sdk/config"
)

// Severity of a validation finding. Errors stop `pvtr run`; warnings do not.
const (
	severityError   = "error"
	severityWarning = "warning"
)

// validOutputTypes and validLogLevels mirror the values the SDK accepts for
// the top-level output and loglevel keys (config.NewConfig and SetBase).
var (
	validOutputTypes = []string{"yaml", "json", "sarif", "gemara"}
	validLogLevels   = []string{"trace", "debug", "info", "warn", "error", "off"}
)

// placeholderPattern matches a value left as a template placeholder: one or
// more <tokens>, optionally joined by a separator, such as
// "<github org or user>" from the README example config or
// "<namespace>/<plugin_id>". Text that merely contains a <token> is not one.
var placeholderPattern = regexp.MustCompile(`^<[^<>]+>(?:[/@:._-]?<[^<>]+>)*$`)

// finding is one problem found in the config. Scope names where it is, such
// as "targets.my-repo" or "output"; it is empty for the config as a whole.
type finding struct {
	Severity string
	Scope    string
	Message  string
}

// validationReport is the result of validating the loaded config.
type validationReport struct {
	ConfigFile string
	// Targets holds the names of the targets that were checked, sorted.
	Targets  []string
	Findings []finding
}

func (r *validationReport) add(severity, scope, format string, args ...any) {
	r.Findings = append(r.Findings, finding{Severity: severity, Scope: scope, Message: fmt.Sprintf(format, args...)})
}

// count returns how many findings have the given severity.
func (r *validationReport) count(severity string) int {
	n := 0
	for _, f := range r.Findings {
		if f.Severity == severity {
			n++
		}
	}
	return n
}

func (c *CLI) addConfigCmd() {
	configCmd := &cobra.Command{
		Use:   "config",
		Short: "Work with the pvtr config file.",
		Args:  cobra.NoArgs,
	}

	validateCmd := &cobra.Command{
		Use:   "validate",
		Args:  cobra.NoArgs,
		Short: "Check the config file for problems before running it.",
		Long: `Check the config file that pvtr run would use, and report every problem found
instead of stopping at the first one. It does not run any plugin.

Errors are problems that stop or break a run: a config file that is missing or
cannot be parsed, no targets, a target without a plugin, a plugin that is not
installed or whose binary is gone, an empty policy, an unknown output or
loglevel, or a value still left as a <placeholder>. Warnings are worth fixing
but do not stop a run, such as the legacy services key.

The config is found the same way as for pvtr run: --config, else ./config.yml,
else ~/.privateer/config.yml. Exits with status 1 when there are errors.`,
		Example: `  pvtr config validate
  pvtr config validate -c ci/config.yml
  pvtr config validate --target my-repo`,
		// The report already says what is wrong; the usage text would bury it.
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			target, _ := cmd.Flags().GetString("target")
			report := validateConfig(target)
			writeValidationReport(cmd.OutOrStdout(), report)
			if n := report.count(severityError); n > 0 {
				return fmt.Errorf("config is not valid: %s", plural(n, "error"))
			}
			return nil
		},
	}
	validateCmd.Flags().String("target", "", "Only check this target (and the config as a whole)")

	configCmd.AddCommand(validateCmd)
	c.rootCmd.AddCommand(configCmd)
}

// validateConfig checks the config loaded into viper by command.ReadConfig.
// When target is set, only that target is checked, along with the settings
// that apply to every target.
func validateConfig(target string) validationReport {
	report := validationReport{ConfigFile: viper.ConfigFileUsed()}

	if !checkConfigFile(&report) {
		return report
	}
	checkTopLevel(&report)

	key, targets := targetsInConfig(&report)
	if len(targets) == 0 {
		report.add(severityError, "", "no targets are defined; add at least one under 'targets'")
		return report
	}

	names := make([]string, 0, len(targets))
	for name := range targets {
		names = append(names, name)
	}
	sort.Strings(names)

	if target != "" {
		match := ""
		for _, name := range names {
			// Viper lowercases map keys, so fold case the same way pvtr run does.
			if strings.EqualFold(name, target) {
				match = name
				break
			}
		}
		if match == "" {
			report.add(severityError, "", "target %q is not in the config; it has: %s", target, strings.Join(names, ", "))
			return report
		}
		names = []string{match}
	}

	for _, name := range names {
		checkTarget(&report, key, name)
	}
	report.Targets = names
	return report
}

// checkConfigFile reports a config file that is missing or cannot be parsed,
// and returns false when there is nothing further to check. ReadConfig only
// logs these failures, so they are read again here to report them.
func checkConfigFile(report *validationReport) bool {
	path := report.ConfigFile
	if path == "" {
		report.add(severityError, "", "no config file found: pass --config, or create ./config.yml or ~/.privateer/config.yml")
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			report.add(severityError, "", "config file %s does not exist", path)
		} else {
			report.add(severityError, "", "cannot read config file %s: %v", path, err)
		}
		return false
	}
	if info.IsDir() {
		report.add(severityError, "", "config file %s is a directory", path)
		return false
	}
	v := viper.New()
	v.SetConfigFile(path)
	if err := v.ReadInConfig(); err != nil {
		report.add(severityError, "", "cannot parse config file %s: %v", path, err)
		return false
	}
	return true
}

// checkTopLevel checks the settings that apply to every target.
func checkTopLevel(report *validationReport) {
	if output := strings.ToLower(strings.TrimSpace(viper.GetString("output"))); output != "" && !slices.Contains(validOutputTypes, output) {
		report.add(severityError, "output", "%q is not an output type; use one of: %s", output, strings.Join(validOutputTypes, ", "))
	}
	if level := strings.ToLower(strings.TrimSpace(viper.GetString("loglevel"))); level != "" && !slices.Contains(validLogLevels, level) {
		report.add(severityError, "loglevel", "%q is not a log level; use one of: %s", level, strings.Join(validLogLevels, ", "))
	}
	for _, scope := range []string{"policy", "vars"} {
		checkPlaceholders(report, scope, viper.Get(scope))
	}
}

// targetsInConfig returns the key the SDK reads targets from and the targets
// under it. Like the SDK, it uses "targets" when that map is non-empty and the
// legacy "services" key otherwise, and never merges the two.
func targetsInConfig(report *validationReport) (key string, targets map[string]any) {
	hasTargets := len(viper.GetStringMap("targets")) > 0
	hasServices := len(viper.GetStringMap("services")) > 0
	switch {
	case hasTargets && hasServices:
		report.add(severityWarning, "services", "ignored because 'targets' is also set; move these entries under 'targets'")
	case hasServices:
		report.add(severityWarning, "services", "'services' is the legacy name for 'targets'; rename it")
	}
	return targetsKeyFor(hasTargets), config.GetServices()
}

func targetsKeyFor(hasTargets bool) string {
	if hasTargets {
		return "targets"
	}
	return "services"
}

// checkTarget checks one target the way pvtr run would resolve it.
func checkTarget(report *validationReport, key, name string) {
	scope := key + "." + name
	plugin := config.GetServicePlugin(name)
	version := config.GetServiceVersion(name)

	switch {
	case plugin == "":
		report.add(severityError, scope, "no plugin set; add 'plugin: <namespace>/<plugin_id>'")
	case placeholderPattern.MatchString(plugin):
		report.add(severityError, scope+".plugin", "still the placeholder %s", plugin)
	case strings.Contains(plugin, "@"):
		coord, pin, _ := strings.Cut(plugin, "@")
		report.add(severityError, scope+".plugin", "%q includes a version, which pvtr run does not read there; use 'plugin: %s' and 'version: %s'", plugin, coord, pin)
	default:
		checkPluginInstalled(report, scope, plugin, version, name)
	}

	checkPolicy(report, scope, key, name)
	for _, field := range []string{"version", "policy", "vars"} {
		checkPlaceholders(report, scope+"."+field, viper.Get(scope+"."+field))
	}
}

// checkPluginInstalled resolves the plugin through the same manifest lookup
// pvtr run uses, then checks the binary it points at is still there.
func checkPluginInstalled(report *validationReport, scope, plugin, version, target string) {
	pkg := harness.NewPluginPkg(plugin, version, target)
	if !pkg.Installed {
		ref := plugin
		if version != "" {
			ref += "@" + version
		}
		report.add(severityError, scope, "%v; install it with: pvtr install %s", pkg.Error, ref)
		return
	}
	info, err := os.Stat(pkg.Path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		report.add(severityError, scope, "plugin %s is in plugins.json but its binary %s is missing; reinstall it with: pvtr install %s", plugin, pkg.Path, plugin)
	case err != nil:
		report.add(severityError, scope, "cannot read the binary for plugin %s: %v", plugin, err)
	case info.IsDir():
		report.add(severityError, scope, "the binary for plugin %s at %s is a directory", plugin, pkg.Path)
	}
}

// checkPolicy applies the SDK's policy rule: a target uses its own
// policy.catalogs and policy.applicability, falling back to the top-level
// ones, and a run fails if either ends up empty. Placeholders are reported
// where they are written, by checkTarget and checkTopLevel.
func checkPolicy(report *validationReport, scope, key, name string) {
	for _, field := range []string{"catalogs", "applicability"} {
		if len(viper.GetStringSlice(key+"."+name+".policy."+field)) == 0 &&
			len(viper.GetStringSlice("policy."+field)) == 0 {
			report.add(severityError, scope+".policy."+field, "empty; set it on the target or at the top level")
		}
	}
}

// checkPlaceholders reports every string under value that is still a
// <placeholder>, naming each by its key path.
func checkPlaceholders(report *validationReport, scope string, value any) {
	switch v := value.(type) {
	case string:
		if placeholderPattern.MatchString(v) {
			report.add(severityError, scope, "still the placeholder %s", v)
		}
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			checkPlaceholders(report, scope+"."+k, v[k])
		}
	case []any:
		for i, item := range v {
			checkPlaceholders(report, fmt.Sprintf("%s[%d]", scope, i), item)
		}
	}
}

// writeValidationReport prints the report: the config file, each finding,
// an "ok" line for each checked target with no findings, and a summary.
func writeValidationReport(w io.Writer, report validationReport) {
	if report.ConfigFile != "" {
		_, _ = fmt.Fprintf(w, "Config: %s\n", report.ConfigFile)
	}
	for _, f := range report.Findings {
		if f.Scope == "" {
			_, _ = fmt.Fprintf(w, "%s: %s\n", f.Severity, f.Message)
		} else {
			_, _ = fmt.Fprintf(w, "%s: %s: %s\n", f.Severity, f.Scope, f.Message)
		}
	}
	for _, name := range report.Targets {
		if !targetHasFindings(report, name) {
			_, _ = fmt.Fprintf(w, "ok: %s\n", name)
		}
	}

	errs, warns := report.count(severityError), report.count(severityWarning)
	if errs == 0 && warns == 0 {
		_, _ = fmt.Fprintf(w, "Config is valid (%s checked).\n", plural(len(report.Targets), "target"))
		return
	}
	_, _ = fmt.Fprintf(w, "%s, %s.\n", plural(errs, "error"), plural(warns, "warning"))
}

// targetHasFindings reports whether any finding is about the named target,
// under either the targets or the legacy services key.
func targetHasFindings(report validationReport, name string) bool {
	for _, key := range []string{"targets", "services"} {
		prefix := key + "." + name
		for _, f := range report.Findings {
			if f.Scope == prefix || strings.HasPrefix(f.Scope, prefix+".") {
				return true
			}
		}
	}
	return false
}

// plural formats n with noun, adding "s" unless n is 1.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
