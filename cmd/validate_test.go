package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// validPolicy is a policy block that satisfies the SDK.
const validPolicy = "    policy:\n      catalogs: [osps-baseline]\n      applicability: [maturity-1]\n"

// pluginsDirWith returns a binaries-path holding a manifest with the given
// entries ("name@version" -> binaryPath). Each binary is created unless its
// path is listed in missing.
func pluginsDirWith(t *testing.T, entries map[string]string, missing ...string) string {
	t.Helper()
	dir := t.TempDir()
	var parts []string
	for key, binaryPath := range entries {
		name, version, _ := strings.Cut(key, "@")
		parts = append(parts, `"`+key+`":{"name":"`+name+`","version":"`+version+`","binaryPath":"`+binaryPath+`"}`)
		skip := false
		for _, m := range missing {
			skip = skip || m == binaryPath
		}
		if skip {
			continue
		}
		full := filepath.Join(dir, binaryPath)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatalf("write binary: %v", err)
		}
	}
	writeManifest(t, dir, `{"plugins":{`+strings.Join(parts, ",")+`}}`)
	return dir
}

// loadConfig writes content to a config file and loads it into viper the way
// command.ReadConfig does, with pluginsDir as binaries-path.
func loadConfig(t *testing.T, content, pluginsDir string) string {
	t.Helper()
	t.Cleanup(viper.Reset)
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	viper.SetConfigFile(path)
	_ = viper.ReadInConfig() // a parse error is what some tests check for
	viper.Set("binaries-path", pluginsDir)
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
	expectFinding(t, report, severityError, "loglevel", `"loud" is not a log level`)
	if len(report.Findings) != 2 {
		t.Errorf("expected only the two top-level errors, got:\n%s", messages(report))
	}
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
	expectFinding(t, report, severityError, "targets.gone", "is missing; reinstall it with: pvtr install acme/gone")
	expectFinding(t, report, severityError, "targets.dir", "is a directory")
	if len(report.Findings) != 4 {
		t.Errorf("expected latest and pinned to pass and 4 findings, got:\n%s", messages(report))
	}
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
	writeValidationReport(&buf, report)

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
	writeValidationReport(&buf, validationReport{ConfigFile: "c.yml", Targets: []string{"only"}})
	if want := "Config: c.yml\nok: only\nConfig is valid (1 target checked).\n"; buf.String() != want {
		t.Errorf("got %q, want %q", buf.String(), want)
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

func TestConfigValidateCmd_RejectsArgs(t *testing.T) {
	t.Cleanup(viper.Reset)
	if _, err := runConfigValidate(t, "extra"); err == nil {
		t.Error("expected an error for a positional argument")
	}
}
