package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command/harness"
	"github.com/privateerproj/privateer-sdk/config"
)

// Where a shown value comes from, besides a config key or an environment
// variable, which are named in full.
const (
	sourceDefault  = "default"
	sourceManifest = "plugins.json"
)

// redactedValue replaces the value of a sensitive var in the output.
const redactedValue = "(redacted)"

// Rules mirrored from privateer-sdk for config show. config.NewConfig builds
// each target's settings inside the plugin process and does not export the
// steps, so show repeats them here to say where each value comes from.
// show_sdk_test.go (TestSDKMirror_Show*) runs config.NewConfig on the same
// inputs and checks every value matches:
//
//   - resolveTarget: the merge in config.NewConfig (target over top level for
//     loglevel, invasive and policy; target vars over top-level vars; the
//     inherited top-level ai_* keys)
//   - envVarOverrides, coerceEnvValue: config.overlayEnvVars and
//     config.coerceEnvValue
//   - sensitiveVarPatterns: the patterns config.sanitizeVars redacts. show
//     compares names in lower case with '-' and '.' read as '_'.
var (
	inheritedTopLevelVars = []string{"ai_provider", "ai_model", "ai_api_key", "ai_base_url", "ai_timeout", "ai_max_tokens"}
	sensitiveVarPatterns  = []string{"token", "auth", "password", "secret", "apikey", "api_key"}
)

// setting is one effective value and where it comes from: a config key such
// as "targets.my-repo.loglevel", an environment variable such as
// "env PVTR_OUTPUT", a flag such as "flag --output", "plugins.json" or
// "default".
type setting struct {
	Value  any    `json:"value"`
	Source string `json:"source"`
}

// shownVar is one var a target's plugin receives.
type shownVar struct {
	Name     string `json:"name"`
	Value    any    `json:"value"`
	Source   string `json:"source"`
	Redacted bool   `json:"redacted,omitempty"`
}

// shownTarget is everything config show reports for one target.
type shownTarget struct {
	Name          string     `json:"name"`
	Key           string     `json:"key"`
	Plugin        setting    `json:"plugin"`
	Version       setting    `json:"version"`
	Binary        setting    `json:"binary"`
	Output        setting    `json:"output"`
	LogLevel      setting    `json:"loglevel"`
	Write         setting    `json:"write"`
	WriteDir      setting    `json:"write-directory"`
	Invasive      setting    `json:"invasive"`
	Catalogs      setting    `json:"catalogs"`
	Applicability setting    `json:"applicability"`
	Vars          []shownVar `json:"vars"`
}

// shownConfig is the whole report.
type shownConfig struct {
	ConfigFile string        `json:"config"`
	Targets    []shownTarget `json:"targets"`
}

func (c *CLI) newConfigShowCmd() *cobra.Command {
	showCmd := &cobra.Command{
		Use:   "show",
		Args:  cobra.NoArgs,
		Short: "Show the settings each target's plugin will run with, and where each comes from.",
		Long: `Show, for each target, the settings pvtr run hands its plugin once the config
file, PVTR_* environment variables, flags and defaults are combined: the
plugin and the binary it resolves to, output, loglevel, write, write-directory,
invasive, the policy catalogs and applicability, and every var.

Each value is followed by where it comes from: the config key that set it
(a target's own value wins over the top-level one), the environment variable
(env PVTR_...), the flag, plugins.json, or the default. Vars whose names look
sensitive (token, auth, password, secret, api key) are shown as (redacted).

Nothing is run or installed. Without --target, the target comes from
PVTR_TARGET or the config's target key, as for pvtr run; when none is set,
every target is shown. Use --format json for a machine-readable copy.`,
		Example: `  pvtr config show
  pvtr config show --target my-repo
  PVTR_VARS_ORG=acme pvtr config show --format json`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, _ := cmd.Flags().GetString("format")
			if format != "text" && format != "json" {
				return fmt.Errorf("unknown --format %q; use text or json", format)
			}
			target, _ := cmd.Flags().GetString("target")
			shown, err := showConfig(validationTarget(target), cmd.Flags())
			if err != nil {
				return err
			}
			if format == "json" {
				return writeShownJSON(cmd.OutOrStdout(), shown)
			}
			return writeShownText(cmd.OutOrStdout(), shown)
		},
	}
	showCmd.Flags().String("target", "", "Only show this target")
	showCmd.Flags().String("format", "text", "Output format: text or json")
	return showCmd
}

