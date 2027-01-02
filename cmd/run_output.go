package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/privateerproj/privateer-sdk/config"
	"github.com/privateerproj/privateer-sdk/utils"
	"github.com/spf13/viper"
)

// checkWriteDirectory checks the SDK's output destinations without creating
// files. Findings above a target's own directory are reported once. A skipped
// access probe means a directory needs to allow file creation but the host
// cannot check that without writing.
func checkWriteDirectory(report *validationReport, key string, targets []string) (checked, accessProbeSkipped bool) {
	if len(targets) == 0 || !runWritesEnabled() {
		return false, false
	}
	format := strings.ToLower(strings.TrimSpace(viper.GetString("output")))
	if format != "" && !slices.Contains(validOutputTypes, format) {
		return false, false // the configuration check explains the unsupported format
	}
	switch format {
	case "", "gemara":
		format = "yaml"
	case "junit":
		format = "xml"
	case "markdown":
		format = "md"
	}
	dir := writeDirectory()
	unsearchable := cannotSearch(dir)
	reportedShared := false
	for _, name := range targets {
		scope := key + "." + name + ".write-directory"
		if !filepath.IsLocal(name) {
			report.add(severityError, scope, "%s", nonLocalTargetNameMessage(name))
			continue
		}
		targetDir := filepath.Join(dir, utils.SafeFileName(name))
		if info, err := os.Stat(targetDir); err == nil && info.IsDir() {
			if !checkExistingRunOutputs(report, scope, targetDir, name, format) {
				continue
			}
		}
		atFault, notChecked, problem := inspectWriteDirectory(targetDir)
		accessProbeSkipped = accessProbeSkipped || notChecked
		if problem == nil {
			continue
		}
		// A target directory that cannot be read under a write directory that
		// cannot be searched is the write directory's problem.
		blockedByDir := problem.unreadable && unsearchable
		if atFault == targetDir && !blockedByDir {
			report.add(severityError, scope, "%s", writeDirectoryMessage(targetDir, problem))
			continue
		}
		if blockedByDir {
			// Report the write directory itself, as doctor does.
			if _, _, dirProblem := inspectWriteDirectory(dir); dirProblem != nil {
				problem = dirProblem
			}
		}
		if !reportedShared {
			report.add(severityError, "write-directory", "%s", writeDirectoryMessage(dir, problem))
			reportedShared = true
		}
	}
	return true, accessProbeSkipped
}

func runWritesEnabled() bool {
	return !viper.IsSet("write") || viper.GetBool("write")
}

// checkExistingRunOutputs returns whether a missing output needs to be created.
// When both outputs exist, the SDK opens them in place, so write permission
// on the directory itself is only needed when creating an output.
func checkExistingRunOutputs(report *validationReport, scope, dir, target, format string) (needsDirectoryWrite bool) {
	// Mirror SDK Config.SetupLogging and EvaluationOrchestrator.WriteResults,
	// which sanitize target names with utils.SafeFileName before building the
	// output paths. The SDK uses stderr in place of a log file for the overview
	// service.
	safeName := utils.SafeFileName(target)
	names := []string{safeName + ".log", safeName + "." + format}
	if target == "overview" {
		names = names[1:]
	}
	for _, name := range names {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			if linfo, lerr := os.Lstat(path); lerr == nil && linfo.Mode()&os.ModeSymlink != 0 {
				if symErr := checkDanglingOutputSymlink(path); symErr != nil {
					report.add(severityError, scope, "pvtr run cannot write output file %s: %v", path, symErr)
				}
				continue
			}
			needsDirectoryWrite = true
			continue
		}
		if err == nil {
			switch {
			case info.IsDir():
				err = errors.New("is a directory")
			case info.Mode().IsRegular():
				err = checkRunOutputFileAccess(path)
			}
			// Leave devices and named pipes to the SDK. Opening them during
			// preflight can have side effects or wait for another process.
		}
		if err != nil {
			report.add(severityError, scope, "pvtr run cannot write output file %s: %v", path, err)
		}
	}
	return needsDirectoryWrite
}

