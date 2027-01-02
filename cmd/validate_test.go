package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
)

// validPolicy is a policy block that satisfies the SDK.
const validPolicy = "    policy:\n      catalogs: [osps-baseline]\n      applicability: [maturity-1]\n"

// pluginsDirWith returns a binaries-path holding a manifest with the given
// registry-installed entries ("name@version" -> binaryPath), setting each
// entry's Coordinate to its name. Each binary is created unless its path is
// listed in missing.
func pluginsDirWith(t *testing.T, entries map[string]string, missing ...string) string {
	t.Helper()
	plugins := make([]manifestPlugin, 0, len(entries))
	for key, binaryPath := range entries {
		name, version, _ := strings.Cut(key, "@")
		plugins = append(plugins, manifestPlugin{
			Name:       name,
			Version:    version,
			BinaryPath: binaryPath,
			Coordinate: name,
		})
	}
	return pluginsDirFrom(t, plugins, missing...)
}

// pluginsDirFrom returns a binaries-path holding a manifest with the given
// plugin entries. Each binary is created unless its BinaryPath is listed in
// missing.
func pluginsDirFrom(t *testing.T, entries []manifestPlugin, missing ...string) string {
	t.Helper()
	dir := t.TempDir()
	plugins := make(map[string]manifestPlugin, len(entries))
	for _, entry := range entries {
		plugins[entry.Name+"@"+entry.Version] = entry
		if slices.Contains(missing, entry.BinaryPath) {
			continue
		}
		full := filepath.Join(dir, entry.BinaryPath)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatalf("write binary: %v", err)
		}
	}
	data, err := json.Marshal(map[string]any{"plugins": plugins})
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	writeManifest(t, dir, string(data))
	return dir
}

// loadConfig writes content to a config file and loads it through
// command.ReadConfig, as pvtr does, so PVTR_* environment variables apply.
// pluginsDir is used as binaries-path. Set env vars before calling it.
func loadConfig(t *testing.T, content, pluginsDir string) string {
	t.Helper()
	t.Cleanup(viper.Reset)
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	viper.Set("config", path)
	command.ReadConfig() // only logs a parse error, which some tests check for
	viper.Set("binaries-path", pluginsDir)
	// Keep the default write directory out of the working directory, which
	// may not be writable; configs and PVTR_WRITE_DIRECTORY still override it.
	viper.SetDefault("write-directory", filepath.Join(t.TempDir(), "results"))
	return path
}

// messages renders findings as "severity|scope|message" lines for matching.
func messages(report validationReport) string {
	var lines []string
	for _, f := range report.Findings {
		lines = append(lines, f.Severity+"|"+f.Scope+"|"+f.Message)
	}
	return strings.Join(lines, "\n")
}

// expectFinding fails unless some finding has the severity and scope and a
// message containing want.
func expectFinding(t *testing.T, report validationReport, severity, scope, want string) {
	t.Helper()
	for _, f := range report.Findings {
		if f.Severity == severity && f.Scope == scope && strings.Contains(f.Message, want) {
			return
		}
	}
	t.Errorf("expected a %s at %q containing %q, got:\n%s", severity, scope, want, messages(report))
}

func expectNoFindings(t *testing.T, report validationReport) {
	t.Helper()
	if len(report.Findings) != 0 {
		t.Errorf("expected no findings, got:\n%s", messages(report))
	}
}

func TestValidateConfig_Valid(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a", "acme/b@2.0.0": "b"})
	loadConfig(t, "output: JSON\nloglevel: Info\ntargets:\n  zeta:\n    plugin: acme/a\n"+validPolicy+
		"    vars:\n      owner: me\n  alpha:\n    plugin: acme/b\n    version: v2.0.0\n"+validPolicy, plugins)

	report := validateConfig("")
	expectNoFindings(t, report)
	if got := strings.Join(report.Targets, ","); got != "alpha,zeta" {
		t.Errorf("Targets = %q, want sorted alpha,zeta", got)
	}
}

func TestValidateConfig_ConfigFileProblems(t *testing.T) {
	t.Run("none found", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		report := validateConfig("")
		expectFinding(t, report, severityError, "", "no config file found")
		if len(report.Findings) != 1 {
			t.Errorf("expected checking to stop, got:\n%s", messages(report))
		}
	})
	t.Run("does not exist", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		viper.SetConfigFile(filepath.Join(t.TempDir(), "missing.yml"))
		expectFinding(t, validateConfig(""), severityError, "", "does not exist")
	})
	t.Run("is a directory", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		dir := filepath.Join(t.TempDir(), "config.yml")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		viper.SetConfigFile(dir)
		expectFinding(t, validateConfig(""), severityError, "", "is a directory")
	})
	t.Run("cannot parse", func(t *testing.T) {
		loadConfig(t, "targets: [\n", t.TempDir())
		report := validateConfig("")
		expectFinding(t, report, severityError, "", "cannot parse config file")
		if len(report.Findings) != 1 {
			t.Errorf("expected checking to stop, got:\n%s", messages(report))
		}
	})
}

func TestValidateConfig_NoTargets(t *testing.T) {
	for name, content := range map[string]string{
		"empty file":    "",
		"empty targets": "targets: {}\n",
		"scalar":        "targets: nope\n",
	} {
		t.Run(name, func(t *testing.T) {
			loadConfig(t, content, t.TempDir())
			expectFinding(t, validateConfig(""), severityError, "", "no targets are defined")
		})
	}
}

func TestValidateConfig_TopLevelSettings(t *testing.T) {
	loadConfig(t, "output: xml\nloglevel: loud\ntargets:\n  a:\n    plugin: acme/a\n"+validPolicy,
		pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))

	report := validateConfig("")
	expectFinding(t, report, severityError, "output", `"xml" is not an output type`)
	expectFinding(t, report, severityWarning, "loglevel", `"loud" is not a log level, so pvtr run logs at the default level (info)`)
	if len(report.Findings) != 2 {
		t.Errorf("expected only the two top-level findings, got:\n%s", messages(report))
	}
	if n := report.count(severityError); n != 1 {
		t.Errorf("expected only output to be an error, got %d errors:\n%s", n, messages(report))
	}
}

func TestValidateConfig_TargetLogLevel(t *testing.T) {
	loadConfig(t, "targets:\n  a:\n    plugin: acme/a\n    loglevel: chatty\n"+validPolicy+"  b:\n    plugin: acme/a\n    loglevel: Debug\n"+validPolicy,
		pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))

	report := validateConfig("")
	expectFinding(t, report, severityWarning, "targets.a.loglevel", `"chatty" is not a log level`)
	if len(report.Findings) != 1 {
		t.Errorf("expected only target a's loglevel warning, got:\n%s", messages(report))
	}
}

func TestValidateConfig_Concurrency(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})
	target := "targets:\n  a:\n    plugin: acme/a\n" + validPolicy

	for _, tc := range []struct {
		value string
		bad   bool
	}{
		{"2", false},
		{"0", false},
		{"-1", true},
		{"two", true},
		{"1.5", true},
		{`""`, true},
	} {
		t.Run(tc.value, func(t *testing.T) {
			loadConfig(t, "concurrency: "+tc.value+"\n"+target, plugins)
			report := validateConfig("")
			if tc.bad {
				expectFinding(t, report, severityError, "concurrency", "is not a non-negative integer")
			} else {
				expectNoFindings(t, report)
			}
		})
	}

	t.Run("not set in the config", func(t *testing.T) {
		loadConfig(t, target, plugins)
		expectNoFindings(t, validateConfig(""))
	})

	t.Run("from PVTR_CONCURRENCY", func(t *testing.T) {
		t.Setenv("PVTR_CONCURRENCY", "-3")
		loadConfig(t, "concurrency: 2\n"+target, plugins)
		expectFinding(t, validateConfig(""), severityError, "concurrency", `"-3" is not a non-negative integer`)
	})
}

// pvtr run's plugins create the write directory when they start, and panic
// when they cannot, so validate reports one it cannot write to, as doctor does.
func TestValidateConfig_WriteDirectory(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})
	target := "targets:\n  a:\n    plugin: acme/a\n" + validPolicy
	file := filepath.Join(t.TempDir(), "results")
	if err := os.WriteFile(file, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	withDir := func(dir string) string {
		return fmt.Sprintf("write-directory: %q\n", dir) + target
	}

	t.Run("unset", func(t *testing.T) {
		loadConfig(t, target, plugins)
		expectNoFindings(t, validateConfig(""))
	})
	t.Run("created on the first run", func(t *testing.T) {
		loadConfig(t, withDir(filepath.Join(t.TempDir(), "new", "results")), plugins)
		expectNoFindings(t, validateConfig(""))
	})
	t.Run("a file", func(t *testing.T) {
		loadConfig(t, withDir(file), plugins)
		expectFinding(t, validateConfig(""), severityError, "write-directory", "pvtr run cannot write its results to "+file+": "+file+" is not a directory; move the file aside")
	})
	t.Run("under a file", func(t *testing.T) {
		loadConfig(t, withDir(filepath.Join(file, "nested")), plugins)
		expectFinding(t, validateConfig(""), severityError, "write-directory", file+" is not a directory")
	})
	t.Run("from PVTR_WRITE_DIRECTORY", func(t *testing.T) {
		t.Setenv("PVTR_WRITE_DIRECTORY", file)
		loadConfig(t, target, plugins)
		expectFinding(t, validateConfig(""), severityError, "write-directory", "is not a directory")
	})
	t.Run("ignored with write off", func(t *testing.T) {
		loadConfig(t, "write: false\n"+withDir(file), plugins)
		expectNoFindings(t, validateConfig(""))
	})
	t.Run("reported once for several targets", func(t *testing.T) {
		loadConfig(t, withDir(file)+"  b:\n    plugin: acme/a\n"+validPolicy, plugins)
		report := validateConfig("")
		if len(report.Findings) != 1 || report.Findings[0].Scope != "write-directory" {
			t.Errorf("expected one write-directory finding for both targets, got:\n%s", messages(report))
		}
	})
	t.Run("target directory is a file", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		loadConfig(t, withDir(dir), plugins)
		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.a.write-directory",
			"pvtr run cannot write its results to "+filepath.Join(dir, "a")+": "+filepath.Join(dir, "a")+" is not a directory")
		if len(report.Findings) != 1 {
			t.Errorf("expected only the target's finding, got:\n%s", messages(report))
		}
	})
	t.Run("only the checked target", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "b"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		loadConfig(t, withDir(dir)+"  b:\n    plugin: acme/a\n"+validPolicy, plugins)
		expectNoFindings(t, validateConfig("a"))
	})

	permissionTest := func(t *testing.T) {
		t.Helper()
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("permission bits do not stop this user from writing")
		}
	}
	lock := func(t *testing.T, dir string) {
		t.Helper()
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatalf("chmod: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	}
	t.Run("parent not writable", func(t *testing.T) {
		permissionTest(t)
		parent := filepath.Join(t.TempDir(), "locked")
		if err := os.Mkdir(parent, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		lock(t, parent)
		loadConfig(t, withDir(filepath.Join(parent, "results")), plugins)
		expectFinding(t, validateConfig(""), severityError, "write-directory", "is not writable")
	})
	t.Run("target directory not writable", func(t *testing.T) {
		// Left behind by a run as another user, such as root in a container.
		permissionTest(t)
		dir := t.TempDir()
		targetDir := filepath.Join(dir, "a")
		if err := os.Mkdir(targetDir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		lock(t, targetDir)
		loadConfig(t, withDir(dir), plugins)
		expectFinding(t, validateConfig(""), severityError, "targets.a.write-directory", targetDir+" is not writable")
	})
	t.Run("write directory cannot be searched", func(t *testing.T) {
		// Each target directory then fails to stat, but the cause is the
		// write directory, so it is reported once and not on each target.
		permissionTest(t)
		dir := t.TempDir()
		for _, name := range []string{"a", "b"} {
			if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
		}
		if err := os.Chmod(dir, 0o600); err != nil {
			t.Fatalf("chmod: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		loadConfig(t, withDir(dir)+"  b:\n    plugin: acme/a\n"+validPolicy, plugins)
		report := validateConfig("")
		expectFinding(t, report, severityError, "write-directory", "pvtr run cannot write its results to "+dir+": "+dir+" is not writable")
		if len(report.Findings) != 1 {
			t.Errorf("expected one write-directory finding, got:\n%s", messages(report))
		}
	})
	t.Run("writable target directory under a locked one", func(t *testing.T) {
		permissionTest(t)
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "a"), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		lock(t, dir)
		loadConfig(t, withDir(dir), plugins)
		expectNoFindings(t, validateConfig(""))
	})
}

func TestValidateConfig_LegacyServices(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})

	t.Run("services only", func(t *testing.T) {
		loadConfig(t, "services:\n  old:\n    plugin: acme/a\n"+validPolicy, plugins)
		report := validateConfig("")
		expectFinding(t, report, severityWarning, "services", "legacy name")
		if len(report.Findings) != 1 || strings.Join(report.Targets, ",") != "old" {
			t.Errorf("expected the services target to be checked and pass, got targets %v:\n%s", report.Targets, messages(report))
		}
	})

	t.Run("services ignored next to targets", func(t *testing.T) {
		// The services entry is broken, but the SDK never reads it, so only
		// the warning is reported.
		loadConfig(t, "targets:\n  new:\n    plugin: acme/a\n"+validPolicy+"services:\n  old:\n    plugin: acme/missing\n", plugins)
		report := validateConfig("")
		expectFinding(t, report, severityWarning, "services", "ignored because 'targets' is also set")
		if len(report.Findings) != 1 || strings.Join(report.Targets, ",") != "new" {
			t.Errorf("expected only the warning and target new, got targets %v:\n%s", report.Targets, messages(report))
		}
	})
}

func TestValidateConfig_PolicyCommas(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})
	targetWith := func(policy string) string {
		return "targets:\n  a:\n    plugin: acme/a\n    policy:\n" + policy
	}

	t.Run("target catalogs as one string", func(t *testing.T) {
		loadConfig(t, targetWith("      catalogs: \"osps-baseline, other\"\n      applicability: [maturity-1]\n"), plugins)
		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.a.policy.catalogs", `pvtr run reads this as "osps-baseline,", "other"`)
		expectFinding(t, report, severityError, "targets.a.policy.catalogs", "write it as a list: [osps-baseline, other]")
		if len(report.Findings) != 1 {
			t.Errorf("expected one finding, got:\n%s", messages(report))
		}
	})
	t.Run("target applicability without spaces", func(t *testing.T) {
		loadConfig(t, targetWith("      catalogs: [osps-baseline]\n      applicability: maturity-1,maturity-2\n"), plugins)
		expectFinding(t, validateConfig(""), severityError, "targets.a.policy.applicability", `reads this as "maturity-1,maturity-2"`)
	})
	t.Run("top-level policy", func(t *testing.T) {
		loadConfig(t, "policy:\n  catalogs: \"osps-baseline, other\"\n  applicability: [maturity-1]\ntargets:\n  a:\n    plugin: acme/a\n", plugins)
		expectFinding(t, validateConfig(""), severityError, "policy.catalogs", "write it as a list: [osps-baseline, other]")
	})
	t.Run("lists and space-separated strings", func(t *testing.T) {
		loadConfig(t, targetWith("      catalogs: [osps-baseline, other]\n      applicability: maturity-1 maturity-2\n"), plugins)
		expectNoFindings(t, validateConfig(""))
	})
}

