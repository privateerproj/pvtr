package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cast"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	yaml "go.yaml.in/yaml/v3"
	"golang.org/x/mod/semver"

	"github.com/privateerproj/privateer-sdk/command"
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
//   - autoinstallBlocker: mirrors the manifest load check of the autoinstall
//     preflight (install.FromConfig); coordinate validation calls
//     harness.ValidateCoordinate directly.
//   - lookupManifestPlugin, missingBinaryHint, missingPluginInstallHint,
//     refusedPluginHint: manifest entry resolution (command.PluginPkg.getBinary
//     via manifest.FindVersion / manifest.Latest), Coordinate classification
//     from command.reinstallHint (non-empty Coordinate uses coord@version; empty
//     Coordinate is non-grc.store), and suppressing --local guidance when
//     config.RequireSignedPlugins is true (matching install.Local); pvtr adds
//     --local, filename, and plugin: update guidance on top of that.
//   - checkPluginInstalled (!pkg.Installed error check), localBinaryName,
//     installCoordinateSegment: command.PluginPkg.getBinary error paths
//     (command.ErrPluginVerification / manifest.Load vs absent plugin) and
//     install.Local's "local/" + validNameSegmentRegex naming (exact lowercase;
//     the SDK does not export validNameSegmentRegex).
//   - checkPolicyBlank: pluginkit.EvaluationOrchestrator.planSuites and
//     checkApplicability (all-blank lists fail the run; mixed lists warn and
//     continue).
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

// installCoordinateSegment mirrors install.validNameSegmentRegex (not exported
// by the SDK) for localBinaryName's `local/<name>` check.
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
	r.Findings = append(r.Findings, finding{
		Severity: severity,
		Scope:    scope,
		Message:  printableText(fmt.Sprintf(format, args...)),
	})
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
cannot be parsed, no targets, targets whose names differ only in case, a target
without a plugin, a setting such as write or require-signed-plugins that is
not true or false, a plugin that is not
installed or whose binary is missing, has no execute permission on Unix, or no
longer matches the digest recorded when it was installed, an empty policy, a policy
written as one comma-separated string, an unknown output, an invalid hub-url, a concurrency that is not a non-negative
integer, a write-directory pvtr run cannot write results to, or a value
still left as a <placeholder>. Warnings are worth fixing
but do not stop a run, such as the legacy services key, an unknown loglevel, an
empty write-directory, a key in a target or policy that pvtr does not read (with
the known key it looks like), or a missing plugin that autoinstall will install. With
autoinstall on, a missing plugin is still an error when the installer would refuse it before reaching
grc.store: a coordinate it does not accept (a bare name, or the reserved
local/ and catalogs/ namespaces), a plugins.json it cannot read, or a plugin
already in plugins.json that require-signed-plugins refuses, since autoinstall
never replaces an installed plugin.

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
			if err := writeValidationReport(cmd.OutOrStdout(), report); err != nil {
				return newInternalError("writing validation report: %w", err)
			}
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
	report := validateConfigSettings(target)
	checkWriteDirectory(&report, targetsKeyFor(len(viper.GetStringMap("targets")) > 0), localTargetNames(report.Targets))
	return report
}

// validateConfigSettings leaves output diagnostics to checkWriteDirectory so
// doctor can report them in its dedicated check.
func validateConfigSettings(target string) validationReport {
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
	checkTargetNameCase(&report, key, names)
	checkLocalTargetNames(&report, key, names)

	// Shared values are reported once when several targets use them.
	reportedVars := map[string]bool{}
	reportedPolicy := map[string]bool{}
	for _, name := range names {
		checkTarget(&report, key, name, reportedPolicy)
		checkVars(&report, key, name, reportedVars)
	}
	report.Targets = names
	return report
}

// noConfigFileMessage is what validate and run say when no config file was
// found, so the two point at the same places to put one.
const noConfigFileMessage = "no config file found: pass --config, or create ./config.yml or ~/.privateer/config.yml"

