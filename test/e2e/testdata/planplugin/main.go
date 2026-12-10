// A plugin that supplies real catalog metadata and fails if planning calls
// any assessment code.
package main

import (
	"embed"
	"fmt"
	"os"

	"github.com/gemaraproj/go-gemara"

	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/config"
	"github.com/privateerproj/privateer-sdk/pluginkit"
)

//go:embed catalogs/*.yaml
var catalogs embed.FS

func main() {
	orchestrator := &pluginkit.EvaluationOrchestrator{
		PluginName:    "planfixture",
		PluginVersion: "1.0.0",
	}
	orchestrator.AddLoader(func(*config.Config) (any, error) {
		panic("plan executed the loader")
	})
	if err := orchestrator.AddReferenceCatalogs("catalogs", catalogs); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	check := gemara.NamedStep("requireReview", func(any) (gemara.Result, string, gemara.ConfidenceLevel) {
		panic("plan executed an assessment step")
	})
	if err := orchestrator.AddEvaluationSuite("plan-policy", nil, map[string][]gemara.AssessmentStep{
		"REVIEW.1": {check},
		"REVIEW.2": {check},
		"LOG.1":    {check},
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	root := command.NewPluginCommands("planfixture", "1.0.0", "test", "test", orchestrator)
	if os.Getenv("PVTR_TEST_LEGACY_PLAN_PLUGIN") == "1" {
		for _, child := range root.Commands() {
			if child.Name() == "plan" {
				root.RemoveCommand(child)
			}
		}
	}
	if err := root.Execute(); err != nil {
		os.Exit(1)
	}
}