func TestValidateConfig_PolicyBlankEntries(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})
	targetWith := func(policy string) string {
		return "targets:\n  a:\n    plugin: acme/a\n    policy:\n" + policy
	}

	t.Run("target catalogs all blank", func(t *testing.T) {
		for _, raw := range []string{`[""]`, `["   "]`, `["", "  "]`} {
			t.Run(raw, func(t *testing.T) {
				loadConfig(t, targetWith("      catalogs: "+raw+"\n      applicability: [maturity-1]\n"), plugins)
				report := validateConfig("")
				expectFinding(t, report, severityError, "targets.a.policy.catalogs", "all entries are blank, so pvtr run finds nothing to match")
				if len(report.Findings) != 1 {
					t.Errorf("expected 1 finding, got:\n%s", messages(report))
				}
			})
		}
	})
	t.Run("target applicability all blank", func(t *testing.T) {
		for _, raw := range []string{`[""]`, `["   "]`} {
			t.Run(raw, func(t *testing.T) {
				loadConfig(t, targetWith("      catalogs: [osps-baseline]\n      applicability: "+raw+"\n"), plugins)
				report := validateConfig("")
				expectFinding(t, report, severityError, "targets.a.policy.applicability", "all entries are blank, so pvtr run finds nothing to match")
				if len(report.Findings) != 1 {
					t.Errorf("expected 1 finding, got:\n%s", messages(report))
				}
			})
		}
	})
	t.Run("target catalogs mixed valid and blank", func(t *testing.T) {
		for _, tc := range []struct {
			raw, want string
		}{
			{`["osps-baseline", ""]`, "contains a blank entry that matches nothing in pvtr run"},
			{`["osps-baseline", "  ", ""]`, "contains 2 blank entries that match nothing in pvtr run"},
		} {
			t.Run(tc.raw, func(t *testing.T) {
				loadConfig(t, targetWith("      catalogs: "+tc.raw+"\n      applicability: [maturity-1]\n"), plugins)
				report := validateConfig("")
				expectFinding(t, report, severityWarning, "targets.a.policy.catalogs", tc.want)
				if report.count(severityError) != 0 || len(report.Findings) != 1 {
					t.Errorf("expected 1 warning and 0 errors, got:\n%s", messages(report))
				}
			})
		}
	})
	t.Run("target applicability mixed valid and blank", func(t *testing.T) {
		for _, raw := range []string{`["maturity-1", ""]`, `["maturity-1", "   "]`} {
			t.Run(raw, func(t *testing.T) {
				loadConfig(t, targetWith("      catalogs: [osps-baseline]\n      applicability: "+raw+"\n"), plugins)
				report := validateConfig("")
				expectFinding(t, report, severityWarning, "targets.a.policy.applicability", "contains a blank entry that matches nothing in pvtr run")
				if report.count(severityError) != 0 || len(report.Findings) != 1 {
					t.Errorf("expected 1 warning and 0 errors, got:\n%s", messages(report))
				}
			})
		}
	})
	t.Run("target all-blank overrides valid top-level policy", func(t *testing.T) {
		loadConfig(t, "policy:\n  catalogs: [osps-baseline]\n  applicability: [maturity-1]\ntargets:\n  a:\n    plugin: acme/a\n    policy:\n      catalogs: [\"\"]\n", plugins)
		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.a.policy.catalogs", "all entries are blank")
		if len(report.Findings) != 1 {
			t.Errorf("expected 1 finding, got:\n%s", messages(report))
		}
	})
	t.Run("top-level all-blank inherited by multiple targets reported once", func(t *testing.T) {
		loadConfig(t, "policy:\n  catalogs: [\"\"]\n  applicability: [maturity-1]\ntargets:\n  a:\n    plugin: acme/a\n  b:\n    plugin: acme/a\n", plugins)
		report := validateConfig("")
		expectFinding(t, report, severityError, "policy.catalogs", "all entries are blank")
		if len(report.Findings) != 1 {
			t.Errorf("expected 1 finding, got:\n%s", messages(report))
		}
	})
	t.Run("top-level mixed inherited reported once", func(t *testing.T) {
		loadConfig(t, "policy:\n  catalogs: [osps-baseline]\n  applicability: [\"maturity-1\", \"\"]\ntargets:\n  a:\n    plugin: acme/a\n  b:\n    plugin: acme/a\n", plugins)
		report := validateConfig("")
		expectFinding(t, report, severityWarning, "policy.applicability", "contains a blank entry")
		if report.count(severityError) != 0 || len(report.Findings) != 1 {
			t.Errorf("expected 1 warning and 0 errors, got:\n%s", messages(report))
		}
	})
	t.Run("top-level blank overridden by valid target", func(t *testing.T) {
		loadConfig(t, "policy:\n  catalogs: [\"\"]\n  applicability: [maturity-1]\ntargets:\n  a:\n    plugin: acme/a\n    policy:\n      catalogs: [osps-baseline]\n", plugins)
		expectNoFindings(t, validateConfig(""))
	})
}

func TestValidateConfig_TargetNameCase(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a", "acme/b@1.0.0": "b"})
	target := func(name, plugin string) string {
		return "  " + name + ":\n    plugin: " + plugin + "\n" + validPolicy
	}

	t.Run("two spellings", func(t *testing.T) {
		loadConfig(t, "targets:\n"+target("Repo", "acme/a")+target("repo", "acme/b"), plugins)
		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.repo", `"Repo" and "repo" differ only in case, so pvtr run reads them as one target`)
		if len(report.Findings) != 1 || strings.Join(report.Targets, ",") != "repo" {
			t.Errorf("expected one finding for target repo, got targets %v:\n%s", report.Targets, messages(report))
		}
	})
	t.Run("three spellings", func(t *testing.T) {
		loadConfig(t, "targets:\n"+target("REPO", "acme/a")+target("Repo", "acme/b")+target("repo", "acme/a"), plugins)
		expectFinding(t, validateConfig(""), severityError, "targets.repo", `"REPO" and "Repo" and "repo" differ only in case`)
	})
	t.Run("distinct names", func(t *testing.T) {
		loadConfig(t, "targets:\n"+target("RepoOne", "acme/a")+target("repo-two", "acme/b"), plugins)
		expectNoFindings(t, validateConfig(""))
	})
	t.Run("only the checked target", func(t *testing.T) {
		loadConfig(t, "targets:\n"+target("Repo", "acme/a")+target("repo", "acme/b")+target("other", "acme/a"), plugins)
		expectNoFindings(t, validateConfig("other"))
		expectFinding(t, validateConfig("REPO"), severityError, "targets.repo", "differ only in case")
	})
	t.Run("legacy services key", func(t *testing.T) {
		loadConfig(t, "services:\n"+target("Repo", "acme/a")+target("repo", "acme/b"), plugins)
		expectFinding(t, validateConfig(""), severityError, "services.repo", `"Repo" and "repo" differ only in case`)
	})
	t.Run("JSON config", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		path := filepath.Join(t.TempDir(), "config.json")
		policy := `"policy": {"catalogs": ["osps-baseline"], "applicability": ["maturity-1"]}`
		content := `{"targets": {"Repo": {"plugin": "acme/a", ` + policy + `}, "repo": {"plugin": "acme/b", ` + policy + `}}}`
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		viper.Set("config", path)
		command.ReadConfig()
		viper.Set("binaries-path", plugins)
		expectFinding(t, validateConfig(""), severityError, "targets.repo", `"Repo" and "repo" differ only in case`)
	})
}

func TestValidateConfig_TargetFilter(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})
	content := "targets:\n  good:\n    plugin: acme/a\n" + validPolicy + "  bad:\n    plugin: acme/missing\n" + validPolicy

	t.Run("checks only the named target, case-insensitively", func(t *testing.T) {
		loadConfig(t, content, plugins)
		report := validateConfig("GOOD")
		expectNoFindings(t, report)
		if strings.Join(report.Targets, ",") != "good" {
			t.Errorf("Targets = %v, want [good]", report.Targets)
		}
	})

	t.Run("unknown target lists the known ones", func(t *testing.T) {
		loadConfig(t, content, plugins)
		expectFinding(t, validateConfig("nope"), severityError, "", `target "nope" is not in the config; it has: bad, good`)
	})
}

func TestValidateConfig_PluginField(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})
	loadConfig(t, "targets:\n"+
		"  noplugin:\n"+validPolicy+
		"  placeholder:\n    plugin: <namespace>/<plugin_id>\n"+validPolicy+
		"  pinned:\n    plugin: acme/a@1.0.0\n"+validPolicy, plugins)

	report := validateConfig("")
	expectFinding(t, report, severityError, "targets.noplugin", "no plugin set")
	expectFinding(t, report, severityError, "targets.placeholder.plugin", "still the placeholder <namespace>/<plugin_id>")
	expectFinding(t, report, severityError, "targets.pinned.plugin", "use 'plugin: acme/a' and 'version: 1.0.0'")
	if len(report.Findings) != 3 {
		t.Errorf("expected exactly 3 findings, got:\n%s", messages(report))
	}
}

