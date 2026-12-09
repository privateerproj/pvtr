package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command/harness"
	"github.com/privateerproj/privateer-sdk/config"
)

// Doctor check statuses. The values are part of `pvtr doctor --json` output.
const (
	doctorOK   = "ok"
	doctorWarn = "warn"
	doctorFail = "fail"
	doctorSkip = "skip"
)

// defaultHubURL is the hub pvtr talks to when neither --hub-url nor
// PVTR_HUB_URL is set, as in the SDK.
const defaultHubURL = "https://hub.grc.store"

// doctorHubTimeout bounds the hub reachability check.
const doctorHubTimeout = 10 * time.Second

// doctorHTTPClient is the client the hub check uses; tests replace it.
var doctorHTTPClient = &http.Client{Timeout: doctorHubTimeout}

// doctorCheck is the result of one check.
type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	// Fix says how to resolve a warn or fail.
	Fix string `json:"fix,omitempty"`
}

// doctorReport is everything `pvtr doctor` found.
type doctorReport struct {
	Version string        `json:"version"`
	Checks  []doctorCheck `json:"checks"`
	// Healthy is false when any check failed. Warnings do not count.
	Healthy bool `json:"healthy"`
}

func (c *CLI) addDoctorCmd() {
	var jsonOut, offline bool
	doctorCmd := &cobra.Command{
		Use:   "doctor",
		Args:  cobra.NoArgs,
		Short: "Check that pvtr is set up to install and run plugins.",
		Long: `Run a series of checks on the pvtr setup and print a fix for each problem:

  pvtr             which pvtr binary is running, and whether another one comes first on PATH
  config           the config file pvtr run would use is found, parses, and defines targets
  binaries-path    the plugins directory exists and is writable
  manifest         plugins.json in the plugins directory parses
  plugin binaries  every plugin recorded in plugins.json still has its binary
  config plugins   every target's plugin is installed, at its pinned version if it has one
  write-directory  the results directory can be created and written to
  hub              grc.store answers, for pvtr install, search and outdated

Nothing is installed or changed. A warning is worth fixing but does not stop
pvtr from working, such as having no config yet. Exits with status 1 when any
check fails, so it also works as a CI step.`,
		Example: `  pvtr doctor
  pvtr doctor --offline
  pvtr doctor --json`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			report := c.runDoctor(cmd.Context(), offline)
			if jsonOut {
				if err := writeJSON(c.writer, report); err != nil {
					return err
				}
			} else {
				writeDoctorReport(c.writer, report)
				if err := c.writer.Flush(); err != nil {
					return err
				}
			}
			if !report.Healthy {
				failed := 0
				for _, check := range report.Checks {
					if check.Status == doctorFail {
						failed++
					}
				}
				if failed == 1 {
					return errors.New("1 check failed")
				}
				return fmt.Errorf("%d checks failed", failed)
			}
			return nil
		},
	}
	doctorCmd.Flags().BoolVar(&jsonOut, "json", false, "Print the checks as JSON")
	doctorCmd.Flags().BoolVar(&offline, "offline", false, "Skip the grc.store reachability check")
	c.rootCmd.AddCommand(doctorCmd)
}

// runDoctor runs every check in order. It reads the config pvtr loaded in
// persistentPreRun (command.ReadConfig), so it sees what pvtr run would.
func (c *CLI) runDoctor(ctx context.Context, offline bool) doctorReport {
	if ctx == nil {
		ctx = context.Background()
	}
	binDir := viper.GetString("binaries-path")
	plugins, manifestErr := loadManifestPlugins(binDir)

	checks := []doctorCheck{
		doctorCheckPvtrBinary(),
		doctorCheckConfigFile(),
		doctorCheckBinariesPath(binDir),
		doctorCheckManifest(binDir, plugins, manifestErr),
		doctorCheckPluginBinaries(binDir, plugins, manifestErr),
		doctorCheckConfigPlugins(),
		doctorCheckWriteDirectory(),
	}
	if offline {
		checks = append(checks, doctorCheck{Name: "hub", Status: doctorSkip, Detail: "skipped (--offline)"})
	} else {
		checks = append(checks, doctorCheckHub(ctx, doctorHubURL()))
	}

	report := doctorReport{Version: c.buildVersion, Checks: checks, Healthy: true}
	for _, check := range checks {
		if check.Status == doctorFail {
			report.Healthy = false
		}
	}
	return report
}

