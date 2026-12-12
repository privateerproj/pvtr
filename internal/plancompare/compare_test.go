package plancompare

import (
	"reflect"
	"slices"
	"testing"
)

func TestCompareRequirementTransitions(t *testing.T) {
	for _, tt := range []struct {
		name       string
		before     string
		after      string
		kind       string
		regression bool
	}{
		{"unchanged", PlanRuns, PlanRuns, "", false},
		{"applicable became out of scope", PlanRuns, PlanNotApplicable, changed, true},
		{"steps disappeared", PlanRuns, PlanNoSteps, changed, true},
		{"catalog became invalid", PlanRuns, PlanInvalid, changed, true},
		{"out of scope became runnable", PlanNotApplicable, PlanRuns, changed, false},
		{"steps restored", PlanNoSteps, PlanRuns, changed, false},
		{"invalid became out of scope", PlanInvalid, PlanNotApplicable, changed, false},
		{"out of scope became blocked", PlanNotApplicable, PlanNoSteps, changed, true},
		{"added runnable", "", PlanRuns, added, false},
		{"added out of scope", "", PlanNotApplicable, added, false},
		{"added without steps", "", PlanNoSteps, added, true},
		{"added invalid", "", PlanInvalid, added, true},
		{"removed runnable", PlanRuns, "", removed, true},
		{"removed out of scope", PlanNotApplicable, "", removed, false},
		{"removed invalid", PlanInvalid, "", removed, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			makeTarget := func(status string) TargetPlan {
				cat := plannedCatalog("baseline")
				if status != "" {
					cat.Requirements = []RequirementPlan{plannedRequirement("control", "review", status)}
				}
				return plannedTarget("repo", cat)
			}
			report := Compare(readSnapshot(t, makeTarget(tt.before)), readSnapshot(t, makeTarget(tt.after)))
			if tt.kind == "" {
				if len(report.Changes) != 0 || report.Regressions != 0 {
					t.Fatalf("unexpected changes: %+v", report)
				}
				return
			}
			want := Change{
				Kind: tt.kind, Target: "repo", Catalog: "baseline", Control: "control", Requirement: "review",
				Regression: tt.regression,
				Fields: []FieldChange{
					{Name: "status", Before: tt.before, After: tt.after},
				},
			}
			if len(report.Changes) != 1 || !reflect.DeepEqual(report.Changes[0], want) {
				t.Fatalf("changes = %+v, want %+v", report.Changes, want)
			}
			if (report.Regressions == 1) != tt.regression {
				t.Fatalf("regressions = %d, want regression %v", report.Regressions, tt.regression)
			}
		})
	}
}

func TestCompareRequirementDetails(t *testing.T) {
	old := RequirementPlan{
		Control: "ctrl", Requirement: "req", Status: PlanRuns,
		Text: "old policy", ControlTitle: "old title", Steps: []string{"collect", "verify"},
		Applicability: []string{"b", "a"},
	}
	next := old
	next.Text = "new policy"
	next.ControlTitle = "new title"
	next.Steps = []string{"verify", "collect"}
	next.Applicability = []string{"c", "b"}
	before := readSnapshot(t, plannedTarget("repo", plannedCatalog("cat", old)))
	after := readSnapshot(t, plannedTarget("repo", plannedCatalog("cat", next)))
	report := Compare(before, after)
	want := []FieldChange{
		{Name: "control-title", Before: "old title", After: "new title"},
		{Name: "text", Before: "old policy", After: "new policy"},
		{Name: "steps", Before: []string{"collect", "verify"}, After: []string{"verify", "collect"}},
		{Name: "applicability", Before: []string{"a", "b"}, After: []string{"b", "c"}},
	}
	if len(report.Changes) != 1 || !reflect.DeepEqual(report.Changes[0].Fields, want) || report.Regressions != 0 {
		t.Fatalf("got %+v, want changes %v", report, want)
	}
}

