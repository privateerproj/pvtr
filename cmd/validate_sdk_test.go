package cmd

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"text/tabwriter"

	"github.com/hashicorp/go-hclog"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/command/harness"
	"github.com/privateerproj/privateer-sdk/config"
)

// The TestSDKMirror_* tests hold validate to the rules it copies from the SDK
// (see the list above validOutputTypes in validate.go). Each one asks the
// SDK's own code, through its public API, what pvtr run would do with an
// input, and checks validate agrees. If the SDK changes one of these rules,
// the matching test fails here and the copy can be updated.

// sdkRun runs the SDK's run entry point, the one pvtr run uses, with no log
// output, and returns its exit code.
func sdkRun(t *testing.T, plugins ...*command.PluginPkg) int {
	t.Helper()
	w := tabwriter.NewWriter(&bytes.Buffer{}, 0, 0, 1, ' ', 0)
	return harness.Run(context.Background(), w, hclog.NewNullLogger(), func() []*command.PluginPkg { return plugins })
}

// hasError reports whether the report has an error at scope.
func hasError(report validationReport, scope string) bool {
	for _, f := range report.Findings {
		if f.Severity == severityError && f.Scope == scope {
			return true
		}
	}
	return false
}

// With autoinstall on, validate reports a missing plugin as an error exactly
// when run's preflight gives up before it contacts grc.store. A local hub
// counts requests: the preflight either refuses offline (no request) or goes
// on to resolve the plugin, which this hub then fails.
func TestSDKMirror_AutoinstallPreflight(t *testing.T) {
	var requests atomic.Int64
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	t.Cleanup(hub.Close)

	cases := []struct {
		name, plugin string
		corrupt      bool // plugins.json cannot be parsed
	}{
		{"installable", "acme/absent", false},
		{"installable with dots", "acme.io/scanner_v2", false},
		{"bare name", "scanner", false},
		{"reserved local", "local/foo", false},
		{"reserved catalogs, any case", "CATALOGS/foo", false},
		{"invalid namespace", "-acme/foo", false},
		{"invalid plugin id", "acme/foo/bar", false},
		{"empty plugin id", "acme/", false},
		{"unreadable plugins.json", "acme/absent", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if c.corrupt {
				writeManifest(t, dir, "{not json")
			}
			loadConfig(t, "autoinstall: true\ntargets:\n  one:\n    plugin: "+c.plugin+"\n"+validPolicy, dir)
			viper.Set("hub-url", hub.URL)

			validateRefuses := hasError(validateConfig(""), "targets.one")

			before := requests.Load()
			code := sdkRun(t)
			if code != command.BadUsage {
				t.Fatalf("expected the preflight to fail against the test hub, got exit code %d", code)
			}
			sdkRefusesOffline := requests.Load() == before

			if validateRefuses != sdkRefusesOffline {
				t.Errorf("plugin %q: validate reports an error = %v, but the SDK preflight refuses it before contacting the hub = %v",
					c.plugin, validateRefuses, sdkRefusesOffline)
			}
		})
	}
}

// validate accepts a concurrency value exactly when run does. A run with a
// bad value stops with BadUsage before starting any plugin; with a good one
// it goes on to start the plugin, whose binary is missing here.
func TestSDKMirror_Concurrency(t *testing.T) {
	for _, value := range []string{"1", "0", "4", "-1", "two", "1.5", "", " 2"} {
		t.Run(value, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			viper.Set("concurrency", value)

			report := validationReport{}
			checkConcurrency(&report)
			validateRejects := hasError(report, "concurrency")

			plugin := &command.PluginPkg{
				Name:          "acme/scanner",
				ServiceTarget: "one",
				Requested:     true,
				Installed:     true,
				Command:       exec.Command(filepath.Join(t.TempDir(), "missing")),
			}
			sdkRejects := sdkRun(t, plugin) == command.BadUsage

			if validateRejects != sdkRejects {
				t.Errorf("concurrency %q: validate rejects = %v, run rejects = %v", value, validateRejects, sdkRejects)
			}
		})
	}
}

// validate accepts an output type exactly when config.NewConfig does.
func TestSDKMirror_OutputTypes(t *testing.T) {
	for _, output := range append(slices.Clone(validOutputTypes), "xml", "text", "SARIF", " json ") {
		t.Run(output, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			viper.Set("output", output)

			report := validationReport{}
			checkTopLevel(&report)
			validateRejects := hasError(report, "output")

			err := config.NewConfig(nil).Error
			sdkRejects := err != nil && strings.Contains(err.Error(), "output")

			if validateRejects != sdkRejects {
				t.Errorf("output %q: validate rejects = %v, the SDK rejects = %v (%v)", output, validateRejects, sdkRejects, err)
			}
		})
	}
}

// Every level validate accepts is one hclog recognizes, and the rest fall
// back to hclog's default, which is why validate only warns about them.
func TestSDKMirror_LogLevels(t *testing.T) {
	for _, level := range append(slices.Clone(validLogLevels), "verbose", "warning", "fatal") {
		recognized := hclog.LevelFromString(level) != hclog.NoLevel
		if recognized != slices.Contains(validLogLevels, level) {
			t.Errorf("loglevel %q: hclog recognizes it = %v, validate accepts it = %v", level, recognized, !recognized)
		}
	}
}

// varSetByEnv says an environment variable overrides a var exactly when the
// SDK's env overlay (config.NewConfig) applies it to that target.
func TestSDKMirror_VarEnvOverrides(t *testing.T) {
	const placeholder, fromEnv = "<api key>", "from-env"
	cases := []struct {
		key, env string
	}{
		{"targets", "PVTR_VARS_API_KEY"},
		{"targets", "pvtr_vars_api_key"},
		{"targets", "PVTR_TARGETS_MY_REPO_VARS_API_KEY"},
		{"targets", "PVTR_TARGETS_MY_REPO_VARS_API-KEY"},
		{"targets", "PVTR_TARGETS_MY_REPO_VARS_api-key"},
		{"targets", "PVTR_VARS_Api-Key"},
		{"targets", "PVTR_VARS_API.KEY"},
		{"targets", "PVTR_TARGETS_MY-REPO_VARS_API_KEY"},
		{"targets", "PVTR_TARGETS_OTHER_VARS_API_KEY"},
		{"targets", "PVTR_SERVICES_MY_REPO_VARS_API_KEY"},
		{"targets", "PVTR_VAR_API_KEY"},
		{"targets", "PVTR_VARS_API_KEYS"},
		{"services", "PVTR_SERVICES_MY_REPO_VARS_API_KEY"},
		{"services", "PVTR_TARGETS_MY_REPO_VARS_API_KEY"},
		{"services", "PVTR_VARS_API_KEY"},
	}
	for _, c := range cases {
		t.Run(c.key+"/"+c.env, func(t *testing.T) {
			t.Setenv(c.env, fromEnv)
			loadConfig(t, c.key+":\n  my-repo:\n    plugin: acme/scanner\n    vars:\n      api-key: \""+placeholder+"\"\n"+validPolicy, t.TempDir())
			viper.Set("target", "my-repo")

			sdkApplies := config.NewConfig(nil).Vars["api-key"] == fromEnv
			validateApplies := varSetByEnv(c.key, "my-repo", "api-key")

			if validateApplies != sdkApplies {
				t.Errorf("%s with %s: validate counts it as an override = %v, the SDK applies it = %v", c.env, c.key, validateApplies, sdkApplies)
			}
		})
	}
}
