package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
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

// Rules mirrored from privateer-sdk. validate repeats checks that pvtr run
// makes inside the SDK, where they are not exported. Each copy names its
// source here, and validate_sdk_test.go (TestSDKMirror_*) runs the SDK's own
// code through its public API on the same inputs, so an SDK change fails those
// tests instead of letting validate drift:
//
//   - validOutputTypes: config.allowedOutputTypes, checked in config.NewConfig
//   - validLogLevels: the levels hclog.LevelFromString recognizes
//   - checkConcurrency: command.concurrencyLimit, checked in command.Run
//   - varSetByEnv, envVarKey: config.overlayEnvVars and config.normalizeVarKey
//   - autoinstallBlocker, installCoordinateError, installCoordinateSegment:
//     the offline checks of the autoinstall preflight (install.FromConfig):
//     manifest.Load and install.parseCoordinate with
//     install.checkReservedNamespace. harness.ValidateCoordinate can replace
//     the coordinate check once a privateer-sdk release ships it.
//
// The keys a target and a policy may hold come from the config schema
// (targetSchema and policySchema in schema.go), so validate's unknown key
// warnings and the schema agree; schema_test.go checks the schema's keys
// against what the SDK reads.
//
// A loglevel outside validLogLevels does not stop a run: hclog just falls back
// to its default level.
var (
	validOutputTypes = []string{"yaml", "json", "sarif", "gemara"}
	validLogLevels   = []string{"trace", "debug", "info", "warn", "error", "off"}
)

// installCoordinateSegment is the shape the installer accepts for a
// coordinate's namespace and plugin id (install.validNameSegmentRegex).
var installCoordinateSegment = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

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
	// Target is the target the check was scoped to, or empty for all of them.
	Target string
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
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}

	validateCmd := &cobra.Command{
		Use:   "validate",
		Args:  cobra.NoArgs,
		Short: "Check the config file for problems before running it.",
		Long: `Check the config file that pvtr run would use, and report every problem found
instead of stopping at the first one. It does not run any plugin.

Errors are problems that stop or break a run: a config file that is missing or
cannot be parsed, no targets, a target without a plugin, a plugin that is not
installed or whose binary is gone, an empty policy, an unknown output, a
concurrency that is not a non-negative integer, or a value still left as a
<placeholder>. Warnings are worth fixing but do not stop a run, such as the
legacy services key, an unknown loglevel, a key in a target or policy that pvtr
does not read (with the known key it looks like), or a missing plugin that
autoinstall will install. With autoinstall on, a missing plugin is still an error when
the installer would refuse it before reaching grc.store: a coordinate it does
not accept (a bare name, or the reserved local/ and catalogs/ namespaces), or
a plugins.json it cannot read.

The config is read the same way as for pvtr run: --config, else ./config.yml,
else ~/.privateer/config.yml, with PVTR_* environment variables applied on
top. A var left as a <placeholder> passes when PVTR_VARS_<KEY> or
PVTR_TARGETS_<TARGET>_VARS_<KEY> sets it. Without --target, the target comes
from PVTR_TARGET or the config's target key, as for pvtr run; when none is
set, every target is checked. Exits with status 1 when there are errors.`,
		Example: `  pvtr config validate
  pvtr config validate -c ci/config.yml
  pvtr config validate --target my-repo`,
		// The report already says what is wrong; the usage text would bury it.
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			target, _ := cmd.Flags().GetString("target")
			report := validateConfig(validationTarget(target))
			writeValidationReport(cmd.OutOrStdout(), report)
			if n := report.count(severityError); n > 0 {
				return fmt.Errorf("config is not valid: %s", plural(n, "error"))
			}
			return nil
		},
	}
	validateCmd.Flags().String("target", "", "Only check this target (and the config as a whole)")

	configCmd.AddCommand(c.newConfigSchemaCmd())
	configCmd.AddCommand(validateCmd)
	c.rootCmd.AddCommand(configCmd)
}

