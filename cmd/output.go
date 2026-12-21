package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"unicode"
)

// flushWriter is an io.Writer that buffers output until Flush, such as the
// CLI's tabwriter.
type flushWriter interface {
	io.Writer
	Flush() error
}

// writeJSON writes v to w as indented JSON followed by a newline, then
// flushes w. encoding/json escapes tabs inside strings, so the output passes
// through the CLI's tabwriter unchanged.
func writeJSON(w flushWriter, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding JSON: %w", err)
	}
	if _, err := w.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("writing JSON: %w", err)
	}
	return w.Flush()
}

// writeOutput writes each line to w and then flushes it, returning the first
// error encountered. A tabwriter may pass text through to the underlying
// writer during Write (lines without cells) or hold it until Flush (aligned
// cells), so a failing destination can surface from either call; both are
// checked so callers never report success for output that was not delivered.
func writeOutput(w *tabwriter.Writer, lines ...string) error {
	for _, line := range lines {
		if _, err := io.WriteString(w, line); err != nil {
			return err
		}
	}
	return w.Flush()
}

// printableText drops every rune unicode.IsPrint rejects, such as escape and
// other control characters.
func printableText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s)
}
