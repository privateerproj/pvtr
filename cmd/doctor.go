package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cast"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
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

// doctorHubTimeout bounds the hub reachability check.
const doctorHubTimeout = 10 * time.Second

// doctorHubResponseLimit bounds how much of the plugin list doctor inspects.
const doctorHubResponseLimit = 1 << 20

// errWriteAccessNotChecked is what canCreateIn returns on a platform where it
// cannot tell, without writing, whether a directory accepts new files.
var errWriteAccessNotChecked = errors.New("write access not checked on this platform")

// doctorHTTPClient is the client the hub check uses; tests replace it.
var doctorHTTPClient = &http.Client{Timeout: doctorHubTimeout}

// doctorCheck is the result of one check.
type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	// Findings lists the problems behind a warn or fail when a check finds
	// several, such as the config check's findings from pvtr config validate.
	Findings []string `json:"findings,omitempty"`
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
  config           the checks of pvtr config validate, on the config pvtr run would use
  binaries-path    the plugins directory exists and is writable
  plugins          the installed plugins pvtr env lists, from plugins.json
  plugin-binaries  every installed version's binary matches the digest recorded at install
  write-directory  log and result paths for the selected targets, skipped when writes are disabled
  hub              grc.store answers, for pvtr install and list --installable

On Windows, whether a directory accepts writes cannot be told without
writing, so binaries-path and write-directory say it was not checked.

