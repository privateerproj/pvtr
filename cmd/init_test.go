package cmd

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/command/harness"
	"github.com/privateerproj/privateer-sdk/config"
	"github.com/spf13/viper"
	yaml "go.yaml.in/yaml/v3"
)

// runInit runs `pvtr init` with args in a fresh CLI whose binaries-path is
// pluginsDir, or left unset when it is empty, and returns stdout, stderr and
// the command's error.
func runInit(t *testing.T, pluginsDir string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	t.Cleanup(viper.Reset)
	if pluginsDir != "" {
		viper.Set("binaries-path", pluginsDir)
	}

	var outBuf, errBuf bytes.Buffer
	c := newTestCLI(&outBuf, "1.0.0", "hash", "date")
	c.rootCmd.PersistentFlags().StringP("binaries-path", "b", defaultBinariesPath(), "Path to the directory where plugins are installed")
	_ = viper.BindPFlag("binaries-path", c.rootCmd.PersistentFlags().Lookup("binaries-path"))
	c.addInitCmd()
	c.rootCmd.SetOut(&outBuf)
	c.rootCmd.SetErr(&errBuf)
	c.rootCmd.SetArgs(append([]string{"init"}, args...))
	err = c.rootCmd.Execute()
	return outBuf.String(), errBuf.String(), err
}

// generatedConfig mirrors the parts of the config `pvtr init` writes.
type generatedConfig struct {
	Targets map[string]struct {
		Plugin  string `yaml:"plugin"`
		Version string `yaml:"version"`
		Policy  struct {
			Catalogs      []string `yaml:"catalogs"`
			Applicability []string `yaml:"applicability"`
		} `yaml:"policy"`
		Vars map[string]any `yaml:"vars"`
	} `yaml:"targets"`
}

func parseGenerated(t *testing.T, data []byte) generatedConfig {
	t.Helper()
	var cfg generatedConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("generated config is not valid YAML: %v\n%s", err, data)
	}
	return cfg
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return data
}

func TestTargetNameFor(t *testing.T) {
	tests := map[string]string{
		"openssf/github-repo":           "github-repo",
		"ossf/pvtr-github-repo-scanner": "pvtr-github-repo-scanner",
		"plain":                         "plain",
		"acme/My.Plugin":                "my-plugin",
		"acme/under_score":              "under_score",
		"acme/../../etc":                "etc",
		"acme/...":                      "target",
		"acme/":                         "target",
		"":                              "target",
	}
	for ref, want := range tests {
		if got := targetNameFor(ref); got != want {
			t.Errorf("targetNameFor(%q) = %q, want %q", ref, got, want)
		}
	}
}

