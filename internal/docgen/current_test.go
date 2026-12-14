package docgen

import (
	"bytes"
	"os"
	"path/filepath"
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
