package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gemaraproj/go-gemara"
	"github.com/goccy/go-yaml"

	"github.com/privateerproj/privateer-sdk/pluginkit"
)

// allResults is every gemara result.
var allResults = []gemara.Result{gemara.NotRun, gemara.Passed, gemara.Failed, gemara.NeedsReview, gemara.NotApplicable, gemara.Unknown}

// req is one requirement result in a fixture: control, requirement and
// result, with the catalog taken from the suite.
type req struct {
	control, requirement string
	result               gemara.Result
	message              string
}

// suiteOf builds an evaluation suite the way the SDK fills one in: each
// control and requirement mapping names the catalog.
func suiteOf(catalog string, reqs ...req) *pluginkit.EvaluationSuite {
	byControl := map[string]*gemara.ControlEvaluation{}
	var order []string
	for _, r := range reqs {
		eval, ok := byControl[r.control]
		if !ok {
			eval = &gemara.ControlEvaluation{
				Name:    r.control,
				Control: gemara.EntryMapping{ReferenceId: catalog, EntryId: r.control},
			}
			byControl[r.control] = eval
			order = append(order, r.control)
		}
		eval.AssessmentLogs = append(eval.AssessmentLogs, &gemara.AssessmentLog{
			Requirement: gemara.EntryMapping{ReferenceId: catalog, EntryId: r.requirement},
			Result:      r.result,
			Message:     r.message,
		})
		eval.Result = gemara.UpdateAggregateResult(eval.Result, r.result)
	}
	suite := &pluginkit.EvaluationSuite{Name: catalog + "-suite", CatalogId: catalog}
	for _, c := range order {
		suite.EvaluationLog.Evaluations = append(suite.EvaluationLog.Evaluations, byControl[c])
		suite.Result = gemara.UpdateAggregateResult(suite.Result, byControl[c].Result)
	}
	suite.EvaluationLog.Result = suite.Result
	suite.EvaluationLog.Metadata = gemara.Metadata{
		Id:            catalog,
		Type:          gemara.EvaluationLogArtifact,
		GemaraVersion: gemara.SchemaVersion,
		Author:        gemara.Actor{Id: "test-plugin", Name: "test-plugin", Type: gemara.Software},
	}
	return suite
}

// orchestratorOf builds the results of one target. Like the SDK, it names
// the target in each suite's log.
func orchestratorOf(target string, suites ...*pluginkit.EvaluationSuite) pluginkit.EvaluationOrchestrator {
	for _, s := range suites {
		s.EvaluationLog.Target = gemara.Resource{Id: target, Name: target, Type: gemara.Software}
	}
	return pluginkit.EvaluationOrchestrator{ServiceName: target, PluginName: "test-plugin", Evaluation_Suites: suites}
}