func TestInitTargets_DisambiguatesNames(t *testing.T) {
	got := initTargets([]string{"a/x", "b/x", "c/x@v1", "d/y@1.2.3"})
	want := []initTarget{
		{Name: "x", Plugin: "a/x"},
		{Name: "x-2", Plugin: "b/x"},
		{Name: "x-3", Plugin: "c/x", Version: "v1"},
		{Name: "y", Plugin: "d/y", Version: "1.2.3"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("target %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestInitPluginRefs_Requested(t *testing.T) {
	refs, fromExample, err := initPluginRefs([]string{" b/two ", "a/one", "b/two"}, "/does/not/matter")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fromExample {
		t.Error("expected fromExample=false for requested plugins")
	}
	// Requested order is kept (no sort), duplicates dropped, spaces trimmed.
	if got := strings.Join(refs, ","); got != "b/two,a/one" {
		t.Errorf("got %q, want %q", got, "b/two,a/one")
	}
}

// pvtr run drops a leading "v" from a version, so pins that differ only by it
// name one plugin version and must give one target, not two that run it twice.
func TestInitPluginRefs_RequestedVersionsComparedAsRunReadsThem(t *testing.T) {
	refs, _, err := initPluginRefs([]string{
		"a/one@v1.0.0", "a/one@1.0.0", "a/one", "a/one@1.0.1", "b/two@vnext", "b/two@next",
	}, "/does/not/matter")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// The first of the 1.0.0 pins is kept. The unpinned ref and another
	// version stay. "vnext" is not a "v" before a digit, so it stays apart.
	want := "a/one@v1.0.0,a/one,a/one@1.0.1,b/two@vnext,b/two@next"
	if got := strings.Join(refs, ","); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestInitPluginRefs_RejectsInvalidRequested(t *testing.T) {
	for _, bad := range []string{"", "  ", "a/b c", "a/b\nmalicious: true", "a/b@", "@v1", "a/b@1.0.0@bad", "a/b@@v1", "a/b@1.0/x", "a/b@1.0:x"} {
		if _, _, err := initPluginRefs([]string{bad}, t.TempDir()); err == nil {
			t.Errorf("expected an error for --plugin %q", bad)
		}
	}
}

func TestInitPluginRefs_RejectsWhatTheInstallerRefuses(t *testing.T) {
	for _, bad := range []string{"foo", "a/b/c", "../x", "-a/b", "local/mine", "catalogs/x@v1"} {
		_, _, err := initPluginRefs([]string{bad}, t.TempDir())
		if err == nil || !strings.Contains(err.Error(), "invalid --plugin value") {
			t.Errorf("--plugin %q: expected an invalid --plugin error, got %v", bad, err)
			continue
		}
		plugin, _, _ := strings.Cut(bad, "@")
		if want := harness.ValidateCoordinate(plugin); want == nil || !strings.Contains(err.Error(), want.Error()) {
			t.Errorf("--plugin %q: error %q does not carry the installer rule %v", bad, err, want)
		}
	}
}

func TestInitPluginRefs_AcceptsInstalledNonCoordinate(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, `{"plugins":{"local/mine@local":{"name":"local/mine","version":"local","binaryPath":"local/mine"}}}`)
	refs, _, err := initPluginRefs([]string{"local/mine"}, dir)
	if err != nil || len(refs) != 1 || refs[0] != "local/mine" {
		t.Fatalf("expected the installed local plugin to be accepted, got %v, %v", refs, err)
	}
	if _, _, err := initPluginRefs([]string{"local/other"}, dir); err == nil {
		t.Error("expected local/other, which is not installed, to be refused")
	}
}

func TestInitPluginRefs_InstalledNonCoordinateVersionPin(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, `{"plugins":{`+
		`"local/mine@local":{"name":"local/mine","version":"local","binaryPath":"local/mine"},`+
		`"local/semver@1.2.0":{"name":"local/semver","version":"1.2.0","binaryPath":"local/semver"}}}`)
	for _, tc := range []struct {
		ref     string
		wantErr string
	}{
		{ref: "local/mine"},
		{ref: "local/mine@local"},
		{ref: "local/mine@v1", wantErr: "local/mine is installed at version local, not v1"},
		{ref: "local/mine@1.0.0", wantErr: "local/mine is installed at version local, not 1.0.0"},
		// pvtr run drops a leading "v" before a digit, so v1.2.0 finds 1.2.0.
		{ref: "local/semver@v1.2.0"},
		{ref: "local/semver@1.2.0"},
		{ref: "local/semver@v1.3.0", wantErr: "local/semver is installed at version 1.2.0, not v1.3.0"},
	} {
		t.Run(tc.ref, func(t *testing.T) {
			_, _, err := initPluginRefs([]string{tc.ref}, dir)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("expected %s to be accepted, got %v", tc.ref, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected %s to be refused with %q, got %v", tc.ref, tc.wantErr, err)
			}
		})
	}
}

func TestInitPluginRefs_VPrefixedManifestVersionPin(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, `{"plugins":{`+
		`"local/legacy@v1":{"name":"local/legacy","version":"v1","binaryPath":"legacy"},`+
		`"local/multi@v2":{"name":"local/multi","version":"v2","binaryPath":"multi-v2"},`+
		`"local/multi@1.0.0":{"name":"local/multi","version":"1.0.0","binaryPath":"multi-1"}}}`)

	t.Run("v-prefixed pin explains pvtr run lookup", func(t *testing.T) {
		_, _, err := initPluginRefs([]string{"local/legacy@v1"}, dir)
		if err == nil {
			t.Fatal("expected local/legacy@v1 to be refused")
		}
		got := err.Error()
		want := `invalid --plugin value "local/legacy@v1": local/legacy is installed at version v1, which pvtr run cannot look up by pin (it looks up 1); drop @v1`
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("unpinned v-prefixed plugin is accepted", func(t *testing.T) {
		refs, _, err := initPluginRefs([]string{"local/legacy"}, dir)
		if err != nil || len(refs) != 1 || refs[0] != "local/legacy" {
			t.Fatalf("expected local/legacy to be accepted, got %v, %v", refs, err)
		}
	})

	t.Run("multiple installed versions are sorted deterministically", func(t *testing.T) {
		_, _, err := initPluginRefs([]string{"local/multi@3.0.0"}, dir)
		if err == nil {
			t.Fatal("expected local/multi@3.0.0 to be refused")
		}
		want := `invalid --plugin value "local/multi@3.0.0": local/multi is installed at version 1.0.0, v2, not 3.0.0; drop @3.0.0`
		if err.Error() != want {
			t.Fatalf("got %q, want %q", err.Error(), want)
		}
	})
}

func TestInitPluginRefs_FromManifest(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, `{"plugins":{
		"z/legacy@v1":{"name":"z/legacy","version":"v1","binaryPath":"legacy"},
		"ossf/pvtr-github-repo-scanner@v0.2.0":{"name":"ossf/pvtr-github-repo-scanner","version":"v0.2.0","binaryPath":"a","coordinate":"openssf/github-repo"},
		"ossf/pvtr-github-repo-scanner@v0.3.0":{"name":"ossf/pvtr-github-repo-scanner","version":"v0.3.0","binaryPath":"b","coordinate":"openssf/github-repo"},
		"nameless@":{"name":"","binaryPath":"c"}
	}}`)

	refs, fromExample, err := initPluginRefs(nil, dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fromExample {
		t.Error("expected fromExample=false when plugins are installed")
	}
	// The manifest name is used (it is what run matches on), two versions
	// collapse to one unpinned target, and nameless entries are skipped.
	if got := strings.Join(refs, ","); got != "ossf/pvtr-github-repo-scanner,z/legacy" {
		t.Errorf("got %q, want %q", got, "ossf/pvtr-github-repo-scanner,z/legacy")
	}
}

func TestInitPluginRefs_FallsBackToExample(t *testing.T) {
	for name, setup := range map[string]func(dir string){
		"no manifest":    func(string) {},
		"empty manifest": func(dir string) { writeManifest(t, dir, `{"plugins":{}}`) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			setup(dir)
			refs, fromExample, err := initPluginRefs(nil, dir)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !fromExample || len(refs) != 1 || refs[0] != initExamplePlugin {
				t.Errorf("got refs=%v fromExample=%v, want the example plugin", refs, fromExample)
			}
		})
	}
}

func TestInitPluginRefs_MalformedManifest(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, `not json`)

	_, _, err := initPluginRefs(nil, dir)
	if err == nil || !strings.Contains(err.Error(), "--plugin") {
		t.Fatalf("expected an error that suggests --plugin, got: %v", err)
	}
}

func TestRenderInitConfig_WithPolicy(t *testing.T) {
	data, err := renderInitConfig(
		[]initTarget{{Name: "github-repo", Plugin: "openssf/github-repo"}},
		[]string{"osps-baseline"},
		[]string{"maturity-1", "maturity-2"},
	)
	if err != nil {
		t.Fatalf("renderInitConfig returned error: %v", err)
	}

	cfg := parseGenerated(t, data)
	target, ok := cfg.Targets["github-repo"]
	if !ok {
		t.Fatalf("expected target github-repo, got:\n%s", data)
	}
	if target.Plugin != "openssf/github-repo" {
		t.Errorf("plugin = %q", target.Plugin)
	}
	if strings.Join(target.Policy.Catalogs, ",") != "osps-baseline" {
		t.Errorf("catalogs = %v", target.Policy.Catalogs)
	}
	if strings.Join(target.Policy.Applicability, ",") != "maturity-1,maturity-2" {
		t.Errorf("applicability = %v", target.Policy.Applicability)
	}
	if target.Vars == nil || len(target.Vars) != 0 {
		t.Errorf("expected an empty vars mapping, got %v", target.Vars)
	}
	if strings.Contains(string(data), "TODO") {
		t.Errorf("expected no TODO comments when the policy is given, got:\n%s", data)
	}
}

func TestRenderInitConfig_Placeholders(t *testing.T) {
	data, err := renderInitConfig([]initTarget{{Name: "x", Plugin: "a/x"}}, nil, nil)
	if err != nil {
		t.Fatalf("renderInitConfig returned error: %v", err)
	}

	target := parseGenerated(t, data).Targets["x"]
	if len(target.Policy.Catalogs) != 1 || target.Policy.Catalogs[0] != placeholderCatalog {
		t.Errorf("expected the catalog placeholder, got %v", target.Policy.Catalogs)
	}
	if len(target.Policy.Applicability) != 1 || target.Policy.Applicability[0] != placeholderApplicability {
		t.Errorf("expected the applicability placeholder, got %v", target.Policy.Applicability)
	}
	if got := strings.Count(string(data), "# TODO:"); got != 2 {
		t.Errorf("expected 2 TODO comments, got %d:\n%s", got, data)
	}
}

func TestInitCmd_BlankPolicyFlagsUsePlaceholders(t *testing.T) {
	tests := []struct {
		name          string
		catalog       string
		applicability string
		wantCatalog   string
		wantApplies   string
	}{
		{"blank catalog", "   ", "maturity-1", placeholderCatalog, "maturity-1"},
		{"blank applicability", "osps-baseline", "\t ", "osps-baseline", placeholderApplicability},
	}
	for _, tc := range tests {
		for _, toFile := range []bool{false, true} {
			t.Run(tc.name+"/file="+strconv.FormatBool(toFile), func(t *testing.T) {
				path := "-"
				if toFile {
					path = filepath.Join(t.TempDir(), "config.yml")
				}
				stdout, stderr, err := runInit(t, t.TempDir(),
					"--plugin", "openssf/github-repo", "--catalog", tc.catalog,
					"--applicability", tc.applicability, path)
				if err != nil {
					t.Fatalf("init: %v", err)
				}
				data, notes := []byte(stdout), stderr
				if toFile {
					data, notes = readFile(t, path), stdout
				}
				policy := parseGenerated(t, data).Targets["github-repo"].Policy
				if got := policy.Catalogs; len(got) != 1 || got[0] != tc.wantCatalog {
					t.Errorf("catalogs = %q, want [%q]", got, tc.wantCatalog)
				}
				if got := policy.Applicability; len(got) != 1 || got[0] != tc.wantApplies {
					t.Errorf("applicability = %q, want [%q]", got, tc.wantApplies)
				}
				if !strings.Contains(notes, "Replace the policy placeholders") {
					t.Errorf("missing placeholder guidance:\n%s", notes)
				}
			})
		}
	}
}

func TestInitCmd_MixedBlankPolicyFlagsPreserveValues(t *testing.T) {
	stdout, stderr, err := runInit(t, t.TempDir(),
		"--plugin", "openssf/github-repo",
		"--catalog", "   ", "--catalog", "osps-baseline",
		"--applicability", "maturity-1", "--applicability", "  ", "-")
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	policy := parseGenerated(t, []byte(stdout)).Targets["github-repo"].Policy
	if want := []string{"   ", "osps-baseline"}; !slices.Equal(policy.Catalogs, want) {
		t.Errorf("catalogs = %q, want %q", policy.Catalogs, want)
	}
	if want := []string{"maturity-1", "  "}; !slices.Equal(policy.Applicability, want) {
		t.Errorf("applicability = %q, want %q", policy.Applicability, want)
	}
	if strings.Contains(stdout, "# TODO:") || strings.Contains(stderr, "Replace the policy placeholders") {
		t.Errorf("mixed policy values should not produce placeholder guidance:\nstdout: %s\nstderr: %s", stdout, stderr)
	}
}

func TestRenderInitConfig_ValuesStayStrings(t *testing.T) {
	// Values YAML would otherwise read as other types, or that look like YAML
	// syntax, must come back as the exact strings given.
	tricky := []string{"true", "1.0", "null", "~", "a: b", "[x]", "# not a comment", "quote\"d", "tab\there"}
	data, err := renderInitConfig([]initTarget{{Name: "x", Plugin: "yes"}}, tricky, tricky)
	if err != nil {
		t.Fatalf("renderInitConfig returned error: %v", err)
	}

	target := parseGenerated(t, data).Targets["x"]
	if target.Plugin != "yes" {
		t.Errorf("plugin = %q, want %q", target.Plugin, "yes")
	}
	if strings.Join(target.Policy.Catalogs, "|") != strings.Join(tricky, "|") {
		t.Errorf("catalogs changed:\ngot:  %q\nwant: %q\n%s", target.Policy.Catalogs, tricky, data)
	}
	if strings.Join(target.Policy.Applicability, "|") != strings.Join(tricky, "|") {
		t.Errorf("applicability changed:\ngot:  %q\nwant: %q", target.Policy.Applicability, tricky)
	}
}

func TestRenderInitConfig_VersionOnlyWhenPinned(t *testing.T) {
	data, err := renderInitConfig([]initTarget{{Name: "a", Plugin: "n/a"}, {Name: "b", Plugin: "n/b", Version: "1.0"}}, nil, nil)
	if err != nil {
		t.Fatalf("renderInitConfig returned error: %v", err)
	}
	cfg := parseGenerated(t, data)
	if cfg.Targets["a"].Version != "" {
		t.Errorf("expected no version for an unpinned target, got %q", cfg.Targets["a"].Version)
	}
	// "1.0" must stay a string, not become the float 1.
	if cfg.Targets["b"].Version != "1.0" {
		t.Errorf("version = %q, want %q", cfg.Targets["b"].Version, "1.0")
	}
	if strings.Count(string(data), "version:") != 1 {
		t.Errorf("expected exactly one version key, got:\n%s", data)
	}
}

func TestRenderInitConfig_NoTargets(t *testing.T) {
	if _, err := renderInitConfig(nil, nil, nil); err == nil {
		t.Fatal("expected an error with no targets")
	}
}

func TestRenderInitConfig_LoadsInSDK(t *testing.T) {
	// The real test of the output: the SDK must accept it for a run.
	data, err := renderInitConfig(
		initTargets([]string{"openssf/github-repo", "acme/other@v2.0.0"}),
		[]string{"osps-baseline"},
		[]string{"maturity-1"},
	)
	if err != nil {
		t.Fatalf("renderInitConfig returned error: %v", err)
	}
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	t.Cleanup(viper.Reset)
	viper.SetConfigFile(path)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatalf("viper could not read the generated config: %v", err)
	}
	viper.Set("write", false)
	viper.Set("write-directory", t.TempDir())
	viper.Set("target", "github-repo")

	cfg := config.NewConfig(nil)
	if cfg.Error != nil {
		t.Fatalf("SDK rejected the generated config: %v", cfg.Error)
	}
	if cfg.ServiceName != "github-repo" {
		t.Errorf("ServiceName = %q", cfg.ServiceName)
	}
	if strings.Join(cfg.Policy.ControlCatalogs, ",") != "osps-baseline" ||
		strings.Join(cfg.Policy.Applicability, ",") != "maturity-1" {
		t.Errorf("SDK read policy %+v", cfg.Policy)
	}
	// A pin must land where the run-time resolver reads it.
	if got := config.GetServicePlugin("other"); got != "acme/other" {
		t.Errorf("GetServicePlugin(other) = %q, want acme/other", got)
	}
	if got := config.GetServiceVersion("other"); got != "2.0.0" {
		t.Errorf("GetServiceVersion(other) = %q, want 2.0.0", got)
	}
	if got := config.GetServiceVersion("github-repo"); got != "" {
		t.Errorf("GetServiceVersion(github-repo) = %q, want unpinned", got)
	}
}

