package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"text/tabwriter"

	"github.com/hashicorp/go-hclog"
	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/command/harness"
	"github.com/privateerproj/privateer-sdk/config"
	"github.com/privateerproj/privateer-sdk/pluginkit"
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
		name, plugin, version string
		corrupt               bool // plugins.json cannot be parsed
	}{
		{"installable", "acme/absent", "", false},
		{"installable with dots", "acme.io/scanner_v2", "", false},
		{"installable with valid version", "acme/absent", "1.2.3", false},
		{"invalid version with slash", "acme/absent", "1.0/bad", false},
		{"invalid version with at", "acme/absent", "1.0.0@extra", false},
		{"invalid version with traversal", "acme/absent", "../1.0", false},
		{"invalid version leading dash", "acme/absent", "-1.0", false},
		{"bare name", "scanner", "", false},
		{"reserved local", "local/foo", "", false},
		{"reserved catalogs, any case", "CATALOGS/foo", "", false},
		{"invalid namespace", "-acme/foo", "", false},
		{"invalid plugin id", "acme/foo/bar", "", false},
		{"empty plugin id", "acme/", "", false},
		{"unreadable plugins.json", "acme/absent", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if c.corrupt {
				writeManifest(t, dir, "{not json")
			}
			versionLine := ""
			if c.version != "" {
				versionLine = "    version: " + c.version + "\n"
			}
			loadConfig(t, "autoinstall: true\ntargets:\n  one:\n    plugin: "+c.plugin+"\n"+versionLine+validPolicy, dir)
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

	// A plugin that is installed but refused by require-signed-plugins is not
	// missing, so the preflight does not install it: validate must agree with
	// the run that refuses it offline instead of promising an autoinstall.
	t.Run("refused by require-signed-plugins", func(t *testing.T) {
		dir := pluginsDirFrom(t, []manifestPlugin{
			{Name: "acme/unsigned", Version: "1.0.0", BinaryPath: "unsigned", Coordinate: "acme/unsigned"},
		})
		loadConfig(t, "autoinstall: true\nrequire-signed-plugins: true\ntargets:\n  one:\n    plugin: acme/unsigned\n"+validPolicy, dir)
		viper.Set("hub-url", hub.URL)

		validateRefuses := hasError(validateConfig(""), "targets.one")

		before := requests.Load()
		pkg := harness.NewPluginPkg("acme/unsigned", config.GetServiceVersion("one"), "one")
		pkg.Requested = true
		if code := sdkRun(t, pkg); code != command.BadUsage {
			t.Fatalf("expected the run to refuse the plugin, got exit code %d", code)
		}
		sdkRefusesOffline := requests.Load() == before

		if !sdkRefusesOffline {
			t.Fatal("expected the run to refuse the plugin without contacting the hub")
		}
		if !validateRefuses {
			t.Errorf("validate reports no error, but the SDK run refuses the plugin:\n%s", messages(validateConfig("")))
		}
	})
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
	for _, output := range []string{"yaml", "json", "sarif", "gemara", "junit", "markdown", "xml", "text", "SARIF", " json "} {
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

// lookupManifestPlugin and missingBinaryHint mirror the SDK's manifest entry
// selection (getBinary via FindVersion / Latest) and reinstallHint's
// Coordinate classification (grc.store coord@version vs empty-Coordinate
// non-grc.store), while formatting pvtr-specific recovery guidance.
func TestSDKMirror_MissingBinaryHint(t *testing.T) {
	cases := []struct {
		name    string
		entries []manifestPlugin
		missing []string
		plugin  string
		version string // config version pin (may carry leading "v")
	}{
		{
			name:    "local plugin",
			entries: []manifestPlugin{{Name: "local/myplugin", Version: "local", BinaryPath: filepath.Join("local", "myplugin")}},
			missing: []string{filepath.Join("local", "myplugin")},
			plugin:  "local/myplugin",
		},
		{
			name:    "registry plugin",
			entries: []manifestPlugin{{Name: "acme/gone", Version: "1.0.0", BinaryPath: "gone", Coordinate: "acme/gone"}},
			missing: []string{"gone"},
			plugin:  "acme/gone",
		},
		{
			name: "registry plugin with Name differing from Coordinate",
			entries: []manifestPlugin{{
				Name:       "ossf/pvtr-github-repo-scanner",
				Version:    "0.2.0",
				BinaryPath: "scanner",
				Coordinate: "openssf/github-repo",
			}},
			missing: []string{"scanner"},
			plugin:  "ossf/pvtr-github-repo-scanner",
		},
		{
			name:    "legacy empty-coordinate entry",
			entries: []manifestPlugin{{Name: "acme/legacy", Version: "0.9.0", BinaryPath: "legacy"}},
			missing: []string{"legacy"},
			plugin:  "acme/legacy",
		},
		{
			name: "pinned version in multi-version manifest",
			entries: []manifestPlugin{
				{Name: "acme/a", Version: "1.0.0", BinaryPath: "a/1/a", Coordinate: "acme/a"},
				{Name: "acme/a", Version: "2.0.0", BinaryPath: "a/2/a", Coordinate: "acme/a"},
			},
			missing: []string{"a/1/a"},
			plugin:  "acme/a",
			version: "v1.0.0",
		},
		{
			name: "unpinned multi-version manifest resolves latest",
			entries: []manifestPlugin{
				{Name: "acme/a", Version: "1.0.0", BinaryPath: "a/1/a", Coordinate: "acme/a-old"},
				{Name: "acme/a", Version: "2.0.0", BinaryPath: "a/2/a", Coordinate: "acme/a"},
			},
			missing: []string{"a/2/a"},
			plugin:  "acme/a",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := pluginsDirFrom(t, tc.entries, tc.missing...)
			cfg := "targets:\n  one:\n    plugin: " + tc.plugin + "\n"
			if tc.version != "" {
				cfg += "    version: " + tc.version + "\n"
			}
			loadConfig(t, cfg+validPolicy, dir)

			normVersion := config.GetServiceVersion("one")
			pkg := harness.NewPluginPkg(tc.plugin, normVersion, "one")
			if !pkg.Installed {
				t.Fatalf("expected NewPluginPkg to resolve manifest entry, got error: %v", pkg.Error)
			}

			query := tc.plugin
			if normVersion != "" {
				query += "@" + normVersion
			}
			var out bytes.Buffer
			verifyErr := command.VerifyInstalledPlugins(&out, command.VerifyOptions{Plugins: []string{query}, JSON: true})
			if !errors.Is(verifyErr, command.ErrVerifyFailed) {
				t.Fatalf("expected VerifyInstalledPlugins error wrapping ErrVerifyFailed, got %v", verifyErr)
			}
			var results []command.VerifyResult
			if err := json.Unmarshal(out.Bytes(), &results); err != nil || len(results) == 0 {
				t.Fatalf("unexpected VerifyInstalledPlugins output (%v): %s", err, out.String())
			}
			if tc.version != "" && len(results) != 1 {
				t.Fatalf("expected 1 VerifyResult for pinned query %q, got %d: %s", query, len(results), out.String())
			}

			var sdkResult command.VerifyResult
			foundSDKResult := false
			for _, r := range results {
				if filepath.Clean(r.BinaryPath) == filepath.Clean(pkg.Path) {
					sdkResult = r
					foundSDKResult = true
					break
				}
			}
			if !foundSDKResult {
				t.Fatalf("no VerifyResult matched NewPluginPkg path %q in %s", pkg.Path, out.String())
			}
			if sdkResult.Status != command.VerifyStatusMissing {
				t.Errorf("VerifyResult.Status = %q, want %q (message: %q)", sdkResult.Status, command.VerifyStatusMissing, sdkResult.Message)
			}

			entry, ok, err := lookupManifestPlugin(dir, tc.plugin, normVersion, pkg.Path)
			if err != nil || !ok {
				t.Fatalf("lookupManifestPlugin failed: ok=%v err=%v", ok, err)
			}
			if entry.Name != sdkResult.Name || entry.Version != sdkResult.Version {
				t.Errorf("lookupManifestPlugin resolved %s@%s, SDK resolved %s@%s", entry.Name, entry.Version, sdkResult.Name, sdkResult.Version)
			}
			if gotPath := filepath.Clean(filepath.Join(dir, entry.BinaryPath)); gotPath != filepath.Clean(pkg.Path) {
				t.Errorf("lookupManifestPlugin resolved %q, SDK NewPluginPkg resolved %q", gotPath, pkg.Path)
			}
			sdkMsg := sdkResult.Message

			report := validateConfig("")
			valMsg := messages(report)

			if _, after, hasStoreHint := strings.Cut(sdkMsg, "pvtr install "); hasStoreHint {
				sdkTarget, _, _ := strings.Cut(strings.TrimSuffix(after, "`"), "`")
				if !strings.Contains(valMsg, "pvtr install "+sdkTarget) {
					t.Errorf("SDK suggests %q, but validate did not include %q:\n%s", sdkMsg, "pvtr install "+sdkTarget, valMsg)
				}
			} else if strings.Contains(sdkMsg, "original local binary") {
				if strings.Contains(valMsg, "pvtr install "+tc.plugin) {
					t.Errorf("SDK avoids registry install (%q), but validate suggested pvtr install %s:\n%s", sdkMsg, tc.plugin, valMsg)
				}
			} else {
				t.Fatalf("unexpected SDK verify message: %q", sdkMsg)
			}
		})
	}
}

// validate only appends an install hint when NewPluginPkg fails because the
// plugin is absent from plugins.json — not when verification fails, the
// manifest cannot be read, or require-signed-plugins blocks local installation.
func TestSDKMirror_NotInstalledClassification(t *testing.T) {
	cases := []struct {
		name                      string
		setup                     func(t *testing.T) string
		plugin                    string
		version                   string
		requireSigned             bool
		verifyLocalInstallRefused bool
		wantVerification          bool
		wantManifestErr           bool
		wantHint                  bool
	}{
		{
			name:     "absent registry plugin",
			setup:    func(t *testing.T) string { return t.TempDir() },
			plugin:   "acme/absent",
			wantHint: true,
		},
		{
			name: "absent pinned version when another version is installed",
			setup: func(t *testing.T) string {
				return pluginsDirFrom(t, []manifestPlugin{
					{Name: "acme/a", Version: "1.0.0", BinaryPath: "a", Coordinate: "acme/a"},
				})
			},
			plugin:   "acme/a",
			version:  "v2.0.0",
			wantHint: true,
		},
		{
			name:     "absent local plugin",
			setup:    func(t *testing.T) string { return t.TempDir() },
			plugin:   "local/missing",
			wantHint: true,
		},
		{
			name:                      "absent local plugin under require-signed-plugins",
			setup:                     func(t *testing.T) string { return t.TempDir() },
			plugin:                    "local/missing",
			requireSigned:             true,
			verifyLocalInstallRefused: true,
			wantHint:                  false,
		},
		{
			name: "refused unsigned local plugin under require-signed-plugins",
			setup: func(t *testing.T) string {
				return pluginsDirFrom(t, []manifestPlugin{
					{Name: "local/mine", Version: "local", BinaryPath: filepath.Join("local", "mine")},
				})
			},
			plugin:           "local/mine",
			requireSigned:    true,
			wantVerification: true,
			wantHint:         false,
		},
		{
			name: "refused unrecorded binaryDigest under require-signed-plugins",
			setup: func(t *testing.T) string {
				return pluginsDirFrom(t, []manifestPlugin{{
					Name:           "acme/old",
					Version:        "1.0.0",
					BinaryPath:     "old",
					Coordinate:     "acme/old",
					IndexDigest:    "sha256:index",
					SignerIdentity: "keyless:test",
				}})
			},
			plugin:           "acme/old",
			requireSigned:    true,
			wantVerification: true,
			wantHint:         false,
		},
		{
			name: "refused pinned version under require-signed-plugins",
			setup: func(t *testing.T) string {
				return pluginsDirFrom(t, []manifestPlugin{
					{
						Name:           "acme/a",
						Version:        "1.0.0",
						BinaryPath:     "a/1/a",
						Coordinate:     "acme/a",
						IndexDigest:    "sha256:index",
						SignerIdentity: "keyless:test",
						BinaryDigest:   "sha256:binary",
					},
					{
						Name:           "acme/a",
						Version:        "2.0.0",
						BinaryPath:     "a/2/a",
						Coordinate:     "acme/a",
						IndexDigest:    "sha256:index",
						SignerIdentity: "keyless:test",
					},
				})
			},
			plugin:           "acme/a",
			version:          "v2.0.0",
			requireSigned:    true,
			wantVerification: true,
			wantHint:         false,
		},
		{
			name: "corrupt plugins.json",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				writeManifest(t, dir, "{not json")
				return dir
			},
			plugin:           "acme/absent",
			wantVerification: false,
			wantManifestErr:  true,
			wantHint:         false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := tc.setup(t)
			cfg := ""
			if tc.requireSigned {
				cfg += "require-signed-plugins: true\n"
			}
			cfg += "targets:\n  one:\n    plugin: " + tc.plugin + "\n"
			if tc.version != "" {
				cfg += "    version: " + tc.version + "\n"
			}
			loadConfig(t, cfg+validPolicy, dir)

			normVersion := config.GetServiceVersion("one")
			pkg := harness.NewPluginPkg(tc.plugin, normVersion, "one")
			if pkg.Installed {
				t.Fatal("expected NewPluginPkg to report Installed=false")
			}
			if got := errors.Is(pkg.Error, command.ErrPluginVerification); got != tc.wantVerification {
				t.Errorf("errors.Is(pkg.Error, ErrPluginVerification) = %v, want %v (err=%v)", got, tc.wantVerification, pkg.Error)
			}
			_, manifestErr := loadManifestPlugins(dir)
			if got := manifestErr != nil; got != tc.wantManifestErr {
				t.Errorf("manifest load error = %v, wantErr=%v (SDK err=%v)", manifestErr, tc.wantManifestErr, pkg.Error)
			}

			valMsg := messages(validateConfig(""))
			hasInstallHint := strings.Contains(valMsg, "; install it with:")
			if hasInstallHint != tc.wantHint {
				t.Errorf("wantHint=%v (SDK err=%v, isVerification=%v), got:\n%s",
					tc.wantHint, pkg.Error, errors.Is(pkg.Error, command.ErrPluginVerification), valMsg)
			}
			if tc.verifyLocalInstallRefused {
				if !config.RequireSignedPlugins() {
					t.Fatal("expected config.RequireSignedPlugins() = true")
				}
				localBin := filepath.Join(t.TempDir(), "missing")
				if err := os.WriteFile(localBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
					t.Fatalf("write local binary: %v", err)
				}
				installCmd := harness.GetInstallCmd(func() harness.Writer {
					return tabwriter.NewWriter(&bytes.Buffer{}, 0, 0, 1, ' ', 0)
				})
				installCmd.SetArgs([]string{"--local", localBin})
				installCmd.SetOut(&bytes.Buffer{})
				installCmd.SetErr(&bytes.Buffer{})
				err := installCmd.ExecuteContext(context.Background())
				if err == nil {
					t.Fatal("expected SDK install --local to fail when require-signed-plugins is enabled")
				}
				for _, want := range []string{"refusing to install a local plugin binary", "require-signed-plugins is enabled"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("SDK install --local error %q does not contain %q", err.Error(), want)
					}
				}
				if strings.Contains(valMsg, "--local") || strings.Contains(valMsg, "the file must be named") {
					t.Errorf("validate must not suggest --local when SDK refuses local install:\n%s", valMsg)
				}
			}
		})
	}
}

