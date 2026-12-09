package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestRun_RefusesNothingToDo(t *testing.T) {
	if err := run("", "", "", ""); err == nil || !strings.Contains(err.Error(), "nothing to write") {
		t.Errorf("expected nothing-to-write, got %v", err)
	}
}

func TestRun_RefusesBadDate(t *testing.T) {
	if err := run("", t.TempDir(), "", "yesterday"); err == nil {
		t.Error("expected an unreadable date refused")
	}
}

// The release runs gendocs with -out= to write only the man pages and
// completions.
func TestRun_ReleaseOutputs(t *testing.T) {
	t.Cleanup(viper.Reset)
	base := t.TempDir()
	man, comp := filepath.Join(base, "manpages"), filepath.Join(base, "completions")
	if err := run("", man, comp, "2026-12-01"); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{filepath.Join(man, "pvtr.1"), filepath.Join(comp, "pvtr.bash"), filepath.Join(comp, "_pvtr")} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("expected %s: %v", f, err)
		}
	}
	if matches, _ := filepath.Glob(filepath.Join(base, "*.md")); len(matches) > 0 {
		t.Errorf("-out= should skip the Markdown reference, found %v", matches)
	}
}

func TestRun_AllOutputs(t *testing.T) {
	t.Cleanup(viper.Reset)
	base := t.TempDir()
	if err := run(filepath.Join(base, "cli"), filepath.Join(base, "man"), filepath.Join(base, "comp"), "2026-12-01"); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"cli/README.md", "man/pvtr-run.1", "comp/pvtr.fish"} {
		if _, err := os.Stat(filepath.Join(base, f)); err != nil {
			t.Errorf("expected %s: %v", f, err)
		}
	}
}
