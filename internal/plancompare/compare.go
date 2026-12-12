package plancompare

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

// Report lists changes in target, catalog, control and requirement ID order.
type Report struct {
	Changes     []Change `json:"changes"`
	Regressions int      `json:"regressions"`
}

// Change describes an added, removed or modified entry. Parent additions
// and removals summarize their subtree instead of repeating each child.
type Change struct {
	Kind        string        `json:"kind"`
	Target      string        `json:"target"`
	Catalog     string        `json:"catalog,omitempty"`
	Control     string        `json:"control,omitempty"`
	Requirement string        `json:"requirement,omitempty"`
	Fields      []FieldChange `json:"fields,omitempty"`
	Regression  bool          `json:"regression"`
}

// FieldChange gives the old and new values of a changed field.
type FieldChange struct {
	Name   string `json:"name"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

const (
	added   = "added"
	removed = "removed"
	changed = "changed"
)

// Compare compares saved plans without loading config, plugins or catalogs.
func Compare(before, after Snapshot) Report {
	report := Report{Changes: []Change{}}
	for _, name := range sortedKeys(before.targets, after.targets) {
		old, had := before.targets[name]
		next, has := after.targets[name]
		switch {
		case !had:
			report.add(Change{Kind: added, Target: name, Regression: next.hasBlockers(), Fields: next.addedFields()})
		case !has:
			report.add(Change{Kind: removed, Target: name, Regression: old.hasRunnable() || (old.plan.Source == ConfigurationSource && old.errorMessage() == "")})
		default:
			report.compareTarget(name, old, next)
		}
	}
	return report
}

func (r *Report) add(change Change) {
	if change.Regression {
		r.Regressions++
	}
	r.Changes = append(r.Changes, change)
}

func (r *Report) compareTarget(name string, old, next target) {
	change := Change{Kind: changed, Target: name}
	var narrowedConfig bool
	change.stringField("plugin", old.plan.Plugin, next.plan.Plugin)
	change.stringField("error", old.errorMessage(), next.errorMessage())
	if old.plan.Plan != nil && next.plan.Plan != nil {
		before, after := old.plan.Plan, next.plan.Plan
		change.stringField("plugin-name", before.Plugin, after.Plugin)
		change.stringField("plugin-version", before.PluginVersion, after.PluginVersion)
		change.listField("applicability", sortedValues(before.Applicability), sortedValues(after.Applicability))
		change.listField("unused-applicability", sortedValues(before.UnusedApplicability), sortedValues(after.UnusedApplicability))
		change.listField("requested-catalogs", before.Requested, after.Requested)
		change.listField("warnings", sortedValues(before.Warnings), sortedValues(after.Warnings))
		if old.plan.Source == ConfigurationSource && old.errorMessage() == "" {
			narrowedConfig = losesValue(before.Requested, after.Requested) ||
				losesValue(before.Applicability, after.Applicability)
		}
		change.listField("available-catalogs", sortedValues(before.Available), sortedValues(after.Available))
		oldSkipped, nextSkipped := sortedSkipped(before.Skipped), sortedSkipped(after.Skipped)
		if !slices.EqualFunc(oldSkipped, nextSkipped, equalSkipped) {
			change.field("skipped-catalogs", oldSkipped, nextSkipped)
		}
	}
	if len(change.Fields) > 0 {
		change.Regression = narrowedConfig || (next.errorMessage() != "" && old.errorMessage() != next.errorMessage())
		r.add(change)
	}
	// A target that produced no plan has no catalog data to compare.
	if old.plan.Plan == nil || next.plan.Plan == nil {
		return
	}
	for _, id := range sortedKeys(old.catalogs, next.catalogs) {
		before, had := old.catalogs[id]
		after, has := next.catalogs[id]
		location := Change{Target: name, Catalog: id}
		switch {
		case !had:
			location.Kind = added
			location.Regression = after.hasBlockers()
			location.stringField("error", "", after.plan.Error)
			location.listField("blocked-requirements", nil, after.blockedIDs())
			r.add(location)
		case !has:
			location.Kind = removed
			location.Regression = before.hasRunnable()
			r.add(location)
		default:
			r.compareCatalog(location, before, after)
		}
	}
}

func (r *Report) compareCatalog(location Change, old, next catalog) {
	change := location
	change.Kind = changed
	change.stringField("requested", old.plan.Requested, next.plan.Requested)
	change.stringField("error", old.plan.Error, next.plan.Error)
	if len(change.Fields) > 0 {
		change.Regression = next.plan.Error != "" && next.plan.Error != old.plan.Error
		r.add(change)
	}
	if old.plan.Error != "" || next.plan.Error != "" {
		return
	}
	for _, id := range requirementKeys(old.requirements, next.requirements) {
		before, had := old.requirements[id]
		after, has := next.requirements[id]
		change := location
		change.Control, change.Requirement = id.control, id.id
		switch {
		case !had:
			change.Kind = added
			change.Regression = blocked(after)
			change.stringField("status", "", after.Status)
		case !has:
			change.Kind = removed
			change.Regression = before.Status == PlanRuns
			change.stringField("status", before.Status, "")
		default:
			change.Kind = changed
			change.Regression = before.Status != after.Status &&
				(before.Status == PlanRuns || blocked(after))
			change.stringField("status", before.Status, after.Status)
			change.stringField("result", before.Result, after.Result)
			change.stringField("reason", before.Reason, after.Reason)
			change.stringField("control-title", before.ControlTitle, after.ControlTitle)
			change.stringField("text", before.Text, after.Text)
			change.listField("steps", before.Steps, after.Steps)
			change.listField("applicability", sortedValues(before.Applicability), sortedValues(after.Applicability))
		}
		if change.Kind != changed || len(change.Fields) > 0 {
			r.add(change)
		}
	}
}

func (t target) errorMessage() string {
	if t.plan.Plan == nil {
		return t.plan.Error
	}
	return t.plan.Plan.Error
}

func (t target) hasBlockers() bool {
	if t.errorMessage() != "" {
		return true
	}
	for _, catalog := range t.catalogs {
		if catalog.hasBlockers() {
			return true
		}
	}
	return false
}

func (t target) addedFields() []FieldChange {
	change := Change{}
	change.stringField("plugin", "", t.plan.Plugin)
	change.stringField("error", "", t.errorMessage())
	if t.errorMessage() == "" {
		var errors, blockedRequirements []string
		for _, id := range slices.Sorted(maps.Keys(t.catalogs)) {
			catalog := t.catalogs[id]
			if msg := catalog.plan.Error; msg != "" {
				errors = append(errors, id+": "+msg)
			}
			for _, requirement := range catalog.blockedIDs() {
				blockedRequirements = append(blockedRequirements, id+": "+requirement)
			}
		}
		change.listField("catalog-errors", nil, errors)
		change.listField("blocked-requirements", nil, blockedRequirements)
	}
	return change.Fields
}

func (t target) hasRunnable() bool {
	if t.errorMessage() != "" {
		return false
	}
	for _, catalog := range t.catalogs {
		if catalog.hasRunnable() {
			return true
		}
	}
	return false
}

func (c catalog) hasBlockers() bool {
	if c.plan.Error != "" {
		return true
	}
	for _, requirement := range c.requirements {
		if blocked(requirement) {
			return true
		}
	}
	return false
}

func (c catalog) blockedIDs() []string {
	if c.plan.Error != "" {
		return nil
	}
	var ids []string
	for id, requirement := range c.requirements {
		if blocked(requirement) {
			ids = append(ids, id.control+"/"+id.id+" ("+requirement.Status+")")
		}
	}
	slices.Sort(ids)
	return ids
}

func (c catalog) hasRunnable() bool {
	if c.plan.Error != "" {
		return false
	}
	for _, requirement := range c.requirements {
		if requirement.Status == PlanRuns {
			return true
		}
	}
	return false
}

func blocked(r RequirementPlan) bool {
	return r.Status == PlanInvalid || r.Status == PlanNoSteps
}

func (c *Change) field(name string, before, after any) {
	c.Fields = append(c.Fields, FieldChange{Name: name, Before: before, After: after})
}

func (c *Change) stringField(name, before, after string) {
	if before != after {
		c.field(name, before, after)
	}
}

func (c *Change) listField(name string, before, after []string) {
	if !slices.Equal(before, after) {
		c.field(name, append([]string{}, before...), append([]string{}, after...))
	}
}

func losesValue(before, after []string) bool {
	present := make(map[string]bool, len(after))
	for _, value := range after {
		present[value] = true
	}
	return slices.ContainsFunc(before, func(value string) bool { return !present[value] })
}

func sortedValues(values []string) []string {
	return slices.Compact(slices.Sorted(slices.Values(values)))
}

func sortedKeys[V any](before, after map[string]V) []string {
	keys := slices.AppendSeq(slices.Collect(maps.Keys(before)), maps.Keys(after))
	slices.Sort(keys)
	return slices.Compact(keys)
}

func requirementKeys(before, after map[requirementID]RequirementPlan) []requirementID {
	keys := slices.AppendSeq(slices.Collect(maps.Keys(before)), maps.Keys(after))
	slices.SortFunc(keys, func(a, b requirementID) int {
		return cmp.Or(strings.Compare(a.control, b.control), strings.Compare(a.id, b.id))
	})
	return slices.Compact(keys)
}

func sortedSkipped(values []SkippedCatalog) []SkippedCatalog {
	ordered := make([]SkippedCatalog, len(values))
	for i, value := range values {
		value.Matches = sortedValues(value.Matches)
		ordered[i] = value
	}
	slices.SortFunc(ordered, func(a, b SkippedCatalog) int {
		return cmp.Or(strings.Compare(a.Requested, b.Requested), strings.Compare(a.Reason, b.Reason), slices.Compare(a.Matches, b.Matches))
	})
	return ordered
}

func equalSkipped(a, b SkippedCatalog) bool {
	return a.Requested == b.Requested && a.Reason == b.Reason && slices.Equal(a.Matches, b.Matches)
}
