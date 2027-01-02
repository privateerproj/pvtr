package cmd

import (
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/config"
)

// Tab completion for the values of commands and flags. Suggestions come only
// from local state, the plugin manifest and the config file, because they are
// looked up on every Tab press. Nothing here reports an error: when a value
// cannot be worked out, there are no suggestions.

// addValueCompletions attaches completion to commands and flags, most of which
// privateer-sdk defines, so it must run after every command is registered.
func (c *CLI) addValueCompletions() {
	c.completeArgs("uninstall", c.completeUninstallArgs)
	c.completeArgs("verify", c.completeVerifyArgs)

	c.completeFlag(nil, "loglevel", fixedCompletions(validLogLevels))
	c.completeFlag([]string{"run"}, "output", fixedCompletions(validOutputTypes))
	for _, path := range [][]string{{"run"}, {"benchmark"}, {"config", "validate"}, {"results"}} {
		c.completeFlag(path, "target", c.completeTargets)
	}
}

// completeArgs sets the completion of the named command's arguments.
func (c *CLI) completeArgs(name string, fn cobra.CompletionFunc) {
	if cmd, _, err := c.rootCmd.Find([]string{name}); err == nil && cmd != c.rootCmd {
		cmd.ValidArgsFunction = fn
	}
}

// completeFlag sets the completion of a flag's value on the command at path,
// or on the root command when path is empty.
func (c *CLI) completeFlag(path []string, flag string, fn cobra.CompletionFunc) {
	cmd := c.rootCmd
	if len(path) > 0 {
		found, _, err := c.rootCmd.Find(path)
		if err != nil || found == c.rootCmd {
			return
		}
		cmd = found
	}
	// It fails only for a flag the command does not have, which the completion
	// tests would catch, and there is nothing to do about it at run time.
	_ = cmd.RegisterFlagCompletionFunc(flag, fn)
}

// fixedCompletions suggests from a fixed set of values.
func fixedCompletions(values []string) cobra.CompletionFunc {
	return func(_ *cobra.Command, _ []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
		return matching(values, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

// completeUninstallArgs suggests the plugin to remove. uninstall takes one.
func (c *CLI) completeUninstallArgs(_ *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return c.installedPluginCompletions(toComplete, args), cobra.ShellCompDirectiveNoFileComp
}

// completeVerifyArgs suggests plugins to check. verify takes any number.
func (c *CLI) completeVerifyArgs(_ *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	return c.installedPluginCompletions(toComplete, args), cobra.ShellCompDirectiveNoFileComp
}

// installedPluginCompletions suggests installed plugins by name, leaving out
// those already in args. name@version is suggested too when several versions
// are installed, since uninstall then needs one, or once an "@" is typed.
func (c *CLI) installedPluginCompletions(toComplete string, args []string) []cobra.Completion {
	if !loadCompletionConfig() {
		return nil
	}
	pluginsDir := config.GetBinariesPath()
	// Read the manifest without discoverPlugins, which logs what it cannot read.
	manifest, err := loadManifestPlugins(pluginsDir)
	if err != nil {
		return nil
	}
	versions := map[string][]string{}
	for _, plugin := range installedPlugins(pluginsDir, manifest) {
		versions[plugin.Name] = append(versions[plugin.Name], plugin.Version)
	}

	var values []string
	for name, installed := range versions {
		values = append(values, name)
		if len(installed) < 2 && !strings.Contains(toComplete, "@") {
			continue
		}
		for _, version := range installed {
			if version != "" {
				values = append(values, name+"@"+version)
			}
		}
	}
	sort.Strings(values)
	values = slices.DeleteFunc(values, func(v string) bool { return slices.Contains(args, v) })
	return matching(values, toComplete)
}

// completeTargets suggests the targets defined in the config file.
func (c *CLI) completeTargets(_ *cobra.Command, _ []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if !loadCompletionConfig() {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	key := targetsKeyFor(len(viper.GetStringMap("targets")) > 0)
	// Suggest names as the file spells them. Viper lowercases them, which is
	// all there is for a file that is not YAML or JSON.
	names := targetNamesInFile(viper.ConfigFileUsed(), key)
	if len(names) == 0 {
		for name := range config.GetServices() {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return matching(names, toComplete), cobra.ShellCompDirectiveNoFileComp
}

// loadCompletionConfig reads the config again and reports whether it could be
// read. The first read happens before the flags on the line being completed
// are parsed, so it does not see their --config.
func loadCompletionConfig() bool {
	// The first read may have left the type set to yml, which would apply to a
	// --config file of another type too.
	explicit := viper.GetString("config")
	if ext := strings.TrimPrefix(filepath.Ext(explicit), "."); ext != "" {
		viper.SetConfigType(ext)
	}
	command.ReadConfig()

	// ReadConfig only logs a failure. Check the file with a separate viper,
	// which leaves the settings ReadConfig loaded as they are.
	path := viper.ConfigFileUsed()
	if path == "" {
		return explicit == ""
	}
	check := viper.New()
	check.SetConfigFile(path)
	return check.ReadInConfig() == nil
}

// matching returns the values that start with prefix. Names come from files
// that others can write, and end up on a shell command line, so any holding a
// character a shell might act on is left out.
func matching(values []string, prefix string) []cobra.Completion {
	var out []cobra.Completion
	for _, v := range values {
		if strings.HasPrefix(v, prefix) && shellSafe.MatchString(v) {
			out = append(out, v)
		}
	}
	return out
}