func TestWriteInitConfig_CreatesOwnerOnlyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := writeInitConfig(path, []byte("a: b\n"), false); err != nil {
		t.Fatalf("writeInitConfig returned error: %v", err)
	}
	if got := string(readFile(t, path)); got != "a: b\n" {
		t.Errorf("content = %q", got)
	}
	if runtime.GOOS == "windows" {
		return // Windows does not have Unix permission bits.
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("permissions = %o, want 600", perm)
	}
}

func TestWriteInitConfig_RefusesExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte("original\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	err := writeInitConfig(path, []byte("new\n"), false)
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("expected an error that mentions --force, got: %v", err)
	}
	if got := string(readFile(t, path)); got != "original\n" {
		t.Errorf("existing file was modified: %q", got)
	}
}

func TestWriteInitConfig_ForceReplacesLongerFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte("a much longer original file\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	if err := writeInitConfig(path, []byte("new\n"), true); err != nil {
		t.Fatalf("writeInitConfig returned error: %v", err)
	}
	if got := string(readFile(t, path)); got != "new\n" {
		t.Errorf("expected the file to be fully replaced, got %q", got)
	}
	if runtime.GOOS == "windows" {
		return // Windows does not have Unix permission bits.
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("permissions after --force = %o, want 600 (the old file was 644)", perm)
	}
}