func TestValidateConfig_PluginInstallState(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{
		"acme/a@1.0.0":    "a/1/a",
		"acme/a@2.0.0":    "a/2/a",
		"acme/gone@1.0.0": "gone",
		"acme/dir@1.0.0":  "dirbin",
	}, "gone", "dirbin")
	if err := os.Mkdir(filepath.Join(plugins, "dirbin"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	loadConfig(t, "targets:\n"+
		"  latest:\n    plugin: acme/a\n"+validPolicy+
		"  pinned:\n    plugin: acme/a\n    version: v1.0.0\n"+validPolicy+
		"  wrongpin:\n    plugin: acme/a\n    version: 9.9.9\n"+validPolicy+
		"  absent:\n    plugin: acme/absent\n"+validPolicy+
		"  gone:\n    plugin: acme/gone\n"+validPolicy+
		"  dir:\n    plugin: acme/dir\n"+validPolicy, plugins)

	report := validateConfig("")
	expectFinding(t, report, severityError, "targets.wrongpin", "pvtr install acme/a@9.9.9")
	expectFinding(t, report, severityError, "targets.absent", "is not installed")
	expectFinding(t, report, severityError, "targets.absent", "pvtr install acme/absent")
	expectFinding(t, report, severityError, "targets.gone", "its binary")
	expectFinding(t, report, severityError, "targets.gone", "is missing; reinstall it with: pvtr install acme/gone@1.0.0")
	expectFinding(t, report, severityError, "targets.dir", "is a directory")
	if len(report.Findings) != 4 {
		t.Errorf("expected latest and pinned to pass and 4 findings, got:\n%s", messages(report))
	}
}

func TestValidateConfig_BinaryDigest(t *testing.T) {
	recorded := func(name, version, binaryPath, digest string) manifestPlugin {
		return manifestPlugin{Name: name, Version: version, BinaryPath: binaryPath, Coordinate: name, BinaryDigest: digest}
	}
	plugins := pluginsDirFrom(t, []manifestPlugin{
		recorded("acme/ok", "1.0.0", "ok", doctorBinaryDigest()),
		recorded("acme/changed", "1.0.0", "changed", "sha256:0000"),
		recorded("acme/old", "1.0.0", "old/1", "sha256:0000"),
		recorded("acme/old", "2.0.0", "old/2", doctorBinaryDigest()),
		recorded("acme/unrecorded", "1.0.0", "unrecorded", ""),
		{Name: "local/mine", Version: "local", BinaryPath: filepath.Join("local", "mine"), BinaryDigest: "sha256:0000"},
	})
	loadConfig(t, "targets:\n"+
		"  ok:\n    plugin: acme/ok\n"+validPolicy+
		"  changed:\n    plugin: acme/changed\n"+validPolicy+
		"  oldlatest:\n    plugin: acme/old\n"+validPolicy+
		"  oldpinned:\n    plugin: acme/old\n    version: v1.0.0\n"+validPolicy+
		"  unrecorded:\n    plugin: acme/unrecorded\n"+validPolicy+
		"  mine:\n    plugin: local/mine\n"+validPolicy, plugins)

	report := validateConfig("")
	expectFinding(t, report, severityError, "targets.changed", "acme/changed@1.0.0 binary at "+filepath.Join(plugins, "changed")+" does not match the digest recorded at install")
	expectFinding(t, report, severityError, "targets.changed", "reinstall it with `pvtr install acme/changed@1.0.0 --binaries-path "+plugins+"`")
	// Only the version pvtr run would start is checked: the latest one when
	// unpinned, the pinned one otherwise.
	expectFinding(t, report, severityError, "targets.oldpinned", "acme/old@1.0.0 binary")
	expectFinding(t, report, severityError, "targets.mine", "reinstall it from its original local binary")
	if len(report.Findings) != 3 {
		t.Errorf("expected ok, oldlatest and unrecorded to pass and 3 findings, got:\n%s", messages(report))
	}
}

func TestValidateConfig_UnreadableBinaryWithDigest(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix file permissions")
	}
	recorded := func(name, version, binaryPath, digest string) manifestPlugin {
		return manifestPlugin{Name: name, Version: version, BinaryPath: binaryPath, Coordinate: name, BinaryDigest: digest}
	}
	plugins := pluginsDirFrom(t, []manifestPlugin{
		recorded("acme/unreadable", "1.0.0", "unreadable", doctorBinaryDigest()),
		recorded("acme/unrecorded", "1.0.0", "unrecorded", ""),
	})
	for _, name := range []string{"unreadable", "unrecorded"} {
		p := filepath.Join(plugins, name)
		if err := os.Chmod(p, 0o111); err != nil {
			t.Fatalf("chmod %s: %v", name, err)
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
	}

	loadConfig(t, "targets:\n"+
		"  unreadable:\n    plugin: acme/unreadable\n"+validPolicy+
		"  unrecorded:\n    plugin: acme/unrecorded\n"+validPolicy, plugins)

	report := validateConfig("")
	expectFinding(t, report, severityError, "targets.unreadable", "cannot read the binary for plugin acme/unreadable")
	expectFinding(t, report, severityError, "targets.unreadable", "restore read permission or reinstall the plugin")
	if len(report.Findings) != 1 {
		t.Errorf("expected unrecorded execute-only binary to pass and only 1 finding, got:\n%s", messages(report))
	}
}

func TestValidateConfig_ExternalBinaryWithDigest(t *testing.T) {
	t.Run("tampered and matching symlinks outside binaries-path", func(t *testing.T) {
		outsideDir := t.TempDir()
		tamperedBin := filepath.Join(outsideDir, "tampered")
		if err := os.WriteFile(tamperedBin, []byte("#!/bin/sh\necho tampered\n"), 0o755); err != nil {
			t.Fatalf("write tampered bin: %v", err)
		}
		matchingBin := filepath.Join(outsideDir, "matching")
		if err := os.WriteFile(matchingBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatalf("write matching bin: %v", err)
		}

		plugins := pluginsDirFrom(t, []manifestPlugin{
			{Name: "acme/tampered", Version: "1.0.0", BinaryPath: "tampered", Coordinate: "acme/tampered", BinaryDigest: doctorBinaryDigest()},
			{Name: "local/tampered", Version: "local", BinaryPath: filepath.Join("local", "tampered"), BinaryDigest: doctorBinaryDigest()},
			{Name: "acme/matching", Version: "1.0.0", BinaryPath: "matching", Coordinate: "acme/matching", BinaryDigest: doctorBinaryDigest()},
		}, "tampered", filepath.Join("local", "tampered"), "matching")

		for linkRel, target := range map[string]string{
			"tampered":                         tamperedBin,
			filepath.Join("local", "tampered"): tamperedBin,
			"matching":                         matchingBin,
		} {
			link := filepath.Join(plugins, linkRel)
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatalf("mkdir parent: %v", err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("cannot create symlink: %v", err)
			}
		}

		loadConfig(t, "targets:\n"+
			"  tampered:\n    plugin: acme/tampered\n"+validPolicy+
			"  localtampered:\n    plugin: local/tampered\n"+validPolicy+
			"  matching:\n    plugin: acme/matching\n"+validPolicy, plugins)

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.tampered", "does not match the digest recorded at install")
		expectFinding(t, report, severityError, "targets.tampered", "reinstall it with `pvtr install acme/tampered@1.0.0 --binaries-path "+shellQuote(plugins)+"`")
		expectFinding(t, report, severityError, "targets.localtampered", "does not match the digest recorded at install")
		expectFinding(t, report, severityError, "targets.localtampered", "reinstall it from its original local binary")
		if len(report.Findings) != 2 {
			t.Errorf("expected matching symlink to pass and only 2 findings, got:\n%s", messages(report))
		}
	})

	t.Run("tampered non-local binaryPath outside binaries-path reports mismatch", func(t *testing.T) {
		plugins := pluginsDirWithExternalBinary(t, manifestPlugin{
			Name: "acme/outside", Version: "1.0.0", Coordinate: "acme/outside", BinaryDigest: doctorBinaryDigest(),
		}, "#!/bin/sh\necho tampered\n")
		loadConfig(t, "targets:\n  one:\n    plugin: acme/outside\n"+validPolicy, plugins)

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.one", "does not match the digest recorded at install")
		expectFinding(t, report, severityError, "targets.one", "reinstall it with `pvtr install acme/outside@1.0.0 --binaries-path "+shellQuote(plugins)+"`")
		if len(report.Findings) != 1 {
			t.Errorf("expected 1 finding, got:\n%s", messages(report))
		}
	})

	t.Run("execute-only binaries-path still detects tampered binary digest", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("requires Unix directory permissions")
		}
		plugins := pluginsDirFrom(t, []manifestPlugin{
			{Name: "acme/changed", Version: "1.0.0", BinaryPath: "changed", Coordinate: "acme/changed", BinaryDigest: "sha256:0000"},
		})
		if err := os.Chmod(plugins, 0o111); err != nil {
			t.Fatalf("chmod binaries-path: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(plugins, 0o755) })

		loadConfig(t, "targets:\n  one:\n    plugin: acme/changed\n"+validPolicy, plugins)

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.one", "does not match the digest recorded at install")
		if len(report.Findings) != 1 {
			t.Errorf("expected 1 finding, got:\n%s", messages(report))
		}
	})
}

// pluginsDirWithExternalBinary creates a plugins directory whose manifest entry
// points outside it via a relative path to a binary containing content.
func pluginsDirWithExternalBinary(t *testing.T, entry manifestPlugin, content string) string {
	t.Helper()
	outsideDir := t.TempDir()
	outsideBin := filepath.Join(outsideDir, "outside")
	if err := os.WriteFile(outsideBin, []byte(content), 0o755); err != nil {
		t.Fatalf("write outside bin: %v", err)
	}
	plugins := t.TempDir()
	rel, err := filepath.Rel(plugins, outsideBin)
	if err != nil {
		t.Fatalf("rel path: %v", err)
	}
	entry.BinaryPath = rel
	data, err := json.Marshal(map[string]any{
		"plugins": map[string]manifestPlugin{
			entry.Name + "@" + entry.Version: entry,
		},
	})
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	writeManifest(t, plugins, string(data))
	return plugins
}

func TestValidateConfig_ReinstallSuggestions(t *testing.T) {
	t.Run("local plugin with missing binary", func(t *testing.T) {
		plugins := pluginsDirFrom(t, []manifestPlugin{
			{Name: "local/myplugin", Version: "local", BinaryPath: filepath.Join("local", "myplugin")},
		}, filepath.Join("local", "myplugin"))
		loadConfig(t, "targets:\n  one:\n    plugin: local/myplugin\n"+validPolicy, plugins)

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.one", "recover or rebuild the binary")
		expectFinding(t, report, severityError, "targets.one", "pvtr install --local <path-to-binary>")
		expectFinding(t, report, severityError, "targets.one", `the file must be named "myplugin"`)
		if strings.Contains(messages(report), "pvtr install local/myplugin") {
			t.Errorf("must not suggest invalid reserved-namespace install command:\n%s", messages(report))
		}
	})

	t.Run("registry plugin with missing binary", func(t *testing.T) {
		plugins := pluginsDirWith(t, map[string]string{"acme/gone@1.0.0": "gone"}, "gone")
		loadConfig(t, "targets:\n  one:\n    plugin: acme/gone\n"+validPolicy, plugins)

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.one", "is missing; reinstall it with: pvtr install acme/gone@1.0.0")
		if strings.Contains(messages(report), "update plugin:") {
			t.Errorf("must not ask to update plugin: when Name matches Coordinate:\n%s", messages(report))
		}
	})

	t.Run("registry plugin whose name differs from coordinate", func(t *testing.T) {
		plugins := pluginsDirFrom(t, []manifestPlugin{
			{
				Name:       "ossf/pvtr-github-repo-scanner",
				Version:    "0.2.0",
				BinaryPath: "scanner",
				Coordinate: "openssf/github-repo",
			},
		}, "scanner")
		loadConfig(t, "targets:\n  one:\n    plugin: ossf/pvtr-github-repo-scanner\n"+validPolicy, plugins)

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.one", "reinstall it with: pvtr install openssf/github-repo@0.2.0 --binaries-path "+shellQuote(plugins)+", and update plugin: in your config to openssf/github-repo")
		if strings.Contains(messages(report), "pvtr install ossf/pvtr-github-repo-scanner") {
			t.Errorf("must suggest recorded coordinate instead of manifest name:\n%s", messages(report))
		}
	})

	t.Run("registry plugin with coordinate and empty version", func(t *testing.T) {
		plugins := pluginsDirFrom(t, []manifestPlugin{
			{
				Name:       "acme/scanner",
				Version:    "",
				BinaryPath: "scanner",
				Coordinate: "acme/scanner",
			},
		}, "scanner")
		loadConfig(t, "targets:\n  one:\n    plugin: acme/scanner\n"+validPolicy, plugins)

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.one", "reinstall it with: pvtr install acme/scanner")
		if strings.Contains(messages(report), "acme/scanner@") {
			t.Errorf("must not append empty version:\n%s", messages(report))
		}
	})

	t.Run("legacy non-registry plugin with empty coordinate", func(t *testing.T) {
		plugins := pluginsDirFrom(t, []manifestPlugin{
			{Name: "acme/legacy", Version: "0.9.0", BinaryPath: "legacy"},
		}, "legacy")
		loadConfig(t, "targets:\n  one:\n    plugin: acme/legacy\n"+validPolicy, plugins)

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.one", "reinstall a replacement from grc.store")
		expectFinding(t, report, severityError, "targets.one", "update plugin: in your config to match the newly installed name")
		if strings.Contains(messages(report), "pvtr install acme/legacy") {
			t.Errorf("must not guess a registry coordinate when coordinate is empty:\n%s", messages(report))
		}
		if strings.Contains(messages(report), "recover or rebuild the binary") || strings.Contains(messages(report), "the file must be named") {
			t.Errorf("must not imply --local preserves non-local name acme/legacy:\n%s", messages(report))
		}
	})

	t.Run("uninstalled local plugin with autoinstall off", func(t *testing.T) {
		loadConfig(t, "autoinstall: false\ntargets:\n  one:\n    plugin: local/missing\n"+validPolicy, t.TempDir())

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.one", "pvtr install --local <path-to-binary>")
		expectFinding(t, report, severityError, "targets.one", `the file must be named "missing"`)
		if strings.Contains(messages(report), "pvtr install local/missing") {
			t.Errorf("must not suggest invalid reserved-namespace install command:\n%s", messages(report))
		}
	})

	t.Run("uninstalled bare-name plugin does not suggest pvtr install", func(t *testing.T) {
		loadConfig(t, "autoinstall: false\ntargets:\n  one:\n    plugin: bareplugin\n"+validPolicy, t.TempDir())

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.one", "is not installed")
		if strings.Contains(messages(report), "pvtr install") {
			t.Errorf("must not suggest pvtr install for an invalid coordinate:\n%s", messages(report))
		}
	})

	t.Run("malformed local plugin references do not emit misleading filename hints", func(t *testing.T) {
		for _, plugin := range []string{
			"local/",
			"local/   ",
			"local/foo/bar",
			`local/foo\bar`,
			`local\myplugin`,
			"Local/myplugin",
			"LOCAL/myplugin",
			" local/myplugin ",
			"local/ myplugin",
			"local/my plugin",
			"local/.",
			"local/..",
			"local/.hidden",
			"local/-bad",
			"local/_bad",
		} {
			t.Run(plugin, func(t *testing.T) {
				if name, ok := localBinaryName(plugin); ok {
					t.Errorf("localBinaryName(%q) = (%q, true), want false", plugin, name)
				}
				loadConfig(t, "autoinstall: false\ntargets:\n  one:\n    plugin: "+strconv.Quote(plugin)+"\n"+validPolicy, t.TempDir())
				valMsg := messages(validateConfig(""))
				if strings.Contains(valMsg, "pvtr install --local") || strings.Contains(valMsg, "the file must be named") {
					t.Errorf("must not suggest --local filename hint for malformed local reference %q:\n%s", plugin, valMsg)
				}
			})
		}
		if name, ok := localBinaryName("local/my.plugin_1-0"); !ok || name != "my.plugin_1-0" {
			t.Errorf("localBinaryName(valid) = (%q, %v), want (%q, true)", name, ok, "my.plugin_1-0")
		}
	})

	t.Run("require-signed-plugins refusal does not append install hint", func(t *testing.T) {
		plugins := pluginsDirFrom(t, []manifestPlugin{
			{Name: "local/mine", Version: "local", BinaryPath: filepath.Join("local", "mine")},
			{
				Name:           "acme/old",
				Version:        "1.0.0",
				BinaryPath:     "old",
				Coordinate:     "acme/old",
				IndexDigest:    "sha256:index",
				SignerIdentity: "keyless:test",
			},
		})
		loadConfig(t, "require-signed-plugins: true\ntargets:\n  loc:\n    plugin: local/mine\n"+validPolicy+"  old:\n    plugin: acme/old\n"+validPolicy, plugins)

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.loc", "is not signed")
		expectFinding(t, report, severityError, "targets.old", "has no recorded binary digest")
		if strings.Contains(messages(report), "; install it with:") || strings.Contains(messages(report), "--local") {
			t.Errorf("must not append an install hint when require-signed-plugins refuses a plugin:\n%s", messages(report))
		}
	})

	t.Run("unreadable manifest does not append install hint", func(t *testing.T) {
		dir := t.TempDir()
		writeManifest(t, dir, "{not json")
		loadConfig(t, "autoinstall: false\ntargets:\n  one:\n    plugin: acme/a\n"+validPolicy, dir)

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.one", "loading plugin manifest")
		if strings.Contains(messages(report), "; install it with:") {
			t.Errorf("must not append an install hint when plugins.json fails to load:\n%s", messages(report))
		}
	})

	t.Run("pinned version of multi-version registry plugin with missing binary", func(t *testing.T) {
		plugins := pluginsDirFrom(t, []manifestPlugin{
			{Name: "acme/a", Version: "1.0.0", BinaryPath: "a/1/a", Coordinate: "acme/a"},
			{Name: "acme/a", Version: "2.0.0", BinaryPath: "a/2/a", Coordinate: "acme/a"},
		}, "a/1/a")
		loadConfig(t, "targets:\n  one:\n    plugin: acme/a\n    version: v1.0.0\n"+validPolicy, plugins)

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.one", "reinstall it with: pvtr install acme/a@1.0.0")
	})

	t.Run("missingBinaryHint keeps the selected hub", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		viper.Set("hub-url", "https://mirror.example.invalid")
		dir := pluginsDirFrom(t, []manifestPlugin{
			{Name: "acme/a", Version: "1.0.0", BinaryPath: "a", Coordinate: "acme/a"},
		}, "a")

		hint := missingBinaryHint(dir, "acme/a", "1.0.0", filepath.Join(dir, "a"), false)
		want := "reinstall it with: pvtr install acme/a@1.0.0 --binaries-path " + shellQuote(dir) + " --hub-url https://mirror.example.invalid"
		if !strings.Contains(hint, want) {
			t.Errorf("missingBinaryHint() = %q, want it to contain %q", hint, want)
		}
	})

	t.Run("missingBinaryHint never prints hub credentials", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		viper.Set("hub-url", "https://user:token@mirror.example.invalid")
		dir := pluginsDirFrom(t, []manifestPlugin{
			{Name: "acme/a", Version: "1.0.0", BinaryPath: "a", Coordinate: "acme/a"},
		}, "a")

		hint := missingBinaryHint(dir, "acme/a", "1.0.0", filepath.Join(dir, "a"), false)
		if strings.Contains(hint, "token") {
			t.Errorf("missingBinaryHint() printed the hub credentials: %q", hint)
		}
		if want := "--hub-url <your hub URL>"; !strings.Contains(hint, want) {
			t.Errorf("missingBinaryHint() = %q, want it to contain %q", hint, want)
		}
	})

	t.Run("reinstall hints never print a hub path", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		viper.Set("hub-url", "https://mirror.example.invalid/team-a")
		dir := pluginsDirFrom(t, []manifestPlugin{
			{Name: "acme/a", Version: "1.0.0", BinaryPath: "a", Coordinate: "acme/a"},
		}, "a")

		for name, hint := range map[string]string{
			"missingBinaryHint":           missingBinaryHint(dir, "acme/a", "1.0.0", filepath.Join(dir, "a"), false),
			"digestMismatchReinstallHint": digestMismatchReinstallHint(dir, manifestPlugin{Coordinate: "acme/a", Version: "1.0.0"}),
			"missingPluginInstallHint":    missingPluginInstallHint("acme/a", "1.0.0", dir, false),
		} {
			if strings.Contains(hint, "team-a") {
				t.Errorf("%s() printed the hub path: %q", name, hint)
			}
			if want := "--hub-url <your hub URL>"; !strings.Contains(hint, want) {
				t.Errorf("%s() = %q, want it to contain %q", name, hint, want)
			}
		}
	})

	t.Run("reinstall hints keep a hub with a root or empty path", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		for _, hub := range []string{"https://mirror.example.invalid", "https://mirror.example.invalid/"} {
			viper.Set("hub-url", hub)
			dir := pluginsDirFrom(t, []manifestPlugin{
				{Name: "acme/a", Version: "1.0.0", BinaryPath: "a", Coordinate: "acme/a"},
			}, "a")
			// harness.HubURL trims a trailing slash, so both print the same.
			want := "--hub-url https://mirror.example.invalid"
			if hint := missingBinaryHint(dir, "acme/a", "1.0.0", filepath.Join(dir, "a"), false); !strings.Contains(hint, want) {
				t.Errorf("missingBinaryHint() = %q, want it to contain %q", hint, want)
			}
			if hint := digestMismatchReinstallHint(dir, manifestPlugin{Coordinate: "acme/a", Version: "1.0.0"}); !strings.Contains(hint, want) {
				t.Errorf("digestMismatchReinstallHint() = %q, want it to contain %q", hint, want)
			}
		}
	})

	t.Run("reinstall hints quote a plugin reference from plugins.json", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		viper.Reset()
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		coord := "acme/a;touch $(pwned) `x`"
		dir := pluginsDirFrom(t, []manifestPlugin{
			{Name: coord, Version: "1.0.0", BinaryPath: "a", Coordinate: coord},
		}, "a")
		quoted := "'acme/a;touch $(pwned) `x`@1.0.0'"

		if hint, want := missingBinaryHint(dir, coord, "1.0.0", filepath.Join(dir, "a"), false), "pvtr install "+quoted; !strings.Contains(hint, want) {
			t.Errorf("missingBinaryHint() = %q, want it to contain %q", hint, want)
		}
		if hint, want := digestMismatchReinstallHint(defaultBinariesPath(), manifestPlugin{Coordinate: coord, Version: "1.0.0"}), "reinstall it with `pvtr install "+quoted+"`"; hint != want {
			t.Errorf("digestMismatchReinstallHint() = %q, want %q", hint, want)
		}
		// A single quote in the version must not end the quoting early.
		if hint, want := digestMismatchReinstallHint(defaultBinariesPath(), manifestPlugin{Coordinate: "acme/a", Version: "1.0.0'; id; '"}), `pvtr install 'acme/a@1.0.0'\''; id; '\'''`; !strings.Contains(hint, want) {
			t.Errorf("digestMismatchReinstallHint() = %q, want it to contain %q", hint, want)
		}
	})

	t.Run("digestMismatchReinstallHint keeps binaries-path, selected hub, and omits trailing @", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		viper.Reset()
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		dir := t.TempDir()

		viper.Set("hub-url", "https://mirror.example.invalid")
		got := digestMismatchReinstallHint(dir, manifestPlugin{Coordinate: "acme/a", Version: "1.0.0"})
		want := "reinstall it with `pvtr install acme/a@1.0.0 --binaries-path " + shellQuote(dir) + " --hub-url https://mirror.example.invalid`"
		if got != want {
			t.Errorf("digestMismatchReinstallHint() = %q, want %q", got, want)
		}

		// Empty version must not leave a dangling '@' suffix.
		gotNoVer := digestMismatchReinstallHint(defaultBinariesPath(), manifestPlugin{Coordinate: "acme/a"})
		wantNoVer := "reinstall it with `pvtr install acme/a --hub-url https://mirror.example.invalid`"
		if gotNoVer != wantNoVer {
			t.Errorf("digestMismatchReinstallHint(empty version) = %q, want %q", gotNoVer, wantNoVer)
		}

		// Credentials in hub-url are redacted.
		viper.Set("hub-url", "https://user:secret@mirror.example.invalid")
		gotCreds := digestMismatchReinstallHint(dir, manifestPlugin{Coordinate: "acme/a", Version: "1.0.0"})
		if strings.Contains(gotCreds, "secret") {
			t.Errorf("digestMismatchReinstallHint() leaked hub credentials: %q", gotCreds)
		}
		if !strings.Contains(gotCreds, "--hub-url <your hub URL>") {
			t.Errorf("digestMismatchReinstallHint() = %q, want redacted hub flag", gotCreds)
		}

		// Control characters in binaries-path are stripped.
		gotCtrl := digestMismatchReinstallHint(dir+"\x1b[2J\n", manifestPlugin{Coordinate: "acme/a", Version: "1.0.0"})
		if strings.ContainsAny(gotCtrl, "\x1b\r\n\t") {
			t.Errorf("digestMismatchReinstallHint() kept control runes: %q", gotCtrl)
		}
	})

	t.Run("missingBinaryHint keeps --hub-url for local installs", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		viper.Set("hub-url", "https://mirror.example.invalid")
		dir := pluginsDirFrom(t, []manifestPlugin{
			{Name: "local/myplugin", Version: "local", BinaryPath: filepath.Join("local", "myplugin")},
			{Name: "legacy/plugin", Version: "1.0.0", BinaryPath: filepath.Join("legacy", "plugin")},
		}, filepath.Join("local", "myplugin"), filepath.Join("legacy", "plugin"))

		wantLocal := "pvtr install --local <path-to-binary> --binaries-path " + shellQuote(dir) + " --hub-url https://mirror.example.invalid"
		localHint := missingBinaryHint(dir, "local/myplugin", "local", filepath.Join(dir, "local", "myplugin"), false)
		if !strings.Contains(localHint, wantLocal) {
			t.Errorf("local reinstall hint should keep --hub-url, want %q in %q", wantLocal, localHint)
		}

		legacyHint := missingBinaryHint(dir, "legacy/plugin", "1.0.0", filepath.Join(dir, "legacy", "plugin"), false)
		wantRegistry := "pvtr install <namespace>/<plugin_id> --binaries-path " + shellQuote(dir) + " --hub-url https://mirror.example.invalid"
		if !strings.Contains(legacyHint, wantRegistry) {
			t.Errorf("legacy grc.store hint should keep --hub-url, want %q in %q", wantRegistry, legacyHint)
		}
		if !strings.Contains(legacyHint, wantLocal+")") {
			t.Errorf("legacy --local hint should keep --hub-url, want %q in %q", wantLocal+")", legacyHint)
		}
	})

	t.Run("missingBinaryHint handles unreadable manifest safely", func(t *testing.T) {
		dir := t.TempDir()
		writeManifest(t, dir, "{not json")
		for _, requireSigned := range []bool{false, true} {
			hint := missingBinaryHint(dir, "acme/a", "1.0.0", filepath.Join(dir, "a"), requireSigned)
			if strings.Contains(hint, "pvtr install ") {
				t.Errorf("must not guess an install command when manifest fails to load (requireSigned=%v), got: %q", requireSigned, hint)
			}
			if requireSigned && strings.Contains(hint, "local binary") {
				t.Errorf("must not suggest local binary when requireSigned is true, got: %q", hint)
			}
		}
	})

	t.Run("require-signed-plugins suppresses local hints while preserving grc.store hints", func(t *testing.T) {
		t.Run("missing local plugin omits --local hint", func(t *testing.T) {
			loadConfig(t, "require-signed-plugins: true\nautoinstall: false\ntargets:\n  one:\n    plugin: local/missing\n"+validPolicy, t.TempDir())

			report := validateConfig("")
			expectFinding(t, report, severityError, "targets.one", "is not installed")
			if strings.Contains(messages(report), "--local") || strings.Contains(messages(report), "; install it with:") || strings.Contains(messages(report), "the file must be named") {
				t.Errorf("must not suggest --local when require-signed-plugins is true:\n%s", messages(report))
			}
		})

		t.Run("existing local manifest entry with missing binary omits --local hint", func(t *testing.T) {
			plugins := pluginsDirFrom(t, []manifestPlugin{
				{Name: "local/unsigned", Version: "local", BinaryPath: filepath.Join("local", "unsigned")},
				{
					Name:           "local/marked",
					Version:        "local",
					BinaryPath:     filepath.Join("local", "marked"),
					IndexDigest:    "sha256:index",
					SignerIdentity: "keyless:test",
					BinaryDigest:   "sha256:binary",
				},
			}, filepath.Join("local", "unsigned"), filepath.Join("local", "marked"))
			loadConfig(t, "require-signed-plugins: true\ntargets:\n  unsigned:\n    plugin: local/unsigned\n"+validPolicy+"  marked:\n    plugin: local/marked\n"+validPolicy, plugins)

			report := validateConfig("")
			expectFinding(t, report, severityError, "targets.unsigned", "is not signed")
			expectFinding(t, report, severityError, "targets.marked", "reinstall a replacement from grc.store (pvtr install <namespace>/<plugin_id> --binaries-path "+shellQuote(plugins)+")")
			expectFinding(t, report, severityError, "targets.marked", "update plugin: in your config to match the newly installed name")
			if strings.Contains(messages(report), "--local") || strings.Contains(messages(report), "recover or rebuild") {
				t.Errorf("must not suggest --local recovery when require-signed-plugins is true:\n%s", messages(report))
			}
		})

		t.Run("legacy empty-coordinate entry omits local-binary alternative", func(t *testing.T) {
			plugins := pluginsDirFrom(t, []manifestPlugin{
				{
					Name:           "acme/legacy",
					Version:        "0.9.0",
					BinaryPath:     "legacy",
					IndexDigest:    "sha256:index",
					SignerIdentity: "keyless:test",
					BinaryDigest:   "sha256:binary",
				},
			}, "legacy")
			loadConfig(t, "require-signed-plugins: true\ntargets:\n  one:\n    plugin: acme/legacy\n"+validPolicy, plugins)

			report := validateConfig("")
			expectFinding(t, report, severityError, "targets.one", "reinstall a replacement from grc.store (pvtr install <namespace>/<plugin_id> --binaries-path "+shellQuote(plugins)+")")
			expectFinding(t, report, severityError, "targets.one", "update plugin: in your config to match the newly installed name")
			if strings.Contains(messages(report), "--local") || strings.Contains(messages(report), "local binary") {
				t.Errorf("must not offer local binary alternative when require-signed-plugins is true:\n%s", messages(report))
			}
		})

		t.Run("registry plugins retain valid install and reinstall hints", func(t *testing.T) {
			plugins := pluginsDirFrom(t, []manifestPlugin{
				{
					Name:           "acme/gone",
					Version:        "1.0.0",
					BinaryPath:     "gone",
					Coordinate:     "acme/gone",
					IndexDigest:    "sha256:index",
					SignerIdentity: "keyless:test",
					BinaryDigest:   "sha256:binary",
				},
			}, "gone")
			loadConfig(t, "require-signed-plugins: true\nautoinstall: false\ntargets:\n  absent:\n    plugin: acme/absent\n"+validPolicy+"  gone:\n    plugin: acme/gone\n"+validPolicy, plugins)

			report := validateConfig("")
			expectFinding(t, report, severityError, "targets.absent", "; install it with: pvtr install acme/absent")
			expectFinding(t, report, severityError, "targets.gone", "is missing; reinstall it with: pvtr install acme/gone@1.0.0")
		})
	})
}

