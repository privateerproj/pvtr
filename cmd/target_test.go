package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

const editable = `# Shared config. Keep this comment.
target: api
policy:
  catalogs: [osps-baseline]
  applicability: [maturity-1]
targets:
  # The public API.
  api:
    plugin: openssf/github-repo # pinned below
    version: "0.33.0"
    vars:
      repo: api
      token: ghp_secret
  web:
    plugin: openssf/github-repo
    vars: {}
`

func editableConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func runTarget(t *testing.T, path string, args ...string) (string, error) {
	t.Helper()
	return runPvtrConfig(t, "", append([]string{"config", "target", "-c", path}, args...)...)
}

func TestTargetList(t *testing.T) {
	path := editableConfig(t, editable)
	out, err := runTarget(t, path, "list", "--json")
	var rows []targetRow
	if err != nil || json.Unmarshal([]byte(out), &rows) != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	if len(rows) != 2 || !rows[0].Default || rows[0].Version != "0.33.0" || !slices.Equal(rows[1].Catalogs, []string{"osps-baseline"}) {
		t.Errorf("rows = %+v", rows)
	}
	out, err = runTarget(t, path, "list")
	if err != nil || !strings.Contains(out, "api (default)") || !strings.Contains(out, "latest") {
		t.Errorf("table: %v\n%s", err, out)
	}
}

func TestTargetShowMasksSecrets(t *testing.T) {
	path := editableConfig(t, editable)
	out, err := runTarget(t, path, "show", "API")
	if err != nil || strings.Contains(out, "ghp_secret") || !strings.Contains(out, "repo: api") {
		t.Fatalf("show: %v\n%s", err, out)
	}
	if out, _ := runTarget(t, path, "show", "api", "--show-secrets"); !strings.Contains(out, "ghp_secret") {
		t.Errorf("--show-secrets: %s", out)
	}
	if read(t, path) != editable {
		t.Error("show changed the file")
	}
}