func TestWriteInitConfig_ForceReplacesSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs extra privileges on Windows")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "elsewhere.yml")
	if err := os.WriteFile(target, []byte("not yours to truncate\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	path := filepath.Join(dir, "config.yml")
	if err := os.Symlink("elsewhere.yml", path); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	if err := writeInitConfig(path, []byte("new\n"), true); err != nil {
		t.Fatalf("writeInitConfig returned error: %v", err)
	}
	if got := string(readFile(t, target)); got != "not yours to truncate\n" {
		t.Errorf("the symlink's target was written through: %q", got)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat: %v", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Errorf("expected a regular 0600 file at the path, got mode %v", info.Mode())
	}
	if got := string(readFile(t, path)); got != "new\n" {
		t.Errorf("content = %q", got)
	}
}

func TestWriteInitConfig_SymlinkNeedsForce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs extra privileges on Windows")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")
	if err := os.Symlink(filepath.Join(dir, "missing.yml"), path); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := writeInitConfig(path, []byte("new\n"), false); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("expected a dangling symlink to count as existing, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "missing.yml")); !os.IsNotExist(err) {
		t.Errorf("expected nothing created through the symlink, stat err: %v", err)
	}
}

func TestWriteInitConfig_CreatesParentDirs(t *testing.T) {
	for _, force := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "ci", "nested", "config.yml")
		if err := writeInitConfig(path, []byte("a: b\n"), force); err != nil {
			t.Fatalf("writeInitConfig (force=%v): %v", force, err)
		}
		if got := readFile(t, path); string(got) != "a: b\n" {
			t.Errorf("unexpected content (force=%v): %q", force, got)
		}
	}
}

func TestWriteInitConfig_Errors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"parent is a file": filepath.Join(file, "config.yml"),
		"path is a dir":    dir,
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			for _, force := range []bool{false, true} {
				if err := writeInitConfig(path, []byte("a: b\n"), force); err == nil {
					t.Errorf("expected an error (force=%v)", force)
				}
			}
		})
	}
}

func TestInitCmd_DefaultPathUsesExample(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	t.Chdir(t.TempDir())

	stdout, _, err := runInit(t, "")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	cfg := parseGenerated(t, readFile(t, defaultInitPath))
	if cfg.Targets["github-repo"].Plugin != initExamplePlugin {
		t.Errorf("expected the example plugin target, got %+v", cfg.Targets)
	}
	for _, want := range []string{
		"Wrote config.yml with 1 target: github-repo",
		"pvtr install " + initExamplePlugin,
		"Replace the policy placeholders",
		"Check it: pvtr config validate -c config.yml\n",
		"Run: pvtr run -c config.yml\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("expected output to contain %q, got:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "--binaries-path") {
		t.Errorf("default output unexpectedly included --binaries-path: %s", stdout)
	}
}

func TestInitCmd_RequestedMissingPluginIncludesInstallStep(t *testing.T) {
	pluginsDir := filepath.Join(t.TempDir(), "my plugins")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeManifest(t, pluginsDir, `{"plugins":{"acme/ready@1.0.0":{"name":"acme/ready","version":"1.0.0","binaryPath":"ready"}}}`)
	path := filepath.Join(t.TempDir(), "config.yml")

	stdout, _, err := runInit(t, pluginsDir, path, "-p", "acme/ready@v1.0.0", "-p", "acme/ready@v2.0.0", "-p", "acme/new@v2.0.0", "-p", "acme/absent")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}
	for _, ref := range []string{"acme/ready@v2.0.0", "acme/new@v2.0.0", "acme/absent"} {
		want := "Install the requested plugin: pvtr install --binaries-path " + shellQuote(pluginsDir) + " " + ref
		if !strings.Contains(stdout, want) {
			t.Errorf("missing install step %q in:\n%s", want, stdout)
		}
		if strings.Index(stdout, want) > strings.Index(stdout, "Check it: pvtr config validate") {
			t.Errorf("install step must precede validation:\n%s", stdout)
		}
	}
	if strings.Contains(stdout, "pvtr install --binaries-path "+shellQuote(pluginsDir)+" acme/ready@v1.0.0") {
		t.Errorf("already installed plugin was suggested for installation:\n%s", stdout)
	}
}

// Config values can carry terminal escapes; init must strip them before
// printing, as validate, doctor and env do.
func TestInitCmd_SanitizesControlCharacters(t *testing.T) {
	pluginsDir := "plug\x1b[31mRED\x1b[0m"
	path := filepath.Join(t.TempDir(), "config.yml")

	stdout, _, err := runInit(t, pluginsDir, path, "--plugin", "acme/x")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}
	if strings.ContainsRune(stdout, 0x1b) {
		t.Errorf("init printed a raw escape byte:\n%q", stdout)
	}
	if !strings.Contains(stdout, "plug[31mRED[0m") {
		t.Errorf("expected the sanitized binaries path in the notes, got:\n%s", stdout)
	}
}

