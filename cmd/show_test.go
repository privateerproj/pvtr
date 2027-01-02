package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/config"
)

// showTarget loads content and returns what config show reports for target.
func showTarget(t *testing.T, content, target string) shownTarget {
	t.Helper()
	loadConfig(t, content, t.TempDir())
	shown, err := showConfig(target, nil)
	if err != nil {
		t.Fatalf("showConfig: %v", err)
	}
	if len(shown.Targets) != 1 {
		t.Fatalf("expected 1 target, got %d", len(shown.Targets))
	}
	return shown.Targets[0]
}

// expectSetting fails unless s has the value and source.
func expectSetting(t *testing.T, name string, s setting, value any, source string) {
	t.Helper()
	if formatValue(s.Value) != formatValue(value) || s.Source != source {
		t.Errorf("%s = %v from %q, want %v from %q", name, formatValue(s.Value), s.Source, formatValue(value), source)
	}
}

// varNamed returns the var called name, failing when there is none.
func varNamed(t *testing.T, vars []shownVar, name string) shownVar {
	t.Helper()
	for _, v := range vars {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("no var %q in %+v", name, vars)
	return shownVar{}
}

func TestShow_PluginAndVersion(t *testing.T) {
	got := showTarget(t, "targets:\n  a:\n    plugin: acme/a\n    version: 1.2.0\n"+validPolicy, "a")
	expectSetting(t, "plugin", got.Plugin, "acme/a", "targets.a.plugin")
	expectSetting(t, "version", got.Version, "1.2.0", "targets.a.version")

	got = showTarget(t, "targets:\n  a:\n    plugin: acme/a\n"+validPolicy, "a")
	expectSetting(t, "version", got.Version, "latest", sourceDefault)
}

func TestShow_Binary(t *testing.T) {
	cases := []struct {
		name, content string
		plugins       func(t *testing.T) string
		want          string
	}{
		{
			name:    "not installed names the install command",
			content: "targets:\n  a:\n    plugin: acme/a\n    version: 2.0.0\n" + validPolicy,
			plugins: func(t *testing.T) string { return t.TempDir() },
			want:    "not installed; run: pvtr install acme/a@2.0.0",
		},
		{
			name:    "binary removed after install",
			content: "targets:\n  a:\n    plugin: acme/a\n" + validPolicy,
			plugins: func(t *testing.T) string {
				return pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}, "a")
			},
			want: "(missing)",
		},
		{
			name:    "no plugin",
			content: "targets:\n  a:\n    vars:\n      x: y\n" + validPolicy,
			plugins: func(t *testing.T) string { return t.TempDir() },
			want:    "none: the target has no plugin",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			loadConfig(t, c.content, c.plugins(t))
			shown, err := showConfig("a", nil)
			if err != nil {
				t.Fatal(err)
			}
			got := formatValue(shown.Targets[0].Binary.Value)
			if !strings.Contains(got, c.want) {
				t.Errorf("binary = %q, want it to contain %q", got, c.want)
			}
		})
	}
}

func TestShow_BinaryInstalled(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})
	loadConfig(t, "targets:\n  a:\n    plugin: acme/a\n"+validPolicy, plugins)
	shown, err := showConfig("a", nil)
	if err != nil {
		t.Fatal(err)
	}
	expectSetting(t, "binary", shown.Targets[0].Binary, filepath.Join(plugins, "a"), sourceManifest)
}

