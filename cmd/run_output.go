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
	"github.com/spf13/viper"
)

// checkWriteDirectory checks the SDK's output destinations without creating
// files. Findings above a target's own directory are reported once.
func checkWriteDirectory(report *validationReport, key string, targets []string) {
	if len(targets) == 0 || (viper.IsSet("write") && !viper.GetBool("write")) {
		return
	}
	format := strings.ToLower(strings.TrimSpace(viper.GetString("output")))
	if format != "" && !slices.Contains(validOutputTypes, format) {
		return // let the configuration check explain the unsupported format
	}
	if format == "" || format == "gemara" {
		format = "yaml"
	}
	dir := writeDirectory()
	unsearchable := cannotSearch(dir)
	reportedShared := false
	for _, name := range targets {
		targetDir := filepath.Join(dir, name)
		scope := key + "." + name + ".write-directory"
		if info, err := os.Stat(targetDir); err == nil && info.IsDir() {
			if !checkExistingRunOutputs(report, scope, targetDir, name, format) {
				continue
			}
		}
		atFault, _, problem := inspectWriteDirectory(targetDir)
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
}

// checkExistingRunOutputs returns whether a missing output needs to be created.
// When both outputs exist, the SDK opens them in place, so write permission
// on the directory itself is only needed when creating an output.
func checkExistingRunOutputs(report *validationReport, scope, dir, target, format string) (needsDirectoryWrite bool) {
	// Mirror SDK Config.SetupLogging and EvaluationOrchestrator.WriteResults.
	// The SDK uses stderr in place of a log file for the overview service.
	names := []string{target + ".log", target + "." + format}
	if target == "overview" {
		names = names[1:]
	}
	for _, name := range names {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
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

func preflightRunOutputs() error {
	selected := config.TargetName()
	services := config.GetServices()
	names := make([]string, 0, len(services))
	for name := range services {
		if selected == "" || strings.EqualFold(name, selected) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var report validationReport
	checkWriteDirectory(&report, targetsKeyFor(len(viper.GetStringMap("targets")) > 0), names)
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
