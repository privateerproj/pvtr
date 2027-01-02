package main

import (
	"embed"
	"errors"
	"fmt"
	"os"

	"github.com/gemaraproj/go-gemara"
	"github.com/privateerproj/privateer-sdk/command"
	"github.com/privateerproj/privateer-sdk/config"
	"github.com/privateerproj/privateer-sdk/pluginkit"
)

//go:embed catalogs/*.yaml
var catalogs embed.FS

type payload struct {
	events  string
	outcome string
	calls   int
}

func (p *payload) APICallCount() int { return p.calls }

func (p *payload) record(event string) error {
	f, err := os.OpenFile(p.events, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, event)
	return errors.Join(err, f.Close())
}

func loadGlobal(cfg *config.Config) (any, error) {
	p := &payload{events: cfg.GetString("events"), calls: 2}
	return p, p.record("global:" + cfg.ServiceName)
}

func loadCatalog(cfg *config.Config) (any, error) {
	p := &payload{events: cfg.GetString("events"), outcome: cfg.GetString("outcome"), calls: 3}
	if err := p.record("catalog:" + p.outcome); err != nil {
		return nil, err
	}
	if p.outcome == "broken" {
		return nil, errors.New("fixture could not load the catalog payload")
	}
	return p, nil
}

func loadUnselected(cfg *config.Config) (any, error) {
	p := &payload{events: cfg.GetString("events")}
	return nil, p.record("unselected catalog")
}

func observe(raw any) (gemara.Result, string, gemara.ConfidenceLevel) {
	return verdict(raw, "observe", gemara.Passed)
}

func evaluate(raw any) (gemara.Result, string, gemara.ConfidenceLevel) {
	outcome := gemara.Passed
	if raw.(*payload).outcome == "fail" {
		outcome = gemara.Failed
	}
	return verdict(raw, "evaluate", outcome)
}

func excluded(raw any) (gemara.Result, string, gemara.ConfidenceLevel) {
	return verdict(raw, "excluded", gemara.Failed)
}

func verdict(raw any, event string, result gemara.Result) (gemara.Result, string, gemara.ConfidenceLevel) {
	if err := raw.(*payload).record(event); err != nil {
		return gemara.Unknown, err.Error(), gemara.High
	}
	return result, event, gemara.High
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	const name, version = "benchmark-fixture", "1.0.0"
	o := &pluginkit.EvaluationOrchestrator{PluginName: name, PluginVersion: version}
	o.AddLoader(loadGlobal)
	if err := o.AddReferenceCatalogs("catalogs", catalogs); err != nil {
		return err
	}
	if err := o.AddEvaluationSuite("benchmark-catalog", loadCatalog, map[string][]gemara.AssessmentStep{
		"BENCH.1": {observe, evaluate},
		"BENCH.2": {excluded},
	}); err != nil {
		return err
	}
	if err := o.AddEvaluationSuite("unselected-catalog", loadUnselected, nil); err != nil {
		return err
	}
	return command.NewPluginCommands(name, version, "", "", o).Execute()
}