func TestInitCmd_SanitizesOutputPathAndPluginRef(t *testing.T) {
	pluginsDir := t.TempDir()
	path := filepath.Join(t.TempDir(), "cfg\x1b[31mRED\x1b[0m.yml")
	writeManifest(t, pluginsDir, `{"plugins":{
		"local/my\u001b[32mplugin@local":{"name":"local/my\u001b[32mplugin","version":"local","binaryPath":"local/my"}
	}}`)

	stdout, _, err := runInit(t, pluginsDir, path, "--plugin", "local/my\x1b[32mplugin@local")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}
	if strings.ContainsRune(stdout, 0x1b) {
		t.Errorf("init printed a raw escape byte:\n%q", stdout)
	}
	if !strings.Contains(stdout, "cfg[31mRED[0m.yml") {
		t.Errorf("expected the sanitized output path in the notes, got:\n%s", stdout)
	}
	if !strings.Contains(stdout, "Wrote ") || !strings.Contains(stdout, "-c ") {
		t.Errorf("expected Wrote and next-step -c lines in output, got:\n%s", stdout)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Errorf("expected config file to be written at the raw path %q: %v", path, statErr)
	}

	_, _, err = runInit(t, pluginsDir, path, "--plugin", "local/my\x1b[32mplugin@local")
	if err == nil {
		t.Fatal("expected second init without --force to fail")
	}
	if strings.ContainsRune(err.Error(), 0x1b) {
		t.Errorf("already-exists error printed a raw escape byte: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "cfg[31mRED[0m.yml already exists") {
		t.Errorf("expected sanitized path in already-exists error, got: %q", err.Error())
	}
	if !errors.Is(err, fs.ErrExist) {
		t.Errorf("expected already-exists error to unwrap to fs.ErrExist, got: %v", err)
	}

	fileParent := filepath.Join(t.TempDir(), "b\x1b[31mRED")
	if err := os.WriteFile(fileParent, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	mkdirErr := writeInitConfig(filepath.Join(fileParent, "config.yml"), []byte("a: b\n"), false)
	if mkdirErr == nil {
		t.Fatal("expected writeInitConfig under a file parent to fail")
	}
	if strings.ContainsRune(mkdirErr.Error(), 0x1b) {
		t.Errorf("creating-config-directory error printed a raw escape byte: %q", mkdirErr.Error())
	}
	if !strings.Contains(mkdirErr.Error(), "b[31mRED") {
		t.Errorf("expected sanitized path in creating-config-directory error, got: %q", mkdirErr.Error())
	}
	var pathErr *fs.PathError
	if !errors.As(mkdirErr, &pathErr) {
		t.Errorf("expected creating-config-directory error to preserve *fs.PathError, got: %T (%v)", mkdirErr, mkdirErr)
	}
}

func TestWrapSanitized_PreservesErrorChain(t *testing.T) {
	cause := &fs.PathError{Op: "open", Path: "a\x1b[31mRED.yml", Err: fs.ErrPermission}
	err := wrapSanitized("creating config", cause)
	if strings.ContainsRune(err.Error(), 0x1b) {
		t.Errorf("Error() leaked raw escape byte: %q", err.Error())
	}
	if want := "creating config: open a[31mRED.yml: permission denied"; err.Error() != want {
		t.Errorf("Error() = %q, want %q", err.Error(), want)
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("errors.Is(err, fs.ErrPermission) = false, want true")
	}
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) || pathErr != cause {
		t.Errorf("errors.As(err, &pathErr) = %v, want %v", pathErr, cause)
	}
}

func TestInitCmd_InstallHintKeepsCustomHub(t *testing.T) {
	viper.Set("hub-url", "https://mirror.example.invalid")
	pluginsDir := filepath.Join(t.TempDir(), "my plugins")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.yml")

	stdout, _, err := runInit(t, pluginsDir, path, "-p", "acme/new@v2.0.0")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}
	want := "Install the requested plugin: pvtr install --binaries-path " + shellQuote(pluginsDir) + " --hub-url https://mirror.example.invalid acme/new@v2.0.0"
	if !strings.Contains(stdout, want) {
		t.Errorf("install step must keep the selected hub, want %q in:\n%s", want, stdout)
	}
}

func TestInitCmd_InstalledPluginsAndPolicyFlags(t *testing.T) {
	pluginsDir := t.TempDir()
	writeManifest(t, pluginsDir, `{"plugins":{
		"b/two@v1":{"name":"b/two","version":"v1","binaryPath":"two"},
		"a/one@v1":{"name":"a/one","version":"v1","binaryPath":"one"}
	}}`)
	path := filepath.Join(t.TempDir(), "ci.yaml")

	stdout, _, err := runInit(t, pluginsDir, path, "--catalog", "osps-baseline", "--applicability", "maturity-1")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	cfg := parseGenerated(t, readFile(t, path))
	if len(cfg.Targets) != 2 || cfg.Targets["one"].Plugin != "a/one" || cfg.Targets["two"].Plugin != "b/two" {
		t.Errorf("unexpected targets: %+v", cfg.Targets)
	}
	if !strings.Contains(stdout, "with 2 targets: one, two") {
		t.Errorf("expected the target summary, got:\n%s", stdout)
	}
	if strings.Contains(stdout, "placeholders") || strings.Contains(stdout, "example plugin") {
		t.Errorf("expected no placeholder or example notes, got:\n%s", stdout)
	}
	for _, want := range []string{"Check it: pvtr config validate --binaries-path " + shellQuote(pluginsDir) + " -c " + shellQuote(path), "Run: pvtr run --binaries-path " + shellQuote(pluginsDir) + " -c " + shellQuote(path)} {
		if !strings.Contains(stdout, want) {
			t.Errorf("expected %q, got:\n%s", want, stdout)
		}
	}
}

func TestInitCmd_SiblingConfigGetsDashC(t *testing.T) {
	for _, sibling := range []string{"config.json", "config.toml", "config.yaml"} {
		t.Run(sibling, func(t *testing.T) {
			t.Chdir(t.TempDir())
			pluginsDir := t.TempDir()
			if err := os.WriteFile(sibling, []byte("{}"), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
			stdout, _, err := runInit(t, pluginsDir, "-p", "a/x")
			if err != nil {
				t.Fatalf("init failed: %v", err)
			}
			for _, want := range []string{
				"pvtr run reads " + sibling + " before config.yml",
				"Check it: pvtr config validate --binaries-path " + shellQuote(pluginsDir) + " -c config.yml\n",
				"Run: pvtr run --binaries-path " + shellQuote(pluginsDir) + " -c config.yml\n",
			} {
				if !strings.Contains(stdout, want) {
					t.Errorf("expected %q, got:\n%s", want, stdout)
				}
			}
		})
	}
}

func TestInitCmd_PathIsShellQuoted(t *testing.T) {
	pluginsDir := t.TempDir()
	path := filepath.Join(t.TempDir(), "my config's.yml")
	stdout, _, err := runInit(t, pluginsDir, path, "-p", "a/x")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}
	want := "Run: pvtr run --binaries-path " + shellQuote(pluginsDir) + " -c '" + strings.ReplaceAll(path, "'", `'\''`) + "'"
	if !strings.Contains(stdout, want) {
		t.Errorf("expected %q, got:\n%s", want, stdout)
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"config.yml":         "config.yml",
		"/tmp/ci/config.yml": "/tmp/ci/config.yml",
		"my config.yml":      "'my config.yml'",
		"it's.yml":           `'it'\''s.yml'`,
		"$(rm -rf).yml":      "'$(rm -rf).yml'",
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPluginInstallCommand(t *testing.T) {
	tests := []struct {
		name         string
		ref          string
		binariesPath string
		quoteRef     bool
		hubURL       string
		want         string
	}{
		{"validate unpinned", "acme/a", "", false, "", "pvtr install acme/a"},
		{"validate pinned", "acme/a@v1.2.0", "", false, "", "pvtr install acme/a@v1.2.0"},
		{"init default path", "acme/a", "", true, "", "pvtr install acme/a"},
		{"init custom path", "acme/a@v1.2.0", "/tmp/plugins", true, "", "pvtr install --binaries-path /tmp/plugins acme/a@v1.2.0"},
		{"init path with spaces", "acme/a", "/tmp/my plugins", true, "", "pvtr install --binaries-path '/tmp/my plugins' acme/a"},
		{"init quoted reference", "acme/a@it's", "", true, "", `pvtr install 'acme/a@it'\''s'`},
		{"default hub is left out", "acme/a", "", false, harness.DefaultHubURL, "pvtr install acme/a"},
		{"custom hub is passed on", "acme/a", "", false, "https://mirror.example.invalid", "pvtr install --hub-url https://mirror.example.invalid acme/a"},
		{"hub with credentials is not printed", "acme/a", "", false, "https://user:token@mirror.example.invalid", "pvtr install --hub-url <your hub URL> acme/a"},
		{"hub with a token query is not printed", "acme/a", "", false, "https://mirror.example.invalid?token=s3cret", "pvtr install --hub-url <your hub URL> acme/a"},
		{"hub with a control character is not printed", "acme/a", "", false, "https://mirror.example.invalid\x1b[31m", "pvtr install --hub-url <your hub URL> acme/a"},
		{"hub with a bell control character is not printed", "acme/a", "", false, "https://mirror.example.invalid\x07", "pvtr install --hub-url <your hub URL> acme/a"},
		{"hub with a non-http scheme is not printed", "acme/a", "", false, "ftp://mirror.example.invalid", "pvtr install --hub-url <your hub URL> acme/a"},
		{"hub with an empty host is not printed", "acme/a", "", false, "https://", "pvtr install --hub-url <your hub URL> acme/a"},
		{"hub with a trailing question mark is not printed", "acme/a", "", false, "https://mirror.example.invalid?", "pvtr install --hub-url <your hub URL> acme/a"},
		{"hub with a path is not printed", "acme/a", "", false, "https://mirror.example.invalid/team-a", "pvtr install --hub-url <your hub URL> acme/a"},
		{"hub with a nested path is not printed", "acme/a", "", false, "https://mirror.example.invalid/team-a/hub/", "pvtr install --hub-url <your hub URL> acme/a"},
		{"hub with an escaped slash path is not printed", "acme/a", "", false, "https://mirror.example.invalid/%2F", "pvtr install --hub-url <your hub URL> acme/a"},
		{"custom hub with a path and a space is not printed", "acme/a", "/tmp/plugins", true, "https://mirror.example.invalid/a b", "pvtr install --binaries-path /tmp/plugins --hub-url <your hub URL> acme/a"},
		{"hub with a root path is passed on", "acme/a", "", false, "https://mirror.example.invalid/", "pvtr install --hub-url https://mirror.example.invalid/ acme/a"},
		{"hub with a port is passed on", "acme/a", "", false, "http://127.0.0.1:8080", "pvtr install --hub-url http://127.0.0.1:8080 acme/a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pluginInstallCommand(tt.ref, tt.binariesPath, tt.quoteRef, tt.hubURL); got != tt.want {
				t.Errorf("pluginInstallCommand(%q, %q, %t, %q) = %q, want %q", tt.ref, tt.binariesPath, tt.quoteRef, tt.hubURL, got, tt.want)
			}
		})
	}
}

func TestInitCmd_UnreadableManifestKeepsInstallationStateUnknown(t *testing.T) {
	pluginsDir := t.TempDir()
	writeManifest(t, pluginsDir, `not json`)
	path := filepath.Join(t.TempDir(), "config.yml")

	stdout, _, err := runInit(t, pluginsDir, path, "-p", "acme/scanner@v2")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}
	if !strings.Contains(stdout, "Could not check installed plugins:") || strings.Contains(stdout, "Install the requested plugin:") {
		t.Errorf("expected an unknown-state note without an install claim, got:\n%s", stdout)
	}

	cfg := parseGenerated(t, readFile(t, path))
	if got := cfg.Targets["scanner"]; got.Plugin != "acme/scanner" || got.Version != "v2" {
		t.Errorf("expected plugin acme/scanner pinned to v2, got: %+v", cfg.Targets)
	}
}