Nothing is installed or changed. A warning is worth fixing but does not stop
pvtr from working, such as having no config yet. Exits with status 1 when any
check fails, so it also works as a CI step.`,
		Example: `  pvtr doctor
  pvtr doctor --offline
  pvtr doctor --json`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			report := c.runDoctor(cmd.Context(), offline)
			var err error
			if jsonOut {
				err = writeJSON(c.writer, report)
			} else {
				err = writeDoctorReport(c.writer, report)
			}
			if err != nil {
				// The command was invoked correctly; only the output destination
				// failed, so report the error without printing usage help.
				cmd.SilenceUsage = true
				return newInternalError("writing doctor output: %w", err)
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
	binDir := config.GetBinariesPath()
	manifest, manifestErr := loadManifestPlugins(binDir)

	checks := []doctorCheck{
		doctorCheckPvtrBinary(),
		doctorCheckConfig(),
		doctorCheckBinariesPath(binDir),
		doctorCheckPlugins(binDir, manifest, manifestErr),
		doctorCheckPluginBinaries(manifest, manifestErr),
		doctorCheckWriteDirectory(),
	}
	if offline {
		checks = append(checks, doctorCheckHubOffline(ctx, harness.HubURL()))
	} else {
		checks = append(checks, doctorCheckHub(ctx, harness.HubURL()))
	}

	for i, check := range checks {
		checks[i] = sanitizeDoctorCheck(check)
	}

	report := doctorReport{Version: printableText(c.buildVersion), Checks: checks, Healthy: true}
	for _, check := range checks {
		if check.Status == doctorFail {
			report.Healthy = false
		}
	}
	return report
}

// sanitizeDoctorCheck drops unprintable runes from a check's text fields so
// untrusted config values, paths, or manifest entries cannot emit terminal
// escapes or control characters in text or JSON output.
func sanitizeDoctorCheck(check doctorCheck) doctorCheck {
	check.Detail = printableText(check.Detail)
	check.Fix = printableText(check.Fix)
	for i, f := range check.Findings {
		check.Findings[i] = printableText(f)
	}
	return check
}

// doctorCheckPvtrBinary reports the running binary, and warns when the first pvtr
// on PATH is a different binary, since a shell would run that one instead.
func doctorCheckPvtrBinary() doctorCheck {
	check := doctorCheck{Name: "pvtr", Status: doctorOK}
	self, err := os.Executable()
	if err != nil {
		check.Status = doctorWarn
		check.Detail = fmt.Sprintf("cannot tell which binary is running: %v", err)
		return sanitizeDoctorCheck(check)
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
	return sanitizeDoctorCheck(check)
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

// doctorCheckConfig runs the checks of pvtr config validate on the config pvtr
// run would use, on the same targets, and reports their findings. Errors
// fail the check and warnings warn. Having no config file yet is only a
// warning: pvtr install and the other commands work without one.
func doctorCheckConfig() doctorCheck {
	check := doctorCheck{Name: "config"}
	if viper.ConfigFileUsed() == "" {
		check.Status = doctorWarn
		check.Detail = "no config file found"
		check.Fix = "pvtr run needs one: pass --config, or create ./config.yml or ~/.privateer/config.yml"
		return check
	}
	report := validateConfigSettings(validationTarget(""))
	for _, f := range report.Findings {
		line := f.Severity + ": "
		if f.Scope != "" {
			line += f.Scope + ": "
		}
		check.Findings = append(check.Findings, line+f.Message)
	}
	errs, warns := report.count(severityError), report.count(severityWarning)
	switch {
	case errs > 0:
		check.Status = doctorFail
	case warns > 0:
		check.Status = doctorWarn
	default:
		check.Status = doctorOK
		check.Detail = fmt.Sprintf("%s (%s checked)", report.ConfigFile, plural(len(report.Targets), "target"))
		return sanitizeDoctorCheck(check)
	}
	check.Detail = fmt.Sprintf("%s: %s, %s", report.ConfigFile, plural(errs, "error"), plural(warns, "warning"))
	check.Fix = "fix each finding above; pvtr config validate reports the same list"
	return sanitizeDoctorCheck(check)
}

// doctorCheckBinariesPath checks the plugins directory exists and is writable,
// which pvtr install needs. A missing directory is created on first install.
func doctorCheckBinariesPath(binDir string) doctorCheck {
	check := doctorCheck{Name: "binaries-path"}
	info, err := os.Stat(binDir)
	switch {
	case errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		if link, ok := brokenSymlinkAt(binDir); ok {
			check.Status = doctorFail
			check.Detail = fmt.Sprintf("%s is a broken symlink", link)
			check.Fix = "remove or repair the broken symlink, or point --binaries-path at a directory"
			return sanitizeDoctorCheck(check)
		}
		if errors.Is(err, os.ErrNotExist) {
			if ancestor, aerr := nearestExistingDir(binDir); aerr == nil && ancestor != "" {
				if werr := canCreateIn(ancestor); werr != nil && !errors.Is(werr, errWriteAccessNotChecked) {
					check.Status = doctorFail
					check.Detail = fmt.Sprintf("%s does not exist and %s is not writable: %v", binDir, ancestor, werr)
					check.Fix = "pvtr install creates binaries-path here; fix its permissions or choose another --binaries-path"
					return sanitizeDoctorCheck(check)
				}
			}
			check.Status = doctorWarn
			check.Detail = fmt.Sprintf("%s does not exist yet", binDir)
			check.Fix = "it is created on the first pvtr install"
			return sanitizeDoctorCheck(check)
		}
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("cannot read %s: %v", binDir, err)
		return sanitizeDoctorCheck(check)
	case err != nil:
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("cannot read %s: %v", binDir, err)
		return sanitizeDoctorCheck(check)
	case !info.IsDir():
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("%s is not a directory", binDir)
		check.Fix = "move the file aside, or point --binaries-path at a directory"
		return sanitizeDoctorCheck(check)
	}
	err = canCreateIn(binDir)
	switch {
	case errors.Is(err, errWriteAccessNotChecked):
		check.Status = doctorOK
		check.Detail = binDir + " (write access not checked on this platform)"
		return sanitizeDoctorCheck(check)
	case err != nil:
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("%s is not writable: %v", binDir, err)
		check.Fix = "pvtr install writes plugins here; fix its permissions or choose another --binaries-path"
		return sanitizeDoctorCheck(check)
	}
	check.Status = doctorOK
	check.Detail = binDir
	return sanitizeDoctorCheck(check)
}

// doctorCheckPlugins lists the installed plugins the way pvtr env does, from
// plugins.json in the plugins directory, and fails when that file does not
// parse, since pvtr then finds no installed plugin at all. A missing binary
// stays in that list, marked the same way env marks it, and this check warns.
// Whether the binary matches the digest recorded at install is plugin-binaries.
func doctorCheckPlugins(binDir string, manifest []manifestPlugin, loadErr error) doctorCheck {
	check := doctorCheck{Name: "plugins"}
	path := filepath.Join(binDir, pluginManifestFile)
	if loadErr != nil {
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("cannot read %s: %v", path, loadErr)
		check.Fix = "pvtr cannot find any installed plugin until it parses; restore it from a backup, or move it aside and reinstall your plugins"
		return sanitizeDoctorCheck(check)
	}
	plugins := installedPlugins(binDir, manifest)
	if len(plugins) == 0 {
		check.Status = doctorWarn
		check.Detail = "no plugins installed"
		check.Fix = "install one with: pvtr install <namespace>/<plugin_id>" + binariesPathOption(binDir) + hubURLFlag(harness.HubURL())
		return sanitizeDoctorCheck(check)
	}
	list := fmt.Sprintf("%s: %s", plural(len(plugins), "plugin"), formatPluginList(plugins))
	for _, p := range plugins {
		if p.Missing {
			check.Status = doctorWarn
			check.Detail = list
			check.Fix = "reinstall each missing plugin; plugin-binaries and pvtr verify report the same check"
			return sanitizeDoctorCheck(check)
		}
	}
	check.Status = doctorOK
	check.Detail = list
	return sanitizeDoctorCheck(check)
}

// doctorCheckPluginBinaries re-checks every installed binary against the
// digest plugins.json recorded at install, using the SDK's verify
// (command.VerifyInstalledPlugins). Verify makes the same digest and
// require-signed-plugins checks pvtr run makes before it starts a plugin, and
// is stricter in two ways: it checks every installed version, not only those
// the config selects, and it fails a binary that resolves outside
// binaries-path, through its recorded path or a symlink, which pvtr run does
// not check. Any result verify fails fails this check: modified, missing,
// refused, or one it could not check. An entry with no recorded digest only
// warns, since there is nothing to check it against. It only reads.
func doctorCheckPluginBinaries(manifest []manifestPlugin, loadErr error) doctorCheck {
	check := doctorCheck{Name: "plugin-binaries"}
	if loadErr != nil {
		check.Status = doctorSkip
		check.Detail = "skipped (plugins.json does not parse)"
		return check
	}
	if len(manifest) == 0 {
		check.Status = doctorSkip
		check.Detail = "skipped (no plugins installed)"
		return check
	}

	results, err := verifyInstalledPluginsJSON()
	if err != nil {
		check.Status = doctorFail
		var decodeErr *verifyDecodeError
		if errors.As(err, &decodeErr) {
			check.Detail = "cannot read the verify report: " + printableText(err.Error())
		} else {
			check.Detail = "cannot check the installed binaries: " + printableText(err.Error())
		}
		return check
	}

	var failed, unrecorded int
	for _, r := range results {
		switch {
		case r.Failed():
			failed++
			check.Findings = append(check.Findings, doctorVerifyFinding(r))
		case r.Status == command.VerifyStatusUnrecorded:
			unrecorded++
			check.Findings = append(check.Findings, doctorVerifyFinding(r))
		}
	}
	switch {
	case failed > 0:
		check.Status = doctorFail
		check.Detail = fmt.Sprintf("%d of %s failed verification", failed, binaries(len(results)))
		// Most findings carry verify's own fix, which differs between grc.store
		// and local installs. Some, such as an unsigned or unreadable binary or
		// a symlink out of binaries-path, carry none, so give a fallback.
		check.Fix = doctorVerifyFix
	case unrecorded > 0:
		check.Status = doctorWarn
		check.Detail = fmt.Sprintf("%d of %s installed without a recorded digest", unrecorded, binaries(len(results)))
		check.Fix = "reinstall them with this pvtr so their digests are recorded and checked"
	default:
		check.Status = doctorOK
		check.Detail = binaries(len(results)) + " checked, all match plugins.json"
	}
	return check
}

const doctorVerifyFix = "follow the fix in each finding above; where there is none, reinstall the plugin, " +
	"or turn off require-signed-plugins to run an unsigned local install"

// binaries counts installed binaries in words: "1 binary", "3 binaries".
func binaries(n int) string {
	if n == 1 {
		return "1 binary"
	}
	return fmt.Sprintf("%d binaries", n)
}

// doctorVerifyFinding describes one verify result that is not a clean match.
// The message embeds names, paths and digests from plugins.json, which anyone
// who can edit that file controls, so unprintable runes such as terminal
// escapes and newlines are dropped, as the hub check does for what it prints.
func doctorVerifyFinding(r command.VerifyResult) string {
	line := fmt.Sprintf("%s@%s: %s", r.Name, r.Version, r.Status)
	if r.Message != "" {
		line += ": " + r.Message
	}
	return printableText(line)
}

// doctorCheckWriteDirectory checks pvtr run can write its results: the directory
// is writable, or the nearest existing parent is so it can be created. Like
// every check, it only looks: permissions are checked with canCreateIn, and
// nothing is created.
func doctorCheckWriteDirectory() doctorCheck {
	check := doctorCheck{Name: "write-directory"}
	if !runWritesEnabled() {
		check.Status = doctorSkip
		check.Detail = "write is disabled"
		return check
	}
	dir := writeDirectory()
	var report validationReport
	checked, notChecked := checkWriteDirectory(&report, targetsKeyFor(len(viper.GetStringMap("targets")) > 0), selectedRunOutputTargets())
	if checked {
		switch len(report.Findings) {
		case 0:
			_, err := os.Stat(dir)
			return sanitizeDoctorCheck(doctorWriteDirectoryOK(check, dir, errors.Is(err, os.ErrNotExist), notChecked))
		case 1:
			check.Detail = report.Findings[0].Message
		default:
			check.Detail = fmt.Sprintf("%d output path problems", len(report.Findings))
			for _, f := range report.Findings {
				check.Findings = append(check.Findings, f.Scope+": "+f.Message)
			}
		}
		check.Status = doctorFail
		check.Fix = "fix the blocked output paths, or set write-directory (-w) to a writable directory"
		return sanitizeDoctorCheck(check)
	}

	// With no applicable targets, diagnose the base path for a future run.
	existing, notChecked, problem := inspectWriteDirectory(dir)
	if problem != nil {
		check.Status = doctorFail
		check.Detail = problem.detail
		check.Fix = problem.fix
		return sanitizeDoctorCheck(check)
	}
	return sanitizeDoctorCheck(doctorWriteDirectoryOK(check, dir, existing != dir, notChecked))
}

func doctorWriteDirectoryOK(check doctorCheck, dir string, createdOnRun, notChecked bool) doctorCheck {
	check.Status = doctorOK
	check.Detail = dir
	if writeDirectoryEmptyInConfig() {
		check.Detail = sdkEmptyWriteDirectoryName()
	}
	if createdOnRun {
		check.Detail += " (created on the first run)"
	}
	if notChecked {
		check.Detail += " (write access not checked on this platform)"
	}
	return check
}

// writeDirectory is the directory pvtr run writes results to, as the config
// and PVTR_WRITE_DIRECTORY set it, or the SDK's default.
func writeDirectory() string {
	if dir := viper.GetString("write-directory"); dir != "" {
		return dir
	}
	// pvtr run hands an empty value to each plugin as PVTR_WRITE_DIRECTORY="",
	// which the plugin ignores, so it reads write-directory from the config
	// file itself.
	if dir, set := configFileWriteDirectory(); set {
		if dir == "" {
			return sdkEmptyWriteDirectory()
		}
		return dir
	}
	return "evaluation_results"
}

// writeDirectoryEmptyInConfig reports whether the plugins read an empty
// write-directory from the config file, which privateer-sdk replaces with
// sdkEmptyWriteDirectory.
func writeDirectoryEmptyInConfig() bool {
	if viper.GetString("write-directory") != "" {
		return false
	}
	dir, set := configFileWriteDirectory()
	return set && dir == ""
}

// configFileWriteDirectory reads write-directory from the config file alone,
// as a plugin does when PVTR_WRITE_DIRECTORY is empty. A null value is unset.
func configFileWriteDirectory() (dir string, set bool) {
	path := viper.ConfigFileUsed()
	if path == "" {
		return "", false
	}
	v := viper.New()
	v.SetConfigFile(path)
	if v.ReadInConfig() != nil {
		return "", false
	}
	value := v.Get("write-directory")
	if value == nil {
		return "", false
	}
	return cast.ToString(value), true
}

// sdkEmptyWriteDirectory is where privateer-sdk writes when write-directory is
// empty (config.defaultWritePath): ~/.privateer/logs/<time>, with the time
// taken once by each plugin process.
func sdkEmptyWriteDirectory() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "." // the SDK then writes relative to the working directory
	}
	stamp := strings.ReplaceAll(time.Now().Local().Format(time.RFC3339), ":", "")
	return filepath.Join(home, ".privateer", "logs", stamp)
}

// sdkEmptyWriteDirectoryName describes sdkEmptyWriteDirectory for messages.
// Its time is the plugin's own, so it is shown as a placeholder.
func sdkEmptyWriteDirectoryName() string {
	dir := sdkEmptyWriteDirectory()
	if dir == "." {
		return "the working directory"
	}
	return filepath.Join(filepath.Dir(dir), "<time of the run>")
}

// writeDirectoryProblem is why pvtr run cannot write its results under a
// write directory, and how to fix it. reason names the path at fault; detail
// is how doctor words it. fix is empty when there is no one fix.
type writeDirectoryProblem struct {
	reason string
	detail string
	fix    string
	// unreadable is set when the path at fault could not be stat'ed, which
	// may be because its parent cannot be searched.
	unreadable bool
}

// inspectWriteDirectory reports whether pvtr run can write its results under
// dir, which its plugins create when it does not exist yet. existing is dir,
// or its nearest parent that exists, which must then be a directory the user
// can create files in. notChecked is true where that cannot be told without
// writing, on Windows. Nothing is created.
func inspectWriteDirectory(dir string) (existing string, notChecked bool, problem *writeDirectoryProblem) {
	existing = dir
	for {
		info, err := os.Stat(existing)
		if err == nil {
			if !info.IsDir() {
				reason := fmt.Sprintf("%s is not a directory", existing)
				return existing, false, &writeDirectoryProblem{
					reason: reason,
					detail: reason,
					fix:    "move the file aside, or set write-directory to a directory",
				}
			}
			break
		}
		// A file where a parent directory should be makes stat fail with
		// ENOTDIR; keep walking up so the file itself is reported.
		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			reason := fmt.Sprintf("cannot read %s: %v", existing, err)
			return existing, false, &writeDirectoryProblem{reason: reason, detail: reason, unreadable: true}
		}
		// os.Stat follows symlinks and returns ErrNotExist/ENOTDIR for a broken
		// symlink, whereas os.MkdirAll fails with EEXIST because the entry exists.
		if linfo, lerr := os.Lstat(existing); lerr == nil && linfo.Mode()&os.ModeSymlink != 0 {
			reason := fmt.Sprintf("%s is a broken symlink", existing)
			return existing, false, &writeDirectoryProblem{
				reason: reason,
				detail: reason,
				fix:    "remove or repair the broken symlink, or set write-directory to a directory",
			}
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		existing = parent
	}
	err := canCreateIn(existing)
	if errors.Is(err, errWriteAccessNotChecked) {
		return existing, true, nil
	}
	if err != nil {
		reason := fmt.Sprintf("%s is not writable: %v", existing, err)
		return existing, false, &writeDirectoryProblem{
			reason: reason,
			detail: fmt.Sprintf("results go to %s, but %s", dir, reason),
			fix:    "fix its permissions, or set write-directory (-w) to a writable directory",
		}
	}
	return existing, false, nil
}

// nearestExistingDir walks up from path's parent and returns the closest
// existing ancestor directory, or "" if none exists.
func nearestExistingDir(path string) (string, error) {
	cur := filepath.Dir(filepath.Clean(path))
	for {
		info, err := os.Stat(cur)
		if err == nil {
			if info.IsDir() {
				return cur, nil
			}
			return "", nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", nil
		}
		cur = parent
	}
}

// brokenSymlinkAt reports whether path or one of its ancestors is a broken
// symlink (an existing symlink whose target does not exist).
func brokenSymlinkAt(path string) (string, bool) {
	for cur := filepath.Clean(path); ; {
		info, err := os.Lstat(cur)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				if _, statErr := os.Stat(cur); errors.Is(statErr, os.ErrNotExist) || errors.Is(statErr, syscall.ENOTDIR) {
					return cur, true
				}
			}
			return "", false
		}
		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return "", false
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		cur = parent
	}
}

// doctorCheckHub checks the hub answers its anonymous plugin listing, which pvtr
// install and list --installable need. Unreachable is a warning: running
// installed plugins does not need the hub.
func doctorCheckHub(ctx context.Context, hubURL string) doctorCheck {
	check := doctorCheck{Name: "hub"}
	ctx, cancel := context.WithTimeout(ctx, doctorHubTimeout)
	defer cancel()
	req, shown, ok := hubPluginsRequest(ctx, hubURL)
	if !ok {
		return doctorInvalidHubCheck(hubURL)
	}
	resp, err := doctorHTTPClient.Do(req)
	if err != nil {
		check.Status = doctorWarn
		check.Detail = fmt.Sprintf("cannot reach %s: %s", shown, doctorErrorText(err))
		check.Fix = "pvtr install needs the hub; check your network or proxy, or the hub URL (--hub-url, config hub-url, PVTR_HUB_URL). Installed plugins still run"
		return check
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, doctorHubResponseLimit))
		check.Status = doctorWarn
		// resp.Status carries the server's own reason phrase, and the hub URL
		// can come from a config.yml in the current directory, so print only
		// the code and Go's text for it.
		check.Detail = strings.TrimSpace(fmt.Sprintf("%s answered %d %s", shown, resp.StatusCode, http.StatusText(resp.StatusCode)))
		check.Fix = "pvtr install needs the hub; check the hub URL (--hub-url, config hub-url, PVTR_HUB_URL), or try again later"
		return check
	}
	// Read one byte past the diagnostic limit so a truncated valid list is
	// reported as inconclusive rather than as invalid JSON.
	body, err := io.ReadAll(io.LimitReader(resp.Body, doctorHubResponseLimit+1))
	if err != nil {
		check.Status = doctorWarn
		check.Detail = shown + " returned a plugin list that could not be read; hub check is inconclusive"
		check.Fix = "try pvtr list --installable or check the hub connection"
		return check
	}
	if len(body) > doctorHubResponseLimit {
		check.Status = doctorWarn
		check.Detail = shown + " returned a plugin list larger than 1 MiB; hub check is inconclusive"
		check.Fix = "try pvtr list --installable; doctor checks only the first 1 MiB of the hub response"
		return check
	}
	// The SDK's list --installable decodes this response as a plugin list.
	// An HTTP 200 with HTML or an incompatible items field cannot serve it.
	var listing struct {
		Items []struct {
			Namespace     string `json:"namespace"`
			PluginID      string `json:"plugin_id"`
			LatestVersion string `json:"latest_version"`
			Signed        bool   `json:"signed"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &listing); err != nil {
		check.Status = doctorWarn
		check.Detail = shown + " returned an invalid plugin list"
		check.Fix = "check the hub URL and whether the hub serves a JSON plugin list at /v1/plugins"
		return check
	}
	check.Status = doctorOK
	check.Detail = shown
	return check
}

