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
)

func (c *CLI) addEnvCmd() {
	envCmd := &cobra.Command{
		Use:     "env",
		Aliases: []string{"info"},
		Args:    cobra.NoArgs,
		Short:   "Display runtime environment details.",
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
		if _, err := os.Stat(configFile); err == nil {
			cfg.Status = configStatusFound
		} else {
			cfg.Status = configStatusNotFound
		}
	}

	pluginsDir := viper.GetString("binaries-path")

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
		fmt.Sprintf("Binary:\t%s\n", info.Binary),
		fmt.Sprintf("Config:\t%s\n", configStatus),
		fmt.Sprintf("Plugins Dir:\t%s\n", info.PluginsDir),
		fmt.Sprintf("Plugins:\t%s\n", formatPluginList(info.Plugins)),
		fmt.Sprintf("Version:\t%s\n", info.Version),
		fmt.Sprintf("Commit:\t%s\n", info.Commit),
		fmt.Sprintf("Build Time:\t%s\n", info.BuildTime),
		fmt.Sprintf("Go Version:\t%s\n", info.GoVersion),
		fmt.Sprintf("OS/Arch:\t%s/%s\n", info.OS, info.Arch),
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
// When the same name and version appear twice, a copy whose file is on disk
// wins. It returns an empty, non-nil slice when there are none.
func installedPlugins(pluginsDir string, plugins []manifestPlugin) []pluginInfo {
	type id struct{ name, version string }
	type accumulated struct {
		info  pluginInfo
		found bool
	}
	seen := make(map[id]accumulated)
	for _, p := range plugins {
		if p.Name == "" {
			continue
		}
		key := id{p.Name, p.Version}
		got, ok := seen[key]
		if !ok {
			got.info = pluginInfo{Name: p.Name, Version: p.Version}
		}
		// A recorded path that is not a file marks the plugin missing. A
		// duplicate whose file is on disk wins, and stays won if a later
		// duplicate is missing.
		if p.BinaryPath != "" {
			exists, absent := binaryState(pluginsDir, p.BinaryPath)
			switch {
			case exists:
				got.info.Missing = false
				got.found = true
			case absent && !got.found:
				got.info.Missing = true
			}
		}
		seen[key] = got
	}
	out := make([]pluginInfo, 0, len(seen))
	for _, got := range seen {
		out = append(out, got.info)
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

// binaryState reports whether binaryPath is a regular file. A relative path is
// resolved under pluginsDir, which is how the SDK records binaryPath. An
// absolute path is used as itself: on Windows, filepath.Join does not drop the
// directory when the next element has a drive letter, so joining would stat a
// path that cannot exist.
//
// exists is true only for a regular file. absent is true when that path is not
// a file: it does not exist, a parent path is a file, or something other than
// a file is there. Any other stat error (for example permission denied) is
// neither, so the plugin is not called missing.
func binaryState(pluginsDir, binaryPath string) (exists, absent bool) {
	path := binaryPath
	if !filepath.IsAbs(binaryPath) {
		path = filepath.Join(pluginsDir, binaryPath)
	}
	info, err := os.Stat(path)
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