// The install commands validate suggests must install into the
// binaries-path it checked, or following them leaves the plugin missing
// there. A plain pvtr install uses the default directory.
func TestValidateConfig_InstallHintsUseCheckedBinariesPath(t *testing.T) {
	// A directory with a space shows the option is quoted for a shell.
	spaced := func(t *testing.T, dir string) string {
		t.Helper()
		moved := filepath.Join(t.TempDir(), "my plugins")
		if err := os.Rename(dir, moved); err != nil {
			t.Fatalf("rename: %v", err)
		}
		return moved
	}
	plugins := spaced(t, pluginsDirFrom(t, []manifestPlugin{
		{Name: "acme/gone", Version: "1.0.0", BinaryPath: "gone", Coordinate: "acme/gone"},
		{Name: "local/lost", Version: "local", BinaryPath: filepath.Join("local", "lost")},
		// A legacy entry with no recorded coordinate.
		{Name: "acme/old", Version: "0.9.0", BinaryPath: "old"},
	}, "gone", filepath.Join("local", "lost"), "old"))
	loadConfig(t, "targets:\n"+
		"  absent:\n    plugin: acme/absent\n    version: 1.2.0\n"+validPolicy+
		"  mine:\n    plugin: local/mine\n"+validPolicy+
		"  gone:\n    plugin: acme/gone\n"+validPolicy+
		"  lost:\n    plugin: local/lost\n"+validPolicy+
		"  old:\n    plugin: acme/old\n"+validPolicy, plugins)
	option := " --binaries-path '" + plugins + "'"

	report := validateConfig("")
	expectFinding(t, report, severityError, "targets.absent", "; install it with: pvtr install acme/absent@1.2.0"+option)
	expectFinding(t, report, severityError, "targets.mine", `; install it with: pvtr install --local <path-to-binary>`+option+` (the file must be named "mine")`)
	expectFinding(t, report, severityError, "targets.gone", "is missing; reinstall it with: pvtr install acme/gone@1.0.0"+option)
	expectFinding(t, report, severityError, "targets.lost", `reinstall it with: pvtr install --local <path-to-binary>`+option+` (the file must be named "lost")`)
	expectFinding(t, report, severityError, "targets.old", "reinstall a replacement from grc.store (pvtr install <namespace>/<plugin_id>"+option+") or as a local binary (pvtr install --local <path-to-binary>"+option+")")
	if len(report.Findings) != 5 {
		t.Errorf("expected 5 findings, got:\n%s", messages(report))
	}

	// Two targets with no plugin installed, for the default-directory cases.
	const missingTargets = "targets:\n  absent:\n    plugin: acme/absent\n" + validPolicy +
		"  mine:\n    plugin: local/mine\n" + validPolicy
	// defaultSetup gives the test its own HOME, so the default directory is
	// empty, and a working directory with config.yml holding content, which
	// pvtr finds on its own, as a plain pvtr install would.
	defaultSetup := func(t *testing.T, content string) {
		t.Helper()
		t.Cleanup(viper.Reset)
		viper.Reset()
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		t.Chdir(t.TempDir())
		if err := os.WriteFile("config.yml", []byte(content), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		command.ReadConfig()
		viper.SetDefault("write-directory", filepath.Join(t.TempDir(), "results"))
	}

	t.Run("the default directory needs no option", func(t *testing.T) {
		defaultSetup(t, missingTargets)

		report := validateConfig("")
		for _, f := range report.Findings {
			if f.Scope == "targets.absent" && !strings.HasSuffix(f.Message, "; install it with: pvtr install acme/absent") {
				t.Errorf("want the plain install command at the end, got: %q", f.Message)
			}
		}
		expectFinding(t, report, severityError, "targets.mine", `; install it with: pvtr install --local <path-to-binary> (the file must be named "mine")`)
		if strings.Contains(messages(report), "--binaries-path") {
			t.Errorf("must not add --binaries-path for the default directory:\n%s", messages(report))
		}
	})

	// With --config, the directory checked can be the default while
	// ./config.yml, which a plain pvtr install reads, names another one.
	t.Run("the default directory with --config is named", func(t *testing.T) {
		defaultSetup(t, "binaries-path: elsewhere\n")
		other := filepath.Join(t.TempDir(), "other.yml")
		if err := os.WriteFile(other, []byte(missingTargets), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		viper.Reset()
		viper.Set("config", other)
		command.ReadConfig()
		viper.SetDefault("write-directory", filepath.Join(t.TempDir(), "results"))

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.absent", "; install it with: pvtr install acme/absent --binaries-path "+shellQuote(defaultBinariesPath()))
	})

	// -b set to the default overrides a binaries-path in ./config.yml, which
	// a plain pvtr install would follow.
	t.Run("the default directory set explicitly is named", func(t *testing.T) {
		defaultSetup(t, "binaries-path: elsewhere\n"+missingTargets)
		viper.Set("binaries-path", defaultBinariesPath())

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.mine", "; install it with: pvtr install --local <path-to-binary> --binaries-path "+shellQuote(defaultBinariesPath())+` (the file must be named "mine")`)
	})
}

func TestBinariesPathOption(t *testing.T) {
	t.Cleanup(viper.Reset)
	viper.Reset()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	def := defaultBinariesPath()
	for _, tc := range []struct{ dir, want string }{
		{"", ""},
		{def, ""},
		{def + string(filepath.Separator), ""},
		{"plugins", " --binaries-path plugins"},
		{"./my plugins", " --binaries-path './my plugins'"},
		{"it's", ` --binaries-path 'it'\''s'`},
	} {
		if got := binariesPathOption(tc.dir); got != tc.want {
			t.Errorf("binariesPathOption(%q) = %q, want %q", tc.dir, got, tc.want)
		}
	}

	// A plain pvtr install may not land in the default directory when
	// --config or binaries-path chose it, so it is named then.
	for _, key := range []string{"config", "binaries-path"} {
		viper.Reset()
		viper.Set(key, def)
		if got, want := binariesPathOption(def), " --binaries-path "+shellQuote(def); got != want {
			t.Errorf("with %s set: binariesPathOption(default) = %q, want %q", key, got, want)
		}
	}
}

func TestValidateConfig_AutoInstall(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/gone@1.0.0": "gone"}, "gone")
	targets := "targets:\n  absent:\n    plugin: acme/absent\n" + validPolicy + "  gone:\n    plugin: acme/gone\n" + validPolicy

	check := func(t *testing.T) {
		t.Helper()
		report := validateConfig("")
		expectFinding(t, report, severityWarning, "targets.absent", "pvtr run will install it first because autoinstall is on")
		// autoinstall only installs plugins missing from plugins.json; a
		// listed plugin whose binary is gone still fails the run.
		expectFinding(t, report, severityError, "targets.gone", "is missing")
		if len(report.Findings) != 2 {
			t.Errorf("expected one warning and one error, got:\n%s", messages(report))
		}
	}

	t.Run("from the config", func(t *testing.T) {
		loadConfig(t, "autoinstall: true\n"+targets, plugins)
		check(t)
	})

	t.Run("from PVTR_AUTOINSTALL", func(t *testing.T) {
		t.Setenv("PVTR_AUTOINSTALL", "true")
		loadConfig(t, targets, plugins)
		check(t)
	})

	t.Run("off", func(t *testing.T) {
		loadConfig(t, "autoinstall: false\n"+targets, plugins)
		expectFinding(t, validateConfig(""), severityError, "targets.absent", "pvtr install acme/absent")
	})

	// The preflight refuses these before it contacts grc.store, so pvtr run
	// fails on them even with autoinstall on.
	for name, c := range map[string]struct{ plugin, want string }{
		"bare name":         {"scanner", "is not a grc.store coordinate"},
		"reserved local":    {"local/foo", `namespace "local" is reserved`},
		"reserved catalogs": {"Catalogs/foo", `namespace "Catalogs" is reserved`},
		"invalid namespace": {"-acme/foo", "invalid namespace"},
		"invalid plugin id": {"acme/foo/bar", "invalid plugin id"},
		"empty plugin id":   {"acme/", "invalid plugin id"},
	} {
		t.Run(name, func(t *testing.T) {
			loadConfig(t, "autoinstall: true\ntargets:\n  one:\n    plugin: "+c.plugin+"\n"+validPolicy, t.TempDir())
			report := validateConfig("")
			expectFinding(t, report, severityError, "targets.one", c.want)
			expectFinding(t, report, severityError, "targets.one", "autoinstall cannot install it")
		})
	}

	t.Run("unreadable plugins.json", func(t *testing.T) {
		dir := t.TempDir()
		writeManifest(t, dir, "{not json")
		loadConfig(t, "autoinstall: true\ntargets:\n  one:\n    plugin: acme/absent\n"+validPolicy, dir)
		expectFinding(t, validateConfig(""), severityError, "targets.one", "cannot read plugins.json")
	})

	// A plugin that plugins.json lists but require-signed-plugins refuses is
	// not missing, so the preflight never reinstalls it: validate must report
	// the refusal as an error, not promise an autoinstall.
	t.Run("require-signed-plugins refusal is not an autoinstall", func(t *testing.T) {
		plugins := pluginsDirFrom(t, []manifestPlugin{
			{Name: "acme/unsigned", Version: "1.0.0", BinaryPath: "unsigned", Coordinate: "acme/unsigned"},
			{Name: "local/mine", Version: "local", BinaryPath: filepath.Join("local", "mine")},
		})
		loadConfig(t, "autoinstall: true\nrequire-signed-plugins: true\ntargets:\n"+
			"  hub:\n    plugin: acme/unsigned\n"+validPolicy+
			"  loc:\n    plugin: local/mine\n"+validPolicy, plugins)

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.hub", "is not signed")
		expectFinding(t, report, severityError, "targets.hub", "reinstall it with: pvtr install acme/unsigned@1.0.0 --binaries-path "+shellQuote(plugins))
		expectFinding(t, report, severityError, "targets.hub", "turn off require-signed-plugins")
		expectFinding(t, report, severityError, "targets.loc", "is not signed")
		expectFinding(t, report, severityError, "targets.loc", "reinstall a replacement from grc.store")
		expectFinding(t, report, severityError, "targets.loc", "update plugin: in your config to match the newly installed name")
		if strings.Contains(messages(report), "pvtr install local/mine") {
			t.Errorf("must not suggest pvtr install for a reserved local name:\n%s", messages(report))
		}
		if strings.Contains(messages(report), "will install it first") {
			t.Errorf("must not promise autoinstall for a plugin signing refused:\n%s", messages(report))
		}
	})

	// A refused entry with no recorded digest triggers an SDK error that
	// already names `pvtr install`, but without --binaries-path or --hub-url.
	// validate must still suggest its own command so a reinstall lands where
	// it was checked and uses the selected hub.
	t.Run("require-signed-plugins refusal with no digest includes reinstall flags", func(t *testing.T) {
		plugins := pluginsDirFrom(t, []manifestPlugin{{
			Name:           "acme/old",
			Version:        "1.0.0",
			BinaryPath:     "old",
			Coordinate:     "acme/old",
			IndexDigest:    "sha256:index",
			SignerIdentity: "keyless:test",
		}})
		loadConfig(t, "autoinstall: true\nrequire-signed-plugins: true\ntargets:\n"+
			"  old:\n    plugin: acme/old\n"+validPolicy, plugins)
		viper.Set("hub-url", "https://mirror.example.invalid")

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.old", "has no recorded binary digest")
		expectFinding(t, report, severityError, "targets.old",
			"reinstall it with: pvtr install acme/old@1.0.0 --binaries-path "+shellQuote(plugins)+" --hub-url https://mirror.example.invalid")
		expectFinding(t, report, severityError, "targets.old", "turn off require-signed-plugins")
	})
}

func TestValidateConfig_Policy(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})

	t.Run("empty policy", func(t *testing.T) {
		loadConfig(t, "targets:\n  a:\n    plugin: acme/a\n    policy:\n      catalogs: [osps-baseline]\n", plugins)
		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.a.policy.applicability", "empty")
		if len(report.Findings) != 1 {
			t.Errorf("expected only applicability to be reported, got:\n%s", messages(report))
		}
	})

	t.Run("falls back to the top-level policy", func(t *testing.T) {
		loadConfig(t, "policy:\n  catalogs: [osps-baseline]\n  applicability: [maturity-1]\ntargets:\n  a:\n    plugin: acme/a\n", plugins)
		expectNoFindings(t, validateConfig(""))
	})

	t.Run("top-level placeholder is reported once", func(t *testing.T) {
		loadConfig(t, "policy:\n  catalogs: [<catalog-id>]\n  applicability: [maturity-1]\ntargets:\n"+
			"  a:\n    plugin: acme/a\n  b:\n    plugin: acme/a\n", plugins)
		report := validateConfig("")
		expectFinding(t, report, severityError, "policy.catalogs[0]", "still the placeholder <catalog-id>")
		if len(report.Findings) != 1 {
			t.Errorf("expected one finding, got:\n%s", messages(report))
		}
	})
}

