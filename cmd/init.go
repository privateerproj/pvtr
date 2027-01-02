package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/privateerproj/privateer-sdk/command/harness"
	"github.com/privateerproj/privateer-sdk/config"
	"github.com/privateerproj/privateer-sdk/utils"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	yaml "go.yaml.in/yaml/v3"
)

const (
	// defaultInitPath is where `pvtr init` writes when no path is given; it is
	// also the first place `pvtr run` looks for a config.
	defaultInitPath = "config.yml"
	// initStdoutPath makes `pvtr init` print the config instead of writing it.
	initStdoutPath = "-"
	// initExamplePlugin is the plugin the README walks through; init uses it
	// when no plugin is installed or requested.
	initExamplePlugin = "openssf/github-repo"

	placeholderCatalog       = "<catalog-id>"
	placeholderApplicability = "<applicability>"
)

// initTarget is one entry under `targets` in the generated config. Version is
// written as the target's separate `version` key, which is where the SDK reads
// a pin from; an "@<version>" left in the plugin field would never resolve.
type initTarget struct {
	Name    string
	Plugin  string
	Version string
}

func (c *CLI) addInitCmd() {
	initCmd := &cobra.Command{
		Use:   "init [path]",
		Args:  cobra.MaximumNArgs(1),
		Short: "Write a starter config file.",
		Long: `Write a starter config file for pvtr run, with one target per plugin.

The config is written to ./config.yml by default. Use a .yml or .yaml filename
for a custom path, or pass "-" to print the YAML to stdout. Missing parent
directories are created. An existing file is never overwritten unless --force
is set.

Targets come from --plugin when it is given, otherwise from the plugins
installed in --binaries-path, otherwise from the example plugin
openssf/github-repo. Set the policy with --catalog and --applicability; any
left out are written as placeholders to fill in. Add the vars each plugin needs
by hand; see the plugin's README.`,
		Example: `  pvtr init
  pvtr init --plugin openssf/github-repo --catalog osps-baseline --applicability maturity-1
  pvtr init ci/config.yml --force
  pvtr init - > config.yml`,
		// The error already says what to do; the usage text would bury it.
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			path := defaultInitPath
			if len(args) == 1 {
				path = args[0]
			}
			ext := filepath.Ext(path)
			if path != initStdoutPath && ext != ".yml" && ext != ".yaml" {
				return fmt.Errorf("invalid output path %q: use a .yml or .yaml filename, or pass - to print YAML to stdout", path)
			}
			plugins, _ := cmd.Flags().GetStringSlice("plugin")
			catalogs, _ := cmd.Flags().GetStringSlice("catalog")
			applicability, _ := cmd.Flags().GetStringSlice("applicability")
			force, _ := cmd.Flags().GetBool("force")

			refs, fromExample, err := initPluginRefs(plugins, config.GetBinariesPath())
			if err != nil {
				return err
			}
			targets := initTargets(refs)

			data, err := renderInitConfig(targets, catalogs, applicability)
			if err != nil {
				return err
			}

			notes := cmd.OutOrStdout()
			if path == initStdoutPath {
				if _, err := cmd.OutOrStdout().Write(data); err != nil {
					return newInternalError("writing config: %w", err)
				}
				// Keep stdout pure YAML so it can be redirected to a file.
				notes = cmd.ErrOrStderr()
			} else {
				if err := writeInitConfig(path, data, force); err != nil {
					return err
				}
				// The config is already written; informational notes are best-effort.
				_, _ = fmt.Fprintf(notes, "Wrote %s with %s: %s\n", printableText(path), plural(len(targets), "target"), printableText(targetNames(targets)))
			}
			binariesPath := config.GetBinariesPath()
			flag := cmd.InheritedFlags().Lookup("binaries-path")
			if (flag == nil || !flag.Changed) && filepath.Clean(binariesPath) == filepath.Clean(defaultBinariesPath()) {
				binariesPath = ""
			}
			// Config values can carry terminal escapes; print them the way
			// validate, doctor and env do.
			printableBinariesPath := printableText(binariesPath)
			if fromExample {
				_, _ = fmt.Fprintf(notes, "No plugins are installed, so the config uses the example plugin %s; install it with: %s\n", initExamplePlugin, pluginInstallCommand(initExamplePlugin, printableBinariesPath, true, harness.HubURL()))
			}
			var missing []string
			if len(plugins) > 0 {
				var manifestErr error
				missing, manifestErr = missingRequestedPlugins(targets, config.GetBinariesPath())
				if manifestErr != nil {
					_, _ = fmt.Fprintf(notes, "Could not check installed plugins: %s; review the plugin manifest before running.\n", printableText(manifestErr.Error()))
				}
			}
			printInitNextSteps(notes, path, allBlankPolicyValues(catalogs) || allBlankPolicyValues(applicability), printableBinariesPath, missing)
			return nil
		},
	}

	initCmd.Flags().StringSliceP("plugin", "p", nil, "Plugin to add a target for, as <namespace>/<plugin_id>[@<version>] (repeatable; default: installed plugins)")
	initCmd.Flags().StringSlice("catalog", nil, "Control catalog for every target's policy.catalogs (repeatable)")
	initCmd.Flags().StringSlice("applicability", nil, "Applicability for every target's policy.applicability (repeatable)")
	initCmd.Flags().Bool("force", false, "Overwrite the config file if it already exists")

	c.rootCmd.AddCommand(initCmd)
}

