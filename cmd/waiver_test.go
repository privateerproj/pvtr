package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/viper"

	"github.com/privateerproj/privateer-sdk/command"
)

var testToday = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func fixToday(t *testing.T) {
	t.Helper()
	old := waiverNow
	waiverNow = func() time.Time { return testToday }
	t.Cleanup(func() { waiverNow = old })
}

// runFile is a results envelope with one suite. Each control is
// "ID:Result[:req=Result,...]".
func runFile(corrupted bool, controls ...string) string {
	var b strings.Builder
	b.WriteString("plugin-name: scanner\nplugin-version: 1.0.0\nevaluation-suites:\n- catalog-id: cat\n")
	if corrupted {
		b.WriteString("  corrupted-state: true\n")
	}
	b.WriteString("  control-evaluations:\n    evaluations:\n")
	for _, c := range controls {
		parts := strings.SplitN(c, ":", 3)
		b.WriteString("    - name: " + parts[0] + "\n      result: " + parts[1] + "\n      message: why " + parts[0] + "\n      control: {entry-id: " + parts[0] + "}\n")
		if len(parts) == 3 {
			b.WriteString("      assessment-logs:\n")
			for _, pair := range strings.Split(parts[2], ",") {
				id, result, _ := strings.Cut(pair, "=")
				b.WriteString("      - requirement: {entry-id: " + id + "}\n        result: " + result + "\n")
			}
		}
	}
	return b.String()
}

func writeRun(t *testing.T, dir, target, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, target), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, target, name), []byte(content), 0o600); err != nil {
		t.Fatalf("write run: %v", err)
	}
}

// runPvtr runs a command and returns its output.
func runPvtr(t *testing.T, args ...string) (string, error) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("HOME", t.TempDir())
	c := NewCLI("test", "test", "test")
	var out bytes.Buffer
	c.rootCmd.SetOut(&out)
	c.rootCmd.SetErr(&out)
	c.rootCmd.SetArgs(args)
	err := c.rootCmd.Execute()
	return out.String(), err
}

func TestWaiverExpiry(t *testing.T) {
	for expires, expired := range map[string]bool{
		"2026-12-09": true,
		"2026-12-10": false, // the whole last day counts
		"2027-01-01": false,
		"not-a-date": true,
	} {
		if got := (waiver{Expires: expires}).expired(testToday); got != expired {
			t.Errorf("expires %s: expired = %t, want %t", expires, got, expired)
		}
	}
}