// requireConfigFile returns a BadUsage error without printing usage when config
// reading failed or no config file was loaded.
func (c *CLI) requireConfigFile() error {
	if c.configErr != nil {
		return newBadUsageErrorNoUsage(c.configErr)
	}
	if viper.ConfigFileUsed() == "" {
		return newBadUsageErrorNoUsage(errors.New(noConfigFileMessage + "; pvtr init writes a starter one"))
	}
	return nil
}

// checkConfigFile reports a config file that is missing or cannot be parsed,
// and returns false when there is nothing further to check. ReadConfig only
// logs these failures, so they are read again here to report them.
func checkConfigFile(report *validationReport) bool {
	path := report.ConfigFile
	if path == "" {
		report.add(severityError, "", "%s", noConfigFileMessage)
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
	for _, key := range boolSettings {
		checkBool(report, key)
	}
	checkLogLevel(report, "loglevel")
	checkConcurrency(report)
	checkHubURL(report)
	checkEmptyWriteDirectory(report)
}

// checkEmptyWriteDirectory warns that an empty write-directory in the config
// file does not mean evaluation_results: privateer-sdk writes under the home
// directory instead, in a new directory for each run.
func checkEmptyWriteDirectory(report *validationReport) {
	if !runWritesEnabled() || !writeDirectoryEmptyInConfig() {
		return
	}
	report.add(severityWarning, "write-directory", "empty, so pvtr run writes results to %s, not evaluation_results; remove the setting to use evaluation_results, or name a directory",
		sdkEmptyWriteDirectoryName())
}

// checkHubURL reports an effective hub-url that is not a valid http or https
// URL (or is still a <placeholder>), using the same check as pvtr doctor's hub
// check. The raw URL is not echoed on parse or scheme errors so embedded
// credentials or query tokens cannot leak into terminal or CI logs.
func checkHubURL(report *validationReport) {
	hubURL := harness.HubURL()
	if placeholderPattern.MatchString(hubURL) {
		report.add(severityError, "hub-url", "still the placeholder %s", hubURL)
		return
	}
	if _, _, ok := hubPluginsRequest(context.Background(), hubURL); !ok {
		if hubURLHasQueryOrFragment(hubURL) {
			report.add(severityError, "hub-url", "the hub URL must not have a query or fragment; check --hub-url, hub-url in your config file, or PVTR_HUB_URL")
			return
		}
		report.add(severityError, "hub-url", "the hub URL is not a valid http or https URL; check --hub-url, hub-url in your config file, or PVTR_HUB_URL")
	}
}

// checkLogLevel warns about a loglevel hclog does not recognize. pvtr run
// carries on with such a value at hclog's default level.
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

// boolSettings are the top-level settings pvtr run reads as true or false.
var boolSettings = []string{
	"autoinstall",
	"benchmark",
	"benchmark-payload-only",
	"include-payload",
	"invasive",
	"require-signed-plugins",
	"write",
}

// checkBool reports a true or false setting set to another value. pvtr run
// reads such a value as false without saying so, which turns off a setting
// that is on by default, such as write. require-signed-plugins is the
// exception: privateer-sdk reads it fail closed, so any value that is not
// clearly false turns it on. YAML reads yes and on as strings, so they are
// common examples. It accepts what viper's GetBool reads without an error.
func checkBool(report *validationReport, key string) {
	value := viper.Get(key)
	if value == nil {
		return
	}
	if _, err := cast.ToBoolE(value); err != nil {
		readAs := "false"
		if failClosedBoolSettings[key] {
			readAs = "true"
		}
		report.add(severityError, key, "%q is not true or false, so pvtr run reads it as %s; use true or false", fmt.Sprint(value), readAs)
	}
}

// failClosedBoolSettings are the bool settings privateer-sdk reads as true
// unless they are clearly false.
var failClosedBoolSettings = map[string]bool{"require-signed-plugins": true}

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

// checkTargetNameCase reports checked targets whose names in the config file
// differ only in case. Viper lowercases keys as it reads the file, so such
// targets become one, and pvtr run assesses only one of them. Which one can
// change from one run to the next.
func checkTargetNameCase(report *validationReport, key string, checked []string) {
	byLower := map[string][]string{}
	for _, name := range targetNamesInFile(report.ConfigFile, key) {
		lower := strings.ToLower(name)
		byLower[lower] = append(byLower[lower], name)
	}
	for _, name := range checked {
		spellings := byLower[name]
		if len(spellings) < 2 {
			continue
		}
		sort.Strings(spellings)
		quoted := make([]string, len(spellings))
		for i, s := range spellings {
			quoted[i] = strconv.Quote(s)
		}
		report.add(severityError, key+"."+name, "%s differ only in case, so pvtr run reads them as one target and assesses only one of them; give each target a distinct name", strings.Join(quoted, " and "))
	}
}

// targetNamesInFile returns the target names under key as the config file
// spells them, before viper lowercases them. It returns nil for a file that
// is not YAML or JSON, which a YAML parser also reads.
func targetNamesInFile(path, key string) []string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".yml", ".yaml", ".json":
	default:
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc map[string]any
	if yaml.Unmarshal(data, &doc) != nil {
		return nil
	}
	var names []string
	for top, value := range doc {
		// Viper merges top-level keys that differ only in case too.
		if !strings.EqualFold(top, key) {
			continue
		}
		targets, _ := value.(map[string]any)
		for name := range targets {
			names = append(names, name)
		}
	}
	return names
}

