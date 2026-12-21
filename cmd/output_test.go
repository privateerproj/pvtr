package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"text/tabwriter"
)

// errWriteFailed is the sentinel returned by failingWriter and failOnceWriter.
var errWriteFailed = errors.New("simulated write failure")

// failingWriter accepts up to limit bytes and then rejects further writes with
// errWriteFailed. A limit of 0 rejects every write, like a full device; a
// positive limit models output that is cut off part-way through.
type failingWriter struct {
	limit   int
	written int
}

func (w *failingWriter) Write(p []byte) (int, error) {
	remaining := w.limit - w.written
	if len(p) <= remaining {
		w.written += len(p)
		return len(p), nil
	}
	if remaining < 0 {
		remaining = 0
	}
	w.written += remaining
	return remaining, errWriteFailed
}

// failOnceWriter fails on its first Write and succeeds on subsequent writes.
// This ensures TestWriteOutput_ReturnsWriteError proves writeOutput returns
// the Write error immediately rather than letting Flush retry and succeed.
type failOnceWriter struct {
	calls int
}

func (w *failOnceWriter) Write(p []byte) (int, error) {
	w.calls++
	if w.calls == 1 {
		return 0, errWriteFailed
	}
	return len(p), nil
}

func TestWriteOutput_Success(t *testing.T) {
	var buf bytes.Buffer
	w := tabwriter.NewWriter(&buf, 1, 1, 1, ' ', 0)

	if err := writeOutput(w, "a:\t1\n", "long key:\t2\n"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := "a:        1\nlong key: 2\n"
	if got := buf.String(); got != want {
		t.Errorf("unexpected output:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestWriteOutput_ReturnsWriteError(t *testing.T) {
	// A line without tab-separated cells is passed straight through by the
	// tabwriter, so the destination's error surfaces from Write.
	fw := &failOnceWriter{}
	w := tabwriter.NewWriter(fw, 1, 1, 1, ' ', 0)

	if err := writeOutput(w, "plain line\n"); !errors.Is(err, errWriteFailed) {
		t.Fatalf("expected %v, got %v", errWriteFailed, err)
	}
	if fw.calls != 1 {
		t.Errorf("expected writeOutput to return on first Write without Flush retry, got %d Write calls", fw.calls)
	}
}

func TestWriteOutput_ReturnsFlushError(t *testing.T) {
	// Aligned cells are buffered until Flush, so the destination's error
	// surfaces from Flush rather than Write.
	w := tabwriter.NewWriter(&failingWriter{}, 1, 1, 1, ' ', 0)

	if err := writeOutput(w, "key:\tvalue\n"); !errors.Is(err, errWriteFailed) {
		t.Fatalf("expected %v, got %v", errWriteFailed, err)
	}
}

func TestWriteOutput_ReturnsPartialWriteError(t *testing.T) {
	w := tabwriter.NewWriter(&failingWriter{limit: 4}, 1, 1, 1, ' ', 0)

	if err := writeOutput(w, "key:\tvalue\n", "other:\tvalue\n"); !errors.Is(err, errWriteFailed) {
		t.Fatalf("expected %v, got %v", errWriteFailed, err)
	}
}

func TestWriteJSON_IndentsAndEndsWithNewline(t *testing.T) {
	var buf bytes.Buffer
	w := tabwriter.NewWriter(&buf, 1, 1, 1, ' ', 0)

	if err := writeJSON(w, versionInfo{Version: "1.2.3", Commit: "abc", BuildTime: "now"}); err != nil {
		t.Fatalf("writeJSON returned error: %v", err)
	}

	want := "{\n  \"version\": \"1.2.3\",\n  \"commit\": \"abc\",\n  \"buildTime\": \"now\"\n}\n"
	if got := buf.String(); got != want {
		t.Errorf("unexpected JSON output:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestWriteJSON_TabsInValuesSurviveTabwriter(t *testing.T) {
	var buf bytes.Buffer
	w := tabwriter.NewWriter(&buf, 1, 1, 1, ' ', 0)

	if err := writeJSON(w, envConfig{Path: "dir\twith\ttabs/config.yml", Status: configStatusFound}); err != nil {
		t.Fatalf("writeJSON returned error: %v", err)
	}

	var got envConfig
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, buf.String())
	}
	if got.Path != "dir\twith\ttabs/config.yml" {
		t.Errorf("path changed on its way through the tabwriter: %q", got.Path)
	}
}

func TestWriteJSON_EncodeErrorWritesNothing(t *testing.T) {
	var buf bytes.Buffer
	w := tabwriter.NewWriter(&buf, 1, 1, 1, ' ', 0)

	err := writeJSON(w, map[string]any{"bad": make(chan int)})
	if err == nil {
		t.Fatal("expected an error for a value encoding/json cannot encode")
	}
	if !strings.Contains(err.Error(), "encoding JSON") {
		t.Errorf("expected an encoding error, got: %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("expected no output on encode failure, got: %q", buf.String())
	}
}

// stubFlushWriter fails Write or Flush on demand.
type stubFlushWriter struct {
	writeErr, flushErr error
	flushed            bool
}

func (s *stubFlushWriter) Write(p []byte) (int, error) {
	if s.writeErr != nil {
		return 0, s.writeErr
	}
	return len(p), nil
}

func (s *stubFlushWriter) Flush() error {
	s.flushed = true
	return s.flushErr
}

func TestWriteJSON_ReturnsWriteError(t *testing.T) {
	w := &stubFlushWriter{writeErr: errors.New("disk full")}

	err := writeJSON(w, versionInfo{})
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("expected the write error to be returned, got: %v", err)
	}
	if w.flushed {
		t.Error("expected no flush after a failed write")
	}
}

func TestWriteJSON_ReturnsFlushError(t *testing.T) {
	w := &stubFlushWriter{flushErr: errors.New("broken pipe")}

	err := writeJSON(w, versionInfo{})
	if err == nil || !strings.Contains(err.Error(), "broken pipe") {
		t.Fatalf("expected the flush error to be returned, got: %v", err)
	}
}

func TestPrintableText(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain text unchanged", in: "acme/plugin@1.0.0", want: "acme/plugin@1.0.0"},
		{name: "strips ANSI CSI and OSC escapes", in: "\x1b]0;pwned\x07\x1b[2Jsafe\x1b[0m", want: "]0;pwned[2Jsafe[0m"},
		{name: "strips newlines carriage returns and tabs", in: "line1\r\n\tline2", want: "line1line2"},
		{name: "strips C1 control rune", in: "a\u009bb", want: "ab"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := printableText(tc.in); got != tc.want {
				t.Errorf("printableText(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