func TestValidateConfig_EffectivePolicyPlaceholders(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})

	t.Run("overridden global catalog", func(t *testing.T) {
		loadConfig(t, "policy:\n  catalogs: [<catalog-id>]\n  applicability: [maturity-1]\ntargets:\n"+
			"  a:\n    plugin: acme/a\n    policy:\n      catalogs: [osps-baseline]\n", plugins)
		expectNoFindings(t, validateConfig("a"))
	})

	t.Run("inherited global catalog", func(t *testing.T) {
		loadConfig(t, "policy:\n  catalogs: [<catalog-id>]\n  applicability: [maturity-1]\ntargets:\n"+
			"  a:\n    plugin: acme/a\n", plugins)
		report := validateConfig("a")
		expectFinding(t, report, severityError, "policy.catalogs[0]", "<catalog-id>")
	})

	t.Run("only the selected target overrides", func(t *testing.T) {
		loadConfig(t, "policy:\n  catalogs: [<catalog-id>]\n  applicability: [maturity-1]\ntargets:\n"+
			"  a:\n    plugin: acme/a\n    policy:\n      catalogs: [osps-baseline]\n"+
			"  b:\n    plugin: acme/a\n", plugins)
		expectNoFindings(t, validateConfig("a"))
		expectFinding(t, validateConfig("b"), severityError, "policy.catalogs[0]", "<catalog-id>")
	})

	t.Run("each policy field falls back independently", func(t *testing.T) {
		loadConfig(t, "policy:\n  catalogs: [<catalog-id>]\n  applicability: [<applicability>]\ntargets:\n"+
			"  a:\n    plugin: acme/a\n    policy:\n      catalogs: [osps-baseline]\n", plugins)
		report := validateConfig("a")
		expectFinding(t, report, severityError, "policy.applicability[0]", "<applicability>")
		for _, finding := range report.Findings {
			if finding.Scope == "policy.catalogs[0]" {
				t.Errorf("overridden catalog was reported: %+v", finding)
			}
		}
	})
}