// Open without O_CREATE or O_TRUNC to verify write access, including ACLs,
// without changing any existing contents.
func checkRunOutputFileAccess(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	return f.Close()
}

// checkDanglingOutputSymlink resolves a symlink whose target does not exist yet
// and reports an error only if the target cannot be created by O_CREATE (for
// example, missing or unwritable target parent directory).
func checkDanglingOutputSymlink(path string) error {
	const maxHops = 40
	cur := path
	for range maxHops {
		info, err := os.Lstat(cur)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			parent := filepath.Dir(cur)
			pinfo, perr := os.Stat(parent)
			if perr != nil {
				if errors.Is(perr, fs.ErrNotExist) {
					return errors.New("is a broken symlink")
				}
				return perr
			}
			if !pinfo.IsDir() {
				return fmt.Errorf("%s is not a directory", parent)
			}
			if werr := canCreateIn(parent); werr != nil && !errors.Is(werr, errWriteAccessNotChecked) {
				return fmt.Errorf("%s is not writable: %w", parent, werr)
			}
			return nil
		}
		if info.Mode()&os.ModeSymlink == 0 {
			return nil
		}
		target, err := os.Readlink(cur)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(cur), target)
		}
		cur = target
	}
	return errors.New("too many levels of symbolic links")
}

func selectedRunOutputTargets() []string {
	selected := config.TargetName()
	services := config.GetServices()
	names := make([]string, 0, len(services))
	for name := range services {
		if selected == "" || strings.EqualFold(name, selected) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func nonLocalTargetNameMessage(name string) string {
	return fmt.Sprintf("target name %q is not a local path; avoid '..', leading '/', or absolute paths so plugins keep logs and results inside write-directory", name)
}

// checkLocalTargetNames reports target names that are not local paths
// (such as "..", "../escape", or absolute paths). Plugins built on SDK
// versions older than v1.38.4 join the raw target name with write-directory,
// so a non-local name would write outside write-directory.
func checkLocalTargetNames(report *validationReport, key string, targets []string) {
	for _, name := range targets {
		if !filepath.IsLocal(name) {
			report.add(severityError, key+"."+name, "%s", nonLocalTargetNameMessage(name))
		}
	}
}

func localTargetNames(targets []string) []string {
	out := make([]string, 0, len(targets))
	for _, name := range targets {
		if filepath.IsLocal(name) {
			out = append(out, name)
		}
	}
	return out
}

func preflightRunOutputs() error {
	key := targetsKeyFor(len(viper.GetStringMap("targets")) > 0)
	targets := selectedRunOutputTargets()

	var nameReport validationReport
	checkLocalTargetNames(&nameReport, key, targets)
	if len(nameReport.Findings) > 0 {
		messages := make([]string, 0, len(nameReport.Findings))
		for _, finding := range nameReport.Findings {
			messages = append(messages, finding.Message)
		}
		return newBadUsageErrorNoUsage(errors.New(strings.Join(messages, "\n")))
	}

	var report validationReport
	checkWriteDirectory(&report, key, targets)
	if len(report.Findings) == 0 {
		return nil
	}
	messages := make([]string, 0, len(report.Findings))
	for _, finding := range report.Findings {
		messages = append(messages, finding.Message)
	}
	return newInternalError("%s", strings.Join(messages, "\n"))
}

// cannotSearch reports whether dir denies the search permission needed to
// reach anything in it. Where that cannot be told without trying, on Windows,
// it reports false.
func cannotSearch(dir string) bool {
	return errors.Is(canSearch(dir), os.ErrPermission)
}

// writeDirectoryMessage words a problem writing results to dir.
func writeDirectoryMessage(dir string, problem *writeDirectoryProblem) string {
	msg := fmt.Sprintf("pvtr run cannot write its results to %s: %s", dir, problem.reason)
	if problem.fix != "" {
		msg += "; " + problem.fix
	}
	return msg
}