func TestSDKMirror_UnreadableBinaryDigest(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix file permissions")
	}

	t.Run("execute-only binary with recorded digest fails both validate and run", func(t *testing.T) {
		plugins := pluginsDirFrom(t, []manifestPlugin{
			{Name: "acme/unreadable", Version: "1.0.0", BinaryPath: "unreadable", Coordinate: "acme/unreadable", BinaryDigest: doctorBinaryDigest()},
		})
		bin := filepath.Join(plugins, "unreadable")
		if err := os.Chmod(bin, 0o111); err != nil {
			t.Fatalf("chmod: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(bin, 0o755) })

		loadConfig(t, "targets:\n  one:\n    plugin: acme/unreadable\n"+validPolicy, plugins)

		validateRejects := hasError(validateConfig(""), "targets.one")
		sdkRejects := sdkRun(t, harness.GetPlugins()...) == command.BadUsage
		if !validateRejects || !sdkRejects {
			t.Errorf("validateRejects=%v, sdkRejects=%v; want both true", validateRejects, sdkRejects)
		}
	})

	t.Run("readable symlink outside binaries-path passes both validate and verifyBeforeExec", func(t *testing.T) {
		outsideDir := t.TempDir()
		outsideBin := filepath.Join(outsideDir, "outside")
		if err := os.WriteFile(outsideBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatalf("write outside bin: %v", err)
		}
		plugins := pluginsDirFrom(t, []manifestPlugin{
			{Name: "acme/linked", Version: "1.0.0", BinaryPath: "linked", Coordinate: "acme/linked", BinaryDigest: doctorBinaryDigest()},
		}, "linked")
		link := filepath.Join(plugins, "linked")
		if err := os.Symlink(outsideBin, link); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}

		loadConfig(t, "targets:\n  one:\n    plugin: acme/linked\n"+validPolicy, plugins)

		validateRejects := hasError(validateConfig(""), "targets.one")
		sdkRejectsBadUsage := sdkRun(t, harness.GetPlugins()...) == command.BadUsage
		if validateRejects || sdkRejectsBadUsage {
			t.Errorf("validateRejects=%v, sdkRejectsBadUsage=%v; want both false", validateRejects, sdkRejectsBadUsage)
		}
	})

	t.Run("tampered symlink outside binaries-path fails both validate and verifyBeforeExec", func(t *testing.T) {
		outsideDir := t.TempDir()
		outsideBin := filepath.Join(outsideDir, "outside")
		if err := os.WriteFile(outsideBin, []byte("#!/bin/sh\necho tampered\n"), 0o755); err != nil {
			t.Fatalf("write outside bin: %v", err)
		}
		plugins := pluginsDirFrom(t, []manifestPlugin{
			{Name: "acme/linked", Version: "1.0.0", BinaryPath: "linked", Coordinate: "acme/linked", BinaryDigest: doctorBinaryDigest()},
		}, "linked")
		link := filepath.Join(plugins, "linked")
		if err := os.Symlink(outsideBin, link); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}

		loadConfig(t, "targets:\n  one:\n    plugin: acme/linked\n"+validPolicy, plugins)

		validateRejects := hasError(validateConfig(""), "targets.one")
		sdkRejects := sdkRun(t, harness.GetPlugins()...) == command.BadUsage
		if !validateRejects || !sdkRejects {
			t.Errorf("validateRejects=%v, sdkRejects=%v; want both true", validateRejects, sdkRejects)
		}
	})

	t.Run("tampered non-local binaryPath outside binaries-path fails both validate and verifyBeforeExec", func(t *testing.T) {
		plugins := pluginsDirWithExternalBinary(t, manifestPlugin{
			Name: "acme/outside", Version: "1.0.0", Coordinate: "acme/outside", BinaryDigest: doctorBinaryDigest(),
		}, "#!/bin/sh\necho tampered\n")

		loadConfig(t, "targets:\n  one:\n    plugin: acme/outside\n"+validPolicy, plugins)

		validateRejects := hasError(validateConfig(""), "targets.one")
		sdkRejects := sdkRun(t, harness.GetPlugins()...) == command.BadUsage
		if !validateRejects || !sdkRejects {
			t.Errorf("validateRejects=%v, sdkRejects=%v; want both true", validateRejects, sdkRejects)
		}
	})
}

