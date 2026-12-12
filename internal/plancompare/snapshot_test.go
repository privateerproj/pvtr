package plancompare

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func readSnapshot(t *testing.T, plans ...TargetPlan) Snapshot {
	t.Helper()
	if plans == nil {
		plans = []TargetPlan{}
	}
	data, err := json.Marshal(plans)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Read(strings.NewReader(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func plannedTarget(name string, catalogs ...CatalogPlan) TargetPlan {
	return TargetPlan{
		Target: name,
		Plugin: "local/plugin",
		Plan: &Plan{
			Target:        name,
			Plugin:        "plugin",
			PluginVersion: "1.0.0",
			Catalogs:      catalogs,
		},
	}
}

func plannedCatalog(id string, reqs ...RequirementPlan) CatalogPlan {
	return CatalogPlan{Catalog: id, Requested: id, Requirements: reqs}
}

func plannedRequirement(control, id, status string) RequirementPlan {
	return RequirementPlan{Control: control, Requirement: id, Status: status}
}

func TestReadRecognizesPlanShapes(t *testing.T) {
	for _, tt := range []struct {
		name    string
		input   string
		targets int
	}{
		{
			name:  "empty snapshots are comparable",
			input: " \n[]\t",
		},
		{
			name:    "additional target and plugin fields",
			input:   `[{"target":"repo","plugin":"local/p","extra":true,"plan":{"target":"repo","extra":1}}]`,
			targets: 1,
		},
		{
			name:    "plugin could not be started",
			input:   `[{"target":"repo","plugin":"local/p","error":"binary missing"}]`,
			targets: 1,
		},
		{
			name:    "plugin returned a partial plan with an error",
			input:   `[{"target":"repo","plugin":"local/p","plan":{"target":"repo","error":"bad applicability"}}]`,
			targets: 1,
		},
		{
			name:    "catalog could not be evaluated",
			input:   `[{"target":"repo","plugin":"local/p","plan":{"target":"repo","catalogs":[{"catalog":"shared","error":"no requirements"}]}}]`,
			targets: 1,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			snapshot, err := Read(strings.NewReader(tt.input))
			if err != nil || len(snapshot.targets) != tt.targets {
				t.Fatalf("snapshot has %d targets, err %v", len(snapshot.targets), err)
			}
		})
	}
}

func TestReadRejectsMalformedSnapshots(t *testing.T) {
	const prefix = `[{"target":"repo","plugin":"p","plan":{"target":"repo","catalogs":`
	const suffix = `}}]`
	for _, tt := range []struct {
		name  string
		input string
		want  string
	}{
		{"empty", "", "expected a JSON array"},
		{"null", "null", "expected a JSON array"},
		{"object", "{}", "expected a JSON array"},
		{"incomplete", "[", "decoding plan JSON"},
		{"multiple JSON values", "[] []", "decoding plan JSON"},
		{"array of scalars", "[1]", "decoding plan JSON"},
		{"null entry", "[null]", "missing its target or plugin"},
		{"missing plugin", `[{"target":"repo"}]`, "missing its target or plugin"},
		{"missing plan", `[{"target":"repo","plugin":"p"}]`, "missing plan and error"},
		{
			"plan and outer error",
			`[{"target":"repo","plugin":"p","error":"bad","plan":{"target":"repo"}}]`,
			"contains both a plan and an error",
		},
		{
			"nested target differs",
			`[{"target":"repo","plugin":"p","plan":{"target":"other"}}]`,
			`nested plan names target "other"`,
		},
		{
			"duplicate target",
			`[{"target":"repo","plugin":"p","error":"bad"},{"target":"repo","plugin":"q","error":"bad"}]`,
			`duplicate target "repo"`,
		},
		{
			"missing catalog ID",
			prefix + `[{}]` + suffix,
			"catalog has no ID",
		},
		{
			"duplicate catalog",
			prefix + `[{"catalog":"cat"},{"catalog":"cat"}]` + suffix,
			`duplicate catalog "cat"`,
		},
		{
			"missing control",
			prefix + `[{"catalog":"cat","requirements":[{"requirement":"r","status":"runs"}]}]` + suffix,
			"missing its control or requirement ID",
		},
		{
			"missing requirement",
			prefix + `[{"catalog":"cat","requirements":[{"control":"c","status":"runs"}]}]` + suffix,
			"missing its control or requirement ID",
		},
		{
			"missing status",
			prefix + `[{"catalog":"cat","requirements":[{"control":"c","requirement":"r"}]}]` + suffix,
			`has unknown status ""`,
		},
		{
			"unknown status",
			prefix + `[{"catalog":"cat","requirements":[{"control":"c","requirement":"r","status":"other"}]}]` + suffix,
			`has unknown status "other"`,
		},
		{
			"duplicate requirement within one control",
			prefix + `[{"catalog":"cat","requirements":[{"control":"c","requirement":"r","status":"runs"},` +
				`{"control":"c","requirement":"r","status":"no-steps"}]}]` + suffix,
			`duplicate requirement "r" in control "c"`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			snapshot, err := Read(strings.NewReader(tt.input))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
			if snapshot.targets != nil {
				t.Fatal("a rejected snapshot retained partially decoded input")
			}
		})
	}
}

func TestReadAllowsSameRequirementIDInDifferentControls(t *testing.T) {
	snapshot := readSnapshot(t, plannedTarget("repo", plannedCatalog("cat",
		plannedRequirement("core", "review", PlanRuns),
		plannedRequirement("optional", "review", PlanNoSteps),
	)))
	if n := len(snapshot.targets["repo"].catalogs["cat"].requirements); n != 2 {
		t.Fatalf("indexed %d requirements, want 2", n)
	}
}

type readFailure struct{ err error }

func (r readFailure) Read([]byte) (int, error) { return 0, r.err }

type whitespaceReader struct{}

func (whitespaceReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}

func TestReadLimitsInput(t *testing.T) {
	t.Run("at limit", func(t *testing.T) {
		input := io.MultiReader(strings.NewReader("[]"), io.LimitReader(whitespaceReader{}, MaxSnapshotBytes-2))
		if _, err := Read(input); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("over limit", func(t *testing.T) {
		input := io.MultiReader(strings.NewReader("[]"), io.LimitReader(whitespaceReader{}, MaxSnapshotBytes-1))
		if _, err := Read(input); err == nil || !strings.Contains(err.Error(), "exceeds 32 MiB") {
			t.Fatalf("got %v, want size error", err)
		}
	})
}

func TestReadPropagatesReadError(t *testing.T) {
	want := errors.New("connection closed")
	if _, err := Read(readFailure{want}); !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

func TestReadConfigurationSnapshots(t *testing.T) {
	const config = `[{"target":"repo","source":"configuration","plugin":"","plan":{"target":"repo","error":"missing plugin"}}]`
	configuration, err := Read(strings.NewReader(config))
	if err != nil {
		t.Fatal(err)
	}
	evaluation := readSnapshot(t, plannedTarget("repo"))
	if err := CheckSources(configuration, evaluation); err == nil || !strings.Contains(err.Error(), "plan sources") {
		t.Fatalf("expected incompatible source error, got %v", err)
	}
	if err := CheckSources(configuration, readSnapshot(t)); err != nil {
		t.Fatalf("empty snapshot should be comparable: %v", err)
	}
	if err := CheckSources(configuration, configuration); err != nil {
		t.Fatalf("same source should be comparable: %v", err)
	}
}

func TestReadRejectsUnexpectedSourcesAndConfigurationDetails(t *testing.T) {
	for _, tt := range []struct {
		input string
		want  string
	}{
		{
			`[{"target":"repo","plugin":"p","source":"unknown","plan":{"target":"repo"}}]`,
			"unknown plan source",
		},
		{
			`[{"target":"a","plugin":"p","source":"configuration","plan":{"target":"a"}},` +
				`{"target":"b","plugin":"p","plan":{"target":"b"}}]`,
			"must use one plan source",
		},
		{
			`[{"target":"repo","plugin":"p","source":"configuration","plan":{"target":"repo","catalogs":[{"catalog":"c"}]}}]`,
			"evaluation details in a configuration plan",
		},
	} {
		if _, err := Read(strings.NewReader(tt.input)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("Read(%s) = %v, want %q", tt.input, err, tt.want)
		}
	}
}
