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

	"github.com/privateerproj/pvtr/internal/plancompare"
)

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

func decodeConfigPlans(t *testing.T, output result, wantCode int) []plancompare.TargetPlan {
	t.Helper()
	if output.code != wantCode {
		t.Fatalf("got exit %d, want %d:\n%s", output.code, wantCode, output)
	}
	var targets []plancompare.TargetPlan
	if err := json.Unmarshal([]byte(output.stdout), &targets); err != nil {
		t.Fatalf("decoding plan: %v\n%s", err, output)
	}
	for _, target := range targets {
		if target.Source != plancompare.ConfigurationSource || target.Plan == nil {
			t.Fatalf("expected a configuration plan: %+v", target)
		}
	}
	return targets
}

func TestPlanInstalledPlugin(t *testing.T) {
	e := newEnv(t)
	plugin := installPlanFixture(t, e)
	pilot := target{name: "pilot-repo", plugin: plugin, catalog: "pilot-policy", applicability: []string{"pilot"}}
	prod := target{name: "prod-repo", plugin: plugin, catalog: "prod-policy", applicability: []string{"production"}}
	baseConfig := e.config(t, "yaml", pilot, prod)

	t.Run("all targets without starting plugin or writing results", func(t *testing.T) {
		marker := filepath.Join(e.work, "plugin-started")
		output := e.run(t, []string{"PVTR_TEST_PLAN_PLUGIN_STARTED=" + marker, "PVTR_WRITE=true"},
			"--config", baseConfig, "plan", "--json")
		targets := decodeConfigPlans(t, output, testPass)
		if len(targets) != 2 || targets[0].Target != pilot.name || targets[1].Target != prod.name {
			t.Fatalf("unexpected targets:\n%s", output)
		}
		for i, want := range []target{pilot, prod} {
			got := targets[i]
			if got.Plugin != plugin || got.Plan.Target != want.name ||
				!slices.Equal(got.Plan.Requested, []string{want.catalog}) ||
				!slices.Equal(got.Plan.Applicability, want.applicability) ||
				got.Plan.Error != "" || len(got.Plan.Catalogs) != 0 {
				t.Errorf("unexpected plan: %+v (%+v)", got, got.Plan)
			}
		}
		for _, path := range []string{marker, e.results(baseConfig)} {
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("planning created %s or the check failed: %v", path, err)
			}
		}
	})

	t.Run("select target over environment", func(t *testing.T) {
		output := e.run(t, []string{"PVTR_TARGET=" + pilot.name}, "--config", baseConfig,
			"plan", "--target", strings.ToUpper(prod.name), "--json")
		plans := decodeConfigPlans(t, output, testPass)
		if len(plans) != 1 || plans[0].Target != prod.name {
			t.Fatalf("expected only the explicit target:\n%s", output)
		}
	})

	t.Run("text plan lists requested policy and version selection", func(t *testing.T) {
		output := e.pvtr(t, "plan", "--config", baseConfig, "--target", prod.name)
		if output.code != testPass {
			t.Fatalf("text plan failed:\n%s", output)
		}
		for _, want := range []string{prod.name, plugin, "latest installed", "prod-policy", "production"} {
			if !strings.Contains(output.stdout, want) {
				t.Errorf("text plan missing %q:\n%s", want, output)
			}
		}
		if strings.Contains(output.stdout, pilot.name) {
			t.Errorf("scoped output includes %q:\n%s", pilot.name, output)
		}
	})

	t.Run("unknown target", func(t *testing.T) {
		output := e.pvtr(t, "plan", "--config", baseConfig, "--target", "unknown", "--json")
		if output.code != badUsage || !strings.Contains(output.stderr, "unknown") || output.stdout != "" {
			t.Fatalf("expected target error and empty stdout:\n%s", output)
		}
	})

	t.Run("installation error retains other targets", func(t *testing.T) {
		missing := target{name: "missing", plugin: "example/uninstalled", catalog: "policy"}
		cfg := e.config(t, "yaml", missing, prod)
		output := e.pvtr(t, "plan", "--config", cfg, "--json")
		plans := decodeConfigPlans(t, output, badUsage)
		if len(plans) != 2 || !strings.Contains(plans[0].Plan.Error, missing.plugin) || plans[1].Plan.Error != "" {
			t.Fatalf("expected two plans with only the missing plugin blocked:\n%s", output)
		}
	})

	t.Run("autoinstall becomes a warning without installation", func(t *testing.T) {
		missing := target{name: "missing", plugin: "example/uninstalled", catalog: "policy"}
		cfg := e.config(t, "yaml", missing)
		manifest := filepath.Join(e.bin, "plugins.json")
		before, err := os.ReadFile(manifest)
		if err != nil {
			t.Fatal(err)
		}
		output := e.pvtr(t, "plan", "--config", cfg, "--autoinstall", "--json")
		plans := decodeConfigPlans(t, output, testPass)
		if len(plans) != 1 || len(plans[0].Plan.Warnings) == 0 || !strings.Contains(plans[0].Plan.Warnings[0], "autoinstall") {
			t.Fatalf("expected missing installation warning:\n%s", output)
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
		baseline := saveConfigPlan(t, e, "baseline.json", baseConfig)
		current := saveConfigPlan(t, e, "current.json", nextConfig)
		output := e.pvtr(t, "plan", "compare", "--fail-on", "regression", baseline, current)
		if output.code != testFail || !strings.Contains(output.stdout, "applicability") ||
			!strings.Contains(output.stdout, "[regression]") || strings.Contains(output.stdout, prod.name) {
			t.Fatalf("expected the scoped applicability regression:\n%s", output)
		}
		jsonOutput := e.pvtr(t, "--config", filepath.Join(e.work, "missing-config.yml"),
			"plan", "compare", "--json", baseline, current)
		var report plancompare.Report
		err := json.Unmarshal([]byte(jsonOutput.stdout), &report)
		if jsonOutput.code != testPass || jsonOutput.stderr != "" || err != nil || report.Regressions != 1 || len(report.Changes) != 1 {
			t.Fatalf("unexpected offline comparison (%+v, %v):\n%s", report, err, jsonOutput)
		}
	})

	t.Run("legacy services and inherited policy", func(t *testing.T) {
		path := filepath.Join(e.work, "legacy.yml")
		config := "policy:\n  catalogs: [shared]\n  applicability: [default]\nservices:\n  legacy:\n    plugin: " + plugin + "\n"
		if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		output := e.pvtr(t, "plan", "--config", path, "--json")
		plans := decodeConfigPlans(t, output, testPass)
		if len(plans) != 1 || plans[0].Target != "legacy" ||
			!slices.Equal(plans[0].Plan.Requested, []string{"shared"}) ||
			!slices.Equal(plans[0].Plan.Applicability, []string{"default"}) {
			t.Fatalf("unexpected inherited policy:\n%s", output)
		}
	})
}

func saveConfigPlan(t *testing.T, e *env, name, cfg string) string {
	t.Helper()
	output := e.pvtr(t, "plan", "--config", cfg, "--json")
	decodeConfigPlans(t, output, testPass)
	path := filepath.Join(e.work, name)
	if err := os.WriteFile(path, []byte(output.stdout), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