func TestValidateConfig_Placeholders(t *testing.T) {
	loadConfig(t, "vars:\n  ai_api_key: <key>\ntargets:\n  a:\n    plugin: acme/a\n    version: <version>\n"+
		"    policy:\n      catalogs: [osps-baseline, <catalog-id>]\n      applicability: [maturity-1]\n"+
		"    vars:\n      owner: <github org or user>\n      repo: real-repo\n      nested:\n        list: [ok, <item>]\n      angle: a <b> c\n",
		t.TempDir())

	report := validateConfig("")
	expectFinding(t, report, severityError, "vars.ai_api_key", "<key>")
	expectFinding(t, report, severityError, "targets.a.version", "<version>")
	expectFinding(t, report, severityError, "targets.a.policy.catalogs[1]", "<catalog-id>")
	expectFinding(t, report, severityError, "targets.a.vars.owner", "<github org or user>")
	expectFinding(t, report, severityError, "targets.a.vars.nested.list[1]", "<item>")
	for _, f := range report.Findings {
		if strings.HasSuffix(f.Scope, ".repo") || strings.HasSuffix(f.Scope, ".angle") {
			t.Errorf("a real value was reported as a placeholder: %+v", f)
		}
	}
}

func TestValidateConfig_VarEnvOverrides(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})

	t.Run("PVTR_VARS replaces a top-level placeholder", func(t *testing.T) {
		t.Setenv("PVTR_VARS_TOKEN", "real")
		loadConfig(t, "vars:\n  token: <GitHub token>\ntargets:\n  a:\n    plugin: acme/a\n"+validPolicy, plugins)
		expectNoFindings(t, validateConfig(""))
	})

	t.Run("PVTR_VARS replaces a target placeholder", func(t *testing.T) {
		t.Setenv("PVTR_VARS_TOKEN", "real")
		loadConfig(t, "targets:\n  a:\n    plugin: acme/a\n"+validPolicy+"    vars:\n      token: <GitHub token>\n", plugins)
		expectNoFindings(t, validateConfig(""))
	})

	t.Run("names are normalized like the SDK's", func(t *testing.T) {
		t.Setenv("PVTR_TARGETS_MY_REPO_VARS_API_KEY", "real")
		loadConfig(t, "targets:\n  my-repo:\n    plugin: acme/a\n"+validPolicy+"    vars:\n      api-key: <key>\n", plugins)
		expectNoFindings(t, validateConfig(""))
	})

	t.Run("a target override covers only that target", func(t *testing.T) {
		t.Setenv("PVTR_TARGETS_A_VARS_TOKEN", "real")
		loadConfig(t, "vars:\n  token: <GitHub token>\ntargets:\n"+
			"  a:\n    plugin: acme/a\n"+validPolicy+
			"  b:\n    plugin: acme/a\n"+validPolicy+
			"  c:\n    plugin: acme/a\n"+validPolicy, plugins)
		report := validateConfig("")
		expectFinding(t, report, severityError, "vars.token", "<GitHub token>")
		if len(report.Findings) != 1 {
			t.Errorf("expected the shared placeholder once, for b and c, got:\n%s", messages(report))
		}
		if targetHasFindings(report, "a") {
			t.Errorf("target a has an override and should pass, got:\n%s", messages(report))
		}
		if !strings.Contains(validateConfigOutput(t, "a"), "ok: a") {
			t.Error("expected --target a to pass")
		}
	})

	t.Run("a target value wins over a top-level override's absence", func(t *testing.T) {
		loadConfig(t, "vars:\n  token: real\ntargets:\n  a:\n    plugin: acme/a\n"+validPolicy+"    vars:\n      token: <GitHub token>\n", plugins)
		expectFinding(t, validateConfig(""), severityError, "targets.a.vars.token", "<GitHub token>")
	})

	t.Run("legacy services prefix applies only under services", func(t *testing.T) {
		t.Setenv("PVTR_SERVICES_A_VARS_TOKEN", "real")
		loadConfig(t, "services:\n  a:\n    plugin: acme/a\n"+validPolicy+"    vars:\n      token: <t>\n", plugins)
		report := validateConfig("")
		if report.count(severityError) != 0 {
			t.Errorf("expected the services override to apply, got:\n%s", messages(report))
		}

		loadConfig(t, "targets:\n  a:\n    plugin: acme/a\n"+validPolicy+"    vars:\n      token: <t>\n", plugins)
		expectFinding(t, validateConfig(""), severityError, "targets.a.vars.token", "<t>")
	})

	t.Run("an override for another var does not count", func(t *testing.T) {
		t.Setenv("PVTR_VARS_TOKEN_OLD", "real")
		loadConfig(t, "vars:\n  token: <t>\ntargets:\n  a:\n    plugin: acme/a\n"+validPolicy, plugins)
		expectFinding(t, validateConfig(""), severityError, "vars.token", "<t>")
	})
}

// validateConfigOutput runs validateConfig scoped to target and returns the
// printed report.
func validateConfigOutput(t *testing.T, target string) string {
	t.Helper()
	var buf bytes.Buffer
	if err := writeValidationReport(&buf, validateConfig(target)); err != nil {
		t.Fatalf("write report: %v", err)
	}
	return buf.String()
}