func TestShow_BinaryIsADirectory(t *testing.T) {
	plugins := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}, "a")
	if err := os.Mkdir(filepath.Join(plugins, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	loadConfig(t, "targets:\n  a:\n    plugin: acme/a\n"+validPolicy, plugins)
	shown, err := showConfig("a", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := formatValue(shown.Targets[0].Binary.Value); !strings.HasSuffix(got, "(a directory)") {
		t.Errorf("binary = %q, want it to say it is a directory", got)
	}
}

func TestShow_Output(t *testing.T) {
	t.Run("from the config file, lowercased", func(t *testing.T) {
		got := showTarget(t, "output: JSON\ntargets:\n  a:\n    plugin: acme/a\n"+validPolicy, "a")
		expectSetting(t, "output", got.Output, "json", "output")
	})
	t.Run("default", func(t *testing.T) {
		got := showTarget(t, "targets:\n  a:\n    plugin: acme/a\n"+validPolicy, "a")
		expectSetting(t, "output", got.Output, "yaml", sourceDefault)
	})
	t.Run("PVTR_OUTPUT beats the config file", func(t *testing.T) {
		t.Setenv("PVTR_OUTPUT", "sarif")
		got := showTarget(t, "output: json\ntargets:\n  a:\n    plugin: acme/a\n"+validPolicy, "a")
		expectSetting(t, "output", got.Output, "sarif", "env PVTR_OUTPUT")
	})
	t.Run("a flag beats both", func(t *testing.T) {
		t.Setenv("PVTR_OUTPUT", "sarif")
		loadConfig(t, "output: json\ntargets:\n  a:\n    plugin: acme/a\n"+validPolicy, t.TempDir())
		flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
		flags.String("output", "yaml", "")
		if err := viper.BindPFlag("output", flags.Lookup("output")); err != nil {
			t.Fatal(err)
		}
		if err := flags.Set("output", "gemara"); err != nil {
			t.Fatal(err)
		}
		shown, err := showConfig("a", flags)
		if err != nil {
			t.Fatal(err)
		}
		expectSetting(t, "output", shown.Targets[0].Output, "gemara", "flag --output")
	})
	t.Run("an unchanged flag is only the default", func(t *testing.T) {
		loadConfig(t, "targets:\n  a:\n    plugin: acme/a\n"+validPolicy, t.TempDir())
		flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
		flags.String("output", "yaml", "")
		if err := viper.BindPFlag("output", flags.Lookup("output")); err != nil {
			t.Fatal(err)
		}
		shown, err := showConfig("a", flags)
		if err != nil {
			t.Fatal(err)
		}
		expectSetting(t, "output", shown.Targets[0].Output, "yaml", sourceDefault)
	})
}

func TestShow_LogLevel(t *testing.T) {
	cases := []struct {
		name, content, value, source string
	}{
		{"target wins", "loglevel: info\ntargets:\n  a:\n    plugin: acme/a\n    loglevel: debug\n" + validPolicy, "debug", "targets.a.loglevel"},
		{"top level", "loglevel: info\ntargets:\n  a:\n    plugin: acme/a\n" + validPolicy, "info", "loglevel"},
		{"default", "targets:\n  a:\n    plugin: acme/a\n" + validPolicy, "Error", sourceDefault},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := showTarget(t, c.content, "a")
			expectSetting(t, "loglevel", got.LogLevel, c.value, c.source)
		})
	}
}

func TestShow_WriteAndWriteDirectory(t *testing.T) {
	got := showTarget(t, "write: false\nwrite-directory: out\ntargets:\n  a:\n    plugin: acme/a\n"+validPolicy, "a")
	expectSetting(t, "write", got.Write, false, "write")
	expectSetting(t, "write-directory", got.WriteDir, "out", "write-directory")

	t.Setenv("PVTR_WRITE_DIRECTORY", "from-env")
	got = showTarget(t, "write-directory: out\ntargets:\n  a:\n    plugin: acme/a\n"+validPolicy, "a")
	expectSetting(t, "write-directory", got.WriteDir, "from-env", "env PVTR_WRITE_DIRECTORY")
}

func TestShow_WriteDirectoryDefault(t *testing.T) {
	loadConfig(t, "targets:\n  a:\n    plugin: acme/a\n"+validPolicy, t.TempDir())
	viper.SetDefault("write-directory", "") // loadConfig sets one for the other tests
	shown, err := showConfig("a", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := shown.Targets[0]
	if got.WriteDir.Source != sourceDefault || !strings.Contains(formatValue(got.WriteDir.Value), ".privateer") {
		t.Errorf("write-directory = %v from %q, want the SDK's default log directory", got.WriteDir.Value, got.WriteDir.Source)
	}
	expectSetting(t, "write", got.Write, false, sourceDefault)
}

func TestShow_Invasive(t *testing.T) {
	cases := []struct {
		name, content string
		value         bool
		source        string
	}{
		{"target on", "targets:\n  a:\n    plugin: acme/a\n    invasive: true\n" + validPolicy, true, "targets.a.invasive"},
		{"top level on", "invasive: true\ntargets:\n  a:\n    plugin: acme/a\n" + validPolicy, true, "invasive"},
		{"target off overrides top level on", "invasive: true\ntargets:\n  a:\n    plugin: acme/a\n    invasive: false\n" + validPolicy, false, "targets.a.invasive"},
		{"target off", "targets:\n  a:\n    plugin: acme/a\n    invasive: false\n" + validPolicy, false, "targets.a.invasive"},
		{"default", "targets:\n  a:\n    plugin: acme/a\n" + validPolicy, false, sourceDefault},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := showTarget(t, c.content, "a")
			expectSetting(t, "invasive", got.Invasive, c.value, c.source)
		})
	}
}