// showConfig resolves every target in the loaded config, or only target when
// it is set. flags are the command's flags, used to tell a value given on the
// command line from one in the config file.
func showConfig(target string, flags *pflag.FlagSet) (shownConfig, error) {
	shown := shownConfig{ConfigFile: viper.ConfigFileUsed()}

	// checkConfigFile explains a missing or broken config file the same way
	// config validate does.
	report := validationReport{ConfigFile: shown.ConfigFile}
	if !checkConfigFile(&report) {
		return shown, errors.New(report.Findings[0].Message)
	}
	file := viper.New()
	file.SetConfigFile(shown.ConfigFile)
	if err := file.ReadInConfig(); err != nil {
		return shown, fmt.Errorf("cannot parse config file %s: %w", shown.ConfigFile, err)
	}

	key := targetsKeyFor(len(viper.GetStringMap("targets")) > 0)
	names := make([]string, 0)
	for name := range config.GetServices() {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return shown, errors.New("no targets are defined; add at least one under 'targets'")
	}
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
			return shown, fmt.Errorf("target %q is not in the config; it has: %s", target, strings.Join(names, ", "))
		}
		names = []string{match}
	}

	src := sources{file: file, flags: flags}
	for _, name := range names {
		shown.Targets = append(shown.Targets, resolveTarget(src, key, name))
	}
	return shown, nil
}

// sources answers where a top-level value comes from. Viper takes a value
// from, in order: a flag given on the command line, a PVTR_ environment
// variable, the config file, then the flag's default.
type sources struct {
	file  *viper.Viper
	flags *pflag.FlagSet
}

// of returns where the value viper holds for key comes from. A nested key
// such as targets.my-repo.loglevel can only be set in the config file.
func (s sources) of(key string) string {
	if s.flags != nil && !strings.Contains(key, ".") {
		if f := s.flags.Lookup(key); f != nil && f.Changed {
			return "flag --" + key
		}
	}
	if !strings.Contains(key, ".") {
		env := "PVTR_" + strings.ToUpper(strings.ReplaceAll(key, "-", "_"))
		if _, ok := os.LookupEnv(env); ok {
			return "env " + env
		}
	}
	if s.file.IsSet(key) {
		return key
	}
	return sourceDefault
}

// resolveTarget works out the settings a target's plugin runs with, the way
// config.NewConfig does inside the plugin process.
func resolveTarget(src sources, key, name string) shownTarget {
	scope := key + "." + name
	t := shownTarget{Name: name, Key: scope}

	plugin := config.GetServicePlugin(name)
	version := config.GetServiceVersion(name)
	t.Plugin = setting{Value: plugin, Source: scope + ".plugin"}
	if plugin == "" {
		t.Plugin.Source = sourceDefault
	}
	t.Version = setting{Value: "latest", Source: sourceDefault}
	if version != "" {
		t.Version = setting{Value: version, Source: scope + ".version"}
	}
	t.Binary = resolveBinary(plugin, version, name)

	output := strings.ToLower(strings.TrimSpace(viper.GetString("output")))
	outputSource := src.of("output")
	if output == "" {
		output, outputSource = "yaml", sourceDefault
	}
	t.Output = setting{Value: output, Source: outputSource}

	switch {
	case viper.GetString(scope+".loglevel") != "":
		t.LogLevel = setting{Value: viper.GetString(scope + ".loglevel"), Source: scope + ".loglevel"}
	case viper.GetString("loglevel") != "":
		t.LogLevel = setting{Value: viper.GetString("loglevel"), Source: src.of("loglevel")}
	default:
		t.LogLevel = setting{Value: "Error", Source: sourceDefault}
	}

	t.Write = setting{Value: viper.GetBool("write"), Source: src.of("write")}
	if dir := viper.GetString("write-directory"); dir != "" {
		t.WriteDir = setting{Value: dir, Source: src.of("write-directory")}
	} else {
		t.WriteDir = setting{Value: "~/.privateer/logs/<time of the run>", Source: sourceDefault}
	}

	t.Invasive = resolveInvasive(src, scope)

	t.Catalogs = resolvePolicy(src, scope, "catalogs")
	t.Applicability = resolvePolicy(src, scope, "applicability")
	t.Vars = redactVars(effectiveVars(src, key, name))
	return t
}

// resolveInvasive follows config.resolveInvasive: PVTR_INVASIVE, then the
// target's value, then the top level. A PVTR_INVASIVE that is not a boolean
// turns invasive off.
func resolveInvasive(src sources, scope string) setting {
	if raw := strings.TrimSpace(os.Getenv("PVTR_INVASIVE")); raw != "" {
		on, err := strconv.ParseBool(raw)
		return setting{Value: err == nil && on, Source: "env PVTR_INVASIVE"}
	}
	if viper.IsSet(scope + ".invasive") {
		return setting{Value: viper.GetBool(scope + ".invasive"), Source: scope + ".invasive"}
	}
	return setting{Value: viper.GetBool("invasive"), Source: src.of("invasive")}
}