func TestValidationTarget(t *testing.T) {
	t.Run("flag wins", func(t *testing.T) {
		t.Setenv("PVTR_TARGET", "env")
		loadConfig(t, "target: file\n", t.TempDir())
		if got := validationTarget("flag"); got != "flag" {
			t.Errorf("got %q, want flag", got)
		}
	})
	t.Run("PVTR_TARGET over the config", func(t *testing.T) {
		t.Setenv("PVTR_TARGET", "env")
		loadConfig(t, "target: file\n", t.TempDir())
		if got := validationTarget(""); got != "env" {
			t.Errorf("got %q, want env", got)
		}
	})
	t.Run("the config's target key", func(t *testing.T) {
		loadConfig(t, "target: file\n", t.TempDir())
		if got := validationTarget(""); got != "file" {
			t.Errorf("got %q, want file", got)
		}
	})
	t.Run("none set", func(t *testing.T) {
		loadConfig(t, "targets: {}\n", t.TempDir())
		if got := validationTarget(""); got != "" {
			t.Errorf("got %q, want empty", got)
		}
	})
}

func TestValidateConfig_InvalidTargetVersionPin(t *testing.T) {
	t.Run("autoinstall reports invalid version pin as error in validate and doctor", func(t *testing.T) {
		for _, ver := range []string{"1.0/bad", "1.0.0@extra", "../1.0", "-1.0"} {
			t.Run(ver, func(t *testing.T) {
				cfg := "autoinstall: true\ntargets:\n  one:\n    plugin: openssf/github-repo\n    version: " + ver + "\n" + validPolicy
				loadConfig(t, cfg, t.TempDir())

				report := validateConfig("")
				expectFinding(t, report, severityError, "targets.one", "autoinstall cannot install it")
				if report.count(severityWarning) != 0 {
					t.Errorf("expected no autoinstall warning, got:\n%s", messages(report))
				}

				check := doctorCheckConfig()
				if check.Status != doctorFail {
					t.Errorf("doctorCheckConfig() = %+v, want fail", check)
				}
			})
		}
	})

	t.Run("missing plugin hint omits pvtr install command when version pin is invalid", func(t *testing.T) {
		cfg := "targets:\n  one:\n    plugin: openssf/github-repo\n    version: 1.0/bad\n" + validPolicy
		loadConfig(t, cfg, t.TempDir())

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.one", "openssf/github-repo")
		for _, f := range report.Findings {
			if strings.Contains(f.Message, "pvtr install") {
				t.Errorf("unexpected install hint for invalid version pin: %q", f.Message)
			}
		}
	})

	t.Run("missing plugin hint includes pvtr install command when version pin is valid", func(t *testing.T) {
		cfg := "targets:\n  one:\n    plugin: openssf/github-repo\n    version: 1.4.0\n" + validPolicy
		loadConfig(t, cfg, t.TempDir())

		report := validateConfig("")
		expectFinding(t, report, severityError, "targets.one", "pvtr install openssf/github-repo@1.4.0")
	})
}

func TestPlaceholderPattern(t *testing.T) {
	placeholders := []string{"<x>", "<github org or user>", "<namespace>/<plugin_id>", "<a>@<b>", "<a><b>"}
	values := []string{"", "x", "a <b> c", "<a", "a>", "<>", "<a>/b", "x<a>", "<<a>>"}
	for _, v := range placeholders {
		if !placeholderPattern.MatchString(v) {
			t.Errorf("expected %q to be a placeholder", v)
		}
	}
	for _, v := range values {
		if placeholderPattern.MatchString(v) {
			t.Errorf("expected %q not to be a placeholder", v)
		}
	}
}

func TestWriteValidationReport(t *testing.T) {
	report := validationReport{
		ConfigFile: "/tmp/config.yml",
		Targets:    []string{"a", "b", "c"},
		Findings: []finding{
			{Severity: severityError, Scope: "", Message: "whole config"},
			{Severity: severityWarning, Scope: "services", Message: "legacy"},
			{Severity: severityError, Scope: "targets.b.policy.catalogs", Message: "empty"},
			{Severity: severityError, Scope: "services.c", Message: "broken"},
		},
	}
	var buf bytes.Buffer
	if err := writeValidationReport(&buf, report); err != nil {
		t.Fatalf("write report: %v", err)
	}

	want := `Config: /tmp/config.yml
error: whole config
warning: services: legacy
error: targets.b.policy.catalogs: empty
error: services.c: broken
ok: a
3 errors, 1 warning.
`
	if got := buf.String(); got != want {
		t.Errorf("report output:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestWriteValidationReport_Valid(t *testing.T) {
	var buf bytes.Buffer
	if err := writeValidationReport(&buf, validationReport{ConfigFile: "c.yml", Targets: []string{"only"}}); err != nil {
		t.Fatalf("write report: %v", err)
	}
	if want := "Config: c.yml\nok: only\nConfig is valid (1 target checked).\n"; buf.String() != want {
		t.Errorf("got %q, want %q", buf.String(), want)
	}
}

func TestWriteValidationReport_ReturnsWriteError(t *testing.T) {
	report := validationReport{ConfigFile: "c.yml", Targets: []string{"only"}}
	for _, limit := range []int{0, 20} {
		w := &failingWriter{limit: limit}
		if err := writeValidationReport(w, report); !errors.Is(err, errWriteFailed) {
			t.Errorf("limit %d: expected write failure, got %v", limit, err)
		}
	}

	w := &failOnceWriter{}
	if err := writeValidationReport(w, report); !errors.Is(err, errWriteFailed) {
		t.Fatalf("expected first write failure, got %v", err)
	}
	if w.calls != 1 {
		t.Errorf("expected report to stop after first failed write, got %d writes", w.calls)
	}
}

func TestTargetHasFindings_PrefixIsExact(t *testing.T) {
	report := validationReport{Findings: []finding{{Scope: "targets.ab.vars.x"}}}
	if targetHasFindings(report, "a") {
		t.Error("a finding for target ab must not count for target a")
	}
	if !targetHasFindings(report, "ab") {
		t.Error("expected the finding to count for target ab")
	}
}

func TestPlural(t *testing.T) {
	for n, want := range map[int]string{0: "0 errors", 1: "1 error", 2: "2 errors"} {
		if got := plural(n, "error"); got != want {
			t.Errorf("plural(%d) = %q, want %q", n, got, want)
		}
	}
}

// runConfigValidate runs `pvtr config validate` with args against the config
// already loaded into viper.
func runConfigValidate(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addConfigCmd()
	c.rootCmd.SetOut(&buf)
	c.rootCmd.SetErr(&buf)
	c.rootCmd.SetArgs(append([]string{"config", "validate"}, args...))
	err := c.rootCmd.Execute()
	return buf.String(), err
}

func TestConfigValidateCmd_Valid(t *testing.T) {
	path := loadConfig(t, "targets:\n  a:\n    plugin: acme/a\n"+validPolicy,
		pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))

	out, err := runConfigValidate(t)
	if err != nil {
		t.Fatalf("expected success, got %v\n%s", err, out)
	}
	for _, want := range []string{"Config: " + path, "ok: a", "Config is valid (1 target checked)."} {
		if !strings.Contains(out, want) {
			t.Errorf("expected output to contain %q, got:\n%s", want, out)
		}
	}
}

func TestConfigValidateCmd_PluginExecuteBits(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not use Unix execute bits")
	}
	plugins := pluginsDirWith(t, map[string]string{"local/scanner@local": "local/scanner"})
	path := filepath.Join(plugins, "local", "scanner")
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("remove execute bits: %v", err)
	}
	loadConfig(t, "targets:\n  scanner:\n    plugin: local/scanner\n"+validPolicy, plugins)

	out, err := runConfigValidate(t)
	if err == nil || !strings.Contains(err.Error(), "1 error") {
		t.Fatalf("expected one validation error, got %v\n%s", err, out)
	}
	want := "error: targets.scanner: the binary for plugin local/scanner at " + path + " has no execute permission; restore execute permission or reinstall the plugin"
	if !strings.Contains(out, want) {
		t.Errorf("expected output to contain %q, got:\n%s", want, out)
	}

	if err := os.Chmod(path, 0o744); err != nil {
		t.Fatalf("set owner execute bit: %v", err)
	}
	if out, err := runConfigValidate(t); err != nil || !strings.Contains(out, "ok: scanner") {
		t.Errorf("expected validation to pass with only the owner execute bit set, got %v\n%s", err, out)
	}
}

func TestConfigValidateCmd_OutputFailure(t *testing.T) {
	loadConfig(t, "targets:\n  a:\n    plugin: acme/a\n"+validPolicy,
		pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))

	var stderr bytes.Buffer
	c := newTestCLIWithWriter(io.Discard, "1.0.0", "hash", "date")
	c.addConfigCmd()
	c.rootCmd.SetOut(&failingWriter{})
	c.rootCmd.SetErr(&stderr)
	c.rootCmd.SetArgs([]string{"config", "validate"})

	err := c.rootCmd.Execute()
	if !errors.Is(err, errWriteFailed) {
		t.Fatalf("expected report write failure, got %v", err)
	}
	var exitErr *exitCodeError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != int(command.InternalError) {
		t.Errorf("expected internal error exit code, got %v", err)
	}
}

func TestConfigValidateCmd_InvalidConfigOutputFailure(t *testing.T) {
	loadConfig(t, "targets:\n  a:\n    plugin: acme/missing\n"+validPolicy, t.TempDir())

	c := newTestCLIWithWriter(io.Discard, "1.0.0", "hash", "date")
	c.addConfigCmd()
	c.rootCmd.SetOut(&failingWriter{})
	c.rootCmd.SetArgs([]string{"config", "validate"})

	err := c.rootCmd.Execute()
	if !errors.Is(err, errWriteFailed) {
		t.Fatalf("expected report write failure, got %v", err)
	}
	var exitErr *exitCodeError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != int(command.InternalError) {
		t.Errorf("expected internal error exit code, got %v", err)
	}
}

func TestConfigValidateCmd_InvalidFailsWithoutUsage(t *testing.T) {
	loadConfig(t, "targets:\n  a:\n    plugin: acme/missing\n"+validPolicy, t.TempDir())

	out, err := runConfigValidate(t)
	if err == nil || !strings.Contains(err.Error(), "1 error") {
		t.Fatalf("expected an error counting 1 error, got: %v", err)
	}
	if !strings.Contains(out, "error: targets.a:") {
		t.Errorf("expected the finding in the output, got:\n%s", out)
	}
	if strings.Contains(out, "Usage:") {
		t.Errorf("expected no usage text after a failed validation, got:\n%s", out)
	}
}

func TestConfigValidateCmd_WarningsOnlySucceed(t *testing.T) {
	loadConfig(t, "services:\n  a:\n    plugin: acme/a\n"+validPolicy,
		pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))

	out, err := runConfigValidate(t)
	if err != nil {
		t.Fatalf("expected warnings alone not to fail, got %v\n%s", err, out)
	}
	if !strings.Contains(out, "0 errors, 1 warning.") {
		t.Errorf("expected the warning summary, got:\n%s", out)
	}
}

func TestConfigValidateCmd_TargetFlag(t *testing.T) {
	loadConfig(t, "targets:\n  good:\n    plugin: acme/a\n"+validPolicy+"  bad:\n    plugin: acme/missing\n"+validPolicy,
		pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))

	if out, err := runConfigValidate(t, "--target", "good"); err != nil {
		t.Errorf("expected --target good to pass, got %v\n%s", err, out)
	}
	if _, err := runConfigValidate(t, "--target", "bad"); err == nil {
		t.Error("expected --target bad to fail")
	}
}

func TestConfigValidateCmd_TargetFromEnvAndConfig(t *testing.T) {
	content := "targets:\n  good:\n    plugin: acme/a\n" + validPolicy + "  bad:\n    plugin: acme/missing\n" + validPolicy
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})

	t.Run("PVTR_TARGET skips a broken unrelated target", func(t *testing.T) {
		t.Setenv("PVTR_TARGET", "good")
		loadConfig(t, content, plugins)
		out, err := runConfigValidate(t)
		if err != nil {
			t.Fatalf("expected success, got %v\n%s", err, out)
		}
		if !strings.Contains(out, "Target: good\n") || strings.Contains(out, "bad") {
			t.Errorf("expected only target good to be checked, got:\n%s", out)
		}
	})

	t.Run("the config's target key", func(t *testing.T) {
		loadConfig(t, "target: good\n"+content, plugins)
		if out, err := runConfigValidate(t); err != nil {
			t.Errorf("expected success, got %v\n%s", err, out)
		}
	})

	t.Run("the flag overrides PVTR_TARGET", func(t *testing.T) {
		t.Setenv("PVTR_TARGET", "good")
		loadConfig(t, content, plugins)
		if _, err := runConfigValidate(t, "--target", "bad"); err == nil {
			t.Error("expected --target bad to fail")
		}
	})

	t.Run("an unknown PVTR_TARGET fails like run", func(t *testing.T) {
		t.Setenv("PVTR_TARGET", "nope")
		loadConfig(t, content, plugins)
		out, err := runConfigValidate(t)
		if err == nil || !strings.Contains(out, `target "nope" is not in the config`) {
			t.Errorf("expected the unknown target to fail, got %v\n%s", err, out)
		}
	})
}