// PVTR_INVASIVE wins over the config, and one that is not a boolean turns
// invasive off, as in the SDK.
func TestShow_InvasiveEnv(t *testing.T) {
	for raw, want := range map[string]bool{"true": true, "false": false, "sure": false} {
		t.Run(raw, func(t *testing.T) {
			t.Setenv("PVTR_INVASIVE", raw)
			got := showTarget(t, "invasive: true\ntargets:\n  a:\n    plugin: acme/a\n    invasive: "+strconv.FormatBool(!want)+"\n"+validPolicy, "a")
			expectSetting(t, "invasive", got.Invasive, want, "env PVTR_INVASIVE")
			if sdk := config.NewConfig(nil).Invasive; sdk != want {
				t.Errorf("the SDK uses %v, want %v", sdk, want)
			}
		})
	}
}

func TestShow_Policy(t *testing.T) {
	t.Run("target lists", func(t *testing.T) {
		got := showTarget(t, "targets:\n  a:\n    plugin: acme/a\n"+validPolicy, "a")
		expectSetting(t, "catalogs", got.Catalogs, []string{"osps-baseline"}, "targets.a.policy.catalogs")
		expectSetting(t, "applicability", got.Applicability, []string{"maturity-1"}, "targets.a.policy.applicability")
	})
	t.Run("top-level fallback, per field", func(t *testing.T) {
		got := showTarget(t, "policy:\n  catalogs: [top-cat]\n  applicability: [top-app]\ntargets:\n  a:\n    plugin: acme/a\n    policy:\n      applicability: [own]\n", "a")
		expectSetting(t, "catalogs", got.Catalogs, []string{"top-cat"}, "policy.catalogs")
		expectSetting(t, "applicability", got.Applicability, []string{"own"}, "targets.a.policy.applicability")
	})
	t.Run("not set anywhere", func(t *testing.T) {
		got := showTarget(t, "targets:\n  a:\n    plugin: acme/a\n", "a")
		if !strings.HasPrefix(got.Catalogs.Source, "not set") || formatValue(got.Catalogs.Value) != "(empty)" {
			t.Errorf("catalogs = %v from %q, want it reported as not set", got.Catalogs.Value, got.Catalogs.Source)
		}
	})
}

func TestShow_Vars(t *testing.T) {
	content := "vars:\n  org: acme\n  shared: top\ntargets:\n  a:\n    plugin: acme/a\n" + validPolicy +
		"    vars:\n      shared: own\n      repo: widgets\n"
	got := showTarget(t, content, "a")

	for _, c := range []struct{ name, value, source string }{
		{"org", "acme", "vars.org"},
		{"shared", "own", "targets.a.vars.shared"},
		{"repo", "widgets", "targets.a.vars.repo"},
	} {
		v := varNamed(t, got.Vars, c.name)
		if formatValue(v.Value) != c.value || v.Source != c.source {
			t.Errorf("var %s = %v from %q, want %s from %q", c.name, v.Value, v.Source, c.value, c.source)
		}
	}
	if names := len(got.Vars); names != 3 {
		t.Errorf("expected 3 vars, got %d: %+v", names, got.Vars)
	}
	for i := 1; i < len(got.Vars); i++ {
		if got.Vars[i-1].Name > got.Vars[i].Name {
			t.Errorf("vars are not sorted by name: %+v", got.Vars)
		}
	}
}