// validate reports an error on an all-blank policy list exactly when the SDK's
// Mobilize fails to match any suite or requirement, and only warns on a mixed
// list that still includes a matching entry so Mobilize succeeds.
func TestSDKMirror_PolicyBlankEntries(t *testing.T) {
	const testCatalogYAML = `title: Test Catalog
metadata:
  id: test-catalog
  type: ControlCatalog
  gemara-version: v1.0.0
  description: Minimal catalog for SDK policy mirror tests.
controls:
  - id: T.C01
    family: test
    title: Test Control
    objective: Verify catalog and applicability matching.
    assessment-requirements:
      - id: T.C01.TR01
        text: Must match default applicability.
        applicability: [default]
`
	catalogFS := fstest.MapFS{
		"catalogs/test.yaml": {Data: []byte(testCatalogYAML)},
	}

	cases := []struct {
		name          string
		catalogs      string
		applicability string
		wantScope     string
		wantSeverity  string
		wantSDKFail   bool
	}{
		{
			name:          "all-blank catalogs",
			catalogs:      `[""]`,
			applicability: `["default"]`,
			wantScope:     "targets.one.policy.catalogs",
			wantSeverity:  severityError,
			wantSDKFail:   true,
		},
		{
			name:          "whitespace-only catalogs",
			catalogs:      `["   "]`,
			applicability: `["default"]`,
			wantScope:     "targets.one.policy.catalogs",
			wantSeverity:  severityError,
			wantSDKFail:   true,
		},
		{
			name:          "all-blank applicability",
			catalogs:      `["test-catalog"]`,
			applicability: `[""]`,
			wantScope:     "targets.one.policy.applicability",
			wantSeverity:  severityError,
			wantSDKFail:   true,
		},
		{
			name:          "whitespace-only applicability",
			catalogs:      `["test-catalog"]`,
			applicability: `["   "]`,
			wantScope:     "targets.one.policy.applicability",
			wantSeverity:  severityError,
			wantSDKFail:   true,
		},
		{
			name:          "mixed valid and blank catalogs",
			catalogs:      `["test-catalog", ""]`,
			applicability: `["default"]`,
			wantScope:     "targets.one.policy.catalogs",
			wantSeverity:  severityWarning,
			wantSDKFail:   false,
		},
		{
			name:          "mixed valid and blank applicability",
			catalogs:      `["test-catalog"]`,
			applicability: `["default", ""]`,
			wantScope:     "targets.one.policy.applicability",
			wantSeverity:  severityWarning,
			wantSDKFail:   false,
		},
		{
			name:          "valid policy",
			catalogs:      `["test-catalog"]`,
			applicability: `["default"]`,
			wantSDKFail:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := pluginsDirWith(t, map[string]string{"acme/a@1.0.0": "a"})
			cfg := "write: false\ntargets:\n  one:\n    plugin: acme/a\n    policy:\n      catalogs: " + tc.catalogs + "\n      applicability: " + tc.applicability + "\n"
			loadConfig(t, cfg, dir)
			viper.Set("target", "one")

			report := validateConfig("")
			if tc.wantSeverity == "" {
				expectNoFindings(t, report)
			} else {
				var matched bool
				for _, f := range report.Findings {
					if f.Severity == tc.wantSeverity && f.Scope == tc.wantScope {
						matched = true
						break
					}
				}
				if !matched {
					t.Errorf("expected a %s at %q, got:\n%s", tc.wantSeverity, tc.wantScope, messages(report))
				}
				if tc.wantSeverity == severityWarning && report.count(severityError) != 0 {
					t.Errorf("expected 0 errors for mixed list, got:\n%s", messages(report))
				}
			}

			orch := &pluginkit.EvaluationOrchestrator{
				PluginName:    "test",
				PluginVersion: "0.0.0",
			}
			orch.AddLoader(func(*config.Config) (any, error) { return struct{}{}, nil })
			if err := orch.AddReferenceCatalogs("catalogs", catalogFS); err != nil {
				t.Fatalf("AddReferenceCatalogs: %v", err)
			}
			if err := orch.AddEvaluationSuite("test-catalog", nil, nil); err != nil {
				t.Fatalf("AddEvaluationSuite: %v", err)
			}
			// Payload-only benchmark stops right after planSuites, checkApplicability,
			// and loadPayload without needing registered assessment steps.
			viper.Set("benchmark", true)
			viper.Set("benchmark-payload-only", true)
			err := orch.Mobilize()
			if (err != nil) != tc.wantSDKFail {
				t.Errorf("SDK Mobilize() err = %v, wantFail = %v", err, tc.wantSDKFail)
			}
		})
	}
}

