package docgen

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// referenceDir is the committed reference, relative to this package.
var referenceDir = filepath.Join("..", "..", "docs", "cli")

// TestReferenceIsCurrent fails when a command, flag or help text changed and
// docs/cli was not regenerated.
func TestReferenceIsCurrent(t *testing.T) {
	want := map[string][]byte{}
	for _, p := range referencePages(t) {
		want[p.Name] = p.Content
	}

	committed, err := filepath.Glob(filepath.Join(referenceDir, "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	var problems []string
	have := map[string]bool{}
	for _, path := range committed {
		name := filepath.Base(path)
		// The rule WriteMarkdown uses: a note kept beside the pages is not one.
		if name != IndexFile && !isPageName(ReferenceRoot(), name) {
			continue
		}
		have[name] = true
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		// A Windows checkout may turn LF into CRLF; the content is the same.
		got = bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n"))
		wantContent, ok := want[name]
		switch {
		case !ok:
			problems = append(problems, name+" documents a command pvtr no longer has")
		case !bytes.Equal(got, wantContent):
			problems = append(problems, name+" is out of date")
		}
	}
	for name := range want {
		if !have[name] {
			problems = append(problems, name+" is missing")
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		t.Errorf("docs/cli does not match pvtr's commands; run `make docs` and commit the result:\n  %s",
			strings.Join(problems, "\n  "))
	}
}

// TestReleaseFilesAreCurrent fails when the committed man pages or completion
// scripts, which releases ship as they are, no longer match the commands.
func TestReleaseFilesAreCurrent(t *testing.T) {
	for dir, write := range map[string]func(string) error{
		"manpages":    func(out string) error { return WriteMan(releaseRoot(t), out) },
		"completions": func(out string) error { return WriteCompletions(releaseRoot(t), out) },
	} {
		want := t.TempDir()
		if err := write(want); err != nil {
			t.Fatal(err)
		}
		committed := filepath.Join("..", "..", dir)
		names := map[string]bool{}
		for _, side := range []string{want, committed} {
			entries, err := os.ReadDir(side)
			if err != nil {
				t.Fatalf("%s: %v; run `make docs` and commit the result", dir, err)
			}
			for _, entry := range entries {
				names[entry.Name()] = true
			}
		}
		for name := range names {
			wanted, wantErr := os.ReadFile(filepath.Join(want, name))
			got, gotErr := os.ReadFile(filepath.Join(committed, name))
			// A Windows checkout may turn LF into CRLF; the content is the same.
			got = bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n"))
			if wantErr != nil || gotErr != nil || !bytes.Equal(wanted, got) {
				t.Errorf("%s/%s does not match pvtr's commands; run `make docs` and commit the result", dir, name)
			}
		}
	}
}

// HOME is / for a user with no home directory, as in a container run with
// --user. make docs and these checks must still give the committed files.
func TestFilesAreCurrent_RootHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("HOME does not set the home directory on Windows")
	}
	t.Setenv("HOME", "/")
	t.Run("reference", TestReferenceIsCurrent)
	t.Run("release files", TestReleaseFilesAreCurrent)
}