func TestShow_VarsInheritTopLevelAISettings(t *testing.T) {
	t.Run("from the config file", func(t *testing.T) {
		got := showTarget(t, "ai_model: m1\ntargets:\n  a:\n    plugin: acme/a\n"+validPolicy, "a")
		v := varNamed(t, got.Vars, "ai_model")
		if v.Value != "m1" || v.Source != "ai_model" {
			t.Errorf("ai_model = %v from %q, want m1 from ai_model", v.Value, v.Source)
		}
	})
	t.Run("a var of the same name wins", func(t *testing.T) {
		got := showTarget(t, "ai_model: m1\nvars:\n  ai_model: m2\ntargets:\n  a:\n    plugin: acme/a\n"+validPolicy, "a")
		v := varNamed(t, got.Vars, "ai_model")
		if v.Value != "m2" || v.Source != "vars.ai_model" {
			t.Errorf("ai_model = %v from %q, want m2 from vars.ai_model", v.Value, v.Source)
		}
	})
	t.Run("from PVTR_AI_MODEL", func(t *testing.T) {
		t.Setenv("PVTR_AI_MODEL", "m3")
		got := showTarget(t, "targets:\n  a:\n    plugin: acme/a\n"+validPolicy, "a")
		v := varNamed(t, got.Vars, "ai_model")
		if v.Value != "m3" || v.Source != "env PVTR_AI_MODEL" {
			t.Errorf("ai_model = %v from %q, want m3 from env PVTR_AI_MODEL", v.Value, v.Source)
		}
	})
	t.Run("other top-level keys are not vars", func(t *testing.T) {
		got := showTarget(t, "ai_unknown: x\ntargets:\n  a:\n    plugin: acme/a\n"+validPolicy, "a")
		if len(got.Vars) != 0 {
			t.Errorf("expected no vars, got %+v", got.Vars)
		}
	})
}

func TestShow_VarsFromEnvironment(t *testing.T) {
	content := "vars:\n  org: acme\n  retries: 3\n  debug: false\n  ratio: 0.5\ntargets:\n  my-repo:\n    plugin: acme/a\n" + validPolicy +
		"    vars:\n      repo: widgets\n"

	t.Run("each tier, the most specific winning", func(t *testing.T) {
		t.Setenv("PVTR_VARS_ORG", "global")
		t.Setenv("PVTR_VARS_REPO", "global")
		t.Setenv("PVTR_TARGETS_MY_REPO_VARS_REPO", "target")
		got := showTarget(t, content, "my-repo")
		org := varNamed(t, got.Vars, "org")
		if org.Value != "global" || org.Source != "env PVTR_VARS_ORG" {
			t.Errorf("org = %v from %q", org.Value, org.Source)
		}
		repo := varNamed(t, got.Vars, "repo")
		if repo.Value != "target" || repo.Source != "env PVTR_TARGETS_MY_REPO_VARS_REPO" {
			t.Errorf("repo = %v from %q", repo.Value, repo.Source)
		}
	})

	t.Run("typed values keep their type", func(t *testing.T) {
		t.Setenv("PVTR_VARS_RETRIES", "5")
		t.Setenv("PVTR_VARS_DEBUG", "true")
		t.Setenv("PVTR_VARS_RATIO", "not a number")
		got := showTarget(t, content, "my-repo")
		if v := varNamed(t, got.Vars, "retries").Value; v != 5 {
			t.Errorf("retries = %#v, want the int 5", v)
		}
		if v := varNamed(t, got.Vars, "debug").Value; v != true {
			t.Errorf("debug = %#v, want the bool true", v)
		}
		if v := varNamed(t, got.Vars, "ratio").Value; v != "not a number" {
			t.Errorf("ratio = %#v, want the text kept", v)
		}
	})

	t.Run("a var only the environment sets", func(t *testing.T) {
		t.Setenv("PVTR_TARGETS_MY_REPO_VARS_EXTRA_FLAG", "on")
		got := showTarget(t, content, "my-repo")
		v := varNamed(t, got.Vars, "extra_flag")
		if v.Value != "on" || v.Source != "env PVTR_TARGETS_MY_REPO_VARS_EXTRA_FLAG" {
			t.Errorf("extra_flag = %v from %q", v.Value, v.Source)
		}
	})

	t.Run("another target's variable does not apply", func(t *testing.T) {
		t.Setenv("PVTR_TARGETS_OTHER_VARS_ORG", "nope")
		got := showTarget(t, content, "my-repo")
		if v := varNamed(t, got.Vars, "org"); v.Value != "acme" {
			t.Errorf("org = %v, want acme", v.Value)
		}
	})

	t.Run("legacy services variables apply only to a services config", func(t *testing.T) {
		t.Setenv("PVTR_SERVICES_MY_REPO_VARS_ORG", "legacy")
		got := showTarget(t, content, "my-repo")
		if v := varNamed(t, got.Vars, "org"); v.Value != "acme" {
			t.Errorf("with targets, org = %v, want acme", v.Value)
		}
		got = showTarget(t, strings.Replace(content, "targets:", "services:", 1), "my-repo")
		if v := varNamed(t, got.Vars, "org"); v.Value != "legacy" || v.Source != "env PVTR_SERVICES_MY_REPO_VARS_ORG" {
			t.Errorf("with services, org = %v from %q, want legacy", v.Value, v.Source)
		}
	})
}