func TestInitCmd_StdoutIsPureYAML(t *testing.T) {
	t.Chdir(t.TempDir())

	stdout, stderr, err := runInit(t, t.TempDir(), initStdoutPath, "-p", "a/x")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	if cfg := parseGenerated(t, []byte(stdout)); cfg.Targets["x"].Plugin != "a/x" {
		t.Errorf("unexpected YAML on stdout:\n%s", stdout)
	}
	if strings.Contains(stdout, "Next steps") {
		t.Errorf("notes leaked onto stdout:\n%s", stdout)
	}
	if !strings.Contains(stderr, "Next steps") {
		t.Errorf("expected the notes on stderr, got:\n%s", stderr)
	}
	if !strings.Contains(stderr, "Install the requested plugin: pvtr install") || !strings.Contains(stderr, " a/x") || strings.Contains(stdout, "Install the requested plugin:") {
		t.Errorf("expected the install hint only on stderr; stdout=%q stderr=%q", stdout, stderr)
	}
	if _, err := os.Stat(defaultInitPath); !os.IsNotExist(err) {
		t.Errorf("expected no file to be written with %q, stat err: %v", initStdoutPath, err)
	}
}

func TestInitCmd_StdoutWriteFailureReturnsInternalError(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Cleanup(viper.Reset)

	var stderr bytes.Buffer
	c := newTestCLIWithWriter(&failingWriter{}, "1.0.0", "hash", "date")
	c.addInitCmd()
	c.rootCmd.SetOut(&failingWriter{})
	c.rootCmd.SetErr(&stderr)
	c.rootCmd.SetArgs([]string{"init", initStdoutPath, "-p", "a/x"})

	err := c.rootCmd.Execute()
	if !errors.Is(err, errWriteFailed) {
		t.Fatalf("expected config output error %v, got %v", errWriteFailed, err)
	}
	var exitErr *exitCodeError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != int(command.InternalError) {
		t.Errorf("expected internal error exit code, got %v", err)
	}
	if !strings.Contains(err.Error(), "writing config") {
		t.Errorf("expected config write context, got %v", err)
	}
}

