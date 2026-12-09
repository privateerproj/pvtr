package cmd

import (
	"encoding/json"
	"fmt"
	"io"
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
