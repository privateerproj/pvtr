package plancompare

import (
	"encoding/json"
	"fmt"
	"io"
)

// WriteJSON prints a machine-readable comparison.
func WriteJSON(w io.Writer, report Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}

// WriteText prints each change with its location and changed fields.
func WriteText(w io.Writer, report Report) error {
	if len(report.Changes) == 0 {
		_, err := fmt.Fprintln(w, "No plan changes.")
		return err
	}
	if _, err := fmt.Fprintf(w, "Plan changes: %d (regressions: %d)\n", len(report.Changes), report.Regressions); err != nil {
		return err
	}
	for _, change := range report.Changes {
		line := describe(change)
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
		for _, field := range change.Fields {
			before, err := json.Marshal(field.Before)
			if err != nil {
				return fmt.Errorf("encoding previous %s: %w", field.Name, err)
			}
			after, err := json.Marshal(field.After)
			if err != nil {
				return fmt.Errorf("encoding current %s: %w", field.Name, err)
			}
			if _, err := fmt.Fprintf(w, "  %s: %s -> %s\n", field.Name, before, after); err != nil {
				return err
			}
		}
	}
	return nil
}

func describe(c Change) string {
	line := fmt.Sprintf("%s target %q", c.Kind, c.Target)
	if c.Catalog != "" {
		line += fmt.Sprintf(", catalog %q", c.Catalog)
	}
	if c.Requirement != "" {
		line += fmt.Sprintf(", control %q, requirement %q", c.Control, c.Requirement)
	}
	if c.Regression {
		line += " [regression]"
	}
	return line
}
