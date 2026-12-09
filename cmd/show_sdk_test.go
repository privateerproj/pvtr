package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/config"
)

// The TestSDKMirror_Show* tests hold config show to the rules it copies from
// config.NewConfig (see the list above inheritedTopLevelVars in show.go).
// Each case loads a config, asks show what a target runs with, then builds
// the same target's config with the SDK and compares every value.

type showMirrorCase struct {
	name    string
	content string
	target  string
	env     map[string]string
}

func showMirrorCases() []showMirrorCase {
	base := "targets:\n  my-repo:\n    plugin: acme/a\n"
	return []showMirrorCase{
		{name: "defaults", content: base + validPolicy, target: "my-repo"},
		{name: "top-level settings", target: "my-repo",
			content: "output: JSON\nloglevel: info\ninvasive: true\nwrite: false\n" + base + validPolicy},
		{name: "target settings win", target: "my-repo",
			content: "loglevel: info\n" + base + "    loglevel: debug\n    invasive: true\n" + validPolicy},
		{name: "target invasive false does not turn off top level", target: "my-repo",
			content: "invasive: true\n" + base + "    invasive: false\n" + validPolicy},
		{name: "policy fallback per field", target: "my-repo",
			content: "policy:\n  catalogs: [top]\n  applicability: [top-app]\n" + base + "    policy:\n      applicability: [own]\n"},
		{name: "no policy", content: base, target: "my-repo"},
		{name: "vars merge", target: "my-repo",
			content: "vars:\n  org: acme\n  shared: top\n  retries: 3\n  labels: [a, b]\n" + base + validPolicy +
				"    vars:\n      shared: own\n      nested:\n        k: v\n"},
		{name: "inherited ai settings", target: "my-repo",
			content: "ai_model: m1\nai_provider: p1\nvars:\n  ai_provider: own\n" + base + validPolicy},
		{name: "inherited ai setting from the environment", target: "my-repo",
			content: base + validPolicy, env: map[string]string{"PVTR_AI_BASE_URL": "http://localhost"}},
		{name: "environment tiers", target: "my-repo",
			content: "vars:\n  org: acme\n  repo: r\n" + base + validPolicy,
			env: map[string]string{
				"PVTR_VARS_ORG":                  "global",
				"PVTR_VARS_REPO":                 "global",
				"PVTR_TARGETS_MY_REPO_VARS_REPO": "target",
				"PVTR_TARGETS_OTHER_VARS_ORG":    "other",
			}},
		{name: "environment typed values", target: "my-repo",
			content: "vars:\n  retries: 3\n  debug: false\n  ratio: 0.5\n  count: 2\n" + base + validPolicy,
			env: map[string]string{
				"PVTR_VARS_RETRIES": "7",
				"PVTR_VARS_DEBUG":   "true",
				"PVTR_VARS_RATIO":   "1.5",
				"PVTR_VARS_COUNT":   "many",
			}},
		{name: "environment adds vars", target: "my-repo", content: base + validPolicy,
			env: map[string]string{"PVTR_VARS_NEW_ONE": "x", "PVTR_TARGETS_MY_REPO_VARS_Other-Thing": "y"}},
		{name: "environment variable in the var's own spelling", target: "my-repo",
			content: "vars:\n  api-key: k\n" + base + validPolicy, env: map[string]string{"PVTR_VARS_API-KEY": "from-env"}},
		{name: "legacy services", target: "my-repo",
			content: "vars:\n  org: acme\n" + strings.Replace(base, "targets:", "services:", 1) + validPolicy,
			env:     map[string]string{"PVTR_SERVICES_MY_REPO_VARS_ORG": "legacy"}},
		{name: "services ignored when targets is set", target: "my-repo",
			content: base + validPolicy + "services:\n  my-repo:\n    plugin: acme/b\n    loglevel: trace\n",
			env:     map[string]string{"PVTR_SERVICES_MY_REPO_VARS_ORG": "legacy"}},
		{name: "mixed case target name", target: "My-Repo",
			content: strings.Replace(base, "my-repo", "My-Repo", 1) + "    vars:\n      x: 1\n" + validPolicy,
			env:     map[string]string{"PVTR_TARGETS_MY_REPO_VARS_X": "2"}},
		{name: "environment over top-level settings", target: "my-repo", content: "output: json\n" + base + validPolicy,
			env: map[string]string{"PVTR_OUTPUT": "sarif", "PVTR_LOGLEVEL": "warn"}},
	}
}