// resolveBinary finds the binary pvtr run would start for the plugin, using
// the same manifest lookup.
func resolveBinary(plugin, version, target string) setting {
	if plugin == "" {
		return setting{Value: "none: the target has no plugin", Source: sourceDefault}
	}
	pkg := harness.NewPluginPkg(plugin, version, target)
	if !pkg.Installed {
		ref := plugin
		if version != "" {
			ref += "@" + version
		}
		return setting{Value: "not installed; run: pvtr install " + ref, Source: sourceManifest}
	}
	info, err := os.Stat(pkg.Path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return setting{Value: pkg.Path + " (missing)", Source: sourceManifest}
	case err == nil && info.IsDir():
		return setting{Value: pkg.Path + " (a directory)", Source: sourceManifest}
	}
	return setting{Value: pkg.Path, Source: sourceManifest}
}

// resolvePolicy applies the SDK's policy rule: the target's own list, or the
// top-level one when the target's is empty.
func resolvePolicy(src sources, scope, field string) setting {
	if own := viper.GetStringSlice(scope + ".policy." + field); len(own) > 0 {
		return setting{Value: own, Source: scope + ".policy." + field}
	}
	if top := viper.GetStringSlice("policy." + field); len(top) > 0 {
		return setting{Value: top, Source: src.of("policy." + field)}
	}
	return setting{Value: []string{}, Source: "not set: pvtr run fails without it"}
}

