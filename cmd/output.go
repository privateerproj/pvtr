package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/privateerproj/privateer-sdk/command"
)

// internalError wraps an error so CLI.Execute exits with command.InternalError
// instead of command.TestFail.
type internalError struct {
	err error
}

func (e *internalError) Error() string { return e.err.Error() }
func (e *internalError) Unwrap() error { return e.err }
func (e *internalError) ExitCode() int { return int(command.InternalError) }

func newInternalError(format string, args ...any) error {
	return &internalError{err: fmt.Errorf(format, args...)}
}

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

// encodeIndented writes v to w as indented JSON.
func encodeIndented(w io.Writer, v any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(v); err != nil {
		return fmt.Errorf("writing JSON: %w", err)
	}
	return nil
}