// validate rejects malformed hub-url values that cause the SDK's autoinstall
// preflight to fail offline, and accepts a valid http/https hub URL that the
// SDK actually contacts.
func TestSDKMirror_HubURL(t *testing.T) {
	t.Setenv("PVTR_HUB_URL", "")
	var requests atomic.Int64
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	t.Cleanup(hub.Close)

	cases := []struct {
		name      string
		hubURL    string
		wantError bool
	}{
		{"valid http hub", hub.URL, false},
		{"missing scheme", "grc.store", true},
		{"unsupported scheme", "ftp://mirror.internal", true},
		{"missing host", "https://", true},
		{"space in host", "http://bad host", true},
		{"placeholder", "<hub-url>", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loadConfig(t, "autoinstall: true\ntargets:\n  one:\n    plugin: acme/absent\n"+validPolicy, t.TempDir())
			viper.Set("hub-url", tc.hubURL)

			validateRejects := hasError(validateConfig(""), "hub-url")
			if validateRejects != tc.wantError {
				t.Errorf("hub-url %q: validate reports hub-url error = %v, want %v", tc.hubURL, validateRejects, tc.wantError)
			}

			before := requests.Load()
			code := sdkRun(t)
			if code != command.BadUsage {
				t.Fatalf("hub-url %q: expected SDK preflight to exit BadUsage (%d), got %d", tc.hubURL, command.BadUsage, code)
			}
			sdkRefusesOffline := requests.Load() == before
			if validateRejects != sdkRefusesOffline {
				t.Errorf("hub-url %q: validate rejects = %v, but SDK preflight failed without contacting the hub = %v",
					tc.hubURL, validateRejects, sdkRefusesOffline)
			}
		})
	}
}
