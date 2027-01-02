package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestDoctorOutputUsesEffectiveTargetAndFormat(t *testing.T) {
	for _, tc := range []struct {
		name        string
		targetsKey  string
		target      string
		format      string
		blocked     string
		wantFailure bool
	}{
		{name: "all targets", targetsKey: "targets", format: "yaml", blocked: "b.yaml", wantFailure: true},
		{name: "selected target ignores other targets", targetsKey: "targets", target: "A", format: "yaml", blocked: "b.yaml"},
		{name: "selected legacy service", targetsKey: "services", target: "B", format: "gemara", blocked: "b.yaml", wantFailure: true},
		{name: "unused extension is ignored", targetsKey: "targets", target: "B", format: "json", blocked: "b.yaml"},
		{name: "selected log is always checked", targetsKey: "targets", target: "B", format: "sarif", blocked: "b.log", wantFailure: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binDir := doctorEnv(t)
			doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0")})
			cfg := fmt.Sprintf("output: %q\n%s:\n  a:\n    plugin: acme/a\n%s  b:\n    plugin: acme/a\n%s",
				tc.format, tc.targetsKey, validPolicy, validPolicy)
			doctorConfig(t, cfg)
			if tc.target != "" {
				viper.Set("target", tc.target)
			}
			dir := t.TempDir()
			viper.Set("write-directory", dir)
			path := filepath.Join(dir, "b", tc.blocked)
			mkdirRunOutputTest(t, path)

			check := doctorCheckWriteDirectory()
			if tc.wantFailure {
				expectDoctorCheck(t, check, doctorFail, path)
			} else {
				expectDoctorCheck(t, check, doctorOK, dir)
			}
			if info, err := os.Stat(path); err != nil || !info.IsDir() {
				t.Errorf("doctor changed %s: %v (%v)", path, info, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "a")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("doctor created an output directory: %v", err)
			}
		})
	}
}

func TestDoctorOutputDirectoryNeedsWriteAccessOnlyToCreateOutputs(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix directory write permissions")
	}
	binDir := doctorEnv(t)
	doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0")})
	doctorConfig(t, runOutputTarget)
	dir := t.TempDir()
	targetDir := filepath.Join(dir, "a")
	mkdirRunOutputTest(t, targetDir)
	chmodRunOutputTest(t, dir, 0o555)
	viper.Set("write-directory", dir)
	expectDoctorCheck(t, doctorCheckWriteDirectory(), doctorOK, dir)

	log := filepath.Join(targetDir, "a.log")
	result := filepath.Join(targetDir, "a.yaml")
	writeRunOutputTest(t, log, "previous log")
	chmodRunOutputTest(t, targetDir, 0o555)
	check := doctorCheckWriteDirectory()
	expectDoctorCheck(t, check, doctorFail, targetDir+" is not writable")
	assertRunOutputTest(t, log, "previous log")
	if _, err := os.Stat(result); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("doctor created a result file: %v", err)
	}
}

func TestDoctorOutputReportsASharedAncestorOnce(t *testing.T) {
	binDir := doctorEnv(t)
	doctorInstall(t, binDir, []manifestPlugin{doctorGrcPlugin("acme/a", "1.0.0")})
	cfg := runOutputTarget + "  b:\n    plugin: acme/a\n" + validPolicy
	path := doctorConfig(t, cfg)
	blocked := filepath.Join(t.TempDir(), "blocked")
	writeRunOutputTest(t, blocked, "keep")
	viper.Set("write-directory", filepath.Join(blocked, "nested"))

	check := doctorCheckWriteDirectory()
	expectDoctorCheck(t, check, doctorFail, blocked+" is not a directory")
	if len(check.Findings) != 0 || strings.Count(check.Detail, "is not a directory") != 1 {
		t.Errorf("shared ancestor reported more than once: %+v", check)
	}
	expectDoctorCheck(t, doctorCheckConfig(), doctorOK, path+" (2 targets checked)")
	report := validateConfig("")
	if report.count(severityError) != 1 {
		t.Errorf("validate reported %d errors, want 1: %+v", report.count(severityError), report.Findings)
	}
	assertRunOutputTest(t, blocked, "keep")
}