// marshalResults encodes results the way the SDK's WriteResults does for
// output, which is yaml, json or gemara.
func marshalResults(t *testing.T, o pluginkit.EvaluationOrchestrator, output string) []byte {
	t.Helper()
	var data []byte
	var err error
	switch output {
	case "yaml":
		data, err = yaml.Marshal(o)
	case "json":
		data, err = json.Marshal(o)
	case "gemara":
		logs := make([]gemara.EvaluationLog, 0, len(o.Evaluation_Suites))
		for _, s := range o.Evaluation_Suites {
			logs = append(logs, s.EvaluationLog)
		}
		data, err = yaml.Marshal(logs)
	default:
		t.Fatalf("unknown output %q", output)
	}
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// writeTargetResults writes a target's results into dir the way pvtr run
// lays them out, <dir>/<target>/<target>.<ext>, and returns the file's path.
func writeTargetResults(t *testing.T, dir string, o pluginkit.EvaluationOrchestrator, output string) string {
	t.Helper()
	ext := map[string]string{"yaml": ".yaml", "json": ".json", "gemara": ".yaml"}[output]
	folder := filepath.Join(dir, o.ServiceName)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, o.ServiceName+ext)
	if err := os.WriteFile(path, marshalResults(t, o, output), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadResultsFile_EachFormat(t *testing.T) {
	o := orchestratorOf("my-repo",
		suiteOf("cat-a",
			req{"C01", "C01.TR01", gemara.Passed, "ok"},
			req{"C01", "C01.TR02", gemara.Failed, "bad"},
			req{"C02", "C02.TR01", gemara.NeedsReview, "look"},
		),
		suiteOf("cat-b", req{"B01", "B01.TR01", gemara.NotApplicable, ""}),
	)
	want := []requirementResult{
		{"my-repo", "cat-a", "C01", "C01.TR01", gemara.Passed, "ok"},
		{"my-repo", "cat-a", "C01", "C01.TR02", gemara.Failed, "bad"},
		{"my-repo", "cat-a", "C02", "C02.TR01", gemara.NeedsReview, "look"},
		{"my-repo", "cat-b", "B01", "B01.TR01", gemara.NotApplicable, ""},
	}
	for _, output := range []string{"yaml", "json", "gemara"} {
		t.Run(output, func(t *testing.T) {
			path := writeTargetResults(t, t.TempDir(), o, output)
			got, notes, err := readResultsFile(targetFile{path: path, target: "my-repo"})
			if err != nil {
				t.Fatal(err)
			}
			if len(notes) != 0 {
				t.Errorf("unexpected notes: %v", notes)
			}
			if len(got) != len(want) {
				t.Fatalf("got %d results, want %d: %+v", len(got), len(want), got)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Errorf("result %d = %+v, want %+v", i, got[i], want[i])
				}
			}
		})
	}
}

func TestReadResultsFile_Errors(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, tc := range []struct {
		name, file, content, want string
	}{
		{"SARIF", "r.sarif", `{"version":"2.1.0"}`, "is SARIF, which cannot be compared"},
		{"empty", "empty.yaml", "  \n", "is empty"},
		{"not results", "other.yaml", "name: something\n", "has no evaluation-suites"},
		{"broken yaml", "broken.yaml", "evaluation-suites: [\n", "cannot parse"},
		{"broken gemara list", "broken-list.yaml", "- result: Nonsense\n", "cannot parse"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := readResultsFile(targetFile{path: write(tc.file, tc.content)})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
	t.Run("missing", func(t *testing.T) {
		_, _, err := readResultsFile(targetFile{path: filepath.Join(dir, "absent.yaml")})
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("err = %v, want not exist", err)
		}
	})
}

func TestReadResultsFile_TargetFallsBackToFolder(t *testing.T) {
	o := orchestratorOf("", suiteOf("cat-a", req{"C01", "C01.TR01", gemara.Passed, ""}))
	dir := t.TempDir()
	path := filepath.Join(dir, "r.yaml")
	if err := os.WriteFile(path, marshalResults(t, o, "yaml"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, _, err := readResultsFile(targetFile{path: path, target: "from-folder"})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Target != "from-folder" {
		t.Errorf("target = %q, want from-folder", got[0].Target)
	}
}

func TestReadResultsFile_CorruptedSuiteIsNoted(t *testing.T) {
	suite := suiteOf("cat-a", req{"C01", "C01.TR01", gemara.Failed, ""})
	suite.CorruptedState = true
	path := writeTargetResults(t, t.TempDir(), orchestratorOf("my-repo", suite), "json")
	_, notes, err := readResultsFile(targetFile{path: path})
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "my-repo: catalog cat-a left the target in a corrupted state") {
		t.Errorf("notes = %v", notes)
	}
}

func TestFromEvaluationLogs_Fallbacks(t *testing.T) {
	eval := func(ref, entry, name string) *gemara.ControlEvaluation {
		return &gemara.ControlEvaluation{
			Name:    name,
			Control: gemara.EntryMapping{ReferenceId: ref, EntryId: entry},
			AssessmentLogs: []*gemara.AssessmentLog{
				nil,
				{Requirement: gemara.EntryMapping{EntryId: "TR01"}, Result: gemara.Passed},
			},
		}
	}
	logs := []gemara.EvaluationLog{
		{Target: gemara.Resource{Id: "by-id", Name: "by-name"}, Evaluations: []*gemara.ControlEvaluation{eval("cat", "C01", "")}},
		{Target: gemara.Resource{Id: "by-id"}, Evaluations: []*gemara.ControlEvaluation{nil, eval("", "", "Named")}},
		{Evaluations: []*gemara.ControlEvaluation{eval("cat", "C03", "")}},
	}
	var got []string
	for _, r := range fromEvaluationLogs(logs, "folder") {
		got = append(got, r.Target+"/"+r.Catalog+"/"+r.Control+"/"+r.Requirement)
	}
	want := "by-name/cat/C01/TR01 by-id//Named/TR01 folder/cat/C03/TR01"
	if strings.Join(got, " ") != want {
		t.Errorf("results = %v, want %s", got, want)
	}
}

func TestFromOrchestrator_ControlWithoutCatalogUsesTheSuite(t *testing.T) {
	suite := suiteOf("cat-a", req{"C01", "C01.TR01", gemara.Passed, ""})
	suite.EvaluationLog.Evaluations[0].Control.ReferenceId = ""
	o := orchestratorOf("repo", suite)
	o.Evaluation_Suites = append([]*pluginkit.EvaluationSuite{nil}, o.Evaluation_Suites...)
	results, _, err := fromOrchestrator(o, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Catalog != "cat-a" {
		t.Errorf("results = %+v", results)
	}
}

func TestIsList(t *testing.T) {
	for doc, want := range map[string]bool{
		"[{}]":                      true,
		"- metadata: {}\n":          true,
		"# comment\n---\n- a\n":     true,
		"-\n  result: Passed\n":     true,
		"{\"a\": 1}":                false,
		"service-name: x\n":         false,
		"# comment\nkey: - value\n": false,
	} {
		if got := isList([]byte(doc)); got != want {
			t.Errorf("isList(%q) = %v, want %v", doc, got, want)
		}
	}
}

func TestFindResultFiles(t *testing.T) {
	dir := t.TempDir()
	o := func(target string) pluginkit.EvaluationOrchestrator {
		return orchestratorOf(target, suiteOf("cat-a", req{"C01", "C01.TR01", gemara.Passed, ""}))
	}
	writeTargetResults(t, dir, o("a"), "yaml")
	writeTargetResults(t, dir, o("b"), "json")
	// A target folder with only a log, a stray file at the top and a folder
	// whose file is not named after it are all skipped.
	for _, p := range []string{"c/c.log", "notes.yaml", "d/other.yaml"} {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	files, err := findResultFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		rel, _ := filepath.Rel(dir, f.path)
		got = append(got, f.target+"="+filepath.ToSlash(rel))
	}
	if strings.Join(got, " ") != "a=a/a.yaml b=b/b.json" {
		t.Errorf("files = %v", got)
	}

	t.Run("a target folder on its own", func(t *testing.T) {
		files, err := findResultFiles(filepath.Join(dir, "a"))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) != 1 || files[0].target != "a" {
			t.Errorf("files = %+v", files)
		}
	})
}

func TestFindResultFiles_NewestWins(t *testing.T) {
	dir := t.TempDir()
	old := writeTargetResults(t, dir, orchestratorOf("a", suiteOf("cat-a", req{"C01", "C01.TR01", gemara.Failed, ""})), "yaml")
	newer := writeTargetResults(t, dir, orchestratorOf("a", suiteOf("cat-a", req{"C01", "C01.TR01", gemara.Passed, ""})), "json")
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	files, err := findResultFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].path != newer {
		t.Errorf("files = %+v, want only %s", files, newer)
	}

	// Swap the ages: now the yaml file is read.
	if err := os.Chtimes(old, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(newer, past, past); err != nil {
		t.Fatal(err)
	}
	files, _ = findResultFiles(dir)
	if len(files) != 1 || files[0].path != old {
		t.Errorf("files = %+v, want only %s", files, old)
	}
}

func TestReadRunResults(t *testing.T) {
	dir := t.TempDir()
	writeTargetResults(t, dir, orchestratorOf("a", suiteOf("cat", req{"C01", "C01.TR01", gemara.Passed, ""})), "yaml")
	writeTargetResults(t, dir, orchestratorOf("b", suiteOf("cat", req{"C01", "C01.TR01", gemara.Failed, ""})), "json")

	t.Run("every target", func(t *testing.T) {
		run, err := readRunResults(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(run.Targets, ",") != "a,b" || len(run.Results) != 2 {
			t.Errorf("targets = %v, %d results", run.Targets, len(run.Results))
		}
	})
	t.Run("one target, any case", func(t *testing.T) {
		run, err := readRunResults(dir, "B")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(run.Targets, ",") != "b" || len(run.Results) != 1 {
			t.Errorf("targets = %v, %d results", run.Targets, len(run.Results))
		}
	})
	t.Run("an unknown target", func(t *testing.T) {
		if _, err := readRunResults(dir, "nope"); err == nil || !strings.Contains(err.Error(), `no results for target "nope"`) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("a single file", func(t *testing.T) {
		run, err := readRunResults(filepath.Join(dir, "a", "a.yaml"), "")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(run.Targets, ",") != "a" {
			t.Errorf("targets = %v", run.Targets)
		}
	})
	t.Run("a missing path", func(t *testing.T) {
		if _, err := readRunResults(filepath.Join(dir, "absent"), ""); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("a directory with no results", func(t *testing.T) {
		if _, err := readRunResults(t.TempDir(), ""); err == nil || !strings.Contains(err.Error(), "no results files") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("a broken file stops the read", func(t *testing.T) {
		bad := t.TempDir()
		if err := os.MkdirAll(filepath.Join(bad, "x"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bad, "x", "x.sarif"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readRunResults(bad, ""); err == nil || !strings.Contains(err.Error(), "SARIF") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("--target skips the files of other targets", func(t *testing.T) {
		mixed := t.TempDir()
		writeTargetResults(t, mixed, orchestratorOf("a", suiteOf("cat", req{"C01", "C01.TR01", gemara.Passed, ""})), "yaml")
		if err := os.MkdirAll(filepath.Join(mixed, "x"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mixed, "x", "x.yaml"), []byte("not: results\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		run, err := readRunResults(mixed, "a")
		if err != nil {
			t.Fatalf("a broken file of another target was read: %v", err)
		}
		if len(run.Results) != 1 {
			t.Errorf("got %d results, want 1", len(run.Results))
		}
	})
}

func TestReadRunResults_RepeatedRequirementKeepsTheWorse(t *testing.T) {
	path := writeTargetResults(t, t.TempDir(), orchestratorOf("a", suiteOf("cat",
		req{"C01", "C01.TR01", gemara.Failed, "first"},
		req{"C01", "C01.TR01", gemara.Passed, "second"},
	)), "yaml")
	run, err := readRunResults(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Results) != 1 {
		t.Fatalf("got %d results, want 1", len(run.Results))
	}
	for _, r := range run.Results {
		if r.Result != gemara.Failed || r.Message != "first" {
			t.Errorf("result = %v %q, want Failed with its own message", r.Result, r.Message)
		}
	}
}

// severity must order results the way gemara's own aggregation does: of two
// results with different severity, UpdateAggregateResult keeps the higher.
func TestSeverity_MatchesGemaraAggregation(t *testing.T) {
	for _, a := range allResults {
		for _, b := range allResults {
			if severity(a) == severity(b) {
				continue
			}
			want := a
			if severity(b) > severity(a) {
				want = b
			}
			if got := gemara.UpdateAggregateResult(a, b); got != want {
				t.Errorf("gemara keeps %v of (%v, %v), but severity ranks %v higher", got, a, b, want)
			}
		}
	}
}

func TestClassify(t *testing.T) {
	for _, tc := range []struct {
		before, after gemara.Result
		want          string
	}{
		{gemara.Passed, gemara.Passed, changeUnchanged},
		{gemara.Passed, gemara.Failed, changeRegressed},
		{gemara.Passed, gemara.NeedsReview, changeRegressed},
		{gemara.Passed, gemara.Unknown, changeRegressed},
		{gemara.NeedsReview, gemara.Failed, changeRegressed},
		{gemara.NotApplicable, gemara.Failed, changeRegressed},
		{gemara.NotRun, gemara.NeedsReview, changeRegressed},
		{gemara.Failed, gemara.Passed, changeImproved},
		{gemara.Failed, gemara.NeedsReview, changeImproved},
		{gemara.Unknown, gemara.NeedsReview, changeImproved},
		{gemara.Failed, gemara.NotApplicable, changeImproved},
		{gemara.Passed, gemara.NotApplicable, changeChanged},
		{gemara.NotApplicable, gemara.Passed, changeChanged},
		{gemara.NotRun, gemara.Passed, changeChanged},
		{gemara.NotApplicable, gemara.NotRun, changeChanged},
	} {
		if got := classify(tc.before, tc.after); got != tc.want {
			t.Errorf("classify(%v, %v) = %s, want %s", tc.before, tc.after, got, tc.want)
		}
	}
}

// Every pair of results lands in exactly the group its definition gives.
func TestClassify_EveryPair(t *testing.T) {
	for _, before := range allResults {
		for _, after := range allResults {
			got := classify(before, after)
			switch {
			case before == after:
				if got != changeUnchanged {
					t.Errorf("%v -> %v = %s, want unchanged", before, after, got)
				}
			case isProblem(after) && severity(after) > severity(before):
				if got != changeRegressed {
					t.Errorf("%v -> %v = %s, want regressed", before, after, got)
				}
			case isProblem(before) && severity(after) < severity(before):
				if got != changeImproved {
					t.Errorf("%v -> %v = %s, want improved", before, after, got)
				}
			default:
				if got != changeChanged {
					t.Errorf("%v -> %v = %s, want changed", before, after, got)
				}
			}
		}
	}
}

// runOf builds runResults for compareRuns from target/catalog/control/req
// tuples.
func runOf(path string, results ...requirementResult) runResults {
	run := runResults{Path: path, Results: map[string]requirementResult{}}
	for _, r := range results {
		run.Results[r.key()] = r
	}
	return run
}

func rr(target, requirement string, result gemara.Result) requirementResult {
	return requirementResult{Target: target, Catalog: "cat", Control: "C01", Requirement: requirement, Result: result, Message: requirement + " message"}
}

func TestCompareRuns(t *testing.T) {
	baseline := runOf("base",
		rr("a", "TR01", gemara.Passed),
		rr("a", "TR02", gemara.Failed),
		rr("a", "TR03", gemara.Passed),
		rr("a", "TR04", gemara.Passed),
		rr("a", "TR05", gemara.NeedsReview),
		rr("b", "TR01", gemara.Passed),
	)
	current := runOf("cur",
		rr("a", "TR01", gemara.Passed),
		rr("a", "TR02", gemara.Passed),
		rr("a", "TR03", gemara.Failed),
		rr("a", "TR04", gemara.NotApplicable),
		rr("a", "TR06", gemara.Passed),
		rr("a", "TR07", gemara.Unknown),
		rr("b", "TR01", gemara.Passed),
	)
	cmp := compareRuns(baseline, current)

	wantCounts := map[string]int{changeRegressed: 2, changeImproved: 1, changeChanged: 1, changeAdded: 1, changeRemoved: 1, changeUnchanged: 2}
	for k, v := range wantCounts {
		if cmp.Counts[k] != v {
			t.Errorf("%s = %d, want %d (counts %v)", k, cmp.Counts[k], v, cmp.Counts)
		}
	}
	var got []string
	for _, ch := range cmp.Changes {
		got = append(got, ch.Change+":"+ch.Target+"/"+ch.Requirement+":"+ch.Before+">"+ch.After)
	}
	want := []string{
		"regressed:a/TR03:Passed>Failed",
		"regressed:a/TR07:>Unknown",
		"improved:a/TR02:Failed>Passed",
		"changed:a/TR04:Passed>Not Applicable",
		"added:a/TR06:>Passed",
		"removed:a/TR05:Needs Review>",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("changes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, ch := range cmp.Changes {
		if ch.Requirement == "TR05" && ch.Message != "TR05 message" {
			t.Errorf("a removed requirement keeps its baseline message, got %q", ch.Message)
		}
		if ch.Requirement == "TR03" && ch.Message != "TR03 message" {
			t.Errorf("a changed requirement shows its current message, got %q", ch.Message)
		}
	}
}

func TestCompareRuns_MatchesOnEveryKeyPart(t *testing.T) {
	base := requirementResult{Target: "a", Catalog: "cat", Control: "C01", Requirement: "TR01", Result: gemara.Passed}
	for name, edit := range map[string]func(*requirementResult){
		"target":      func(r *requirementResult) { r.Target = "b" },
		"catalog":     func(r *requirementResult) { r.Catalog = "other" },
		"control":     func(r *requirementResult) { r.Control = "C02" },
		"requirement": func(r *requirementResult) { r.Requirement = "TR02" },
	} {
		t.Run(name, func(t *testing.T) {
			moved := base
			edit(&moved)
			cmp := compareRuns(runOf("x", base), runOf("y", moved))
			if cmp.Counts[changeAdded] != 1 || cmp.Counts[changeRemoved] != 1 {
				t.Errorf("a different %s must not match: counts %v", name, cmp.Counts)
			}
		})
	}
}

func TestCompareRuns_Notes(t *testing.T) {
	base := runOf("x")
	base.Notes = []string{"one"}
	cur := runOf("y")
	cur.Notes = []string{"two"}
	cmp := compareRuns(base, cur)
	if strings.Join(cmp.Notes, "|") != "baseline: one|current: two" {
		t.Errorf("notes = %v", cmp.Notes)
	}
}

func TestComparisonFailure(t *testing.T) {
	regressed := comparison{Counts: map[string]int{changeRegressed: 2, changeUnchanged: 3}}
	changed := comparison{Counts: map[string]int{changeRemoved: 1}}
	same := comparison{Counts: map[string]int{changeUnchanged: 3}}
	for _, tc := range []struct {
		name   string
		cmp    comparison
		failOn string
		want   string
	}{
		{"regression, default", regressed, failOnRegressed, "2 requirements regressed"},
		{"other change, default", changed, failOnRegressed, ""},
		{"other change, changed", changed, failOnChanged, "1 requirement changed"},
		{"regression, changed", regressed, failOnChanged, "2 requirements changed"},
		{"regression, none", regressed, failOnNone, ""},
		{"nothing changed, changed", same, failOnChanged, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cmp.failure(tc.failOn)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tc.want {
				t.Errorf("failure = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWriteComparisonText(t *testing.T) {
	cmp := compareRuns(
		runOf("base", rr("a", "TR01", gemara.Passed), rr("a", "TR02", gemara.Failed)),
		runOf("cur", rr("a", "TR01", gemara.Failed), rr("a", "TR02", gemara.Failed)),
	)
	cmp.Changes[0].Message = "line one\nline two"
	cmp.Notes = []string{"current: a: catalog cat left the target in a corrupted state"}
	var buf bytes.Buffer
	if err := writeComparisonText(&buf, cmp); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"Baseline: base\nCurrent:  cur\n",
		"\nRegressed (1)\n",
		"a  cat  C01  TR01  Passed -> Failed  line one line two\n",
		"\nNotes\n  current: a: catalog cat left the target in a corrupted state\n",
		"\n1 regressed, 0 improved, 0 changed, 0 added, 0 removed, 1 unchanged.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output is missing %q:\n%s", want, out)
		}
	}
	for _, absent := range []string{"Improved", "Changed (", "Added", "Removed ("} {
		if strings.Contains(out, absent) {
			t.Errorf("an empty section is printed (%q):\n%s", absent, out)
		}
	}
}

func TestWriteComparisonText_SectionsInOrder(t *testing.T) {
	cmp := compareRuns(
		runOf("b", rr("a", "TR01", gemara.Passed), rr("a", "TR02", gemara.Failed), rr("a", "TR03", gemara.Passed), rr("a", "TR05", gemara.Passed)),
		runOf("c", rr("a", "TR01", gemara.Failed), rr("a", "TR02", gemara.Passed), rr("a", "TR03", gemara.NotApplicable), rr("a", "TR04", gemara.Passed)),
	)
	var buf bytes.Buffer
	if err := writeComparisonText(&buf, cmp); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	last := -1
	for _, title := range []string{"Regressed (1)", "Improved (1)", "Changed (1)", "Added (1)", "Removed (1)"} {
		i := strings.Index(out, title)
		if i <= last {
			t.Errorf("%q is missing or out of order:\n%s", title, out)
		}
		last = i
	}
	if !strings.Contains(out, "(absent) -> Passed") || !strings.Contains(out, "Passed -> (absent)") {
		t.Errorf("added and removed rows should show (absent):\n%s", out)
	}
}

func TestWriteComparisonJSON(t *testing.T) {
	cmp := compareRuns(runOf("base", rr("a", "TR01", gemara.Passed)), runOf("cur", rr("a", "TR01", gemara.NeedsReview)))
	var buf bytes.Buffer
	if err := writeComparisonJSON(&buf, cmp); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Baseline string              `json:"baseline"`
		Current  string              `json:"current"`
		Counts   map[string]int      `json:"counts"`
		Changes  []requirementChange `json:"changes"`
		Notes    []string            `json:"notes"`
	}
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, buf.String())
	}
	if decoded.Baseline != "base" || decoded.Current != "cur" || decoded.Notes == nil {
		t.Errorf("decoded = %+v", decoded)
	}
	for _, k := range []string{changeRegressed, changeImproved, changeChanged, changeAdded, changeRemoved, changeUnchanged} {
		if _, ok := decoded.Counts[k]; !ok {
			t.Errorf("counts has no %q: %v", k, decoded.Counts)
		}
	}
	if len(decoded.Changes) != 1 || decoded.Changes[0].Before != "Passed" || decoded.Changes[0].After != "Needs Review" {
		t.Errorf("changes = %+v", decoded.Changes)
	}
}

// compareDirs writes a baseline and a current results directory for target
// "repo" and returns their paths.
func compareDirs(t *testing.T, before, after gemara.Result) (string, string) {
	t.Helper()
	base, cur := t.TempDir(), t.TempDir()
	writeTargetResults(t, base, orchestratorOf("repo", suiteOf("cat", req{"C01", "C01.TR01", before, ""})), "yaml")
	writeTargetResults(t, cur, orchestratorOf("repo", suiteOf("cat", req{"C01", "C01.TR01", after, "now " + after.String()})), "json")
	return base, cur
}

// runCompare runs `pvtr compare` and returns its output and exit code.
func runCompare(t *testing.T, args ...string) (string, int) {
	t.Helper()
	var buf bytes.Buffer
	c := newTestCLI(&buf, "1.0.0", "hash", "date")
	c.addCompareCmd()
	c.rootCmd.SetOut(&buf)
	c.rootCmd.SetErr(&buf)
	c.rootCmd.SetArgs(append([]string{"compare"}, args...))
	code := c.execute()
	return buf.String(), code
}

func TestCompareCmd_ExitCodes(t *testing.T) {
	for _, tc := range []struct {
		name          string
		before, after gemara.Result
		args          []string
		code          int
	}{
		{"regression fails", gemara.Passed, gemara.Failed, nil, 1},
		{"improvement passes", gemara.Failed, gemara.Passed, nil, 0},
		{"no change passes", gemara.Passed, gemara.Passed, nil, 0},
		{"other change passes by default", gemara.Passed, gemara.NotApplicable, nil, 0},
		{"other change fails with --fail-on changed", gemara.Passed, gemara.NotApplicable, []string{"--fail-on", "changed"}, 1},
		{"regression passes with --fail-on none", gemara.Passed, gemara.Failed, []string{"--fail-on", "none"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, cur := compareDirs(t, tc.before, tc.after)
			out, code := runCompare(t, append(tc.args, base, cur)...)
			if code != tc.code {
				t.Errorf("exit = %d, want %d:\n%s", code, tc.code, out)
			}
			if strings.Contains(out, "Usage:") {
				t.Errorf("usage text printed:\n%s", out)
			}
		})
	}
}

func TestCompareCmd_Output(t *testing.T) {
	base, cur := compareDirs(t, gemara.Passed, gemara.Failed)

	out, _ := runCompare(t, base, cur)
	if !strings.Contains(out, "repo  cat  C01  C01.TR01  Passed -> Failed  now Failed") {
		t.Errorf("text output:\n%s", out)
	}

	out, _ = runCompare(t, "--json", base, cur)
	jsonPart := out[:strings.LastIndex(out, "}")+1]
	var decoded comparison
	if err := json.Unmarshal([]byte(jsonPart), &decoded); err != nil {
		t.Fatalf("--json output is not JSON: %v\n%s", err, out)
	}
	if decoded.Counts[changeRegressed] != 1 {
		t.Errorf("counts = %v", decoded.Counts)
	}
}

func TestCompareCmd_CorruptedRunIsNoted(t *testing.T) {
	base, cur := t.TempDir(), t.TempDir()
	writeTargetResults(t, base, orchestratorOf("repo", suiteOf("cat", req{"C01", "C01.TR01", gemara.Passed, ""})), "yaml")
	suite := suiteOf("cat", req{"C01", "C01.TR01", gemara.Passed, ""})
	suite.CorruptedState = true
	writeTargetResults(t, cur, orchestratorOf("repo", suite), "yaml")
	out, code := runCompare(t, base, cur)
	if code != 0 || !strings.Contains(out, "Notes\n  current: repo: catalog cat left the target in a corrupted state\n") {
		t.Errorf("exit %d, output:\n%s", code, out)
	}
}

func TestCompareCmd_Target(t *testing.T) {
	base, cur := t.TempDir(), t.TempDir()
	for _, target := range []string{"good", "bad"} {
		after := gemara.Passed
		if target == "bad" {
			after = gemara.Failed
		}
		writeTargetResults(t, base, orchestratorOf(target, suiteOf("cat", req{"C01", "C01.TR01", gemara.Passed, ""})), "yaml")
		writeTargetResults(t, cur, orchestratorOf(target, suiteOf("cat", req{"C01", "C01.TR01", after, ""})), "yaml")
	}
	if out, code := runCompare(t, "--target", "good", base, cur); code != 0 {
		t.Errorf("--target good: exit %d:\n%s", code, out)
	}
	if out, code := runCompare(t, "--target", "bad", base, cur); code != 1 {
		t.Errorf("--target bad: exit %d:\n%s", code, out)
	}
}

func TestCompareCmd_Errors(t *testing.T) {
	base, cur := compareDirs(t, gemara.Passed, gemara.Passed)
	for _, tc := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"one argument", []string{base}, 1, "accepts 2 arg(s)"},
		{"unknown --fail-on", []string{"--fail-on", "sometimes", base, cur}, 1, `unknown --fail-on "sometimes"`},
		{"unreadable baseline", []string{filepath.Join(base, "absent"), cur}, 3, "baseline:"},
		{"unreadable current", []string{base, filepath.Join(cur, "absent")}, 3, "current:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, code := runCompare(t, tc.args...)
			if code != tc.code || !strings.Contains(out, tc.want) {
				t.Errorf("exit %d (want %d), output:\n%s", code, tc.code, out)
			}
		})
	}
}