func TestCompareTargetMetadata(t *testing.T) {
	before := plannedTarget("repo")
	before.Plan.Applicability = []string{"pilot"}
	before.Plan.UnusedApplicability = []string{"pilot"}
	before.Plan.Requested = []string{"first", "second"}
	before.Plan.Available = []string{"second", "first"}
	before.Plan.Skipped = []SkippedCatalog{{Requested: "first", Reason: "not found"}}

	after := plannedTarget("repo")
	after.Plugin = "new/plugin"
	after.Plan.PluginVersion = "2.0.0"
	after.Plan.Applicability = []string{"production"}
	after.Plan.Requested = []string{"second", "first"}
	after.Plan.Available = []string{"second", "first", "third"}
	after.Plan.Skipped = []SkippedCatalog{{Requested: "first", Reason: "ambiguous", Matches: []string{"third", "first"}}}

	report := Compare(readSnapshot(t, before), readSnapshot(t, after))
	if len(report.Changes) != 1 || report.Regressions != 0 {
		t.Fatalf("report = %+v", report)
	}
	want := []string{"plugin", "plugin-version", "applicability", "unused-applicability", "requested-catalogs", "available-catalogs", "skipped-catalogs"}
	var got []string
	for _, field := range report.Changes[0].Fields {
		got = append(got, field.Name)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("changed fields = %v, want %v", got, want)
	}
	skipped := report.Changes[0].Fields[len(want)-1].After
	wantSkipped := []SkippedCatalog{{Requested: "first", Reason: "ambiguous", Matches: []string{"first", "third"}}}
	if !reflect.DeepEqual(skipped, wantSkipped) {
		t.Fatalf("skipped catalogs = %#v, want %#v", skipped, wantSkipped)
	}
}

func TestCompareIgnoresReorderingOfSetsAndIdentityCollections(t *testing.T) {
	r1 := plannedRequirement("first", "review", PlanRuns)
	r1.Applicability = []string{"prod", "dev", "dev"}
	r2 := plannedRequirement("second", "review", PlanNotApplicable)
	before := plannedTarget("repo", plannedCatalog("cat", r1, r2), plannedCatalog("other"))
	before.Plan.Applicability = []string{"prod", "dev"}
	before.Plan.Available = []string{"cat", "other"}
	before.Plan.UnusedApplicability = []string{"a", "z"}
	before.Plan.Skipped = []SkippedCatalog{
		{Requested: "cat", Reason: "ambiguous", Matches: []string{"other", "cat"}},
		{Requested: "miss", Reason: "not found"},
	}
	afterR1 := r1
	afterR1.Applicability = []string{"dev", "prod"}
	after := plannedTarget("repo", plannedCatalog("other"), plannedCatalog("cat", r2, afterR1))
	after.Plan.Applicability = []string{"dev", "prod"}
	after.Plan.Available = []string{"other", "cat"}
	after.Plan.UnusedApplicability = []string{"z", "a"}
	after.Plan.Skipped = []SkippedCatalog{
		{Requested: "miss", Reason: "not found"},
		{Requested: "cat", Reason: "ambiguous", Matches: []string{"cat", "other"}},
	}
	other := plannedTarget("other")
	result := Compare(readSnapshot(t, before, other), readSnapshot(t, other, after))
	if len(result.Changes) != 0 {
		t.Fatalf("order-only edits changed plan: %+v", result)
	}
}

