package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/privateerproj/privateer-sdk/utils"
	yaml "go.yaml.in/yaml/v3"
)

const (
	// defaultWaiverFile sits beside config.yml, so it is reviewed with it.
	defaultWaiverFile = "waivers.yml"
	// waiverDateLayout is how expiry and creation dates are written.
	waiverDateLayout = "2006-01-02"
	// anyTarget makes a waiver apply to every target.
	anyTarget = "*"
	// waiverFileVersion is the only file format this pvtr reads.
	waiverFileVersion = 1
)

// waiver accepts one failing control, or one of its requirements, until a date.
type waiver struct {
	ID          string `yaml:"id" json:"id"`
	Target      string `yaml:"target" json:"target"`
	Control     string `yaml:"control" json:"control"`
	Requirement string `yaml:"requirement,omitempty" json:"requirement,omitempty"`
	Reason      string `yaml:"reason" json:"reason"`
	Owner       string `yaml:"owner,omitempty" json:"owner,omitempty"`
	Created     string `yaml:"created,omitempty" json:"created,omitempty"`
	Expires     string `yaml:"expires" json:"expires"`
}

type waiverFile struct {
	Version int      `yaml:"version"`
	Waivers []waiver `yaml:"waivers"`
}

// expiry is the first moment the waiver no longer applies: a waiver holds
// through the whole of its expiry date, in UTC.
func (w waiver) expiry() (time.Time, error) {
	day, err := time.Parse(waiverDateLayout, w.Expires)
	if err != nil {
		return time.Time{}, fmt.Errorf("expires %q is not a date as YYYY-MM-DD", w.Expires)
	}
	return day.AddDate(0, 0, 1), nil
}

func (w waiver) expired(now time.Time) bool {
	end, err := w.expiry()
	return err != nil || !now.Before(end)
}

// covers reports whether the waiver is about this control of this target.
// Target names match case-insensitively, as pvtr run matches them.
func (w waiver) covers(target, control string) bool {
	return (w.Target == anyTarget || strings.EqualFold(w.Target, target)) && w.Control == control
}

// problems lists what makes the entry unusable.
func (w waiver) problems() []string {
	var problems []string
	for _, field := range []struct{ name, value string }{
		{"id", w.ID}, {"target", w.Target}, {"control", w.Control}, {"reason", w.Reason}, {"expires", w.Expires},
	} {
		if strings.TrimSpace(field.value) == "" {
			problems = append(problems, field.name+" is required")
		}
	}
	if w.Expires != "" {
		if _, err := w.expiry(); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if w.Created != "" {
		if _, err := time.Parse(waiverDateLayout, w.Created); err != nil {
			problems = append(problems, fmt.Sprintf("created %q is not a date as YYYY-MM-DD", w.Created))
		}
	}
	return problems
}

// loadWaivers reads and checks the waiver file. A missing file is no waivers
// when optional is set. Every problem is reported at once, and any problem
// fails the load: a gate must not run on a half-read list.
func loadWaivers(path string, optional bool) (waiverFile, error) {
	file := waiverFile{Version: waiverFileVersion}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) && optional {
		return file, nil
	}
	if err != nil {
		return file, fmt.Errorf("reading waivers: %w", err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	// A misspelled key, such as "expire", would otherwise be silently ignored.
	decoder.KnownFields(true)
	if err := decoder.Decode(&file); err != nil && !errors.Is(err, io.EOF) {
		return file, fmt.Errorf("parsing %s: %w", path, err)
	}
	if file.Version != waiverFileVersion {
		return file, fmt.Errorf("%s has version %d; this pvtr reads version %d", path, file.Version, waiverFileVersion)
	}
	var problems []error
	seen := map[string]bool{}
	for i, w := range file.Waivers {
		for _, p := range w.problems() {
			problems = append(problems, fmt.Errorf("%s: waiver %d (%s): %s", path, i+1, printableText(w.ID), p))
		}
		if w.ID != "" && seen[w.ID] {
			problems = append(problems, fmt.Errorf("%s: id %q is used twice", path, w.ID))
		}
		seen[w.ID] = true
	}
	return file, errors.Join(problems...)
}

// saveWaivers writes the file atomically.
func saveWaivers(path string, file waiverFile) error {
	var buf bytes.Buffer
	buf.WriteString("# Accepted findings, managed with `pvtr waiver`. Review changes like code.\n")
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(file); err != nil {
		return fmt.Errorf("encoding waivers: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return fmt.Errorf("encoding waivers: %w", err)
	}
	if err := utils.WriteFileAtomic(path, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// nextWaiverID returns the first unused W-<n>.
func nextWaiverID(waivers []waiver) string {
	for n := len(waivers) + 1; ; n++ {
		id := fmt.Sprintf("W-%d", n)
		if !slices.ContainsFunc(waivers, func(w waiver) bool { return w.ID == id }) {
			return id
		}
	}
}