// sdkConfig loads the case and returns config show's view of the target and
// the SDK's. show runs first, because config.NewConfig writes the target's
// vars into the map viper holds for the top-level vars.
func sdkConfig(t *testing.T, c showMirrorCase) (shownTarget, []shownVar, config.Config) {
	t.Helper()
	for k, v := range c.env {
		t.Setenv(k, v)
	}
	writeDir := t.TempDir()
	content := strings.Replace(c.content, "targets:", "write-directory: "+writeDir+"\ntargets:", 1)
	if !strings.Contains(content, writeDir) {
		content = "write-directory: " + writeDir + "\n" + content
	}
	loadConfig(t, content, t.TempDir())

	shown, err := showConfig(c.target, nil)
	if err != nil {
		t.Fatalf("showConfig: %v", err)
	}
	target := shown.Targets[0]
	key := strings.SplitN(target.Key, ".", 2)[0]
	file := viper.New()
	file.SetConfigFile(viper.ConfigFileUsed())
	if err := file.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	raw := effectiveVars(sources{file: file}, key, target.Name)

	viper.Set("target", c.target)
	return target, raw, config.NewConfig(nil)
}

func TestSDKMirror_ShowSettings(t *testing.T) {
	for _, c := range showMirrorCases() {
		t.Run(c.name, func(t *testing.T) {
			shown, _, cfg := sdkConfig(t, c)

			for _, check := range []struct {
				name      string
				show, sdk any
			}{
				{"output", shown.Output.Value, cfg.Output},
				{"loglevel", shown.LogLevel.Value, cfg.LogLevel},
				{"write", shown.Write.Value, cfg.Write},
				{"write-directory", shown.WriteDir.Value, cfg.WriteDirectory},
				{"invasive", shown.Invasive.Value, cfg.Invasive},
				{"catalogs", stringList(shown.Catalogs.Value), stringList(cfg.Policy.ControlCatalogs)},
				{"applicability", stringList(shown.Applicability.Value), stringList(cfg.Policy.Applicability)},
			} {
				if !reflect.DeepEqual(check.show, check.sdk) {
					t.Errorf("%s: show says %#v, the SDK uses %#v", check.name, check.show, check.sdk)
				}
			}
		})
	}
}

func TestSDKMirror_ShowVars(t *testing.T) {
	for _, c := range showMirrorCases() {
		t.Run(c.name, func(t *testing.T) {
			_, raw, cfg := sdkConfig(t, c)

			show := map[string]any{}
			for _, v := range raw {
				show[v.Name] = v.Value
			}
			if !reflect.DeepEqual(show, map[string]any(cfg.Vars)) {
				t.Errorf("vars differ:\nshow: %#v\nSDK:  %#v", show, cfg.Vars)
			}
		})
	}
}

// Every var the SDK hides in its own logs is hidden by config show too. The
// SDK logs a target's vars at trace level, with sensitive values replaced by
// REDACTED, in <write-directory>/<target>/<target>.log.
func TestSDKMirror_ShowRedaction(t *testing.T) {
	names := []string{
		"token", "github_token", "TokenValue", "auth", "oauth_client", "password", "db_password",
		"secret", "client-secret", "apikey", "api_key", "ai_api_key", "org", "repo", "key", "author_name",
	}
	var vars strings.Builder
	for _, n := range names {
		fmt.Fprintf(&vars, "      %s: value-of-%s\n", n, strings.ToLower(n))
	}
	writeDir := t.TempDir()
	loadConfig(t, "write-directory: "+writeDir+"\nwrite: true\ntargets:\n  a:\n    plugin: acme/a\n    loglevel: trace\n"+
		validPolicy+"    vars:\n"+vars.String(), t.TempDir())

	shown, err := showConfig("a", nil)
	if err != nil {
		t.Fatal(err)
	}
	viper.Set("target", "a")
	cfg := config.NewConfig(nil)
	if cfg.Error != nil {
		t.Fatalf("NewConfig: %v", cfg.Error)
	}
	log, err := os.ReadFile(filepath.Join(writeDir, "a", "a.log"))
	if err != nil {
		t.Fatalf("the SDK wrote no log: %v", err)
	}
	if !strings.Contains(string(log), "Using vars") {
		t.Fatalf("the SDK log does not list the vars:\n%s", log)
	}

	for _, n := range names {
		lower := strings.ToLower(n)
		sdkHides := !strings.Contains(string(log), "value-of-"+lower)
		v := varNamed(t, shown.Targets[0].Vars, lower)
		if sdkHides && !v.Redacted {
			t.Errorf("the SDK hides %s but config show prints it", n)
		}
		if !sdkHides && v.Redacted && !sensitiveVar(n) {
			t.Errorf("config show hides %s for no reason", n)
		}
	}
}

// stringList reads a policy list from either side as a []string, so an
// empty list and nil compare equal.
func stringList(v any) []string {
	switch l := v.(type) {
	case []string:
		return append([]string{}, l...)
	case nil:
		return []string{}
	}
	return []string{fmt.Sprint(v)}
}