func TestTargetAdd(t *testing.T) {
	path := editableConfig(t, editable)
	out, err := runTarget(t, path, "add", "docs", "--plugin", "openssf/github-repo", "--version", "1.0",
		"--var", "repo=docs", "--var", "retries=3", "--var", "dry=true", "--var", "id=007")
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	got := read(t, path)
	for _, want := range []string{
		"# Shared config. Keep this comment.", "# The public API.", "# pinned below",
		`version: "1.0"`, "retries: 3\n", "dry: true\n", `id: "007"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Errorf("permissions widened: %v %v", info.Mode(), err)
	}
}

func TestTargetSet(t *testing.T) {
	path := editableConfig(t, editable)
	if out, err := runTarget(t, path, "set", "web", "--version", "2.0.0", "--catalog", "a,b", "--var", "repo=web"); err != nil {
		t.Fatalf("set: %v\n%s", err, out)
	}
	if out, err := runTarget(t, path, "set", "api", "--clear-version", "--unset-var", "token"); err != nil {
		t.Fatalf("unset: %v\n%s", err, out)
	}
	got := read(t, path)
	for _, want := range []string{"version: 2.0.0", "catalogs: [a, b]", "repo: web"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	for _, gone := range []string{"0.33.0", "ghp_secret"} {
		if strings.Contains(got, gone) {
			t.Errorf("still has %q", gone)
		}
	}
}

func TestTargetRemoveRenameCopy(t *testing.T) {
	path := editableConfig(t, editable)
	if out, err := runTarget(t, path, "copy", "api", "docs", "--var", "repo=docs"); err != nil {
		t.Fatalf("copy: %v\n%s", err, out)
	}
	if out, err := runTarget(t, path, "rename", "api", "core"); err != nil {
		t.Fatalf("rename: %v\n%s", err, out)
	}
	got := read(t, path)
	if !strings.Contains(got, "target: core") || !strings.Contains(got, "\n  core:") || !strings.Contains(got, "repo: docs") || !strings.Contains(got, "repo: api") {
		t.Errorf("after copy and rename:\n%s", got)
	}
	if out, err := runTarget(t, path, "remove", "core"); err != nil {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	got = read(t, path)
	if strings.Contains(got, "target: core") || strings.Contains(got, "\n  core:") {
		t.Errorf("the removed target or its default is left:\n%s", got)
	}
}

func TestTargetDryRunMasksAndWritesNothing(t *testing.T) {
	path := editableConfig(t, editable)
	out, err := runTarget(t, path, "set", "api", "--var", "token=ghp_new", "--dry-run")
	if err != nil {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	if strings.Contains(out, "ghp_") || !strings.Contains(out, "+       token: ********") {
		t.Errorf("diff:\n%s", out)
	}
	if read(t, path) != editable {
		t.Error("dry run wrote the file")
	}
}

// A refused edit must leave the file exactly as it was.
func TestTargetRefusals(t *testing.T) {
	anchored := "targets:\n  a: &base\n    plugin: x/y\n  b: *base\n"
	for name, tc := range map[string]struct {
		content, want string
		args          []string
	}{
		"unknown target":      {args: []string{"remove", "nope"}, want: "it has: api, web"},
		"duplicate name":      {args: []string{"add", "API", "--plugin", "x/y"}, want: "already exists"},
		"dotted name":         {args: []string{"add", "a.b", "--plugin", "x/y"}, want: "invalid target name"},
		"no plugin":           {args: []string{"add", "docs"}, want: "needs a plugin"},
		"no name":             {args: []string{"add", "--plugin", "x/y"}, want: "give the target a name"},
		"version in plugin":   {args: []string{"set", "api", "--plugin", "x/y@1"}, want: "--version"},
		"var without value":   {args: []string{"set", "api", "--var", "repo"}, want: "key=value"},
		"set and unset":       {args: []string{"set", "api", "--var", "a=1", "--unset-var", "A"}, want: "both set and unset"},
		"unset missing var":   {args: []string{"set", "web", "--unset-var", "x"}, want: "no var"},
		"nothing to set":      {args: []string{"set", "api"}, want: "nothing to change"},
		"rename onto another": {args: []string{"rename", "api", "web"}, want: "already exists"},
		"removing an anchor":  {content: anchored, args: []string{"remove", "a"}, want: "unreadable"},
		"editing an alias":    {content: anchored, args: []string{"set", "b", "--version", "1"}, want: "edit it by hand"},
		"two documents":       {content: "targets: {}\n---\nx: 1\n", args: []string{"list"}, want: "more than one"},
	} {
		t.Run(name, func(t *testing.T) {
			content := tc.content
			if content == "" {
				content = editable
			}
			path := editableConfig(t, content)
			_, err := runTarget(t, path, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
			if read(t, path) != content {
				t.Error("the file changed")
			}
		})
	}
}

func TestTargetAdd_Interactive(t *testing.T) {
	path := editableConfig(t, "targets:\n")
	plugins := pluginsDirWith(t, map[string]string{"openssf/github-repo@1.0.0": "gh"})
	answers := "9\n1\n\nosps-baseline, extra\nmaturity-1\nbroken\nrepo=x\n\n"
	out, err := runPvtrConfig(t, answers, "config", "target", "add", "-i", "-c", path, "-b", plugins)
	if err != nil {
		t.Fatalf("add -i: %v\n%s", err, out)
	}
	got := read(t, path)
	for _, want := range []string{"github-repo:", "plugin: openssf/github-repo", "catalogs: [osps-baseline, extra]", "repo: x"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if !strings.Contains(out, "choose a number") || !strings.Contains(out, "use key=value") {
		t.Errorf("bad answers should be explained:\n%s", out)
	}

	before := read(t, path)
	if _, err := runPvtrConfig(t, "x/y\n", "config", "target", "add", "-i", "-c", path, "-b", plugins); err == nil {
		t.Error("input that ends early must fail")
	}
	if read(t, path) != before {
		t.Error("a truncated session wrote the file")
	}
}

func TestDiffLines(t *testing.T) {
	diff := renderDiff("a\nb\nc\nd\ne\nf\ng\nh\n", "a\nB\nc\nd\ne\nf\ng\nh\ni\n")
	want := "  a\n- b\n+ B\n  c\n  d\n  ...\n  g\n  h\n+ i\n"
	if diff != want {
		t.Errorf("diff =\n%q\nwant\n%q", diff, want)
	}
	if got := renderDiff("a\n", "a\n"); got != "" {
		t.Errorf("no change should be empty, got %q", got)
	}
}

// Commands that load the config need viper reset between runs.
func runPvtrConfig(t *testing.T, input string, args ...string) (string, error) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("HOME", t.TempDir())
	c := NewCLI("test", "test", "test")
	var out strings.Builder
	c.rootCmd.SetIn(strings.NewReader(input))
	c.rootCmd.SetOut(&out)
	c.rootCmd.SetErr(&out)
	c.rootCmd.SetArgs(args)
	err := c.rootCmd.Execute()
	return out.String(), err
}