func TestCompareRemovedAndAddedTrees(t *testing.T) {
	runnable := plannedRequirement("control", "r", PlanRuns)
	errorCatalog := plannedCatalog("bad-cat", runnable)
	errorCatalog.Error = "catalog has no requirements"
	old := readSnapshot(t,
		plannedTarget("z-old", plannedCatalog("cat", runnable)),
		plannedTarget("a-shared", plannedCatalog("remove", runnable), plannedCatalog("empty")),
		plannedTarget("m-old-empty"),
	)
	next := readSnapshot(t,
		plannedTarget("a-shared", plannedCatalog("add", runnable), errorCatalog),
		plannedTarget("b-new", plannedCatalog("cat", runnable)),
		plannedTarget("c-new-broken", errorCatalog),
		TargetPlan{Target: "x-new-unavailable", Plugin: "local/p", Error: "no plan subcommand"},
	)
	report := Compare(old, next)
	want := []struct {
		kind       string
		target     string
		catalog    string
		regression bool
	}{
		{added, "a-shared", "add", false},
		{added, "a-shared", "bad-cat", true},
		{removed, "a-shared", "empty", false},
		{removed, "a-shared", "remove", true},
		{added, "b-new", "", false},
		{added, "c-new-broken", "", true},
		{removed, "m-old-empty", "", false},
		{added, "x-new-unavailable", "", true},
		{removed, "z-old", "", true},
	}
	if len(report.Changes) != len(want) || report.Regressions != 5 {
		t.Fatalf("got %+v, want %d changes and 5 regressions", report, len(want))
	}
	for i, tt := range want {
		change := report.Changes[i]
		if change.Kind != tt.kind || change.Target != tt.target || change.Catalog != tt.catalog ||
			change.Regression != tt.regression || change.Requirement != "" {
			t.Errorf("change %d = %+v, want %+v", i, change, tt)
		}
	}
}

func TestCompareFailedPlanAndRecovery(t *testing.T) {
	valid := plannedTarget("repo", plannedCatalog("cat", plannedRequirement("c", "r", PlanRuns)))
	noPlan := TargetPlan{Target: "repo", Plugin: valid.Plugin, Error: "plugin too old"}
	badPolicy := plannedTarget("repo")
	badPolicy.Plan.Error = "no applicable requirements"
	for _, tt := range []struct {
		name       string
		before     TargetPlan
		after      TargetPlan
		fields     int
		regression bool
	}{
		{"failed subprocess", valid, noPlan, 1, true},
		{"reinstalled plugin", noPlan, valid, 1, false},
		{"same failed subprocess", noPlan, noPlan, 0, false},
		{"same planning error", badPolicy, badPolicy, 0, false},
		{"different error", noPlan, badPolicy, 1, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			report := Compare(readSnapshot(t, tt.before), readSnapshot(t, tt.after))
			if len(report.Changes) != tt.fields || (report.Regressions != 0) != tt.regression {
				t.Fatalf("unexpected report: %+v", report)
			}
			if tt.fields == 1 {
				change := report.Changes[0]
				if change.Catalog != "" || len(change.Fields) != 1 || change.Fields[0].Name != "error" {
					t.Fatalf("unexpected change: %+v", change)
				}
			}
		})
	}
}

func TestCompareCatalogErrorAndRecovery(t *testing.T) {
	before := plannedCatalog("selected", plannedRequirement("c", "r", PlanRuns))
	before.Requested = "old-alias"
	after := plannedCatalog("selected")
	after.Requested = "new-alias"
	after.Error = "no requirements"
	old := readSnapshot(t, plannedTarget("repo", before))
	next := readSnapshot(t, plannedTarget("repo", after))
	report := Compare(old, next)
	wantFields := []FieldChange{
		{Name: "requested", Before: "old-alias", After: "new-alias"},
		{Name: "error", Before: "", After: "no requirements"},
	}
	if len(report.Changes) != 1 || report.Regressions != 1 ||
		!reflect.DeepEqual(report.Changes[0].Fields, wantFields) {
		t.Fatalf("unexpected report: %+v", report)
	}
	if recovered := Compare(next, old); len(recovered.Changes) != 1 || recovered.Regressions != 0 {
		t.Fatalf("unexpected recovery report: %+v", recovered)
	}
}

func TestCompareDeterministicRequirementOrderAndDistinctControls(t *testing.T) {
	runnable := func(control, id string) RequirementPlan {
		return plannedRequirement(control, id, PlanRuns)
	}
	before := readSnapshot(t, plannedTarget("repo", plannedCatalog("cat",
		runnable("b", "shared"), runnable("a", "z"), runnable("a", "shared"))))
	after := readSnapshot(t, plannedTarget("repo", plannedCatalog("cat",
		plannedRequirement("b", "shared", PlanInvalid),
		plannedRequirement("a", "z", PlanNoSteps),
	)))
	want := []requirementID{{"a", "shared"}, {"a", "z"}, {"b", "shared"}}
	for i := 0; i < 20; i++ {
		result := Compare(before, after)
		var got []requirementID
		for _, change := range result.Changes {
			got = append(got, requirementID{change.Control, change.Requirement})
		}
		if !slices.Equal(got, want) || result.Regressions != 3 {
			t.Fatalf("change IDs = %v, want %v, regressions %d", got, want, result.Regressions)
		}
	}
}