// initPluginRefs picks the plugins to write targets for: the requested ones
// if any, else every installed plugin, else the example plugin. fromExample
// reports the last case. Installed plugins are referenced by their manifest
// name, which is what `pvtr run` matches a target's plugin against (for a
// grc.store install it is the coordinate). Their version is left unpinned, so
// the run uses the latest installed one.
//
// A requested plugin must be a coordinate the installer accepts, the same
// rule config validate applies to a plugin autoinstall would install, unless
// it names a plugin that is already installed, such as a local/ one. Such a
// plugin may only be pinned to a version it is installed at, since pvtr run
// cannot install another. The manifest is read only for a plugin that fails
// that rule.
func initPluginRefs(requested []string, binariesPath string) (refs []string, fromExample bool, err error) {
	if len(requested) > 0 {
		for _, r := range requested {
			r = strings.TrimSpace(r)
			plugin, version, pinned := strings.Cut(r, "@")
			if plugin == "" || (pinned && version == "") || strings.ContainsAny(r, " \t\r\n") {
				return nil, false, fmt.Errorf("invalid --plugin value %q: want <namespace>/<plugin_id>[@<version>]", r)
			}
			if err := harness.ValidateCoordinate(r); err != nil {
				// The installer refuses this name, so it is usable only as
				// already installed, and only at an installed version.
				versions := installedVersions(binariesPath, plugin)
				if len(versions) == 0 {
					return nil, false, fmt.Errorf("invalid --plugin value %q: %w", r, err)
				}
				if pinned {
					lookup := runVersion(version)
					if !slices.Contains(versions, lookup) {
						if slices.Contains(versions, version) {
							return nil, false, fmt.Errorf("invalid --plugin value %q: %s is installed at version %s, which pvtr run cannot look up by pin (it looks up %s); drop @%s", r, plugin, version, lookup, version)
						}
						return nil, false, fmt.Errorf("invalid --plugin value %q: %s is installed at version %s, not %s; drop @%s", r, plugin, strings.Join(versions, ", "), version, version)
					}
				}
			}
			refs = append(refs, r)
		}
		return dedupeRefs(refs), false, nil
	}

	installed, err := loadManifestPlugins(binariesPath)
	if err != nil {
		return nil, false, fmt.Errorf("reading installed plugins (pass --plugin to skip this): %w", err)
	}
	for _, p := range installed {
		if p.Name != "" {
			refs = append(refs, p.Name)
		}
	}
	if len(refs) == 0 {
		return []string{initExamplePlugin}, true, nil
	}
	refs = dedupe(refs)
	sort.Strings(refs)
	return refs, false, nil
}

// installedVersions returns the sorted, deduplicated versions the manifest in
// binariesPath records for a plugin named name. An unreadable manifest counts
// as not installed.
func installedVersions(binariesPath, name string) []string {
	installed, err := loadManifestPlugins(binariesPath)
	if err != nil {
		return nil
	}
	var versions []string
	for _, p := range installed {
		if p.Name == name {
			versions = append(versions, p.Version)
		}
	}
	sort.Strings(versions)
	return dedupe(versions)
}

// missingRequestedPlugins finds requested plugins absent from the manifest.
// An unreadable manifest leaves installation state unknown; it does not
// prevent init from writing a config for explicit --plugin values.
func missingRequestedPlugins(targets []initTarget, binariesPath string) ([]string, error) {
	installed, err := loadManifestPlugins(binariesPath)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, target := range targets {
		found := false
		for _, p := range installed {
			if p.Name == target.Plugin && (target.Version == "" || p.Version == runVersion(target.Version)) {
				found = true
				break
			}
		}
		if !found {
			ref := target.Plugin
			if target.Version != "" {
				ref += "@" + target.Version
			}
			missing = append(missing, ref)
		}
	}
	return missing, nil
}

