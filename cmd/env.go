package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/config"
)

func (c *CLI) addEnvCmd() {
	envCmd := &cobra.Command{
		Use:   "env",
		Args:  cobra.NoArgs,
		Short: "Display runtime environment details.",
		Long: `Display the binary path, config location, plugins directory, installed plugins, version, and build information.

Use --json to print the same details as a JSON object for scripts and CI.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			info := c.collectEnvInfo()

			asJSON, err := cmd.Flags().GetBool("json")
			if err != nil {
				return fmt.Errorf("reading json flag: %w", err)
			}
			if asJSON {
				err = writeJSON(c.writer, info)
			} else {
				err = writeEnvText(c.writer, info)
			}
			if err != nil {
				// The command was invoked correctly; only the output destination
				// failed, so report the error without printing usage help.
				cmd.SilenceUsage = true
				return newInternalError("writing env output: %w", err)
			}
			return nil
		},
	}
	envCmd.Flags().Bool("json", false, "Print the environment details as JSON")
	c.rootCmd.AddCommand(envCmd)
}

// Config file states reported by `pvtr env`.
const (
	configStatusNone     = "none"
	configStatusFound    = "found"
	configStatusNotFound = "not found"
	configStatusInvalid  = "invalid"
)

// envInfo is everything `pvtr env` reports. The JSON field names are part of
// the command's output contract: rename them only with a breaking change.
type envInfo struct {
	Binary     string       `json:"binary"`
	Config     envConfig    `json:"config"`
	PluginsDir string       `json:"pluginsDir"`
	Plugins    []pluginInfo `json:"plugins"`
	Version    string       `json:"version"`
	Commit     string       `json:"commit"`
	BuildTime  string       `json:"buildTime"`
	GoVersion  string       `json:"goVersion"`
	OS         string       `json:"os"`
	Arch       string       `json:"arch"`
}

// envConfig describes the config file viper resolved, if any. Path is empty
// when Status is "none".
type envConfig struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

// pluginInfo is one plugin recorded in the manifest. Missing is true when the
// entry names a binaryPath that is not a file on disk. It is omitted from JSON
// when false so existing consumers see the same object they do today.
type pluginInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Missing bool   `json:"missing,omitempty"`
}

// String formats the plugin as "name@version", or just "name" when the
// manifest entry has no version. A missing binary keeps that name and adds
// " (missing)", the same parenthetical style as the config status.
func (p pluginInfo) String() string {
	s := p.Name
	if p.Version != "" {
		s += "@" + p.Version
	}
	if p.Missing {
		s += " (missing)"
	}
	return s
}

// collectEnvInfo gathers the details `pvtr env` reports, independent of how
// they are rendered.
func (c *CLI) collectEnvInfo() envInfo {
	binaryPath, err := os.Executable()
	if err != nil {
		binaryPath = "unknown"
	}

	cfg := envConfig{Status: configStatusNone}
	if configFile := viper.ConfigFileUsed(); configFile != "" {
		cfg.Path = configFile
		if _, err := os.Stat(configFile); err != nil {
			cfg.Status = configStatusNotFound
		} else if c.configErr != nil {
			cfg.Status = configStatusInvalid
		} else {
			cfg.Status = configStatusFound
		}
	}

	// The same resolution install, run, list and doctor use: an empty value
	// (an explicit -b "" or binaries-path: "") means the home default, not
	// an empty directory.
	pluginsDir := config.GetBinariesPath()

	return envInfo{
		Binary:     binaryPath,
		Config:     cfg,
		PluginsDir: pluginsDir,
		Plugins:    discoverPlugins(c.logger, pluginsDir),
		Version:    c.buildVersion,
		Commit:     c.buildGitCommitHash,
		BuildTime:  c.buildTime,
		GoVersion:  runtime.Version(),
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
	}
}

// writeEnvText renders info as the aligned, human-readable table and flushes w.
func writeEnvText(w *tabwriter.Writer, info envInfo) error {
	configStatus := info.Config.Status
	if info.Config.Path != "" {
		configStatus = fmt.Sprintf("%s (%s)", info.Config.Path, info.Config.Status)
	}

	return writeOutput(w,
		fmt.Sprintf("Binary:\t%s\n", printableText(info.Binary)),
		fmt.Sprintf("Config:\t%s\n", printableText(configStatus)),
		fmt.Sprintf("Plugins Dir:\t%s\n", printableText(info.PluginsDir)),
		fmt.Sprintf("Plugins:\t%s\n", printableText(formatPluginList(info.Plugins))),
		fmt.Sprintf("Version:\t%s\n", printableText(info.Version)),
		fmt.Sprintf("Commit:\t%s\n", printableText(info.Commit)),
		fmt.Sprintf("Build Time:\t%s\n", printableText(info.BuildTime)),
		fmt.Sprintf("Go Version:\t%s\n", printableText(info.GoVersion)),
		fmt.Sprintf("OS/Arch:\t%s/%s\n", printableText(info.OS), printableText(info.Arch)),
	)
}

// pluginManifestFile is the manifest the SDK writes to binaries-path to track
// installed plugins (the same source `pvtr list --installed` reads).
const pluginManifestFile = "plugins.json"

// manifestPlugin declares every field of the SDK's manifest.Plugin with the
// same JSON types, so a manifest the SDK refuses to parse is refused here too.
type manifestPlugin struct {
	Name           string `json:"name"`
	Version        string `json:"version"`
	BinaryPath     string `json:"binaryPath"`
	Coordinate     string `json:"coordinate,omitempty"`
	IndexDigest    string `json:"indexDigest,omitempty"`
	SignerIdentity string `json:"signerIdentity,omitempty"`
	BinaryDigest   string `json:"binaryDigest,omitempty"`
}

// discoverPluginNames lists installed plugins from {pluginsDir}/plugins.json as
// "name@version", sorted. Plugins installed from grc.store live at nested
// paths, so the manifest — not a directory scan — is the source of truth.
// Returns "none" when the manifest is missing, empty, or unreadable.
func discoverPluginNames(logger interface{ Error(string, ...interface{}) }, pluginsDir string) string {
	return formatPluginList(discoverPlugins(logger, pluginsDir))
}

// formatPluginList joins plugins as "name@version" for the text output, or
// returns "none" when there are none.
func formatPluginList(plugins []pluginInfo) string {
	if len(plugins) == 0 {
		return "none"
	}
	names := make([]string, len(plugins))
	for i, p := range plugins {
		names[i] = p.String()
	}
	return strings.Join(names, ", ")
}

// discoverPlugins returns the installed plugins recorded in
// {pluginsDir}/plugins.json, de-duplicated and sorted by name then version.
// Entries without a name are skipped. It returns an empty, non-nil slice when
// the manifest is missing, empty, or unreadable, so JSON output always holds
// an array; a read or parse error is logged.
func discoverPlugins(logger interface{ Error(string, ...interface{}) }, pluginsDir string) []pluginInfo {
	plugins, err := loadManifestPlugins(pluginsDir)
	if err != nil {
		logger.Error("error reading plugin manifest", "dir", pluginsDir, "error", err)
		return []pluginInfo{}
	}
	return installedPlugins(pluginsDir, plugins)
}

// installedPlugins turns manifest entries into the list `pvtr env` reports:
// entries without a name are skipped, and the rest are de-duplicated and
// sorted by name then version. A binaryPath that is not a file under
// pluginsDir is reported missing. An entry that records no binaryPath is left
// unchanged, because older manifests omit it and there is nothing to stat.
// When the same name and version appear twice, the last entry wins, which is
// what the SDK does when it loads a legacy array manifest. It returns an
// empty, non-nil slice when there are none.
func installedPlugins(pluginsDir string, plugins []manifestPlugin) []pluginInfo {
	type id struct{ name, version string }
	seen := make(map[id]pluginInfo)
	for _, p := range plugins {
		if p.Name == "" {
			continue
		}
		info := pluginInfo{Name: p.Name, Version: p.Version}
		if p.BinaryPath != "" {
			exists, absent := binaryState(pluginsDir, p.BinaryPath)
			info.Missing = absent && !exists
		}
		// A later duplicate replaces the earlier one, so [present, gone]
		// is missing and [gone, present] is not.
		seen[id{p.Name, p.Version}] = info
	}
	out := make([]pluginInfo, 0, len(seen))
	for _, info := range seen {
		out = append(out, info)
	}
	// Sort on the (name, version) pair, not the joined "name@version": '-' and
	// other characters sort before '@', so the joined form would put
	// "foo-bar" ahead of "foo". The JSON plugins order is part of the
	// output contract, so it must be the documented one.
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Version < out[j].Version
	})
	return out
}

// binaryState reports whether binaryPath is a regular file under pluginsDir.
// The SDK records binaryPath relative to that directory and always joins.
// pvtr verify rejects a path that is not local (absolute, or containing "..");
// those paths are absent here too. pvtr run does a plain join, so a path such
// as ../x can still open under run while env reports it missing.
//
// exists is true only for a regular file. absent is true when that path is not
// a file: it is not local, it does not exist, a parent path is a file, or
// something other than a file is there. Any other stat error (for example
// permission denied) is neither, so the plugin is not called missing.
func binaryState(pluginsDir, binaryPath string) (exists, absent bool) {
	if !filepath.IsLocal(binaryPath) {
		return false, true
	}
	info, err := os.Stat(filepath.Join(pluginsDir, binaryPath))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return false, true
		}
		return false, false
	}
	if info.Mode().IsRegular() {
		return true, false
	}
	return false, true
}

// loadManifestPlugins reads the manifest, accepting both the current map
// format and the legacy array format. A missing file yields no plugins.
// Mirrors privateer-sdk internal/manifest.Load, which pvtr cannot import; keep in
// sync.
func loadManifestPlugins(pluginsDir string) ([]manifestPlugin, error) {
	data, err := os.ReadFile(filepath.Join(pluginsDir, pluginManifestFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var current struct {
		Plugins map[string]manifestPlugin `json:"plugins"`
	}
	if err := json.Unmarshal(data, &current); err == nil {
		out := make([]manifestPlugin, 0, len(current.Plugins))
		for _, p := range current.Plugins {
			out = append(out, p)
		}
		return out, nil
	}
	var legacy struct {
		Plugins []manifestPlugin `json:"plugins"`
	}
	if err := json.Unmarshal(data, &legacy); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", pluginManifestFile, err)
	}
	return legacy.Plugins, nil
}