func TestInitCmd_NotesFailureIsBestEffort(t *testing.T) {
	for _, path := range []string{"config.yml", initStdoutPath} {
		t.Run(path, func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Cleanup(viper.Reset)

			var stdout, stderr bytes.Buffer
			c := newTestCLI(&stdout, "1.0.0", "hash", "date")
			c.addInitCmd()
			c.rootCmd.SetOut(&stdout)
			c.rootCmd.SetErr(&stderr)
			if path == initStdoutPath {
				c.rootCmd.SetErr(&failingWriter{})
			} else {
				c.rootCmd.SetOut(&failingWriter{})
			}
			c.rootCmd.SetArgs([]string{"init", path, "-p", "a/x"})

			if err := c.rootCmd.Execute(); err != nil {
				t.Fatalf("config should succeed despite notes output failure: %v", err)
			}
			if path == initStdoutPath {
				parseGenerated(t, stdout.Bytes())
			} else {
				parseGenerated(t, readFile(t, path))
			}
		})
	}
}

func TestInitCmd_ExistingFileNeedsForce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte("keep: me\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	_, stderr, err := runInit(t, t.TempDir(), path, "-p", "a/x")
	if err == nil {
		t.Fatal("expected init to refuse an existing file")
	}
	if strings.Contains(stderr, "Usage:") {
		t.Errorf("expected no usage text under the error, got:\n%s", stderr)
	}
	if got := string(readFile(t, path)); got != "keep: me\n" {
		t.Errorf("existing file was modified: %q", got)
	}

	if _, _, err := runInit(t, t.TempDir(), path, "-p", "a/x", "--force"); err != nil {
		t.Fatalf("init --force failed: %v", err)
	}
	if cfg := parseGenerated(t, readFile(t, path)); cfg.Targets["x"].Plugin != "a/x" {
		t.Errorf("expected --force to replace the file, got:\n%s", readFile(t, path))
	}
}

func TestInitCmd_RejectsUnsupportedOutputExtensions(t *testing.T) {
	for _, name := range []string{"config.json", "config.toml", "config", "config.YAML"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			_, _, err := runInit(t, t.TempDir(), path, "-p", "a/x")
			if err == nil || !strings.Contains(err.Error(), "use a .yml or .yaml filename") {
				t.Errorf("expected a YAML filename error, got: %v", err)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("expected no config file to be written, stat error: %v", err)
			}
		})
	}
}

func TestInitCmd_ForceKeepsFileWithUnsupportedExtension(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	original := []byte("{}\n")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	_, _, err := runInit(t, t.TempDir(), path, "-p", "a/x", "--force")
	if err == nil || !strings.Contains(err.Error(), "use a .yml or .yaml filename") {
		t.Errorf("expected a YAML filename error, got: %v", err)
	}
	if got := readFile(t, path); !bytes.Equal(got, original) {
		t.Errorf("existing file was modified: %q", got)
	}
}

func TestInitCmd_Errors(t *testing.T) {
	malformed := t.TempDir()
	writeManifest(t, malformed, `not json`)

	cases := map[string]struct {
		pluginsDir string
		args       []string
		want       string
	}{
		"too many args":      {t.TempDir(), []string{"a.yml", "b.yml"}, "accepts at most 1 arg"},
		"bad plugin":         {t.TempDir(), []string{"-", "-p", "a b"}, "invalid --plugin"},
		"not a coordinate":   {t.TempDir(), []string{"-", "-p", "foo"}, "is not a grc.store coordinate"},
		"malformed manifest": {malformed, []string{"-"}, "reading installed plugins"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := runInit(t, tc.pluginsDir, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("expected an error containing %q, got: %v", tc.want, err)
			}
		})
	}
}

func TestPluralTargets(t *testing.T) {
	if got := plural(1, "target"); got != "1 target" {
		t.Errorf("got %q", got)
	}
	if got := plural(3, "target"); got != "3 targets" {
		t.Errorf("got %q", got)
	}
}

func TestInitCmd_DefaultBinariesPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	binDir := filepath.Join(home, ".privateer", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeManifest(t, binDir, `{"plugins":{"acme/home@v1":{"name":"acme/home","version":"v1","binaryPath":"home"}}}`)
	t.Chdir(t.TempDir())
	// A plugins.json in the working directory must not be read instead.
	writeManifest(t, ".", `{"plugins":{"acme/cwd@v1":{"name":"acme/cwd","version":"v1","binaryPath":"cwd"}}}`)

	stdout, _, err := runInit(t, "", "-")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}
	cfg := parseGenerated(t, []byte(stdout))
	if len(cfg.Targets) != 1 || cfg.Targets["home"].Plugin != "acme/home" {
		t.Errorf("expected the plugin from ~/.privateer/bin, got %+v", cfg.Targets)
	}
}

func TestInitCmd_NextStepsPreserveBinariesPath(t *testing.T) {
	pluginsDir := filepath.Join(t.TempDir(), "my plugins")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatalf("creating binaries directory: %v", err)
	}
	path := filepath.Join(t.TempDir(), "ci config.yml")

	stdout, _, err := runInit(t, "", path, "--binaries-path", pluginsDir, "-p", "a/x")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	quotedBinaries := shellQuote(pluginsDir)
	quotedConfig := shellQuote(path)
	for _, want := range []string{
		"Check it: pvtr config validate --binaries-path " + quotedBinaries + " -c " + quotedConfig,
		"Run: pvtr run --binaries-path " + quotedBinaries + " -c " + quotedConfig,
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("expected %q, got:\n%s", want, stdout)
		}
	}
}

func TestInitCmd_ExampleHintPreservesBinariesPath(t *testing.T) {
	t.Chdir(t.TempDir())
	pluginsDir := filepath.Join(t.TempDir(), "my plugins")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatalf("creating binaries directory: %v", err)
	}

	stdout, _, err := runInit(t, "", "ci config.yml", "--binaries-path", pluginsDir)
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	quotedBinaries := shellQuote(pluginsDir)
	for _, want := range []string{
		"pvtr install --binaries-path " + quotedBinaries + " " + initExamplePlugin,
		"pvtr config validate --binaries-path " + quotedBinaries + " -c 'ci config.yml'",
		"pvtr run --binaries-path " + quotedBinaries + " -c 'ci config.yml'",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("expected %q, got:\n%s", want, stdout)
		}
	}
}