func TestLoadWaivers(t *testing.T) {
	const good = "version: 1\nwaivers:\n- {id: W-1, target: a, control: C, reason: r, expires: 2027-01-01}\n"
	for name, tc := range map[string]struct{ content, want string }{
		"valid":          {content: good},
		"empty file":     {content: ""},
		"misspelled key": {content: strings.Replace(good, "expires", "expire", 1), want: "expire"},
		"no reason":      {content: strings.Replace(good, "reason: r, ", "", 1), want: "reason is required"},
		"bad date":       {content: strings.Replace(good, "2027-01-01", "soon", 1), want: "YYYY-MM-DD"},
		"new version":    {content: "version: 2\n", want: "version 2"},
		"duplicate id":   {content: good + "- {id: W-1, target: b, control: C, reason: r, expires: 2027-01-01}\n", want: "used twice"},
		"not yaml":       {content: "waivers: [\n", want: "parsing"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "w.yml")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := loadWaivers(path, false)
			if tc.want == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestApplyWaivers(t *testing.T) {
	failing := waiverFailOn["failed"]
	control := controlOutcome{Target: "repo", Control: "C1", Result: outcomeFailed, Assessments: []requirementIn{
		{Requirement: "C1.1", Result: outcomeFailed},
		{Requirement: "C1.2", Result: outcomeFailed},
		{Requirement: "C1.3", Result: outcomePassed},
	}}
	w := func(id, target, requirement, expires string) waiver {
		return waiver{ID: id, Target: target, Control: "C1", Requirement: requirement, Reason: "r", Expires: expires}
	}
	const live, dead = "2027-06-01", "2026-01-01"
	for name, tc := range map[string]struct {
		waivers   []waiver
		state     string
		uncovered []string
	}{
		"no waiver":                  {state: stateUnwaived, uncovered: []string{"C1.1", "C1.2"}},
		"whole control":              {waivers: []waiver{w("a", "repo", "", live)}, state: stateWaived},
		"any target":                 {waivers: []waiver{w("a", "*", "", live)}, state: stateWaived},
		"target ignores case":        {waivers: []waiver{w("a", "REPO", "", live)}, state: stateWaived},
		"other target":               {waivers: []waiver{w("a", "other", "", live)}, state: stateUnwaived, uncovered: []string{"C1.1", "C1.2"}},
		"one of two requirements":    {waivers: []waiver{w("a", "repo", "C1.1", live)}, state: stateUnwaived, uncovered: []string{"C1.2"}},
		"both requirements":          {waivers: []waiver{w("a", "repo", "C1.1", live), w("b", "repo", "C1.2", live)}, state: stateWaived},
		"expired":                    {waivers: []waiver{w("a", "repo", "", dead)}, state: stateExpired},
		"one requirement expired":    {waivers: []waiver{w("a", "repo", "C1.1", live), w("b", "repo", "C1.2", dead)}, state: stateExpired},
		"live beats expired":         {waivers: []waiver{w("a", "repo", "", dead), w("b", "repo", "", live)}, state: stateWaived},
		"expired covers only a part": {waivers: []waiver{w("a", "repo", "C1.1", dead)}, state: stateUnwaived, uncovered: []string{"C1.1", "C1.2"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := classify(control, tc.waivers, failing, testToday)
			if got.State != tc.state {
				t.Errorf("state = %s, want %s", got.State, tc.state)
			}
			if !slices.Equal(got.Uncovered, tc.uncovered) {
				t.Errorf("uncovered = %v, want %v", got.Uncovered, tc.uncovered)
			}
		})
	}
}

func TestApplyWaivers_UnusedExpiringAndCorrupted(t *testing.T) {
	runs := []targetRun{{Target: "repo", Corrupted: true, Controls: []controlOutcome{
		{Target: "repo", Control: "C1", Result: outcomeFailed},
		{Target: "repo", Control: "C2", Result: outcomePassed},
	}}}
	waivers := []waiver{
		{ID: "soon", Target: "repo", Control: "C1", Expires: "2026-12-15"},
		{ID: "unused", Target: "repo", Control: "C2", Expires: "2027-01-01"},
		{ID: "not-run", Target: "other", Control: "C1", Expires: "2027-01-01"},
	}
	check := applyWaivers(runs, waivers, waiverFailOn["failed"], testToday, 14*24*time.Hour)
	if len(check.Expiring) != 1 || check.Expiring[0].ID != "soon" {
		t.Errorf("expiring = %v", check.Expiring)
	}
	if len(check.Unused) != 1 || check.Unused[0].ID != "unused" {
		t.Errorf("unused = %v", check.Unused)
	}
	if check.passed() {
		t.Error("a corrupted target must not pass, even with every finding waived")
	}
}

func TestWaiverCommands(t *testing.T) {
	fixToday(t)
	file := filepath.Join(t.TempDir(), "waivers.yml")
	add := func(extra ...string) (string, error) {
		return runPvtr(t, append([]string{"waiver", "add", "-f", file, "--target", "repo", "--control", "C1", "--reason", "known"}, extra...)...)
	}
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no end":      {want: "exactly one of"},
		"both ends":   {args: []string{"--days", "1", "--expires", "2027-01-01"}, want: "exactly one of"},
		"zero days":   {args: []string{"--days", "0"}, want: "at least 1"},
		"in the past": {args: []string{"--expires", "2026-01-01"}, want: "in the past"},
		"not a date":  {args: []string{"--expires", "tomorrow"}, want: "YYYY-MM-DD"},
	} {
		if _, err := add(tc.args...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused add wrote the file: %v", err)
	}

	if out, err := add("--days", "30"); err != nil || !strings.Contains(out, "until 2027-01-09") {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if _, err := add("--days", "5"); err == nil || !strings.Contains(err.Error(), "already covers") {
		t.Errorf("duplicate add: %v", err)
	}
	if _, err := add("--requirement", "C1.1", "--days", "5", "--id", "W-1"); err == nil || !strings.Contains(err.Error(), "already used") {
		t.Errorf("duplicate id: %v", err)
	}
	out, err := runPvtr(t, "waiver", "list", "-f", file)
	if err != nil || !strings.Contains(out, "W-1") || !strings.Contains(out, "active") {
		t.Fatalf("list: %v\n%s", err, out)
	}
	if _, err := runPvtr(t, "waiver", "remove", "-f", file, "W-1", "nope"); err == nil {
		t.Error("remove with an unknown id must fail")
	}
	if out, _ := runPvtr(t, "waiver", "list", "-f", file); !strings.Contains(out, "W-1") {
		t.Error("a failed remove must remove nothing")
	}
	if _, err := runPvtr(t, "waiver", "remove", "-f", file, "W-1"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if out, _ := runPvtr(t, "waiver", "list", "-f", file); !strings.Contains(out, "No waivers") {
		t.Errorf("list after remove: %s", out)
	}
}

func TestWaiverPrune(t *testing.T) {
	fixToday(t)
	path := filepath.Join(t.TempDir(), "w.yml")
	err := saveWaivers(path, waiverFile{Version: 1, Waivers: []waiver{
		{ID: "old", Target: "a", Control: "C", Reason: "r", Expires: "2026-01-01"},
		{ID: "new", Target: "a", Control: "D", Reason: "r", Expires: "2027-01-01"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := runPvtr(t, "waiver", "prune", "-f", path, "--dry-run"); err != nil || !strings.Contains(out, "Would remove 1 expired waiver: old") {
		t.Fatalf("dry run: %v %s", err, out)
	}
	if file, _ := loadWaivers(path, false); len(file.Waivers) != 2 {
		t.Fatal("dry run changed the file")
	}
	if _, err := runPvtr(t, "waiver", "prune", "-f", path); err != nil {
		t.Fatal(err)
	}
	if file, _ := loadWaivers(path, false); len(file.Waivers) != 1 || file.Waivers[0].ID != "new" {
		t.Errorf("after prune: %v", file.Waivers)
	}
}

func TestWaiverCheckCommand(t *testing.T) {
	fixToday(t)
	dir := t.TempDir()
	writeRun(t, dir, "repo", "repo.yaml", runFile(false, "C1:Failed", "C2:Needs Review", "C3:Passed"))
	file := filepath.Join(t.TempDir(), "w.yml")

	out, err := runPvtr(t, "waiver", "check", dir)
	if err == nil || !strings.Contains(out, "UNWAIVED  repo  C1") || strings.Contains(out, "C2") {
		t.Fatalf("unwaived: %v\n%s", err, out)
	}
	if _, err := runPvtr(t, "waiver", "add", "-f", file, "--target", "repo", "--control", "C1", "--reason", "r", "--days", "30"); err != nil {
		t.Fatal(err)
	}
	if out, err := runPvtr(t, "waiver", "check", dir, "-f", file); err != nil || !strings.Contains(out, "0 unwaived, 0 expired, 1 waived") {
		t.Fatalf("waived: %v\n%s", err, out)
	}
	out, err = runPvtr(t, "waiver", "check", dir, "-f", file, "--fail-on", "needs-review", "--json")
	var check waiverCheck
	if decodeErr := json.NewDecoder(strings.NewReader(out)).Decode(&check); decodeErr != nil || err == nil {
		t.Fatalf("json: %v / %v\n%s", err, decodeErr, out)
	}
	if check.Unwaived != 1 || check.Waived != 1 {
		t.Errorf("check = %+v", check)
	}
}

// A gate must not pass when it could not look.
func TestWaiverCheck_UnreadableInputIsAnInternalError(t *testing.T) {
	fixToday(t)
	passing := t.TempDir()
	writeRun(t, passing, "repo", "repo.yaml", runFile(false, "C1:Passed"))
	sarif := t.TempDir()
	writeRun(t, sarif, "repo", "repo.sarif", "{}")
	broken := t.TempDir()
	writeRun(t, broken, "repo", "repo.json", "{")
	for name, args := range map[string][]string{
		"no results directory": {filepath.Join(t.TempDir(), "none")},
		"empty directory":      {t.TempDir()},
		"sarif only":           {sarif},
		"broken file":          {broken},
		"unknown target":       {passing, "--target", "nope"},
		"missing --file":       {passing, "-f", filepath.Join(t.TempDir(), "none.yml")},
	} {
		_, err := runPvtr(t, append([]string{"waiver", "check"}, args...)...)
		if exitCodeOf(err) != int(command.InternalError) {
			t.Errorf("%s: err = %v, want an internal error", name, err)
		}
	}
}

func TestReadRun_Formats(t *testing.T) {
	log := "- metadata: {id: repo_cat, description: 'x; corrupted-state: true'}\n  evaluations:\n  - {name: C1, result: Failed, control: {entry-id: C1}}\n"
	jsonLog := `[{"metadata":{"id":"repo_cat"},"evaluations":[{"name":"C1","result":"Bogus","control":{"entry-id":"C1"}}]}]`
	for name, tc := range map[string]struct {
		content, result string
		corrupted       bool
	}{
		"repo.yaml": {content: log, result: outcomeFailed, corrupted: true},
		"repo.json": {content: jsonLog, result: outcomeUnknown},
	} {
		dir := t.TempDir()
		writeRun(t, dir, "repo", name, tc.content)
		runs, err := readRuns(dir, "")
		if err != nil || len(runs) != 1 || len(runs[0].Controls) != 1 {
			t.Fatalf("%s: %v %+v", name, err, runs)
		}
		got := runs[0].Controls[0]
		if got.Result != tc.result || got.Catalog != "cat" || runs[0].Corrupted != tc.corrupted {
			t.Errorf("%s: got %+v corrupted=%t", name, got, runs[0].Corrupted)
		}
	}
}

// exitCodeOf is the exit code err carries, or 0.
func exitCodeOf(err error) int {
	var exit *exitCodeError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return 0
}

func TestWaiverExitCodes(t *testing.T) {
	fixToday(t)
	for name, args := range map[string][]string{
		"bad --fail-on":  {"waiver", "check", "--fail-on", "x"},
		"bad --days":     {"waiver", "baseline", "--reason", "r", "--days", "0"},
		"missing --days": {"waiver", "baseline", "--reason", "r"},
		"extra argument": {"waiver", "list", "extra"},
	} {
		_, err := runPvtr(t, args...)
		if got := exitCodeOf(err); got != int(command.BadUsage) {
			t.Errorf("%s: exit code %d, want %d (%v)", name, got, command.BadUsage, err)
		}
	}
}
