package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/spf13/viper"
)

// This file reads the result files `pvtr run` writes, for the commands that act
// on them after a run.

// defaultRunDir is run's default --write-directory.
const defaultRunDir = "evaluation_results"

// Result values as the SDK writes them (gemara.Result's string form).
const (
	outcomePassed        = "Passed"
	outcomeFailed        = "Failed"
	outcomeNeedsReview   = "Needs Review"
	outcomeNotApplicable = "Not Applicable"
	outcomeNotRun        = "Not Run"
	outcomeUnknown       = "Unknown"
)

// outcomeOrder lists results from worst to best.
var outcomeOrder = []string{outcomeFailed, outcomeUnknown, outcomeNeedsReview, outcomeNotRun, outcomePassed, outcomeNotApplicable}

// controlOutcome is one control's result for one target.
type controlOutcome struct {
	Target      string          `json:"target"`
	Catalog     string          `json:"catalog,omitempty"`
	Control     string          `json:"control"`
	Name        string          `json:"name,omitempty"`
	Result      string          `json:"result"`
	Message     string          `json:"message,omitempty"`
	Assessments []requirementIn `json:"assessments,omitempty"`
}

// requirementIn is one assessment requirement of a control.
type requirementIn struct {
	Requirement    string `json:"requirement"`
	Result         string `json:"result"`
	Message        string `json:"message,omitempty"`
	Recommendation string `json:"recommendation,omitempty"`
}

// targetRun is what one target's result file holds.
type targetRun struct {
	Target        string           `json:"target"`
	File          string           `json:"file"`
	Plugin        string           `json:"plugin,omitempty"`
	PluginVersion string           `json:"pluginVersion,omitempty"`
	Written       time.Time        `json:"written"`
	Corrupted     bool             `json:"corrupted,omitempty"`
	Controls      []controlOutcome `json:"controls"`
}

type rawEnvelope struct {
	PluginName    string     `json:"plugin-name" yaml:"plugin-name"`
	PluginVersion string     `json:"plugin-version" yaml:"plugin-version"`
	Suites        []rawSuite `json:"evaluation-suites" yaml:"evaluation-suites"`
}

type rawSuite struct {
	CatalogID string `json:"catalog-id" yaml:"catalog-id"`
	Corrupted bool   `json:"corrupted-state" yaml:"corrupted-state"`
	Log       rawLog `json:"control-evaluations" yaml:"control-evaluations"`
}

type rawLog struct {
	Metadata struct {
		ID          string `json:"id" yaml:"id"`
		Description string `json:"description" yaml:"description"`
	} `json:"metadata" yaml:"metadata"`
	Evaluations []*rawEvaluation `json:"evaluations" yaml:"evaluations"`
}

type rawEvaluation struct {
	Name    string `json:"name" yaml:"name"`
	Result  string `json:"result" yaml:"result"`
	Message string `json:"message" yaml:"message"`
	Control struct {
		EntryID string `json:"entry-id" yaml:"entry-id"`
	} `json:"control" yaml:"control"`
	Logs []*rawAssessment `json:"assessment-logs" yaml:"assessment-logs"`
}

type rawAssessment struct {
	Requirement struct {
		EntryID string `json:"entry-id" yaml:"entry-id"`
	} `json:"requirement" yaml:"requirement"`
	Result         string `json:"result" yaml:"result"`
	Message        string `json:"message" yaml:"message"`
	Recommendation string `json:"recommendation" yaml:"recommendation"`
}

// resultsDirectory is the directory argument when given, else write-directory
// from the config, else run's default.
func resultsDirectory(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	if dir := viper.GetString("write-directory"); dir != "" {
		return dir
	}
	return defaultRunDir
}

// readRuns reads every target's result file under dir, or only target's when it
// is set. A directory with nothing to read is an error: a gate that found no
// results must not pass.
func readRuns(dir, target string) ([]targetRun, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no results directory %s: run pvtr run first, or pass the directory it wrote to", dir)
	}
	if err != nil {
		return nil, fmt.Errorf("reading results directory: %w", err)
	}
	var runs []targetRun
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || (target != "" && !strings.EqualFold(name, target)) {
			continue
		}
		path, written, err := newestResultFile(filepath.Join(dir, name), name)
		if err != nil {
			return nil, err
		}
		if path == "" {
			continue
		}
		run, err := readRun(name, path)
		if err != nil {
			return nil, err
		}
		run.Written = written
		runs = append(runs, run)
	}
	if len(runs) == 0 {
		if target != "" {
			return nil, fmt.Errorf("no results for target %q in %s", target, dir)
		}
		return nil, fmt.Errorf("no result files in %s: run pvtr run first, or pass the directory it wrote to", dir)
	}
	return runs, nil
}