func TestConfigValidateCmd_RejectsArgs(t *testing.T) {
	t.Cleanup(viper.Reset)
	if _, err := runConfigValidate(t, "extra"); err == nil {
		t.Error("expected an error for a positional argument")
	}
}

func TestValidateConfig_BoolSettings(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})
	target := "targets:\n  a:\n    plugin: acme/a\n" + validPolicy

	for _, key := range boolSettings {
		t.Run(key+" yes", func(t *testing.T) {
			loadConfig(t, key+": yes\n"+target, plugins)
			report := validateConfig("")
			if failClosedBoolSettings[key] {
				// Read as true, so the unsigned plugin also fails verification.
				expectFinding(t, report, severityError, key, `"yes" is not true or false, so pvtr run reads it as true`)
				expectFinding(t, report, severityError, "targets.a", "require-signed-plugins is enabled")
				return
			}
			expectFinding(t, report, severityError, key, `"yes" is not true or false, so pvtr run reads it as false`)
			if len(report.Findings) != 1 {
				t.Errorf("expected only the %s finding, got:\n%s", key, messages(report))
			}
		})
	}
	t.Run("values GetBool reads", func(t *testing.T) {
		loadConfig(t, "write: true\nautoinstall: false\ninvasive: \"true\"\nbenchmark: 0\ninclude-payload: FALSE\nrequire-signed-plugins: f\n"+target, plugins)
		expectNoFindings(t, validateConfig(""))
	})
	t.Run("on", func(t *testing.T) {
		loadConfig(t, "require-signed-plugins: on\n"+target, plugins)
		expectFinding(t, validateConfig(""), severityError, "require-signed-plugins", `"on" is not true or false`)
	})
	t.Run("from the environment", func(t *testing.T) {
		t.Setenv("PVTR_REQUIRE_SIGNED_PLUGINS", "yes")
		loadConfig(t, target, plugins)
		expectFinding(t, validateConfig(""), severityError, "require-signed-plugins", `"yes" is not true or false`)
	})
	t.Run("target invasive", func(t *testing.T) {
		loadConfig(t, "targets:\n  a:\n    plugin: acme/a\n    invasive: yes\n"+validPolicy, plugins)
		expectFinding(t, validateConfig(""), severityError, "targets.a.invasive", `"yes" is not true or false`)
	})
}

func TestValidateConfig_SanitizesUntrustedOutput(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})

	t.Run("findings from config strip escapes and newlines", func(t *testing.T) {
		loadConfig(t, "targets:\n  \"bad\\u001b[2J\\nok: forged\":\n    plugin: \"acme/a@1.0\\u001b[31m\\nok: forged\"\n    policy:\n      catalogs: [\"<cat\\u001b[2J>\"]\n      applicability: [x]\n", plugins)
		report := validateConfig("")
		if len(report.Findings) == 0 {
			t.Fatal("expected findings")
		}
		for _, f := range report.Findings {
			if strings.ContainsAny(f.Message, "\x1b\r\n\t") {
				t.Errorf("finding message kept control runes: %q", f.Message)
			}
		}

		var buf bytes.Buffer
		if err := writeValidationReport(&buf, report); err != nil {
			t.Fatalf("writeValidationReport: %v", err)
		}
		out := buf.String()
		if strings.ContainsAny(out, "\x1b\r\t") {
			t.Errorf("validation output kept control bytes: %q", out)
		}
		if strings.Contains(out, "\nok:") {
			t.Errorf("failing target with control chars forged or received ok line:\n%s", out)
		}
	})

	t.Run("writeValidationReport sanitizes direct report fields", func(t *testing.T) {
		var buf bytes.Buffer
		report := validationReport{
			ConfigFile: "/tmp/\x1b[2Jconfig.yml",
			Target:     "tgt\x1b[31m\nok: forged",
			Targets:    []string{"clean\x1b[2J\nok: forged", "broken\x1b[2J"},
			Findings: []finding{
				{Severity: severityError, Scope: "targets.broken\x1b[2J", Message: "bad\x1b[2J\nok: forged"},
			},
		}
		if err := writeValidationReport(&buf, report); err != nil {
			t.Fatalf("writeValidationReport: %v", err)
		}
		out := buf.String()
		if strings.ContainsAny(out, "\x1b\r\t") {
			t.Errorf("validation output kept control bytes: %q", out)
		}
		if strings.Contains(out, "\nok: forged") {
			t.Errorf("validation output allowed newline-forged ok line:\n%s", out)
		}
		if strings.Contains(out, "ok: broken") {
			t.Errorf("broken target with control chars was marked ok:\n%s", out)
		}
	})
}

func TestValidateConfig_HubURL(t *testing.T) {
	t.Setenv("PVTR_HUB_URL", "")
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})
	target := "targets:\n  a:\n    plugin: acme/a\n" + validPolicy

	for _, tc := range []struct {
		name string
		cfg  string
	}{
		{"unset uses default", target},
		{"empty falls back to default", "hub-url: \"\"\n" + target},
		{"https url", "hub-url: https://grc.store\n" + target},
		{"http localhost with trailing slash", "hub-url: http://127.0.0.1:8080/\n" + target},
		{"https with path prefix", "hub-url: https://hub.example/api\n" + target},
		{"uppercase scheme", "hub-url: HTTPS://GRC.STORE\n" + target},
	} {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			loadConfig(t, tc.cfg, plugins)
			expectNoFindings(t, validateConfig(""))
		})
	}

	for _, tc := range []struct {
		name   string
		hubURL string
	}{
		{"missing scheme", "grc.store"},
		{"unsupported scheme", "ftp://mirror.internal"},
		{"missing host", "https://"},
		{"port without host", "http://:8080"},
		{"space in host", "http://bad host"},
		{"control character", "https://hub.example\x7f"},
	} {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			loadConfig(t, fmt.Sprintf("hub-url: %q\n", tc.hubURL)+target, plugins)
			report := validateConfig("")
			expectFinding(t, report, severityError, "hub-url", "the hub URL is not a valid http or https URL")
			if len(report.Findings) != 1 {
				t.Errorf("expected only the hub-url finding, got:\n%s", messages(report))
			}
		})
	}

	t.Run("query or fragment rejected without leaking value", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			hubURL string
			secret string
		}{
			{"query", "https://hub.example?token=s3cret", "s3cret"},
			{"trailing query", "https://hub.example?", ""},
			{"fragment", "https://hub.example#fragsecret", "fragsecret"},
			{"trailing fragment", "https://hub.example/api#", ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				loadConfig(t, fmt.Sprintf("hub-url: %q\n", tc.hubURL)+target, plugins)
				report := validateConfig("")
				expectFinding(t, report, severityError, "hub-url", "the hub URL must not have a query or fragment")
				if tc.secret != "" && strings.Contains(messages(report), tc.secret) {
					t.Errorf("hub-url finding leaked secret %q:\n%s", tc.secret, messages(report))
				}
			})
		}
	})

	t.Run("placeholder", func(t *testing.T) {
		loadConfig(t, "hub-url: <hub-url>\n"+target, plugins)
		report := validateConfig("")
		expectFinding(t, report, severityError, "hub-url", "still the placeholder <hub-url>")
	})

	t.Run("PVTR_HUB_URL overrides placeholder", func(t *testing.T) {
		t.Setenv("PVTR_HUB_URL", "https://mirror.example")
		loadConfig(t, "hub-url: <hub-url>\n"+target, plugins)
		expectNoFindings(t, validateConfig(""))
	})

	t.Run("invalid PVTR_HUB_URL", func(t *testing.T) {
		t.Setenv("PVTR_HUB_URL", "ftp://mirror.internal")
		loadConfig(t, target, plugins)
		expectFinding(t, validateConfig(""), severityError, "hub-url", "the hub URL is not a valid http or https URL")
	})

	t.Run("never prints credentials from invalid hub-url", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			raw  string
		}{
			{"unsupported scheme", "ftp://ci-user:s3cret@hub.example"},
			{"unparseable host", "http://ci-user:s3cret@bad host"},
			{"missing scheme", "ci-user:s3cret@hub.example"},
			{"control character", "https://ci-user:s3cret@hub.example\x7f"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				loadConfig(t, fmt.Sprintf("hub-url: %q\n", tc.raw)+target, plugins)
				report := validateConfig("")
				expectFinding(t, report, severityError, "hub-url", "the hub URL is not a valid http or https URL")
				out := messages(report)
				if strings.Contains(out, "s3cret") || strings.Contains(out, "ci-user") {
					t.Errorf("credentials leaked in validation output for %q:\n%s", tc.raw, out)
				}
			})
		}
	})

	t.Run("autoinstall with missing plugin and invalid hub-url fails", func(t *testing.T) {
		loadConfig(t, "autoinstall: true\nhub-url: grc.store\ntargets:\n  a:\n    plugin: acme/absent\n"+validPolicy, t.TempDir())
		report := validateConfig("")
		expectFinding(t, report, severityError, "hub-url", "the hub URL is not a valid http or https URL")
		expectFinding(t, report, severityWarning, "targets.a", "autoinstall is on")
		if report.count(severityError) != 1 {
			t.Errorf("expected 1 error, got:\n%s", messages(report))
		}
	})
}

func TestVerifyDecodeError(t *testing.T) {
	cause := errors.New("unexpected EOF")
	err := &verifyDecodeError{err: cause}
	if err.Error() != cause.Error() {
		t.Errorf("Error() = %q, want %q", err.Error(), cause.Error())
	}
	if !errors.Is(err, cause) {
		t.Errorf("errors.Is(err, cause) = false, want true")
	}
}

func TestCheckBinaryDigestOnDisk_EdgeCases(t *testing.T) {
	t.Run("skips non-regular file", func(t *testing.T) {
		var report validationReport
		dir := t.TempDir()
		entry := manifestPlugin{Name: "acme/a", Version: "1.0.0", BinaryDigest: "sha256:deadbeef"}
		checkBinaryDigestOnDisk(&report, "targets.a", "acme/a", dir, entry)
		expectNoFindings(t, report)
	})

	t.Run("matching digest produces no finding", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "plugin")
		if err := os.WriteFile(path, []byte("ok"), 0o755); err != nil {
			t.Fatal(err)
		}
		digest, err := digestBinaryFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var report validationReport
		entry := manifestPlugin{Name: "acme/a", Version: "1.0.0", BinaryDigest: digest}
		checkBinaryDigestOnDisk(&report, "targets.a", "acme/a", path, entry)
		expectNoFindings(t, report)
	})

	t.Run("mismatched digest hints local reinstall when coordinate is empty", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "plugin")
		if err := os.WriteFile(path, []byte("tampered"), 0o755); err != nil {
			t.Fatal(err)
		}
		var report validationReport
		entry := manifestPlugin{Name: "local/plugin", Version: "local", BinaryDigest: "sha256:expected"}
		checkBinaryDigestOnDisk(&report, "targets.a", "local/plugin", path, entry)
		expectFinding(t, report, severityError, "targets.a", "reinstall it from its original local binary")
	})

	t.Run("mismatched digest hints coordinate reinstall when coordinate is set", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "plugin")
		if err := os.WriteFile(path, []byte("tampered"), 0o755); err != nil {
			t.Fatal(err)
		}
		var report validationReport
		entry := manifestPlugin{Name: "acme/a", Version: "1.0.0", Coordinate: "acme/a", BinaryDigest: "sha256:expected"}
		checkBinaryDigestOnDisk(&report, "targets.a", "acme/a", path, entry)
		expectFinding(t, report, severityError, "targets.a", "reinstall it with `pvtr install acme/a@1.0.0`")
	})

	t.Run("unreadable regular file reports digest read error", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("chmod 000 does not block reads on Windows or as root")
		}
		path := filepath.Join(t.TempDir(), "plugin")
		if err := os.WriteFile(path, []byte("secret"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
		var report validationReport
		entry := manifestPlugin{Name: "acme/a", Version: "1.0.0", BinaryDigest: "sha256:expected"}
		checkBinaryDigestOnDisk(&report, "targets.a", "acme/a", path, entry)
		expectFinding(t, report, severityError, "targets.a", "cannot read the binary for plugin acme/a")
	})
}