func TestEnvVarOverrides_HyphenatedName(t *testing.T) {
	// The variable name's own spelling can match a hyphenated var.
	t.Setenv("PVTR_VARS_API-KEY", "from-env")
	got := envVarOverrides("targets", "a", []string{"api-key"})
	if o, ok := got["api-key"]; !ok || o.value != "from-env" || o.name != "PVTR_VARS_API-KEY" {
		t.Errorf("api-key override = %+v, %v", o, ok)
	}
}

func TestShow_Redaction(t *testing.T) {
	content := "vars:\n  github_token: t0\n  api-key: k0\n  password: p0\n  org: acme\ntargets:\n  a:\n    plugin: acme/a\n" + validPolicy
	t.Setenv("PVTR_VARS_CLIENT_SECRET", "s0")
	got := showTarget(t, content, "a")

	for _, name := range []string{"github_token", "api-key", "password", "client_secret"} {
		v := varNamed(t, got.Vars, name)
		if v.Value != redactedValue || !v.Redacted {
			t.Errorf("%s = %v, want it redacted", name, v.Value)
		}
	}
	if v := varNamed(t, got.Vars, "client_secret"); v.Source != "env PVTR_VARS_CLIENT_SECRET" {
		t.Errorf("a redacted var still names its source, got %q", v.Source)
	}
	if v := varNamed(t, got.Vars, "org"); v.Value != "acme" || v.Redacted {
		t.Errorf("org = %v, want it shown", v.Value)
	}

	var buf bytes.Buffer
	shown := shownConfig{ConfigFile: "c.yml", Targets: []shownTarget{got}}
	if err := writeShownText(&buf, shown); err != nil {
		t.Fatal(err)
	}
	if err := writeShownJSON(&buf, shown); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"t0", "k0", "p0", "s0"} {
		if strings.Contains(buf.String(), " "+secret) || strings.Contains(buf.String(), `"`+secret+`"`) {
			t.Errorf("output leaks %q:\n%s", secret, buf.String())
		}
	}
}