// checkTarget checks one target the way pvtr run would resolve it.
func checkTarget(report *validationReport, key, name string, reportedPolicy map[string]bool) {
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
	checkPolicy(report, scope, key, name, reportedPolicy)
	checkLogLevel(report, scope+".loglevel")
	checkBool(report, scope+".invasive")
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
// pvtr run uses, then checks the binary's presence and Unix execute bits.
func checkPluginInstalled(report *validationReport, scope, plugin, version, target string) {
	pkg := harness.NewPluginPkg(plugin, version, target)
	if !pkg.Installed && config.AutoInstall() {
		// A plugin listed in plugins.json that signing refused is not
		// missing: the preflight only installs plugins absent from the
		// manifest, so autoinstall will never replace it.
		if errors.Is(pkg.Error, command.ErrPluginVerification) {
			report.add(severityError, scope, "%v%s", pkg.Error, refusedPluginHint(config.GetBinariesPath(), plugin, version))
			return
		}
		// pvtr run installs missing plugins before it starts, so this only
		// fails later if the install itself does, except where the preflight
		// refuses before trying.
		if err := autoinstallBlocker(plugin, version); err != nil {
			report.add(severityError, scope, "%v; autoinstall cannot install it, so pvtr run stops before running any plugin", err)
			return
		}
		report.add(severityWarning, scope, "%v; pvtr run will install it first because autoinstall is on", pkg.Error)
		return
	}
	requireSigned := config.RequireSignedPlugins()
	if !pkg.Installed {
		hint := ""
		if !errors.Is(pkg.Error, command.ErrPluginVerification) {
			// Skip install hints when plugins.json itself could not be read;
			// the plugin may already be installed once the manifest is fixed.
			if _, manifestErr := loadManifestPlugins(config.GetBinariesPath()); manifestErr == nil {
				hint = missingPluginInstallHint(plugin, version, config.GetBinariesPath(), requireSigned)
			}
		}
		report.add(severityError, scope, "%v%s", pkg.Error, hint)
		return
	}
	info, err := os.Stat(pkg.Path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		hint := missingBinaryHint(config.GetBinariesPath(), plugin, version, pkg.Path, requireSigned)
		report.add(severityError, scope, "plugin %s is in plugins.json but its binary %s is missing; %s", plugin, pkg.Path, hint)
	case err != nil:
		report.add(severityError, scope, "cannot read the binary for plugin %s: %v", plugin, err)
	case info.IsDir():
		report.add(severityError, scope, "the binary for plugin %s at %s is a directory", plugin, pkg.Path)
	case runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0:
		report.add(severityError, scope, "the binary for plugin %s at %s has no execute permission; restore execute permission or reinstall the plugin", plugin, pkg.Path)
	default:
		checkPluginDigest(report, scope, plugin, version, pkg.Path)
	}
}

// checkPluginDigest reports a plugin binary that cannot be read to verify its
// recorded digest or no longer matches the digest plugins.json recorded at
// install. pvtr run hashes the binary just before it starts the plugin and
// refuses it on a read error or mismatch, so validate checks readability and
// compares the digest when a digest is recorded. It asks the SDK's verify
// first and hashes binaryPath itself when verify cannot: verify returns
// VerifyStatusError for a non-local binaryPath or a symlink that leaves
// binaries-path, and an error when it cannot run at all, such as on an
// execute-only binaries-path. pvtr run still hashes and starts those binaries
// when the digest matches, so only a read failure or mismatch is reported.
func checkPluginDigest(report *validationReport, scope, plugin, version, binaryPath string) {
	entry, found, err := lookupManifestPlugin(config.GetBinariesPath(), plugin, version, binaryPath)
	if err != nil || !found || entry.BinaryDigest == "" {
		return
	}
	if info, statErr := os.Stat(binaryPath); statErr == nil && info.Mode().IsRegular() {
		f, openErr := os.Open(binaryPath)
		if openErr != nil {
			reportUnreadableBinaryDigest(report, scope, plugin, binaryPath, openErr)
			return
		}
		_ = f.Close()
	}
	results, err := verifyInstalledPluginsJSON(entry.Name + "@" + entry.Version)
	if err != nil {
		checkBinaryDigestOnDisk(report, scope, plugin, binaryPath, entry)
		return
	}
	for _, r := range results {
		if r.Version != entry.Version {
			continue
		}
		switch r.Status {
		case command.VerifyStatusModified:
			// The message holds paths and digests from plugins.json; drop
			// unprintable runes, as pvtr doctor does for the same report.
			report.add(severityError, scope, "%s", printableText(r.Message))
		case command.VerifyStatusError:
			checkBinaryDigestOnDisk(report, scope, plugin, binaryPath, entry)
		}
	}
}

// checkBinaryDigestOnDisk hashes binaryPath directly (matching pvtr run's
// manifest.DigestFile) when VerifyInstalledPlugins cannot check it inside
// binaries-path, e.g. for a symlink or non-local path resolving outside it.
func checkBinaryDigestOnDisk(report *validationReport, scope, plugin, binaryPath string, entry manifestPlugin) {
	info, err := os.Stat(binaryPath)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	got, err := digestBinaryFile(binaryPath)
	if err != nil {
		reportUnreadableBinaryDigest(report, scope, plugin, binaryPath, err)
		return
	}
	if got == entry.BinaryDigest {
		return
	}
	report.add(severityError, scope, "%s@%s binary at %s does not match the digest recorded at install (got %s, want %s); it may have been tampered with. pvtr run will refuse it: %s",
		printableText(entry.Name), printableText(entry.Version), printableText(binaryPath),
		printableText(got), printableText(entry.BinaryDigest), digestMismatchReinstallHint(config.GetBinariesPath(), entry))
}

func reportUnreadableBinaryDigest(report *validationReport, scope, plugin, binaryPath string, err error) {
	report.add(severityError, scope, "cannot read the binary for plugin %s at %s to verify its digest: %s; restore read permission or reinstall the plugin",
		printableText(plugin), printableText(binaryPath), printableText(err.Error()))
}

func digestMismatchReinstallHint(binariesPath string, entry manifestPlugin) string {
	if entry.Coordinate == "" {
		return "reinstall it from its original local binary"
	}
	ref := printableText(entry.Coordinate)
	if v := printableText(entry.Version); v != "" {
		ref += "@" + v
	}
	return fmt.Sprintf("reinstall it with `pvtr install %s%s%s`",
		shellQuote(ref), printableText(binariesPathOption(binariesPath)), hubURLFlag(harness.HubURL()))
}

// digestBinaryFile computes the "sha256:<hex>" digest of path, matching
// manifest.DigestFile in privateer-sdk.
func digestBinaryFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

type verifyDecodeError struct{ err error }

func (e *verifyDecodeError) Error() string { return e.err.Error() }
func (e *verifyDecodeError) Unwrap() error { return e.err }

// verifyInstalledPluginsJSON runs the SDK's verify command in JSON mode and
// decodes its report, ignoring ErrVerifyFailed (which indicates failed plugin
// checks rather than an execution failure).
func verifyInstalledPluginsJSON(plugins ...string) ([]command.VerifyResult, error) {
	var out bytes.Buffer
	opts := command.VerifyOptions{JSON: true, Plugins: plugins}
	if err := command.VerifyInstalledPlugins(&out, opts); err != nil && !errors.Is(err, command.ErrVerifyFailed) {
		return nil, err
	}
	var results []command.VerifyResult
	if err := json.Unmarshal(out.Bytes(), &results); err != nil {
		return nil, &verifyDecodeError{err: err}
	}
	return results, nil
}

// missingPluginInstallHint returns the install suggestion suffix for a plugin
// that is genuinely absent from plugins.json. Non-grc.store names (such as
// local/...) cannot be installed with `pvtr install <name>`, and `--local` is
// omitted when requireSigned is true because `pvtr install --local` refuses it.
// The suggested command installs into binariesPath, the directory checked.
func missingPluginInstallHint(plugin, version, binariesPath string, requireSigned bool) string {
	option := binariesPathOption(binariesPath)
	ref := pluginCoordinateRef(plugin, version)
	if harness.ValidateCoordinate(ref) == nil {
		return "; install it with: " + pluginInstallCommand(ref, "", false, harness.HubURL()) + option
	}
	if !requireSigned {
		if binName, isLocal := localBinaryName(plugin); isLocal {
			return fmt.Sprintf("; install it with: pvtr install --local <path-to-binary>%s (the file must be named %q)", option, binName)
		}
	}
	return ""
}

// refusedPluginHint returns the guidance for a plugin that
// require-signed-plugins refused while autoinstall is on. autoinstall only
// installs plugins missing from plugins.json, so it never replaces a refused
// entry: the plugin must be reinstalled, or the policy turned off. The reinstall
// command comes from the manifest entry, like missingBinaryHint, so it includes
// --binaries-path and --hub-url and handles an entry with no coordinate.
func refusedPluginHint(binariesPath, plugin, version string) string {
	option := binariesPathOption(binariesPath)
	hub := hubURLFlag(harness.HubURL())
	reinstall := "reinstall it from its grc.store coordinate"
	entry, ok, err := lookupManifestPlugin(binariesPath, plugin, version, "")
	if err == nil && ok {
		reinstall = manifestReinstallHint(entry, option, hub, true)
	}
	return "; autoinstall will not replace an installed plugin; " + reinstall + ", or turn off require-signed-plugins"
}

// binariesPathOption returns the --binaries-path option a suggested pvtr
// install needs to install into binariesPath, the directory pvtr looked in.
// A plain pvtr install takes its directory from the config it finds on its
// own (./config.yml, then ~/.privateer/config.yml), not from a --config this
// command was given, so the option is left out only when binariesPath is the
// default and neither --config nor binaries-path chose it. It goes after the
// rest of the command, which keeps the "pvtr install <ref>" wording the hints
// have always used.
func binariesPathOption(binariesPath string) string {
	if binariesPath == "" {
		return ""
	}
	if filepath.Clean(binariesPath) == filepath.Clean(defaultBinariesPath()) &&
		viper.GetString("config") == "" && !viper.IsSet("binaries-path") {
		return ""
	}
	return " --binaries-path " + shellQuote(binariesPath)
}

// pluginInstallCommand builds the command shown by init and validate. Init
// shell-quotes the reference and passes binariesPath; validate retains its
// existing unquoted text and appends binariesPathOption after the command
// instead, so its hints keep reading "pvtr install <ref>".
func pluginInstallCommand(ref, binariesPath string, quoteRef bool, hubURL string) string {
	if quoteRef {
		ref = shellQuote(ref)
	}
	command := "pvtr install"
	if binariesPath != "" {
		command += " --binaries-path " + shellQuote(binariesPath)
	}
	return command + hubURLFlag(hubURL) + " " + ref
}

// hubURLFlag returns the --hub-url flag the hints suggest for hubURL, or "" when
// hubURL is empty or the default. The value is printed only when the URL is
// just a scheme and host (with at most a root path), which is all doctor's
// displayHubURL shows. Any user info, path, query or fragment makes the hint
// name the flag and leave the value to the reader's own setting.
func hubURLFlag(hubURL string) string {
	if hubURL == "" || hubURL == harness.DefaultHubURL {
		return ""
	}
	if printableText(hubURL) != hubURL {
		return " --hub-url <your hub URL>"
	}
	if u, err := url.Parse(hubURL); err == nil &&
		(u.Scheme == "http" || u.Scheme == "https") &&
		u.Hostname() != "" &&
		u.User == nil &&
		(u.EscapedPath() == "" || u.EscapedPath() == "/") &&
		u.RawQuery == "" &&
		!u.ForceQuery &&
		u.Fragment == "" {
		return " --hub-url " + shellQuote(hubURL)
	}
	return " --hub-url <your hub URL>"
}

// localBinaryName reports whether plugin matches the exact manifest name shape
// written by `pvtr install --local` ("local/" + validNameSegmentRegex) and
// returns the binary filename after "/".
func localBinaryName(plugin string) (string, bool) {
	namespace, name, ok := strings.Cut(plugin, "/")
	if !ok || namespace != "local" || !installCoordinateSegment.MatchString(name) {
		return "", false
	}
	return name, true
}

// missingBinaryHint returns the reinstall instruction for a plugin listed in
// plugins.json whose binary is missing on disk. It mirrors the SDK's
// Coordinate classification (grc.store vs non-grc.store in command.reinstallHint),
// while tailoring pvtr's guidance (and omitting `--local` options when
// requireSigned is true):
//   - Empty Coordinate + local/ name (when requireSigned is false): recover or
//     rebuild the binary and reinstall with `--local` (noting the filename).
//   - Empty Coordinate (legacy manifest, or local/ when requireSigned is true):
//     reinstall a replacement (from grc.store only when requireSigned is true)
//     and update `plugin:` in config to the newly installed name.
//   - Non-empty Coordinate: reinstall with `pvtr install <coord>[@<version>]`,
//     also telling the user to update `plugin:` when Name differs from Coordinate.
func missingBinaryHint(binariesPath, plugin, version, binaryPath string, requireSigned bool) string {
	option := binariesPathOption(binariesPath)
	hub := hubURLFlag(harness.HubURL())
	entry, ok, err := lookupManifestPlugin(binariesPath, plugin, version, binaryPath)
	if err != nil || !ok {
		if requireSigned {
			return "reinstall it from its grc.store coordinate"
		}
		return "reinstall it from its original local binary or grc.store coordinate"
	}
	return manifestReinstallHint(entry, option, hub, requireSigned)
}

// manifestReinstallHint builds the reinstall instruction for a manifest entry,
// mirroring the SDK's Coordinate classification (grc.store vs non-grc.store in
// command.reinstallHint) and omitting --local options when requireSigned is
// true.
func manifestReinstallHint(entry manifestPlugin, option, hub string, requireSigned bool) string {
	if entry.Coordinate == "" {
		if !requireSigned {
			if binName, isLocal := localBinaryName(entry.Name); isLocal {
				return fmt.Sprintf("recover or rebuild the binary and reinstall it with: pvtr install --local <path-to-binary>%s%s (the file must be named %q)", option, hub, binName)
			}
			return fmt.Sprintf("reinstall a replacement from grc.store (pvtr install <namespace>/<plugin_id>%s%s) or as a local binary (pvtr install --local <path-to-binary>%s%s), and update plugin: in your config to match the newly installed name", option, hub, option, hub)
		}
		return fmt.Sprintf("reinstall a replacement from grc.store (pvtr install <namespace>/<plugin_id>%s%s), and update plugin: in your config to match the newly installed name", option, hub)
	}
	ref := entry.Coordinate
	if entry.Version != "" {
		ref += "@" + entry.Version
	}
	// The reference comes from plugins.json; quote it so the command can be
	// pasted as is.
	ref = shellQuote(ref)
	if entry.Name != entry.Coordinate {
		return fmt.Sprintf("reinstall it with: pvtr install %s%s%s, and update plugin: in your config to %s", ref, option, hub, entry.Coordinate)
	}
	return "reinstall it with: pvtr install " + ref + option + hub
}

// lookupManifestPlugin mirrors command.PluginPkg.getBinary's manifest lookup
// (manifest.FindVersion when version is set, or matching the resolved
// binaryPath selected by manifest.Latest when version is empty). With no
// version and no binaryPath it selects the entry manifest.Latest picks, which
// lets a caller that only knows the refused plugin's name find its entry.
func lookupManifestPlugin(binariesPath, plugin, version, binaryPath string) (manifestPlugin, bool, error) {
	entries, err := loadManifestPlugins(binariesPath)
	if err != nil {
		return manifestPlugin{}, false, err
	}
	wantPath := filepath.Clean(binaryPath)
	var match manifestPlugin
	found := false
	for _, entry := range entries {
		if entry.Name != plugin {
			continue
		}
		if version != "" {
			if entry.Version == version {
				return entry, true, nil
			}
			continue
		}
		if binaryPath == "" {
			if !found || compareManifestVersions(entry.Version, match.Version) > 0 {
				match = entry
				found = true
			}
			continue
		}
		if filepath.Clean(filepath.Join(binariesPath, entry.BinaryPath)) == wantPath {
			if !found || (match.Coordinate == "" && entry.Coordinate != "") {
				match = entry
				found = true
			}
		}
	}
	return match, found, nil
}

// compareManifestVersions mirrors privateer-sdk's manifest sortVersions (not
// exported), so lookupManifestPlugin selects the same entry as manifest.Latest.
func compareManifestVersions(a, b string) int {
	av, bv := semverize(a), semverize(b)
	aValid, bValid := semver.IsValid(av), semver.IsValid(bv)
	var c int
	switch {
	case aValid && bValid:
		c = semver.Compare(av, bv)
	case aValid:
		c = 1
	case bValid:
		c = -1
	default:
		c = strings.Compare(a, b)
	}
	if c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// semverize prefixes a bare version with "v", matching the SDK package, which
// requires the leading "v".
func semverize(v string) string {
	if strings.HasPrefix(v, "v") {
		return v
	}
	return "v" + v
}

func pluginCoordinateRef(plugin, version string) string {
	if version != "" {
		return plugin + "@" + version
	}
	return plugin
}

// autoinstallBlocker returns why pvtr run's autoinstall preflight would stop
// on plugin (and its optional version pin) before it contacts grc.store, or
// nil when it would try the install: the manifest must load, and the
// coordinate ref must be one the installer accepts (harness.ValidateCoordinate).
func autoinstallBlocker(plugin, version string) error {
	if _, err := loadManifestPlugins(config.GetBinariesPath()); err != nil {
		return fmt.Errorf("cannot read %s in %s: %w", pluginManifestFile, config.GetBinariesPath(), err)
	}
	return harness.ValidateCoordinate(pluginCoordinateRef(plugin, version))
}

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

// checkPolicy follows the SDK's per-field target fallback. A top-level
// placeholder matters only when a checked target uses that field.
func checkPolicy(report *validationReport, scope, key, name string, reported map[string]bool) {
	for _, field := range []string{"catalogs", "applicability"} {
		if values := viper.GetStringSlice(key + "." + name + ".policy." + field); len(values) > 0 {
			checkPolicyCommas(report, scope+".policy."+field, values)
			checkPolicyBlank(report, scope+".policy."+field, values)
			continue
		}
		globalKey := "policy." + field
		globalValues := viper.GetStringSlice(globalKey)
		if len(globalValues) == 0 {
			report.add(severityError, scope+".policy."+field, "empty; set it on the target or at the top level")
			continue
		}
		if !reported[field] {
			for i, value := range globalValues {
				checkPlaceholders(report, fmt.Sprintf("%s[%d]", globalKey, i), value)
			}
			checkPolicyCommas(report, globalKey, globalValues)
			checkPolicyBlank(report, globalKey, globalValues)
			reported[field] = true
		}
	}
}

// checkPolicyCommas reports policy values that hold a comma. A policy field
// written as one string, such as "a, b", is split on spaces only, so pvtr run asks the plugin for "a," and the plugin
// stops the run because nothing matches. No catalog id or applicability
// level has a comma in it.
func checkPolicyCommas(report *validationReport, scope string, values []string) {
	var quoted, split []string
	hasComma := false
	for _, value := range values {
		quoted = append(quoted, strconv.Quote(value))
		if strings.Contains(value, ",") {
			hasComma = true
		}
		for _, part := range strings.Split(value, ",") {
			if part = strings.TrimSpace(part); part != "" {
				split = append(split, part)
			}
		}
	}
	if !hasComma {
		return
	}
	report.add(severityError, scope, "pvtr run reads this as %s, since it splits a value on spaces and not commas, so the plugin finds nothing to match; write it as a list: [%s]", strings.Join(quoted, ", "), strings.Join(split, ", "))
}

// checkPolicyBlank reports blank or whitespace-only entries in a policy list.
// When every entry is blank, pvtr run finds no matching catalog or requirement
// and exits 4. When valid entries are also present, pvtr run warns on the
// unmatched blank entry and continues, so validate reports a warning.
func checkPolicyBlank(report *validationReport, scope string, values []string) {
	blanks := 0
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			blanks++
		}
	}
	if blanks == 0 {
		return
	}
	if blanks == len(values) {
		report.add(severityError, scope, "all entries are blank, so pvtr run finds nothing to match; set at least one non-blank value")
		return
	}
	if blanks == 1 {
		report.add(severityWarning, scope, "contains a blank entry that matches nothing in pvtr run; remove it")
		return
	}
	report.add(severityWarning, scope, "contains %d blank entries that match nothing in pvtr run; remove them", blanks)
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
func writeValidationReport(w io.Writer, report validationReport) error {
	write := func(format string, args ...any) error {
		_, err := fmt.Fprintf(w, format, args...)
		return err
	}
	if report.ConfigFile != "" {
		if err := write("Config: %s\n", printableText(report.ConfigFile)); err != nil {
			return err
		}
	}
	if report.Target != "" {
		if err := write("Target: %s\n", printableText(report.Target)); err != nil {
			return err
		}
	}
	for _, f := range report.Findings {
		var err error
		if f.Scope == "" {
			err = write("%s: %s\n", printableText(f.Severity), printableText(f.Message))
		} else {
			err = write("%s: %s: %s\n", printableText(f.Severity), printableText(f.Scope), printableText(f.Message))
		}
		if err != nil {
			return err
		}
	}
	for _, name := range report.Targets {
		if !targetHasFindings(report, name) {
			if err := write("ok: %s\n", printableText(name)); err != nil {
				return err
			}
		}
	}

	errs, warns := report.count(severityError), report.count(severityWarning)
	if errs == 0 && warns == 0 {
		return write("Config is valid (%s checked).\n", plural(len(report.Targets), "target"))
	}
	return write("%s, %s.\n", plural(errs, "error"), plural(warns, "warning"))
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