// validationTarget returns the target to scope the check to: the --target
// flag when it is set, otherwise the target pvtr run would use, which
// config.TargetName reads from PVTR_TARGET or the config's target key.
func validationTarget(flag string) string {
	if flag != "" {
		return flag
	}
	return config.TargetName()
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
		report.Target = match
	}

	// A top-level var is shared by every target, so it is reported once even
	// when several targets see it.
	reportedVars := map[string]bool{}
	for _, name := range names {
		checkTarget(&report, key, name)
		checkVars(&report, key, name, reportedVars)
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

// checkTopLevel checks the settings that apply to every target. Top-level
// vars are checked per target by checkVars, since env overrides apply there.
func checkTopLevel(report *validationReport) {
	if output := strings.ToLower(strings.TrimSpace(viper.GetString("output"))); output != "" && !slices.Contains(validOutputTypes, output) {
		report.add(severityError, "output", "%q is not an output type; use one of: %s", output, strings.Join(validOutputTypes, ", "))
	}
	checkLogLevel(report, "loglevel")
	checkConcurrency(report)
	checkPlaceholders(report, "policy", viper.Get("policy"))
}

// checkLogLevel warns about a loglevel hclog does not recognize. pvtr run
// carries on with such a value at hclog's default level, so it is not an error.
func checkLogLevel(report *validationReport, scope string) {
	level := strings.ToLower(strings.TrimSpace(viper.GetString(scope)))
	if level != "" && !slices.Contains(validLogLevels, level) {
		report.add(severityWarning, scope, "%q is not a log level, so pvtr run logs at the default level (info); use one of: %s", level, strings.Join(validLogLevels, ", "))
	}
}

// checkConcurrency applies the rule pvtr run applies before starting any
// plugin: concurrency must be a non-negative integer, or the run exits with
// a usage error. Unset means the default of 1.
func checkConcurrency(report *validationReport) {
	if !viper.IsSet("concurrency") {
		return
	}
	raw := viper.GetString("concurrency")
	if n, err := strconv.Atoi(raw); err != nil || n < 0 {
		report.add(severityError, "concurrency", "%q is not a non-negative integer; pvtr run stops on it (0 means one plugin per CPU)", raw)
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

	checkUnknownKeys(report, scope, viper.Get(scope), schemaKeys(targetSchema()))
	checkUnknownKeys(report, scope+".policy", viper.Get(scope+".policy"), schemaKeys(policySchema()))
	checkPolicy(report, scope, key, name)
	checkLogLevel(report, scope+".loglevel")
	for _, field := range []string{"version", "policy"} {
		checkPlaceholders(report, scope+"."+field, viper.Get(scope+"."+field))
	}
}

// checkVars reports the vars a target would run with that are still a
// <placeholder>. It resolves each var the way pvtr run does: the target's own
// value over the top-level one, and an environment variable over both, so a
// placeholder that PVTR_VARS_<KEY> or PVTR_TARGETS_<TARGET>_VARS_<KEY> replaces
// is not reported. reported holds the scopes already checked, so a top-level
// var shared by several targets is reported once.
func checkVars(report *validationReport, key, name string, reported map[string]bool) {
	global := viper.GetStringMap("vars")
	own := viper.GetStringMap(key + "." + name + ".vars")

	keys := make([]string, 0, len(global)+len(own))
	for k := range global {
		keys = append(keys, k)
	}
	for k := range own {
		if _, ok := global[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	for _, k := range keys {
		if varSetByEnv(key, name, k) {
			continue
		}
		scope, value := "vars."+k, global[k]
		if v, ok := own[k]; ok {
			scope, value = key+"."+name+".vars."+k, v
		}
		if reported[scope] {
			continue
		}
		reported[scope] = true
		checkPlaceholders(report, scope, value)
	}
}

// varSetByEnv reports whether an environment variable sets the named var for
// the target, the way the SDK's env overlay (config.overlayEnvVars) matches
// them. The name must start with PVTR_TARGETS_<TARGET>_VARS_, with the legacy
// services key PVTR_SERVICES_<TARGET>_VARS_, or PVTR_VARS_, checked in that
// order, and only the first that matches counts. The rest of the name then
// matches either normalized (API_KEY for api-key) or as the var name itself in
// any case (API-KEY). An empty value still counts, since the SDK applies it.
func varSetByEnv(key, target, varName string) bool {
	norm, targetNorm := envVarKey(varName), envVarKey(target)
	prefixes := []string{"PVTR_TARGETS_" + targetNorm + "_VARS_"}
	if key == "services" {
		prefixes = append(prefixes, "PVTR_SERVICES_"+targetNorm+"_VARS_")
	}
	prefixes = append(prefixes, "PVTR_VARS_")
	for _, env := range os.Environ() {
		envName, _, _ := strings.Cut(env, "=")
		upper := strings.ToUpper(envName)
		for _, prefix := range prefixes {
			if !strings.HasPrefix(upper, prefix) {
				continue
			}
			rest := envName[len(prefix):]
			if strings.ToUpper(rest) == norm || strings.EqualFold(rest, varName) {
				return true
			}
			break
		}
	}
	return false
}

// envVarKey normalizes a var or target name the way the SDK does when it
// matches environment variables: upper case, with '-' and '.' as '_'.
func envVarKey(s string) string {
	return strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(s))
}

// checkPluginInstalled resolves the plugin through the same manifest lookup
// pvtr run uses, then checks the binary it points at is still there.
func checkPluginInstalled(report *validationReport, scope, plugin, version, target string) {
	pkg := harness.NewPluginPkg(plugin, version, target)
	if !pkg.Installed && config.AutoInstall() {
		// pvtr run installs missing plugins before it starts, so this only
		// fails later if the install itself does, except where the preflight
		// refuses before trying.
		if err := autoinstallBlocker(plugin); err != nil {
			report.add(severityError, scope, "%v; autoinstall cannot install it, so pvtr run stops before running any plugin", err)
			return
		}
		report.add(severityWarning, scope, "%v; pvtr run will install it first because autoinstall is on", pkg.Error)
		return
	}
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

// autoinstallBlocker returns why pvtr run's autoinstall preflight would stop
// on plugin before it contacts grc.store, or nil when it would try the
// install. It repeats the preflight's offline checks (install.FromConfig): the
// manifest must load, and the plugin must be a coordinate the installer
// accepts (install.parseCoordinate).
func autoinstallBlocker(plugin string) error {
	if _, err := loadManifestPlugins(config.GetBinariesPath()); err != nil {
		return fmt.Errorf("cannot read %s in %s: %w", pluginManifestFile, config.GetBinariesPath(), err)
	}
	return installCoordinateError(plugin)
}

// installCoordinateError returns why the installer would refuse plugin as a
// grc.store coordinate (install.parseCoordinate), or nil when it accepts it.
// It makes no network call and reads no file.
func installCoordinateError(plugin string) error {
	namespace, id, ok := strings.Cut(strings.TrimSpace(plugin), "/")
	switch {
	case !ok:
		return fmt.Errorf("%q is not a grc.store coordinate; use <namespace>/<plugin_id>", plugin)
	case !installCoordinateSegment.MatchString(namespace):
		return fmt.Errorf("%q has an invalid namespace %q", plugin, namespace)
	case strings.EqualFold(namespace, "local"), strings.EqualFold(namespace, "catalogs"):
		return fmt.Errorf("%q uses the reserved namespace %q, which grc.store installs cannot use", plugin, namespace)
	case !installCoordinateSegment.MatchString(id):
		return fmt.Errorf("%q has an invalid plugin id %q", plugin, id)
	}
	return nil
}

// checkPolicy applies the SDK's policy rule: a target uses its own
// policy.catalogs and policy.applicability, falling back to the top-level
// ones, and a run fails if either ends up empty. Placeholders are reported
// where they are written, by checkTarget and checkTopLevel.
// checkUnknownKeys warns about each key of a target or policy that pvtr does
// not read, which the run ignores, and suggests the known key it is closest
// to. The known keys are the ones the config schema allows there, so
// validate and the schema agree on them.
func checkUnknownKeys(report *validationReport, scope string, value any, known []string) {
	m, ok := value.(map[string]any)
	if !ok {
		return
	}
	var unknown []string
	for k := range m {
		if !slices.Contains(known, k) {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	for _, k := range unknown {
		if suggestion := closestKey(k, known); suggestion != "" {
			report.add(severityWarning, scope+"."+k, "pvtr does not read %q here, so it is ignored; did you mean %q?", k, suggestion)
			continue
		}
		report.add(severityWarning, scope+"."+k, "pvtr does not read %q here, so it is ignored; use one of: %s", k, strings.Join(known, ", "))
	}
}

// schemaKeys returns the property names of an object schema, sorted.
func schemaKeys(schema map[string]any) []string {
	props, _ := schema["properties"].(map[string]any)
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// closestKey returns the known key within two edits of key, the closest
// first, or "" when none is that close. Viper lowercases keys, so case does
// not count.
func closestKey(key string, known []string) string {
	best, bestDist := "", 3
	for _, k := range known {
		if d := editDistance(strings.ToLower(key), k); d < bestDist {
			best, bestDist = k, d
		}
	}
	return best
}

// editDistance is the Levenshtein distance between a and b.
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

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
	if report.Target != "" {
		_, _ = fmt.Fprintf(w, "Target: %s\n", report.Target)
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
