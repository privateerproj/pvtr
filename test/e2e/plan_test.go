package e2e

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/pluginkit"
)

const planCatalog = "plan-policy"

func installPlanFixture(t *testing.T, e *env) string {
	t.Helper()
	path := filepath.Join(e.work, exe("planfixture"))
	build := exec.Command("go", "build", "-o", path, "./test/e2e/testdata/planplugin")
	build.Dir = e.repo
	build.Env = e.environ
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building plan fixture: %v\n%s", err, output)
	}
	if installed := e.pvtr(t, "install", "--local", path); installed.code != testPass {
		t.Fatalf("installing plan fixture:\n%s", installed)
	}
	return "local/" + exe("planfixture")
}

func planTargets(t *testing.T, output result, wantCode int) []command.TargetPlan {
	t.Helper()
	if output.code != wantCode {
		t.Fatalf("got exit %d, want %d:\n%s", output.code, wantCode, output)
	}
	var targets []command.TargetPlan
	if err := json.Unmarshal([]byte(output.stdout), &targets); err != nil {
		t.Fatalf("decoding plan: %v\n%s", err, output)
	}
	return targets
}

func planStatuses(t *testing.T, target command.TargetPlan) map[string]string {
	t.Helper()
	if target.Plan == nil || len(target.Plan.Catalogs) != 1 {
		t.Fatalf("expected one planned catalog: %+v", target)
	}
	catalog := target.Plan.Catalogs[0]
	if catalog.Catalog != planCatalog {
		t.Fatalf("catalog = %q, want %q", catalog.Catalog, planCatalog)
	}
	statuses := make(map[string]string)
	for _, requirement := range catalog.Requirements {
		statuses[requirement.Requirement] = requirement.Status
	}
	return statuses
}

