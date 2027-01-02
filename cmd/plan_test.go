package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/pvtr/internal/plancompare"
)

const runnablePlan = `[
  {
    "target": "repo",
    "plugin": "local/example",
    "plan": {
      "target": "repo",
      "catalogs": [
        {
          "catalog": "policy",
          "requirements": [
            {"control":"C1","requirement":"R1","status":"runs","steps":["review"]}
          ]
        }
      ]
    }
  }
]`

func setupPlanCLI(t *testing.T) *CLI {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PVTR_CONFIG", "")
	t.Setenv("PVTR_TARGET", "")
	t.Setenv("PVTR_SERVICE", "")
	t.Setenv("PVTR_WRITE", "false")
	viper.Reset()
	t.Cleanup(viper.Reset)
	logOutput := log.Writer()
	t.Cleanup(func() { log.SetOutput(logOutput) })
	return NewCLI("test", "test", "test")
}

func savePlanFixture(t *testing.T, dir, name, contents string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPlanCompareCLI(t *testing.T) {
	for _, tt := range []struct {
		name       string
		args       []string
		before     string
		after      string
		code       int
		changes    int
		regression int
		stderr     string
	}{
		{
			name:   "identical plans",
			args:   []string{"--fail-on", "change"},
			before: runnablePlan,
			after:  runnablePlan,
		},
		{
			name:       "regression is printed even when gate fails",
			args:       []string{"--fail-on", "regression"},
			before:     runnablePlan,
			after:      "[]",
			code:       1,
			changes:    1,
			regression: 1,
			stderr:     "found 1 regression",
		},
		{
			name:    "change gate detects harmless changes",
			args:    []string{"--fail-on", "change"},
			before:  "[]",
			after:   runnablePlan,
			code:    1,
			changes: 1,
			stderr:  "found 1 change",
		},
		{
			name:    "regression gate allows an increase in coverage",
			args:    []string{"--fail-on", "regression"},
			before:  "[]",
			after:   runnablePlan,
			changes: 1,
		},
		{
			name:       "default reports regressions as information",
			before:     runnablePlan,
			after:      "[]",
			changes:    1,
			regression: 1,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cli := setupPlanCLI(t)
			dir := t.TempDir()
			baseline := savePlanFixture(t, dir, "before.json", tt.before)
			current := savePlanFixture(t, dir, "after.json", tt.after)
			var stdout, stderr bytes.Buffer
			cli.rootCmd.SetOut(&stdout)
			cli.rootCmd.SetErr(&stderr)
			args := []string{"--config", filepath.Join(dir, "config-does-not-exist"), "plan", "compare", "--json"}
			args = append(args, tt.args...)
			cli.rootCmd.SetArgs(append(args, baseline, current))
			if code := cli.execute(); code != tt.code {
				t.Fatalf("exit %d, want %d. stdout: %s, stderr: %s", code, tt.code, &stdout, &stderr)
			}
			var report plancompare.Report
			if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
				t.Fatalf("decode JSON: %v. stdout: %s", err, &stdout)
			}
			if report.Changes == nil || len(report.Changes) != tt.changes || report.Regressions != tt.regression {
				t.Fatalf("unexpected comparison: %+v", report)
			}
			if tt.stderr == "" && stderr.Len() != 0 || tt.stderr != "" && !strings.Contains(stderr.String(), tt.stderr) {
				t.Fatalf("stderr %q, want %q", &stderr, tt.stderr)
			}
		})
	}
}

func TestPlanCompareStdin(t *testing.T) {
	for _, baselineFromStdin := range []bool{true, false} {
		name := "current"
		if baselineFromStdin {
			name = "baseline"
		}
		t.Run(name, func(t *testing.T) {
			cli := setupPlanCLI(t)
			baseline, current := "-", savePlanFixture(t, t.TempDir(), "other.json", "[]")
			if !baselineFromStdin {
				baseline, current = current, baseline
			}
			cli.rootCmd.SetIn(strings.NewReader("[]"))
			var stdout bytes.Buffer
			cli.rootCmd.SetOut(&stdout)
			cli.rootCmd.SetArgs([]string{"plan", "compare", baseline, current})
			if code := cli.execute(); code != 0 || stdout.String() != "No plan changes.\n" {
				t.Fatalf("exit %d, output %q", code, &stdout)
			}
		})
	}
}

func TestPlanCompareInvalidInputs(t *testing.T) {
	for _, tt := range []struct {
		name string
		args func(good, bad, missing string) []string
		want string
		code int
	}{
		{
			name: "unknown gate",
			args: func(good, _, _ string) []string { return []string{"--fail-on", "maybe", good, good} },
			want: "invalid --fail-on",
			code: command.BadUsage,
		},
		{
			name: "both use stdin",
			args: func(_, _, _ string) []string { return []string{"-", "-"} },
			want: "only one plan can be read from stdin",
			code: command.BadUsage,
		},
		{
			name: "invalid baseline",
			args: func(good, bad, _ string) []string { return []string{bad, good} },
			want: "baseline:",
			code: command.BadUsage,
		},
		{
			name: "invalid current",
			args: func(good, bad, _ string) []string { return []string{good, bad} },
			want: "current:",
			code: command.BadUsage,
		},
		{
			name: "file missing",
			args: func(good, _, missing string) []string { return []string{good, missing} },
			want: "missing.json",
			code: command.BadUsage,
		},
		{
			name: "one argument",
			args: func(good, _, _ string) []string { return []string{good} },
			want: "accepts 2 arg(s)",
			code: command.BadUsage,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cli := setupPlanCLI(t)
			dir := t.TempDir()
			good := savePlanFixture(t, dir, "good.json", "[]")
			bad := savePlanFixture(t, dir, "bad.json", "{")
			var stdout, stderr bytes.Buffer
			cli.rootCmd.SetOut(&stdout)
			cli.rootCmd.SetErr(&stderr)
			cli.rootCmd.SetArgs(append([]string{"plan", "compare"}, tt.args(good, bad, filepath.Join(dir, "missing.json"))...))
			if code := cli.execute(); code != tt.code || stdout.Len() != 0 || !strings.Contains(stderr.String(), tt.want) {
				t.Fatalf("exit %d, stdout %q, stderr %q, want exit %d and %q", code, &stdout, &stderr, tt.code, tt.want)
			}
		})
	}
}

type planWriteFailure struct{}

func (planWriteFailure) Write([]byte) (int, error) { return 0, errors.New("destination closed") }

func TestPlanCompareOutputFailure(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			cli := setupPlanCLI(t)
			path := savePlanFixture(t, t.TempDir(), "plan.json", "[]")
			cli.rootCmd.SetOut(planWriteFailure{})
			cli.rootCmd.SetErr(io.Discard)
			args := []string{"plan", "compare", path, path}
			if format == "json" {
				args = append(args, "--json")
			}
			cli.rootCmd.SetArgs(args)
			if code := cli.execute(); code != command.InternalError {
				t.Fatalf("exit %d, want InternalError", code)
			}
		})
	}
}