// doctorCheckHubOffline validates hubURL without making any network call,
// skipping the hub reachability probe only when the URL is syntactically valid.
func doctorCheckHubOffline(ctx context.Context, hubURL string) doctorCheck {
	if _, _, ok := hubPluginsRequest(ctx, hubURL); !ok {
		return doctorInvalidHubCheck(hubURL)
	}
	return doctorCheck{Name: "hub", Status: doctorSkip, Detail: "skipped (--offline)"}
}

func doctorInvalidHubCheck(hubURL string) doctorCheck {
	// The URL is not echoed: it can carry a password or token, and
	// whatever fails to parse cannot be reliably redacted.
	detail := "the hub URL is not a valid http or https URL"
	if hubURLHasQueryOrFragment(hubURL) {
		detail = "the hub URL must not have a query or fragment"
	}
	return doctorCheck{
		Name:   "hub",
		Status: doctorFail,
		Detail: detail,
		Fix:    "check --hub-url, hub-url in your config file, or PVTR_HUB_URL",
	}
}

// hubURLHasQueryOrFragment reports whether hubURL parses as an http/https URL
// with a host and also carries a query string, trailing '?', or fragment
// (including a bare trailing '#', which url.Parse drops). privateer-sdk's
// oci.CheckHubURL rejects queries and fragments because it appends request
// paths to the hub base URL.
func hubURLHasQueryOrFragment(hubURL string) bool {
	u, err := url.Parse(hubURL)
	return err == nil &&
		(u.Scheme == "http" || u.Scheme == "https") &&
		u.Hostname() != "" &&
		(u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(hubURL, "#"))
}