func TestSensitiveVar(t *testing.T) {
	for name, want := range map[string]bool{
		"token":        true,
		"GITHUB_TOKEN": true,
		"auth_header":  true,
		"db.password":  true,
		"secret":       true,
		"apikey":       true,
		"api_key":      true,
		"api-key":      true,
		"API.KEY":      true,
		"org":          false,
		"repo":         false,
		"key":          false,
		"api":          false,
	} {
		if got := sensitiveVar(name); got != want {
			t.Errorf("sensitiveVar(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestShowConfig_Targets(t *testing.T) {
	content := "targets:\n  b:\n    plugin: acme/b\n" + validPolicy + "  a:\n    plugin: acme/a\n" + validPolicy

	t.Run("all targets, sorted", func(t *testing.T) {
		loadConfig(t, content, t.TempDir())
		shown, err := showConfig("", nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(shown.Targets) != 2 || shown.Targets[0].Name != "a" || shown.Targets[1].Name != "b" {
			t.Errorf("targets = %+v, want a then b", shown.Targets)
		}
	})
	t.Run("one target, any case", func(t *testing.T) {
		loadConfig(t, content, t.TempDir())
		shown, err := showConfig("B", nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(shown.Targets) != 1 || shown.Targets[0].Name != "b" {
			t.Errorf("targets = %+v, want only b", shown.Targets)
		}
	})
	t.Run("an unknown target lists the real ones", func(t *testing.T) {
		loadConfig(t, content, t.TempDir())
		_, err := showConfig("nope", nil)
		if err == nil || !strings.Contains(err.Error(), `target "nope" is not in the config; it has: a, b`) {
			t.Errorf("got %v", err)
		}
	})
	t.Run("legacy services key", func(t *testing.T) {
		loadConfig(t, strings.Replace(content, "targets:", "services:", 1), t.TempDir())
		shown, err := showConfig("a", nil)
		if err != nil {
			t.Fatal(err)
		}
		if shown.Targets[0].Key != "services.a" || shown.Targets[0].Plugin.Source != "services.a.plugin" {
			t.Errorf("target = %+v, want it read from services", shown.Targets[0])
		}
	})
	t.Run("targets wins over services", func(t *testing.T) {
		loadConfig(t, content+"services:\n  c:\n    plugin: acme/c\n"+validPolicy, t.TempDir())
		shown, err := showConfig("", nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(shown.Targets) != 2 {
			t.Errorf("expected the services entry to be ignored, got %+v", shown.Targets)
		}
	})
	t.Run("no targets", func(t *testing.T) {
		loadConfig(t, "output: json\n", t.TempDir())
		if _, err := showConfig("", nil); err == nil || !strings.Contains(err.Error(), "no targets are defined") {
			t.Errorf("got %v", err)
		}
	})
}

func TestShowConfig_ConfigFileProblems(t *testing.T) {
	t.Run("no config file", func(t *testing.T) {
		viper.Reset()
		t.Cleanup(viper.Reset)
		if _, err := showConfig("", nil); err == nil || !strings.Contains(err.Error(), "no config file found") {
			t.Errorf("got %v", err)
		}
	})
	t.Run("missing file", func(t *testing.T) {
		viper.Reset()
		t.Cleanup(viper.Reset)
		viper.SetConfigFile(filepath.Join(t.TempDir(), "absent.yml"))
		if _, err := showConfig("", nil); err == nil || !strings.Contains(err.Error(), "does not exist") {
			t.Errorf("got %v", err)
		}
	})
	t.Run("unparsable file", func(t *testing.T) {
		loadConfig(t, "targets: [unclosed\n", t.TempDir())
		if _, err := showConfig("", nil); err == nil || !strings.Contains(err.Error(), "cannot parse config file") {
			t.Errorf("got %v", err)
		}
	})
}

func TestWriteShownText(t *testing.T) {
	loadConfig(t, "output: json\nvars:\n  org: acme\n  token: t0\n  labels: [x, y]\n  nested:\n    k: v\n"+
		"targets:\n  a:\n    plugin: acme/a\n"+validPolicy+"  b:\n    plugin: acme/b\n"+validPolicy,
		pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"}))
	shown, err := showConfig("", nil)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := writeShownText(&buf, shown); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"Config: " + shown.ConfigFile + "\n",
		"\na (targets.a)\n",
		"\nb (targets.b)\n",
		"not installed; run: pvtr install acme/b",
		"targets.a.policy.catalogs",
		"labels",
		"x, y",
		`{"k":"v"}`,
		"(redacted)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output is missing %q:\n%s", want, out)
		}
	}
	// Columns line up: every setting row of target a has its value at the
	// same offset.
	var offsets []int
	for line := range strings.Lines(out) {
		for _, label := range []string{"plugin", "write-directory"} {
			if strings.HasPrefix(line, "  "+label+" ") {
				rest := line[2+len(label):]
				offsets = append(offsets, 2+len(label)+len(rest)-len(strings.TrimLeft(rest, " ")))
			}
		}
	}
	for _, o := range offsets {
		if o != offsets[0] {
			t.Errorf("values are not aligned: %v\n%s", offsets, out)
			break
		}
	}
}

func TestWriteShownText_NoVars(t *testing.T) {
	var buf bytes.Buffer
	shown := shownConfig{ConfigFile: "c.yml", Targets: []shownTarget{{Name: "a", Key: "targets.a"}}}
	if err := writeShownText(&buf, shown); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "  vars") || !strings.Contains(buf.String(), "none") {
		t.Errorf("expected vars to read none:\n%s", buf.String())
	}
}

func TestFormatValue(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{
		{"", `""`},
		{"x", "x"},
		{[]string{}, "(empty)"},
		{[]string{"a", "b"}, "a, b"},
		{[]any{"a", 1}, "a, 1"},
		{map[string]any{"k": "v"}, `{"k":"v"}`},
		{3, "3"},
		{true, "true"},
	} {
		if got := formatValue(c.in); got != c.want {
			t.Errorf("formatValue(%#v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestWriteShownJSON(t *testing.T) {
	loadConfig(t, "vars:\n  retries: 3\n  token: t0\ntargets:\n  a:\n    plugin: acme/a\n"+validPolicy+"  b:\n    plugin: acme/b\n"+validPolicy, t.TempDir())
	shown, err := showConfig("", nil)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := writeShownJSON(&buf, shown); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Config  string `json:"config"`
		Targets []struct {
			Name   string `json:"name"`
			Output struct {
				Value  string `json:"value"`
				Source string `json:"source"`
			} `json:"output"`
			Vars []struct {
				Name     string `json:"name"`
				Value    any    `json:"value"`
				Source   string `json:"source"`
				Redacted bool   `json:"redacted"`
			} `json:"vars"`
		} `json:"targets"`
	}
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, buf.String())
	}
	if decoded.Config != shown.ConfigFile || len(decoded.Targets) != 2 {
		t.Fatalf("decoded = %+v", decoded)
	}
	a := decoded.Targets[0]
	if a.Output.Value != "yaml" || a.Output.Source != sourceDefault {
		t.Errorf("output = %+v", a.Output)
	}
	if len(a.Vars) != 2 || a.Vars[0].Name != "retries" || a.Vars[0].Value != float64(3) || a.Vars[1].Name != "token" || !a.Vars[1].Redacted {
		t.Errorf("vars = %+v", a.Vars)
	}
}

func TestWriteShownJSON_EmptyListsAreArrays(t *testing.T) {
	var buf bytes.Buffer
	if err := writeShownJSON(&buf, shownConfig{Targets: []shownTarget{{Name: "a"}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"vars": []`) {
		t.Errorf("expected an empty vars array:\n%s", buf.String())
	}
	buf.Reset()
	if err := writeShownJSON(&buf, shownConfig{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"targets": []`) {
		t.Errorf("expected an empty targets array:\n%s", buf.String())
	}
}

// runConfigShow runs `pvtr config show` with args against the config already
// loaded into viper.
func runConfigShow(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addConfigCmd()
	c.rootCmd.SetOut(&buf)
	c.rootCmd.SetErr(&buf)
	c.rootCmd.SetArgs(append([]string{"config", "show"}, args...))
	err := c.rootCmd.Execute()
	return buf.String(), err
}

func TestConfigShowCmd(t *testing.T) {
	content := "targets:\n  good:\n    plugin: acme/a\n" + validPolicy + "  other:\n    plugin: acme/b\n" + validPolicy

	t.Run("text", func(t *testing.T) {
		loadConfig(t, content, t.TempDir())
		out, err := runConfigShow(t)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !strings.Contains(out, "good (targets.good)") || !strings.Contains(out, "other (targets.other)") {
			t.Errorf("expected both targets:\n%s", out)
		}
	})
	t.Run("json and --target", func(t *testing.T) {
		loadConfig(t, content, t.TempDir())
		out, err := runConfigShow(t, "--format", "json", "--target", "good")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		var decoded shownConfig
		if err := json.Unmarshal([]byte(out), &decoded); err != nil {
			t.Fatalf("not JSON: %v\n%s", err, out)
		}
		if len(decoded.Targets) != 1 || decoded.Targets[0].Name != "good" {
			t.Errorf("targets = %+v", decoded.Targets)
		}
	})
	t.Run("PVTR_TARGET picks the target", func(t *testing.T) {
		t.Setenv("PVTR_TARGET", "other")
		loadConfig(t, content, t.TempDir())
		out, err := runConfigShow(t)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if strings.Contains(out, "good") || !strings.Contains(out, "other (targets.other)") {
			t.Errorf("expected only target other:\n%s", out)
		}
	})
	t.Run("an unknown format fails without usage", func(t *testing.T) {
		loadConfig(t, content, t.TempDir())
		out, err := runConfigShow(t, "--format", "xml")
		if err == nil || !strings.Contains(err.Error(), `unknown --format "xml"`) {
			t.Errorf("got %v", err)
		}
		if strings.Contains(out, "Usage:") {
			t.Errorf("expected no usage text:\n%s", out)
		}
	})
	t.Run("an unknown target fails", func(t *testing.T) {
		loadConfig(t, content, t.TempDir())
		if _, err := runConfigShow(t, "--target", "nope"); err == nil {
			t.Error("expected an error")
		}
	})
	t.Run("rejects arguments", func(t *testing.T) {
		t.Cleanup(viper.Reset)
		if _, err := runConfigShow(t, "extra"); err == nil {
			t.Error("expected an error for a positional argument")
		}
	})
}