// doctorCheckPvtrBinary reports the running binary, and warns when the first pvtr
// on PATH is a different binary, since a shell would run that one instead.
func doctorCheckPvtrBinary() doctorCheck {
	check := doctorCheck{Name: "pvtr", Status: doctorOK}
	self, err := os.Executable()
	if err != nil {
		check.Status = doctorWarn
		check.Detail = fmt.Sprintf("cannot tell which binary is running: %v", err)
		return check
	}
	check.Detail = self
	onPath, err := exec.LookPath("pvtr")
	switch {
	case err != nil:
		check.Status = doctorWarn
		check.Detail = self + " (no pvtr on PATH)"
		check.Fix = fmt.Sprintf("add %s to PATH", filepath.Dir(self))
	case !sameFile(self, onPath):
		check.Status = doctorWarn
		check.Detail = fmt.Sprintf("%s, but %s comes first on PATH", self, onPath)
		check.Fix = fmt.Sprintf("remove or reorder %s so the pvtr you expect runs", filepath.Dir(onPath))
	}
	return check
}

// sameFile reports whether a and b are the same file once symlinks are
// resolved, as for a Homebrew install.
func sameFile(a, b string) bool {
	ai, aerr := os.Stat(a)
	bi, berr := os.Stat(b)
	if aerr != nil || berr != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return os.SameFile(ai, bi)
}

// doctorCheckConfigFile checks the config pvtr run would use. ReadConfig only logs
// a missing or unparsable file, so it is read again here to report it.
func doctorCheckConfigFile() doctorCheck {
	check := doctorCheck{Name: "config"}
	path := viper.ConfigFileUsed()
	if path == "" {
		check.Status = doctorWarn
		check.Detail = "no config file found"
		check.Fix = "pvtr run needs one: pass --config, or create ./config.yml or ~/.privateer/config.yml"
		return check
	}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("%s does not exist", path)
		check.Fix = "check the --config path"
		return check
	case err != nil:
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("cannot read %s: %v", path, err)
		return check
	case info.IsDir():
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("%s is a directory", path)
		check.Fix = "point --config at the config file itself"
		return check
	}
	v := viper.New()
	v.SetConfigFile(path)
	if err := v.ReadInConfig(); err != nil {
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("cannot parse %s: %v", path, err)
		check.Fix = "fix the YAML syntax"
		return check
	}
	targets := len(config.GetServices())
	if targets == 0 {
		check.Status = doctorWarn
		check.Detail = fmt.Sprintf("%s defines no targets", path)
		check.Fix = "add at least one target under 'targets' for pvtr run to evaluate"
		return check
	}
	check.Status = doctorOK
	check.Detail = fmt.Sprintf("%s (%s)", path, doctorCount(targets, "target"))
	return check
}

// doctorCheckBinariesPath checks the plugins directory exists and is writable,
// which pvtr install needs. A missing directory is created on first install.
func doctorCheckBinariesPath(binDir string) doctorCheck {
	check := doctorCheck{Name: "binaries-path"}
	info, err := os.Stat(binDir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		check.Status = doctorWarn
		check.Detail = fmt.Sprintf("%s does not exist yet", binDir)
		check.Fix = "it is created on the first pvtr install"
		return check
	case err != nil:
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("cannot read %s: %v", binDir, err)
		return check
	case !info.IsDir():
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("%s is not a directory", binDir)
		check.Fix = "move the file aside, or point --binaries-path at a directory"
		return check
	}
	if err := probeWritable(binDir); err != nil {
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("%s is not writable: %v", binDir, err)
		check.Fix = "pvtr install writes plugins here; fix its permissions or choose another --binaries-path"
		return check
	}
	check.Status = doctorOK
	check.Detail = binDir
	return check
}

// probeWritable creates and removes a temporary file in dir.
func probeWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".pvtr-doctor-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}