// effectiveVars builds the vars the target's plugin receives, in the order
// config.NewConfig applies them: top-level vars, the target's own vars over
// them, the inherited top-level ai_* settings for names not set yet, then
// environment variables over all of them. A plugin's required vars are not
// known here, so a var that only an environment variable sets is named the
// way the SDK names one it did not expect: the rest of the variable name in
// lower case.
func effectiveVars(src sources, key, name string) []shownVar {
	vars := map[string]shownVar{}
	for k, v := range viper.GetStringMap("vars") {
		vars[k] = shownVar{Name: k, Value: v, Source: "vars." + k}
	}
	for k, v := range viper.GetStringMap(key + "." + name + ".vars") {
		vars[k] = shownVar{Name: k, Value: v, Source: key + "." + name + ".vars." + k}
	}
	for _, k := range inheritedTopLevelVars {
		if _, ok := vars[k]; ok || !viper.IsSet(k) {
			continue
		}
		vars[k] = shownVar{Name: k, Value: viper.Get(k), Source: src.of(k)}
	}

	existing := make([]string, 0, len(vars))
	for k := range vars {
		existing = append(existing, k)
	}
	for k, o := range envVarOverrides(key, name, existing) {
		vars[k] = shownVar{Name: k, Value: coerceEnvValue(vars[k].Value, o.value), Source: "env " + o.name}
	}

	out := make([]shownVar, 0, len(vars))
	for _, v := range vars {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// redactVars hides the values of sensitive vars.
func redactVars(vars []shownVar) []shownVar {
	for i, v := range vars {
		if sensitiveVar(v.Name) {
			vars[i].Value, vars[i].Redacted = redactedValue, true
		}
	}
	return vars
}

// envOverride is the environment variable that sets a var, and its value.
type envOverride struct {
	name  string
	value string
}

// envVarOverrides returns the vars that environment variables set for the
// target, keyed by var name, following config.overlayEnvVars:
//
//   - PVTR_TARGETS_<TARGET>_VARS_<KEY> wins over the legacy
//     PVTR_SERVICES_<TARGET>_VARS_<KEY> (read only when the config uses
//     services), which wins over PVTR_VARS_<KEY>.
//   - <TARGET> and <KEY> are upper case with '-' and '.' as '_'. A <KEY> that
//     matches no var adds one, named by the rest of the variable name in
//     lower case; that name can also be a var that exists, such as api-key
//     from PVTR_VARS_API-KEY.
//   - The first matching prefix decides a variable's tier, so a target
//     named like "vars_x" does not turn its variables into global ones.
func envVarOverrides(key, target string, existing []string) map[string]envOverride {
	targetNorm := envVarKey(target)
	targetsPrefix, servicesPrefix := "", ""
	if targetNorm != "" {
		targetsPrefix = "PVTR_TARGETS_" + targetNorm + "_VARS_"
		if key == "services" {
			servicesPrefix = "PVTR_SERVICES_" + targetNorm + "_VARS_"
		}
	}
	const globalPrefix = "PVTR_VARS_"

	normToKeys := map[string][]string{}
	addKey := func(norm, actual string) {
		for _, k := range normToKeys[norm] {
			if k == actual {
				return
			}
		}
		normToKeys[norm] = append(normToKeys[norm], actual)
	}
	for _, k := range existing {
		addKey(envVarKey(k), k)
	}

	// tiers[0] is the targets prefix, tiers[1] services, tiers[2] global.
	var tiers [3]map[string]envOverride
	for i := range tiers {
		tiers[i] = map[string]envOverride{}
	}
	for _, env := range os.Environ() {
		rawKey, val, ok := strings.Cut(env, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(rawKey)
		for i, prefix := range []string{targetsPrefix, servicesPrefix, globalPrefix} {
			if prefix == "" || !strings.HasPrefix(upper, prefix) {
				continue
			}
			suffix := upper[len(prefix):]
			tiers[i][suffix] = envOverride{name: rawKey, value: val}
			if _, known := normToKeys[suffix]; !known {
				addKey(suffix, strings.ToLower(rawKey[len(prefix):]))
			}
			break
		}
	}

	out := map[string]envOverride{}
	for norm, keys := range normToKeys {
		for _, tier := range tiers {
			o, ok := tier[norm]
			if !ok {
				continue
			}
			for _, k := range keys {
				out[k] = o
			}
			break
		}
	}
	return out
}

// coerceEnvValue converts an environment variable's text to the type of the
// value it replaces, as config.coerceEnvValue does, so int, bool and float
// vars keep their type. Text that does not convert stays text.
func coerceEnvValue(existing any, val string) any {
	switch existing.(type) {
	case int:
		if i, err := strconv.Atoi(val); err == nil {
			return i
		}
	case int64:
		if i, err := strconv.ParseInt(val, 10, 64); err == nil {
			return i
		}
	case bool:
		if b, err := strconv.ParseBool(val); err == nil {
			return b
		}
	case float64:
		if f, err := strconv.ParseFloat(val, 64); err == nil {
			return f
		}
	}
	return val
}

// sensitiveVar reports whether a var's value is hidden in the output.
func sensitiveVar(name string) bool {
	lower := strings.ToLower(name)
	normalized := strings.NewReplacer("-", "_", ".", "_").Replace(lower)
	for _, pattern := range sensitiveVarPatterns {
		if strings.Contains(lower, pattern) || strings.Contains(normalized, pattern) {
			return true
		}
	}
	return false
}

// writeShownText prints one block per target: each setting, its value and
// its source in aligned columns, then the vars.
func writeShownText(w io.Writer, shown shownConfig) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintf(tw, "Config: %s\n", shown.ConfigFile)
	for _, t := range shown.Targets {
		_, _ = fmt.Fprintf(tw, "\n%s (%s)\n", t.Name, t.Key)
		for _, row := range []struct {
			label string
			s     setting
		}{
			{"plugin", t.Plugin},
			{"version", t.Version},
			{"binary", t.Binary},
			{"output", t.Output},
			{"loglevel", t.LogLevel},
			{"write", t.Write},
			{"write-directory", t.WriteDir},
			{"invasive", t.Invasive},
			{"catalogs", t.Catalogs},
			{"applicability", t.Applicability},
		} {
			_, _ = fmt.Fprintf(tw, "  %s\t%s\t%s\n", row.label, formatValue(row.s.Value), row.s.Source)
		}
		if len(t.Vars) == 0 {
			_, _ = fmt.Fprintf(tw, "  vars\tnone\t\n")
			continue
		}
		_, _ = fmt.Fprintf(tw, "  vars\t\t\n")
		for _, v := range t.Vars {
			_, _ = fmt.Fprintf(tw, "    %s\t%s\t%s\n", v.Name, formatValue(v.Value), v.Source)
		}
	}
	return tw.Flush()
}

// formatValue prints a value on one line: lists comma separated, maps and
// other structures as JSON, an empty string as "".
func formatValue(v any) string {
	switch val := v.(type) {
	case string:
		if val == "" {
			return `""`
		}
		return val
	case []string:
		if len(val) == 0 {
			return "(empty)"
		}
		return strings.Join(val, ", ")
	case []any:
		parts := make([]string, len(val))
		for i, item := range val {
			parts[i] = formatValue(item)
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		data, err := json.Marshal(val)
		if err != nil {
			return fmt.Sprint(val)
		}
		return string(data)
	default:
		return fmt.Sprint(val)
	}
}

// writeShownJSON prints the report as indented JSON.
func writeShownJSON(w io.Writer, shown shownConfig) error {
	if shown.Targets == nil {
		shown.Targets = []shownTarget{}
	}
	for i := range shown.Targets {
		if shown.Targets[i].Vars == nil {
			shown.Targets[i].Vars = []shownVar{}
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(shown)
}