func TestInitCmd_ConfigBinariesPathPreserved(t *testing.T) {
	t.Cleanup(viper.Reset)
	pluginsDir := filepath.Join(t.TempDir(), "configured plugins")
	configPath := filepath.Join(t.TempDir(), "pvtr.yml")
	configData, err := yaml.Marshal(map[string]string{
		"binaries-path": pluginsDir,
	})
	if err != nil {
		t.Fatalf("marshaling config: %v", err)
	}
	if err := os.WriteFile(configPath, configData, 0o600); err != nil {
		t.Fatalf("writing config: %v", err)
	}
	viper.SetConfigFile(configPath)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatalf("reading config: %v", err)
	}

	path := filepath.Join(t.TempDir(), "ci config.yml")
	stdout, _, err := runInit(t, "", path, "-p", "a/x")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	quotedBinaries := shellQuote(pluginsDir)
	quotedConfig := shellQuote(path)
	for _, want := range []string{
		"pvtr config validate --binaries-path " + quotedBinaries + " -c " + quotedConfig,
		"pvtr run --binaries-path " + quotedBinaries + " -c " + quotedConfig,
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("expected %q, got:\n%s", want, stdout)
		}
	}
}

func TestInitCmd_NextStepsExplicitConfigSelection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	tests := []struct {
		name      string
		pvtrCfg   string
		competing string
		argPath   string
		wantFlag  string
	}{
		{
			name:     "default config.yml without env or sibling",
			argPath:  "",
			wantFlag: "-c config.yml",
		},
		{
			name:     "default config.yml with PVTR_CONFIG set",
			pvtrCfg:  "old.yml",
			argPath:  "",
			wantFlag: "-c config.yml",
		},
		{
			name:      "default config.yml with competing config.json",
			competing: "config.json",
			argPath:   "",
			wantFlag:  "-c config.yml",
		},
		{
			name:     "custom output filename",
			argPath:  "custom.yml",
			wantFlag: "-c custom.yml",
		},
		{
			name:     "nested output directory",
			argPath:  filepath.Join("configs", "assessment.yml"),
			wantFlag: "-c " + shellQuote(filepath.Join("configs", "assessment.yml")),
		},
		{
			name:     "filename with spaces",
			argPath:  filepath.Join("configs", "my assessment.yml"),
			wantFlag: "-c " + shellQuote(filepath.Join("configs", "my assessment.yml")),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			work := t.TempDir()
			t.Chdir(work)

			if tt.competing != "" {
				if err := os.WriteFile(tt.competing, []byte(`{"targets":{"competing":{"plugin":"a/competing"}}}`), 0o600); err != nil {
					t.Fatalf("writing competing config: %v", err)
				}
			}
			if tt.pvtrCfg != "" {
				oldPath := filepath.Join(work, tt.pvtrCfg)
				if err := os.WriteFile(oldPath, []byte("targets:\n  old:\n    plugin: a/old\n"), 0o600); err != nil {
					t.Fatalf("writing PVTR_CONFIG target: %v", err)
				}
				t.Setenv("PVTR_CONFIG", oldPath)
			} else {
				t.Setenv("PVTR_CONFIG", "")
			}

			var args []string
			if tt.argPath != "" {
				if dir := filepath.Dir(tt.argPath); dir != "." {
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatalf("creating output dir: %v", err)
					}
				}
				args = append(args, tt.argPath)
			}
			args = append(args, "-p", "a/intended", "--catalog", "osps-baseline", "--applicability", "default")

			stdout, _, err := runInit(t, "", args...)
			if err != nil {
				t.Fatalf("init failed: %v", err)
			}

			for _, want := range []string{
				"Check it: pvtr config validate " + tt.wantFlag + "\n",
				"Run: pvtr run " + tt.wantFlag + "\n",
			} {
				if !strings.Contains(stdout, want) {
					t.Errorf("expected %q, got:\n%s", want, stdout)
				}
			}
		})
	}
}

func TestInitCmd_NextStepsWindowsPathPreserved(t *testing.T) {
	var buf bytes.Buffer
	winPath := `D:\Privateer Projects\config.yml`
	printInitNextSteps(&buf, winPath, false, "", nil)
	got := buf.String()

	wantFlag := `-c 'D:\Privateer Projects\config.yml'`
	for _, want := range []string{
		"Check it: pvtr config validate " + wantFlag + "\n",
		"Run: pvtr run " + wantFlag + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q, got:\n%s", want, got)
		}
	}
}

func TestInitCmd_NextStepsSelectsGeneratedConfigOverPVTRConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	work := t.TempDir()
	t.Chdir(work)

	pluginsDir := t.TempDir()
	oldPath := filepath.Join(work, "old.yml")
	if err := os.WriteFile(oldPath, []byte("targets:\n  wrong:\n    plugin: a/wrong\n"), 0o600); err != nil {
		t.Fatalf("writing old.yml: %v", err)
	}
	t.Setenv("PVTR_CONFIG", oldPath)

	stdout, _, err := runInit(t, pluginsDir, "--plugin", "openssf/github-repo", "--catalog", "osps-baseline", "--applicability", "default")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	wantValidate := "Check it: pvtr config validate --binaries-path " + shellQuote(pluginsDir) + " -c config.yml"
	if !strings.Contains(stdout, wantValidate) {
		t.Fatalf("expected %q, got:\n%s", wantValidate, stdout)
	}
	wantRun := "Run: pvtr run --binaries-path " + shellQuote(pluginsDir) + " -c config.yml"
	if !strings.Contains(stdout, wantRun) {
		t.Fatalf("expected %q, got:\n%s", wantRun, stdout)
	}
}

func TestInitCmd_StdoutNextStepsRequireSavedPath(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)

	if err := os.WriteFile("config.json", []byte(`{"targets":{"competing":{"plugin":"a/competing"}}}`), 0o600); err != nil {
		t.Fatalf("writing competing config.json: %v", err)
	}

	pluginsDir := filepath.Join(t.TempDir(), "my plugins")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatalf("creating plugins dir: %v", err)
	}

	stdout, stderr, err := runInit(t, "", initStdoutPath, "--binaries-path", pluginsDir, "-p", "a/x", "--catalog", "osps-baseline", "--applicability", "default")
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	if cfg := parseGenerated(t, []byte(stdout)); cfg.Targets["x"].Plugin != "a/x" {
		t.Errorf("unexpected YAML on stdout:\n%s", stdout)
	}
	if strings.Contains(stdout, "Next steps") || strings.Contains(stdout, "<saved-config-path>") {
		t.Errorf("guidance leaked onto stdout:\n%s", stdout)
	}

	quotedBinaries := shellQuote(pluginsDir)
	for _, want := range []string{
		"Replace <saved-config-path> with the file where you saved the generated config.",
		"Check it: pvtr config validate --binaries-path " + quotedBinaries + " -c <saved-config-path>\n",
		"Run: pvtr run --binaries-path " + quotedBinaries + " -c <saved-config-path>\n",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("expected %q on stderr, got:\n%s", want, stderr)
		}
	}
	if strings.Contains(stderr, "config.yml") || strings.Contains(stderr, " -c -") {
		t.Errorf("stdout guidance must not hardcode config.yml or -: %s", stderr)
	}
}