func TestCompareAddedTreesReportBlockedRequirements(t *testing.T) {
	blocked := plannedCatalog("requirements",
		plannedRequirement("z", "r2", PlanNoSteps),
		plannedRequirement("a", "r1", PlanInvalid),
		plannedRequirement("a", "r2", PlanNotApplicable),
	)
	before := readSnapshot(t, plannedTarget("existing"))
	after := readSnapshot(t, plannedTarget("existing", blocked), plannedTarget("new", blocked))
	report := Compare(before, after)
	if len(report.Changes) != 2 || report.Regressions != 2 {
		t.Fatalf("report = %+v, want two regressions", report)
	}
	want := [][]string{
		{"a/r1 (invalid)", "z/r2 (no-steps)"},
		{"requirements: a/r1 (invalid)", "requirements: z/r2 (no-steps)"},
	}
	for i, change := range report.Changes {
		field := change.Fields[len(change.Fields)-1]
		if field.Name != "blocked-requirements" || !reflect.DeepEqual(field.After, want[i]) {
			t.Errorf("change %d has field %+v, want blocked-requirements %v", i, field, want[i])
		}
	}
}

func TestCompareChangedReasonAndResultWithoutAnotherRegression(t *testing.T) {
	requirement := plannedRequirement("c", "r", PlanInvalid)
	requirement.Result = "Failed"
	requirement.Reason = "no objective"
	next := requirement
	next.Result = "Unknown"
	next.Reason = "invalid applicability"
	old := readSnapshot(t, plannedTarget("repo", plannedCatalog("cat", requirement)))
	current := readSnapshot(t, plannedTarget("repo", plannedCatalog("cat", next)))
	report := Compare(old, current)
	want := []FieldChange{
		{Name: "result", Before: "Failed", After: "Unknown"},
		{Name: "reason", Before: "no objective", After: "invalid applicability"},
	}
	if len(report.Changes) != 1 || report.Regressions != 0 || !reflect.DeepEqual(report.Changes[0].Fields, want) {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestCompareConfigurationRegressions(t *testing.T) {
	makeTarget := func(name string, catalogs, applicability []string) TargetPlan {
		p := plannedTarget(name)
		p.Source = ConfigurationSource
		p.Plan.Requested = catalogs
		p.Plan.Applicability = applicability
		return p
	}
	healthy := makeTarget("repo", []string{"base", "audit"}, []string{"default"})
	before := readSnapshot(t, healthy)
	for _, tt := range []struct {
		name       string
		after      Snapshot
		regression bool
	}{
		{
			name:       "target removed",
			after:      readSnapshot(t),
			regression: true,
		},
		{
			name:       "catalog removed",
			after:      readSnapshot(t, makeTarget("repo", []string{"base"}, []string{"default"})),
			regression: true,
		},
		{
			name:       "applicability replaced",
			after:      readSnapshot(t, makeTarget("repo", []string{"base", "audit"}, []string{"production"})),
			regression: true,
		},
		{
			name:  "catalog added",
			after: readSnapshot(t, makeTarget("repo", []string{"base", "audit", "extra"}, []string{"default"})),
		},
		{
			name:  "catalog precedence changed",
			after: readSnapshot(t, makeTarget("repo", []string{"audit", "base"}, []string{"default"})),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			report := Compare(before, tt.after)
			if len(report.Changes) != 1 || report.Changes[0].Regression != tt.regression {
				t.Fatalf("got %+v, want one change, regression %v", report, tt.regression)
			}
		})
	}
}
