package main

import (
	"embed"
	"fmt"
	"os"
	"time"

	"github.com/gemaraproj/go-gemara"
	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/config"
	"github.com/privateerproj/privateer-sdk/pluginkit"
)

//go:embed catalogs/*.yaml
var catalogs embed.FS

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	o := &pluginkit.EvaluationOrchestrator{PluginName: "output-fixture", PluginVersion: "1.0.0"}
	o.AddLoader(func(cfg *config.Config) (any, error) {
		marker := cfg.GetString("marker")
		return cfg, os.WriteFile(marker, []byte(cfg.ServiceName), 0o600)
	})
	if err := o.AddReferenceCatalogs("catalogs", catalogs); err != nil {
		return err
	}
	step := func(payload any) (gemara.Result, string, gemara.ConfidenceLevel) {
		cfg := payload.(*config.Config)
		// hold_until keeps the run going until the test creates that file.
		if path := cfg.GetString("hold_until"); path != "" {
			for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				if _, err := os.Stat(path); err == nil {
					break
				}
			}
		}
		if message := cfg.GetString("fail_with"); message != "" {
			return gemara.Failed, message, gemara.High
		}
		return gemara.Passed, "fixture passed", gemara.High
	}
	steps := map[string][]gemara.AssessmentStep{"OUTPUT.1": {step}}
	if err := o.AddEvaluationSuite("output-catalog", nil, steps); err != nil {
		return err
	}
	return command.NewPluginCommands("output-fixture", "1.0.0", "", "", o).Execute()
}