// doctorCheckManifest reports whether plugins.json parses and how many plugins it
// records.
func doctorCheckManifest(binDir string, plugins []manifestPlugin, loadErr error) doctorCheck {
	check := doctorCheck{Name: "manifest"}
	path := filepath.Join(binDir, pluginManifestFile)
	switch {
	case loadErr != nil:
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("cannot read %s: %v", path, loadErr)
		check.Fix = "pvtr cannot find any installed plugin until it parses; restore it from a backup, or move it aside and reinstall your plugins"
	case len(plugins) == 0:
		check.Status = doctorWarn
		check.Detail = "no plugins installed"
		check.Fix = "install one with: pvtr install <namespace>/<plugin_id>"
	default:
		check.Status = doctorOK
		check.Detail = fmt.Sprintf("%s (%s)", path, doctorCount(len(plugins), "plugin"))
	}
	return check
}

// doctorCheckPluginBinaries checks every plugin recorded in plugins.json still has
// its binary, since pvtr run cannot start one that is gone.
func doctorCheckPluginBinaries(binDir string, plugins []manifestPlugin, loadErr error) doctorCheck {
	check := doctorCheck{Name: "plugin binaries"}
	if loadErr != nil || len(plugins) == 0 {
		check.Status = doctorSkip
		check.Detail = "no plugins to check"
		return check
	}
	var missing, fixes []string
	for _, p := range plugins {
		ref := p.Name + "@" + p.Version
		path := filepath.Join(binDir, p.BinaryPath)
		info, err := os.Stat(path)
		if err == nil && !info.IsDir() && filepath.IsLocal(p.BinaryPath) {
			continue
		}
		missing = append(missing, ref)
		if p.Coordinate != "" {
			fixes = append(fixes, "pvtr install "+p.Coordinate+"@"+p.Version)
		} else {
			fixes = append(fixes, "reinstall "+ref+" from its original binary")
		}
	}
	if len(missing) == 0 {
		check.Status = doctorOK
		check.Detail = fmt.Sprintf("all %s present", doctorCount(len(plugins), "binary"))
		return check
	}
	sort.Strings(missing)
	sort.Strings(fixes)
	check.Status = doctorFail
	check.Detail = fmt.Sprintf("binary missing or not a file for %s", strings.Join(missing, ", "))
	check.Fix = strings.Join(fixes, "; ")
	return check
}

// doctorCheckConfigPlugins checks each target's plugin resolves the way pvtr run
// resolves it. With autoinstall on, a missing plugin is installed by run, so
// it is a warning.
func doctorCheckConfigPlugins() doctorCheck {
	check := doctorCheck{Name: "config plugins"}
	targets := config.GetServices()
	if viper.ConfigFileUsed() == "" || len(targets) == 0 {
		check.Status = doctorSkip
		check.Detail = "no targets to check"
		return check
	}
	names := make([]string, 0, len(targets))
	for name := range targets {
		names = append(names, name)
	}
	sort.Strings(names)

	var missing, installs []string
	for _, name := range names {
		plugin := config.GetServicePlugin(name)
		if plugin == "" {
			missing = append(missing, name+" (no plugin set)")
			continue
		}
		version := config.GetServiceVersion(name)
		if harness.NewPluginPkg(plugin, version, name).Installed {
			continue
		}
		ref := plugin
		if version != "" {
			ref += "@" + version
		}
		missing = append(missing, fmt.Sprintf("%s (%s)", name, ref))
		installs = append(installs, ref)
	}
	if len(missing) == 0 {
		check.Status = doctorOK
		check.Detail = fmt.Sprintf("%s installed", doctorCount(len(names), "target plugin"))
		return check
	}
	check.Detail = "not installed for " + strings.Join(missing, ", ")
	if config.AutoInstall() {
		check.Status = doctorWarn
		check.Fix = "autoinstall is on, so pvtr run installs them first"
		return check
	}
	check.Status = doctorFail
	if len(installs) > 0 {
		check.Fix = "pvtr install --from-config, or: pvtr install " + strings.Join(installs, " ")
	} else {
		check.Fix = "set 'plugin: <namespace>/<plugin_id>' on each target"
	}
	return check
}

