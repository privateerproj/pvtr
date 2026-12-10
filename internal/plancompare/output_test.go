package plancompare

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestWriteText(t *testing.T) {
	report := Report{
		Regressions: 1,
		Changes: []Change{
			{
				Kind: changed, Target: "demo", Catalog: "audit", Control: "logs", Requirement: "retention",
				Regression: true,
				Fields: []FieldChange{
					{Name: "status", Before: "runs", After: "no-steps"},
					{Name: "steps", Before: []string{"check"}, After: []string{}},
					{Name: "reason", Before: "", After: "No registered steps\nCheck the catalog mapping."},
				},
			},
			{Kind: added, Target: "new"},
		},
	}
	var output bytes.Buffer
	if err := WriteText(&output, report); err != nil {
		t.Fatal(err)
	}
	want := `Plan changes: 2 (regressions: 1)
changed target "demo", catalog "audit", control "logs", requirement "retention" [regression]
  status: "runs" -> "no-steps"
  steps: ["check"] -> []
  reason: "" -> "No registered steps\nCheck the catalog mapping."
added target "new"
`
	if output.String() != want {
		t.Fatalf("text =\n%s\nwant\n%s", &output, want)
	}
}

func TestWriteJSONEmptyReport(t *testing.T) {
	var output bytes.Buffer
	report := Compare(readSnapshot(t), readSnapshot(t))
	if err := WriteJSON(&output, report); err != nil {
		t.Fatal(err)
	}
	const want = "{\n  \"changes\": [],\n  \"regressions\": 0\n}\n"
	if output.String() != want {
		t.Fatalf("JSON = %q, want %q", &output, want)
	}
}

func TestWriteJSONPreservesFieldValues(t *testing.T) {
	report := Report{
		Changes: []Change{{
			Kind: changed, Target: "repo", Catalog: "audit", Control: "c", Requirement: "r",
			Fields: []FieldChange{{Name: "steps", Before: []any{"old"}, After: []any{"new", "check"}}},
		}},
	}
	var output bytes.Buffer
	if err := WriteJSON(&output, report); err != nil {
		t.Fatal(err)
	}
	var decoded Report
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded, report) {
		t.Fatalf("decoded = %#v, want %#v", decoded, report)
	}
}

type failAfterWrites struct {
	ok  int
	err error
}

func (w *failAfterWrites) Write(p []byte) (int, error) {
	if w.ok == 0 {
		return 0, w.err
	}
	w.ok--
	return len(p), nil
}

func TestWriteOutputReturnsWriterErrors(t *testing.T) {
	report := Report{
		Changes: []Change{{
			Kind: changed, Target: "target",
			Fields: []FieldChange{{Name: "plugin", Before: "old", After: "new"}},
		}},
	}
	want := errors.New("output closed")
	for _, tt := range []struct {
		name    string
		write   func(*failAfterWrites) error
		allowed int
	}{
		{"no changes line", func(w *failAfterWrites) error { return WriteText(w, Report{}) }, 0},
		{"header", func(w *failAfterWrites) error { return WriteText(w, report) }, 0},
		{"change", func(w *failAfterWrites) error { return WriteText(w, report) }, 1},
		{"field", func(w *failAfterWrites) error { return WriteText(w, report) }, 2},
		{"json", func(w *failAfterWrites) error { return WriteJSON(w, report) }, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.write(&failAfterWrites{ok: tt.allowed, err: want}); !errors.Is(err, want) {
				t.Fatalf("got %v, want %v", err, want)
			}
		})
	}
}

func TestWriteTextPropagatesInvalidFieldValues(t *testing.T) {
	for _, tt := range []struct {
		name   string
		before any
		after  any
		want   string
	}{
		{"before", make(chan int), "new", "encoding previous field"},
		{"after", "old", make(chan int), "encoding current field"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			report := Report{Changes: []Change{{
				Kind: changed, Target: "repo",
				Fields: []FieldChange{{Name: "field", Before: tt.before, After: tt.after}},
			}}}
			var output bytes.Buffer
			if err := WriteText(&output, report); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
}