// runVersion is the version pvtr run looks a pin up by: one leading "v"
// before a digit is dropped, as config.GetServiceVersion does in the SDK
// ("v1.4.0" -> "1.4.0"; "local" and "vnext" stay as they are).
func runVersion(version string) string {
	if len(version) >= 2 && version[0] == 'v' && version[1] >= '0' && version[1] <= '9' {
		return version[1:]
	}
	return version
}

// dedupeRefs drops plugin refs that name a plugin and version already given,
// keeping the first. Versions are compared the way pvtr run reads them, so
// "x@v1.0.0" and "x@1.0.0" are one ref: two targets for them would run the
// same plugin version twice. An unpinned ref stays apart from a pinned one.
func dedupeRefs(refs []string) []string {
	seen := make(map[string]bool, len(refs))
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		key := ref
		if plugin, version, pinned := strings.Cut(ref, "@"); pinned {
			key = plugin + "@" + runVersion(version)
		}
		if !seen[key] {
			seen[key] = true
			out = append(out, ref)
		}
	}
	return out
}

// dedupe drops repeated values, keeping the first occurrence of each.
func dedupe(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// targetNameUnsafe matches runs of characters kept out of target names. A
// target name becomes a directory and file name under the write directory,
// so it is limited to a safe, portable set.
var targetNameUnsafe = regexp.MustCompile(`[^a-z0-9_-]+`)

// initTargets makes one target per plugin ref. A ref's "@<version>" suffix
// becomes the target's version pin. Targets are named after the plugin id
// ("openssf/github-repo@v1" -> "github-repo"), adding "-2", "-3", ... when two
// refs would get the same name.
func initTargets(refs []string) []initTarget {
	used := make(map[string]bool, len(refs))
	targets := make([]initTarget, 0, len(refs))
	for _, ref := range refs {
		plugin, version, _ := strings.Cut(ref, "@")
		base := targetNameFor(plugin)
		name := base
		for i := 2; used[name]; i++ {
			name = base + "-" + strconv.Itoa(i)
		}
		used[name] = true
		targets = append(targets, initTarget{Name: name, Plugin: plugin, Version: version})
	}
	return targets
}

// targetNameFor derives a target name from a plugin coordinate.
func targetNameFor(plugin string) string {
	name := plugin
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = targetNameUnsafe.ReplaceAllString(strings.ToLower(name), "-")
	name = strings.Trim(name, "-")
	if name == "" {
		return "target"
	}
	return name
}

// renderInitConfig builds the config YAML. Values go through the YAML encoder,
// so any flag value is quoted as needed and cannot change the document's
// structure. Empty catalogs or applicability are written as placeholders.
func renderInitConfig(targets []initTarget, catalogs, applicability []string) ([]byte, error) {
	if len(targets) == 0 {
		return nil, errors.New("no targets to write")
	}

	targetsNode := mappingNode()
	for _, t := range targets {
		policy := mappingNode()
		addPair(policy, scalarNode("catalogs"),
			listOrPlaceholder(catalogs, placeholderCatalog, "the control catalog(s) to assess against"))
		addPair(policy, scalarNode("applicability"),
			listOrPlaceholder(applicability, placeholderApplicability, "which of the catalog's requirements apply"))

		varsKey := scalarNode("vars")
		varsKey.HeadComment = "Vars are defined by each plugin; see its README.\nDon't commit a config that holds a token."

		target := mappingNode()
		addPair(target, scalarNode("plugin"), scalarNode(t.Plugin))
		if t.Version != "" {
			addPair(target, scalarNode("version"), scalarNode(t.Version))
		}
		addPair(target, scalarNode("policy"), policy)
		addPair(target, varsKey, mappingNode())

		addPair(targetsNode, scalarNode(t.Name), target)
	}

	root := mappingNode()
	targetsKey := scalarNode("targets")
	targetsKey.HeadComment = "Each entry names one thing to evaluate and the plugin that evaluates it.\n" +
		"Results are written under the entry's name."
	addPair(root, targetsKey, targetsNode)

	doc := &yaml.Node{
		Kind:        yaml.DocumentNode,
		HeadComment: "pvtr config written by `pvtr init`.\nRun it with: pvtr run",
		Content:     []*yaml.Node{root},
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("encoding config: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("encoding config: %w", err)
	}
	return buf.Bytes(), nil
}

func mappingNode() *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
}

// scalarNode is a string scalar; the explicit tag makes the encoder quote
// values such as "true" or "1.0" that would otherwise read back as another type.
func scalarNode(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

func addPair(mapping, key, value *yaml.Node) {
	mapping.Content = append(mapping.Content, key, value)
}

// allBlankPolicyValues reports a policy flag that has no usable value, including
// one or more whitespace-only entries.
func allBlankPolicyValues(values []string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return false
		}
	}
	return true
}

