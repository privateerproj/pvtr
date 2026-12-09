package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"text/tabwriter"
)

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