func TestPlanInstalledPlugin(t *testing.T) {
	e := newEnv(t)
	plugin := installPlanFixture(t, e)
	pilot := target{name: "pilot-repo", plugin: plugin, catalog: planCatalog, applicability: []string{"pilot"}}
	prod := target{name: "prod-repo", plugin: plugin, catalog: planCatalog, applicability: []string{"production"}}
	baseConfig := e.config(t, "yaml", pilot, prod)

	t.Run("all targets", func(t *testing.T) {
		output := e.pvtr(t, "--config", baseConfig, "plan", "--json")
		targets := planTargets(t, output, testPass)
		if len(targets) != 2 {
			t.Fatalf("got %d targets, want 2:\n%s", len(targets), output)
		}
		for _, plan := range targets {
			if plan.Plugin != plugin || plan.Plan == nil || plan.Plan.Target != plan.Target {
				t.Fatalf("unexpected plan: %+v", plan)
			}
			statuses := planStatuses(t, plan)
			switch plan.Target {
			case pilot.name:
				if statuses["REVIEW.1"] != pluginkit.PlanRuns || statuses["REVIEW.2"] != pluginkit.PlanNotApplicable {
					t.Errorf("pilot statuses: %v", statuses)
				}
			case prod.name:
				if statuses["REVIEW.2"] != pluginkit.PlanRuns || statuses["LOG.2"] != pluginkit.PlanNoSteps {
					t.Errorf("production statuses: %v", statuses)
				}
			default:
				t.Errorf("unexpected target %q", plan.Target)
			}
		}
		if _, err := os.Stat(e.results(baseConfig)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("planning created a results directory or checking it failed: %v", err)
		}
	})

	t.Run("select target over environment", func(t *testing.T) {
		output := e.run(t, []string{"PVTR_TARGET=" + pilot.name}, "--config", baseConfig,
			"plan", "--target", prod.name, "--json")
		plans := planTargets(t, output, testPass)
		if len(plans) != 1 || plans[0].Target != prod.name {
			t.Fatalf("expected only the explicit target:\n%s", output)
		}
	})

	t.Run("text plan lists step names and reasons", func(t *testing.T) {
		output := e.pvtr(t, "plan", "--config", baseConfig, "--target", prod.name)
		if output.code != testPass {
			t.Fatalf("text plan failed:\n%s", output)
		}
		for _, want := range []string{"Plan for " + prod.name, "requireReview", "LOG.2", "no steps", "1 target:"} {
			if !strings.Contains(output.stdout, want) {
				t.Errorf("text plan missing %q:\n%s", want, output)
			}
		}
		if strings.Contains(output.stdout, pilot.name) {
			t.Errorf("scoped output includes %q:\n%s", pilot.name, output)
		}
	})

	t.Run("invalid applicability retains partial JSON", func(t *testing.T) {
		mismatch := pilot
		mismatch.applicability = []string{"typo"}
		bad := e.config(t, "yaml", mismatch, prod)
		output := e.pvtr(t, "plan", "--config", bad, "--json")
		plans := planTargets(t, output, badUsage)
		if len(plans) != 2 {
			t.Fatalf("partial response should keep both targets:\n%s", output)
		}
		for _, target := range plans {
			if target.Plan == nil {
				t.Fatalf("plan was dropped: %+v", target)
			}
			if target.Target == mismatch.name {
				if !strings.Contains(target.Plan.Error, "typo") || len(planStatuses(t, target)) != 4 {
					t.Errorf("partial plan lacks error or requirements:\n%s", output)
				}
			} else if target.Plan.Error != "" {
				t.Errorf("other target failed: %+v", target)
			}
		}
	})

	t.Run("older plugin explains why it has no plan", func(t *testing.T) {
		output := e.run(t, []string{"PVTR_TEST_LEGACY_PLAN_PLUGIN=1"}, "plan",
			"--config", baseConfig, "--target", pilot.name, "--json")
		plans := planTargets(t, output, badUsage)
		if len(plans) != 1 || plans[0].Plan != nil || !strings.Contains(plans[0].Error, "rebuild") {
			t.Fatalf("expected rebuild hint:\n%s", output)
		}
	})

	t.Run("unknown target preserves bad usage", func(t *testing.T) {
		output := e.pvtr(t, "plan", "--config", baseConfig, "--target", "unknown", "--json")
		if output.code != badUsage || !strings.Contains(output.stderr, "unknown") || output.stdout != "" {
			t.Fatalf("expected target error and empty stdout:\n%s", output)
		}
	})

	t.Run("option to autoinstall does not install while planning", func(t *testing.T) {
		uninstalled := target{name: "missing", plugin: "example/uninstalled", catalog: planCatalog}
		config := e.config(t, "yaml", uninstalled)
		manifest := filepath.Join(e.bin, "plugins.json")
		before, err := os.ReadFile(manifest)
		if err != nil {
			t.Fatal(err)
		}
		output := e.pvtr(t, "plan", "--config", config, "--autoinstall", "--json")
		if output.code != badUsage || !strings.Contains(output.stderr, uninstalled.plugin) {
			t.Fatalf("expected missing installation error:\n%s", output)
		}
		after, err := os.ReadFile(manifest)
		if err != nil || !slices.Equal(before, after) {
			t.Fatalf("planning modified installed plugin metadata, read error: %v", err)
		}
	})

	t.Run("compare captured plans with a regression gate", func(t *testing.T) {
		next := pilot
		next.applicability = []string{"production"}
		nextConfig := e.config(t, "yaml", next, prod)
		baseline := savePlan(t, e, "baseline.json", baseConfig)
		current := savePlan(t, e, "current.json", nextConfig)
		output := e.pvtr(t, "plan", "compare", "--fail-on", "regression", baseline, current)
		if output.code != testFail {
			t.Fatalf("expected regression gate to fail:\n%s", output)
		}
		for _, want := range []string{"REVIEW.1", "REVIEW.2", "LOG.2", "regression"} {
			if !strings.Contains(output.stdout, want) {
				t.Errorf("comparison missing %q:\n%s", want, output)
			}
		}
		if strings.Contains(output.stdout, prod.name) {
			t.Errorf("unchanged target is in comparison:\n%s", output)
		}
		jsonOutput := e.pvtr(t, "--config", filepath.Join(e.work, "missing-config.yml"),
			"plan", "compare", "--json", baseline, current)
		var report struct {
			Regressions int               `json:"regressions"`
			Changes     []json.RawMessage `json:"changes"`
		}
		err := json.Unmarshal([]byte(jsonOutput.stdout), &report)
		if jsonOutput.code != testPass || jsonOutput.stderr != "" || err != nil || report.Regressions != 2 || len(report.Changes) != 4 {
			t.Fatalf("unexpected offline comparison (%+v, %v):\n%s", report, err, jsonOutput)
		}
	})
}

func savePlan(t *testing.T, e *env, name, cfg string) string {
	t.Helper()
	output := e.pvtr(t, "plan", "--config", cfg, "--json")
	planTargets(t, output, testPass)
	path := filepath.Join(e.work, name)
	if err := os.WriteFile(path, []byte(output.stdout), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