// listOrPlaceholder is a flow sequence of values, or of the placeholder with a
// TODO comment when every value is blank.
func listOrPlaceholder(values []string, placeholder, hint string) *yaml.Node {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	if allBlankPolicyValues(values) {
		seq.Content = append(seq.Content, scalarNode(placeholder))
		seq.LineComment = "TODO: " + hint
		return seq
	}
	for _, v := range values {
		seq.Content = append(seq.Content, scalarNode(v))
	}
	return seq
}

// writeInitConfig writes data to path with owner-only permissions, since the
// config is where plugin tokens go. Without force it refuses to replace an
// existing file; the check and the create are one atomic open, so it cannot
// race another writer. With force it writes a temp file and renames it over
// path, so the result is always a new 0600 file: an old file's wider mode is
// not kept, a symlink at path is replaced rather than followed, and a failed
// write leaves the old config as it was. Missing parent directories are
// created first.
// sanitizedError preserves err's unwrap chain while stripping control
// characters from the text returned by Error(), so callers can still inspect
// errors.Is/errors.As without emitting raw terminal escapes or flattening
// multi-line errors in PrintErrln.
type sanitizedError struct {
	msg string
	err error
}

func (e *sanitizedError) Error() string { return e.msg }
func (e *sanitizedError) Unwrap() error { return e.err }

func wrapSanitized(prefix string, err error) error {
	return &sanitizedError{
		msg: prefix + ": " + printableText(err.Error()),
		err: err,
	}
}

func writeInitConfig(path string, data []byte, force bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return wrapSanitized("creating config directory", err)
	}
	if force {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return fmt.Errorf("creating config: %s is a directory", printableText(path))
		}
		if err := utils.WriteFileAtomic(path, data, 0o600); err != nil {
			return wrapSanitized("writing config", err)
		}
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return &sanitizedError{
			msg: fmt.Sprintf("%s already exists; pass --force to overwrite it", printableText(path)),
			err: err,
		}
	}
	if err != nil {
		return wrapSanitized("creating config", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return wrapSanitized("writing config", err)
	}
	if err := f.Close(); err != nil {
		return wrapSanitized("writing config", err)
	}
	return nil
}

// printInitNextSteps tells the user what to fill in before running, and how
// to check and run the config.
func printInitNextSteps(w io.Writer, path string, placeholders bool, binariesPath string, missing []string) {
	binariesFlag := ""
	if binariesPath != "" {
		binariesFlag = " --binaries-path " + shellQuote(binariesPath)
	}

	configFlag := " -c <saved-config-path>"
	if path != initStdoutPath {
		// Strip control characters so the hint cannot emit terminal escapes,
		// even though the printed -c argument will not match a path containing them.
		configFlag = " -c " + shellQuote(printableText(path))
		if shadow := shadowingConfig(); filepath.Clean(path) == defaultInitPath && shadow != "" {
			_, _ = fmt.Fprintf(w, "Note: pvtr run reads %s before %s, so pass -c to use the new config.\n", printableText(shadow), defaultInitPath)
		}
	}
	_, _ = fmt.Fprintln(w, "Next steps:")
	for _, ref := range missing {
		_, _ = fmt.Fprintf(w, "  - Install the requested plugin: %s\n", pluginInstallCommand(printableText(ref), binariesPath, true, harness.HubURL()))
	}
	if placeholders {
		_, _ = fmt.Fprintln(w, "  - Replace the policy placeholders (or pass --catalog and --applicability).")
	}
	if path == initStdoutPath {
		_, _ = fmt.Fprintln(w, "  - Replace <saved-config-path> with the file where you saved the generated config.")
	}
	_, _ = fmt.Fprintln(w, "  - Add the vars each plugin needs; see its README.")
	commandArgs := binariesFlag + configFlag
	_, _ = fmt.Fprintf(w, "  - Check it: pvtr config validate%s\n", commandArgs)
	_, _ = fmt.Fprintf(w, "  - Run: pvtr run%s\n", commandArgs)
}

// shadowingConfig returns the config file in the current directory that pvtr
// run would read instead of ./config.yml, or "". Without --config, viper
// looks for config.<ext> in its SupportedExts order, which puts json, toml
// and yaml ahead of yml.
func shadowingConfig() string {
	for _, ext := range viper.SupportedExts {
		if ext == "yml" {
			return ""
		}
		name := "config." + ext
		if info, err := os.Stat(name); err == nil && !info.IsDir() {
			return name
		}
	}
	return ""
}

// shellSafe matches a path that needs no quoting in a POSIX shell.
var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

// shellQuote quotes s for a POSIX shell when it holds anything outside
// shellSafe, so a printed command can be pasted as is.
func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func targetNames(targets []initTarget) string {
	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = t.Name
	}
	return strings.Join(names, ", ")
}
