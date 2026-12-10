package cmd

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWaiverBaseline(t *testing.T) {
	fixToday(t)
	for name, tc := range map[string]struct {
		flags        []string
		requirements []string
	}{
		"per control":     {requirements: []string{"", ""}},
		"per requirement": {flags: []string{"--per-requirement"}, requirements: []string{"C1.1", "C1.2", ""}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeRun(t, dir, "repo", "repo.yaml", runFile(false, "C1:Failed:C1.1=Failed,C1.2=Failed", "C2:Failed", "C3:Passed"))
			file := filepath.Join(t.TempDir(), "w.yml")
			args := append([]string{"waiver", "baseline", dir, "-f", file, "--reason", "old", "--days", "30"}, tc.flags...)

			if out, err := runPvtr(t, append(slices.Clone(args), "--dry-run")...); err != nil || !strings.Contains(out, "Would add") {
				t.Fatalf("dry run: %v\n%s", err, out)
			}
			if got, _ := loadWaivers(file, true); len(got.Waivers) != 0 {
				t.Fatal("dry run wrote waivers")
			}
			if out, err := runPvtr(t, args...); err != nil {
				t.Fatalf("baseline: %v\n%s", err, out)
			}
			got, err := loadWaivers(file, false)
			if err != nil {
				t.Fatal(err)
			}
			var requirements []string
			for _, w := range got.Waivers {
				requirements = append(requirements, w.Requirement)
			}
			if !slices.Equal(requirements, tc.requirements) {
				t.Errorf("requirements = %q, want %q", requirements, tc.requirements)
			}
			// The point of a baseline: the gate now passes, and a second run adds nothing.
			if out, err := runPvtr(t, "waiver", "check", dir, "-f", file); err != nil {
				t.Errorf("check after baseline: %v\n%s", err, out)
			}
			if out, err := runPvtr(t, args...); err != nil || !strings.Contains(out, "Nothing to add") {
				t.Errorf("second baseline: %v\n%s", err, out)
			}
		})
	}
}

func TestWaiverBaseline_Refusals(t *testing.T) {
	fixToday(t)
	corrupted := t.TempDir()
	writeRun(t, corrupted, "repo", "repo.yaml", runFile(true, "C1:Failed"))
	file := filepath.Join(t.TempDir(), "w.yml")
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"corrupted target": {args: []string{corrupted, "--reason", "r", "--days", "1"}, want: "corrupted"},
		"zero days":        {args: []string{corrupted, "--reason", "r", "--days", "0"}, want: "at least 1"},
		"blank reason":     {args: []string{corrupted, "--reason", " ", "--days", "1"}, want: "must not be empty"},
		"bad fail-on":      {args: []string{corrupted, "--reason", "r", "--days", "1", "--fail-on", "x"}, want: "invalid --fail-on"},
	} {
		_, err := runPvtr(t, append([]string{"waiver", "baseline", "-f", file}, tc.args...)...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

func TestWaiverCheck_MaxDays(t *testing.T) {
	fixToday(t)
	dir := t.TempDir()
	writeRun(t, dir, "repo", "repo.yaml", runFile(false, "C1:Failed"))
	file := filepath.Join(t.TempDir(), "w.yml")
	if _, err := runPvtr(t, "waiver", "add", "-f", file, "--target", "repo", "--control", "C1", "--reason", "r", "--days", "100"); err != nil {
		t.Fatal(err)
	}
	if out, err := runPvtr(t, "waiver", "check", dir, "-f", file, "--max-days", "100"); err != nil {
		t.Errorf("at the limit: %v\n%s", err, out)
	}
	_, err := runPvtr(t, "waiver", "check", dir, "-f", file, "--max-days", "90")
	if err == nil || !strings.Contains(err.Error(), "W-1") {
		t.Errorf("over the limit: %v", err)
	}
}