// newestResultFile returns the most recently written result file for target,
// since the output format can change between runs. path is empty when there is
// none.
func newestResultFile(dir, target string) (path string, written time.Time, err error) {
	for _, ext := range []string{".yaml", ".yml", ".json", ".sarif"} {
		candidate := filepath.Join(dir, target+ext)
		info, err := os.Stat(candidate)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", time.Time{}, fmt.Errorf("reading results: %w", err)
		}
		if !info.IsDir() && (path == "" || info.ModTime().After(written)) {
			path, written = candidate, info.ModTime()
		}
	}
	return path, written, nil
}

// readRun parses one result file: the orchestrator envelope (output yaml or
// json) or the list of EvaluationLogs that output gemara writes. SARIF does not
// carry control results, so it is refused rather than read as empty.
func readRun(target, path string) (targetRun, error) {
	run := targetRun{Target: target, File: path}
	if strings.EqualFold(filepath.Ext(path), ".sarif") {
		return run, fmt.Errorf("%s is SARIF, which has no control results: run with --output yaml or json", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return run, fmt.Errorf("reading %s: %w", path, err)
	}
	envelope, err := decodeResults(path, data)
	if err != nil {
		return run, fmt.Errorf("parsing %s: %w", path, err)
	}
	run.Plugin, run.PluginVersion = envelope.PluginName, envelope.PluginVersion
	for _, suite := range envelope.Suites {
		// A bare EvaluationLog has no corrupted-state field, only this marker.
		if suite.Corrupted || strings.Contains(suite.Log.Metadata.Description, "corrupted-state: true") {
			run.Corrupted = true
		}
		catalog := suite.CatalogID
		if catalog == "" {
			catalog = strings.TrimPrefix(suite.Log.Metadata.ID, target+"_")
		}
		for _, e := range suite.Log.Evaluations {
			if e != nil {
				run.Controls = append(run.Controls, toOutcome(target, catalog, e))
			}
		}
	}
	return run, nil
}

func decodeResults(path string, data []byte) (rawEnvelope, error) {
	var envelope rawEnvelope
	if strings.EqualFold(filepath.Ext(path), ".json") {
		if strings.HasPrefix(strings.TrimSpace(string(data)), "[") {
			var logs []rawLog
			if err := json.Unmarshal(data, &logs); err != nil {
				return envelope, err
			}
			return envelopeOf(logs), nil
		}
		return envelope, json.Unmarshal(data, &envelope)
	}
	var logs []rawLog
	if err := yaml.Unmarshal(data, &logs); err == nil && len(logs) > 0 {
		return envelopeOf(logs), nil
	}
	return envelope, yaml.Unmarshal(data, &envelope)
}

func envelopeOf(logs []rawLog) rawEnvelope {
	var envelope rawEnvelope
	for _, log := range logs {
		envelope.Suites = append(envelope.Suites, rawSuite{Log: log})
	}
	return envelope
}

func toOutcome(target, catalog string, e *rawEvaluation) controlOutcome {
	outcome := controlOutcome{
		Target: target, Catalog: catalog, Control: e.Control.EntryID,
		Name: e.Name, Result: knownOutcome(e.Result), Message: e.Message,
	}
	if outcome.Control == "" {
		outcome.Control = e.Name
	}
	for _, a := range e.Logs {
		if a == nil {
			continue
		}
		outcome.Assessments = append(outcome.Assessments, requirementIn{
			Requirement: a.Requirement.EntryID, Result: knownOutcome(a.Result),
			Message: a.Message, Recommendation: a.Recommendation,
		})
	}
	return outcome
}

// knownOutcome treats an unrecognized or empty result as Unknown, never as a pass.
func knownOutcome(result string) string {
	if slices.Contains(outcomeOrder, result) {
		return result
	}
	return outcomeUnknown
}