// hubPluginsRequest validates hubURL as an http or https URL with a host and
// no query or fragment, and builds the /v1/plugins request for it, returning
// the redacted scheme://host display form. ok is false when hubURL fails
// validation or request construction.
func hubPluginsRequest(ctx context.Context, hubURL string) (*http.Request, string, bool) {
	shown, ok := displayHubURL(hubURL)
	if !ok || hubURLHasQueryOrFragment(hubURL) {
		return nil, "", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hubURL+"/v1/plugins", nil)
	if err != nil {
		return nil, "", false
	}
	return req, shown, true
}

// displayHubURL is the hub URL as doctor prints it: only its scheme and host.
// The rest can hold a credential (a user name, password, or query token), and
// the URL can come from a config.yml in the current directory, so nothing
// else of it reaches the output or CI logs. ok is false when the URL does not
// parse as an http or https URL with a host; doctor then prints none of it.
func displayHubURL(hubURL string) (shown string, ok bool) {
	u, err := url.Parse(hubURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", false
	}
	return printableText(u.Scheme + "://" + u.Host), true
}

// doctorErrorText is err as doctor prints it. A *url.Error is unwrapped,
// since it repeats the request URL with any user name or query token in it,
// and runes that are not printable are dropped, since the rest can quote what
// a server sent, such as the names in a TLS certificate, which could carry
// terminal escape sequences.
func doctorErrorText(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		err = urlErr.Err
	}
	return printableText(err.Error())
}

// writeDoctorReport prints one aligned line per check, with the fix under
// each warning and failure, and a summary. It flushes w and returns the first
// write or flush error.
func writeDoctorReport(w *tabwriter.Writer, report doctorReport) error {
	counts := map[string]int{}
	lines := []string{fmt.Sprintf("pvtr %s\n\n", printableText(report.Version))}
	for _, check := range report.Checks {
		counts[check.Status]++
		check = sanitizeDoctorCheck(check)
		lines = append(lines, fmt.Sprintf("[%s]\t%s\t%s\n", printableText(check.Status), printableText(check.Name), check.Detail))
		for _, f := range check.Findings {
			lines = append(lines, fmt.Sprintf("\t\t%s\n", f))
		}
		if check.Fix != "" {
			lines = append(lines, fmt.Sprintf("\t\tfix: %s\n", check.Fix))
		}
	}
	summary := fmt.Sprintf("%d ok, %s, %d failed", counts[doctorOK], plural(counts[doctorWarn], "warning"), counts[doctorFail])
	if n := counts[doctorSkip]; n > 0 {
		summary += fmt.Sprintf(", %d skipped", n)
	}
	lines = append(lines, "\n", summary+".\n")
	return writeOutput(w, lines...)
}