// doctorCheckWriteDirectory checks pvtr run can write its results: the directory
// is writable, or the nearest existing parent is so it can be created.
func doctorCheckWriteDirectory() doctorCheck {
	check := doctorCheck{Name: "write-directory"}
	dir := viper.GetString("write-directory")
	if dir == "" {
		dir = "evaluation_results"
	}
	existing := dir
	for {
		info, err := os.Stat(existing)
		if err == nil {
			if !info.IsDir() {
				check.Status = doctorFail
				check.Detail = fmt.Sprintf("%s is not a directory", existing)
				check.Fix = "move the file aside, or set write-directory to a directory"
				return check
			}
			break
		}
		// A file where a parent directory should be makes stat fail with
		// ENOTDIR; keep walking up so the file itself is reported.
		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			check.Status = doctorFail
			check.Detail = fmt.Sprintf("cannot read %s: %v", existing, err)
			return check
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		existing = parent
	}
	if err := probeWritable(existing); err != nil {
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("results go to %s, but %s is not writable: %v", dir, existing, err)
		check.Fix = "fix its permissions, or set write-directory (-w) to a writable directory"
		return check
	}
	check.Status = doctorOK
	if existing == dir {
		check.Detail = dir
	} else {
		check.Detail = dir + " (created on the first run)"
	}
	return check
}

// doctorHubURL resolves the hub the way the SDK does: --hub-url, then
// PVTR_HUB_URL, then grc.store.
func doctorHubURL() string {
	base := viper.GetString("hub-url")
	if base == "" {
		base = os.Getenv("PVTR_HUB_URL")
	}
	if base == "" {
		base = defaultHubURL
	}
	return strings.TrimRight(base, "/")
}

// doctorCheckHub checks the hub answers its anonymous plugin listing, which pvtr
// install and list --installable need. Unreachable is a warning: running
// installed plugins does not need the hub.
func doctorCheckHub(ctx context.Context, hubURL string) doctorCheck {
	check := doctorCheck{Name: "hub"}
	ctx, cancel := context.WithTimeout(ctx, doctorHubTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hubURL+"/v1/plugins", nil)
	if err != nil {
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("%s is not a valid hub URL: %v", hubURL, err)
		check.Fix = "check --hub-url or PVTR_HUB_URL"
		return check
	}
	resp, err := doctorHTTPClient.Do(req)
	if err != nil {
		check.Status = doctorWarn
		check.Detail = fmt.Sprintf("cannot reach %s: %v", hubURL, err)
		check.Fix = "pvtr install needs the hub; check your network or proxy, or --hub-url. Installed plugins still run"
		return check
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		check.Status = doctorWarn
		check.Detail = fmt.Sprintf("%s answered %s", hubURL, resp.Status)
		check.Fix = "pvtr install needs the hub; check --hub-url, or try again later"
		return check
	}
	check.Status = doctorOK
	check.Detail = hubURL
	return check
}

// writeDoctorReport prints one aligned line per check, with the fix under
// each warning and failure, and a summary.
func writeDoctorReport(w io.Writer, report doctorReport) {
	_, _ = fmt.Fprintf(w, "pvtr %s\n\n", report.Version)
	counts := map[string]int{}
	for _, check := range report.Checks {
		counts[check.Status]++
		_, _ = fmt.Fprintf(w, "[%s]\t%s\t%s\n", check.Status, check.Name, check.Detail)
		if check.Fix != "" {
			_, _ = fmt.Fprintf(w, "\t\tfix: %s\n", check.Fix)
		}
	}
	_, _ = fmt.Fprintln(w)
	summary := fmt.Sprintf("%d ok, %s, %d failed", counts[doctorOK], doctorCount(counts[doctorWarn], "warning"), counts[doctorFail])
	if n := counts[doctorSkip]; n > 0 {
		summary += fmt.Sprintf(", %d skipped", n)
	}
	_, _ = fmt.Fprintln(w, summary+".")
}

// doctorCount formats n with noun, adding "s" unless n is 1 ("binary" takes
// "binaries").
func doctorCount(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	if strings.HasSuffix(noun, "y") {
		return fmt.Sprintf("%d %sies", n, strings.TrimSuffix(noun, "y"))
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
