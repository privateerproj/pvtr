package plancompare

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// MaxSnapshotBytes bounds the memory required to load a saved plan.
const MaxSnapshotBytes = 32 << 20

// Snapshot indexes a pvtr plan by stable IDs. Inputs are validated once so
// comparison can distinguish additions and removals from ambiguous keys.
type Snapshot struct {
	targets map[string]target
	source  string
}

type target struct {
	plan     TargetPlan
	catalogs map[string]catalog
}

type catalog struct {
	plan         CatalogPlan
	requirements map[requirementID]RequirementPlan
}

type requirementID struct {
	control string
	id      string
}

// Read decodes the JSON array emitted by pvtr plan --json. Extra fields are
// permitted so a newer SDK can add metadata without invalidating older tools.
func Read(input io.Reader) (Snapshot, error) {
	var snapshot Snapshot
	data, err := io.ReadAll(io.LimitReader(input, MaxSnapshotBytes+1))
	if err != nil {
		return snapshot, fmt.Errorf("reading plan JSON: %w", err)
	}
	if len(data) > MaxSnapshotBytes {
		return snapshot, fmt.Errorf("plan JSON exceeds %d MiB", MaxSnapshotBytes>>20)
	}
	if data = bytes.TrimSpace(data); len(data) == 0 || data[0] != '[' {
		return snapshot, fmt.Errorf("expected a JSON array from pvtr plan --json")
	}
	var plans []TargetPlan
	if err := json.Unmarshal(data, &plans); err != nil {
		return snapshot, fmt.Errorf("decoding plan JSON: %w", err)
	}
	snapshot.targets = make(map[string]target, len(plans))
	for _, plan := range plans {
		source := plan.Source
		if source == "" {
			source = EvaluationSource
		}
		if source != EvaluationSource && source != ConfigurationSource {
			return Snapshot{}, fmt.Errorf("target %q has unknown plan source %q", plan.Target, source)
		}
		if snapshot.source != "" && source != snapshot.source {
			return Snapshot{}, fmt.Errorf("a snapshot must use one plan source")
		}
		snapshot.source = source
		hasConfigError := source == ConfigurationSource && plan.Plan != nil && plan.Plan.Error != ""
		if plan.Target == "" || (plan.Plugin == "" && !hasConfigError) {
			return Snapshot{}, fmt.Errorf("target plan is missing its target or plugin")
		}
		if source == ConfigurationSource && plan.Plan != nil &&
			(len(plan.Plan.Catalogs) != 0 || len(plan.Plan.Available) != 0 ||
				len(plan.Plan.Skipped) != 0 || len(plan.Plan.UnusedApplicability) != 0) {
			return Snapshot{}, fmt.Errorf("target %q has evaluation details in a configuration plan", plan.Target)
		}
		if _, exists := snapshot.targets[plan.Target]; exists {
			return Snapshot{}, fmt.Errorf("duplicate target %q", plan.Target)
		}
		entry, err := indexTarget(plan)
		if err != nil {
			return Snapshot{}, fmt.Errorf("target %q: %w", plan.Target, err)
		}
		snapshot.targets[plan.Target] = entry
	}
	return snapshot, nil
}

// CheckSources prevents comparing plans with different levels of detail.
func CheckSources(before, after Snapshot) error {
	if before.source != "" && after.source != "" && before.source != after.source {
		return fmt.Errorf("cannot compare plan sources %q and %q", before.source, after.source)
	}
	return nil
}

func indexTarget(plan TargetPlan) (target, error) {
	entry := target{plan: plan}
	if plan.Plan == nil {
		if plan.Error == "" {
			return target{}, fmt.Errorf("missing plan and error")
		}
		return entry, nil
	}
	if plan.Error != "" {
		return target{}, fmt.Errorf("contains both a plan and an error")
	}
	if plan.Plan.Target != plan.Target {
		return target{}, fmt.Errorf("nested plan names target %q", plan.Plan.Target)
	}
	entry.catalogs = make(map[string]catalog, len(plan.Plan.Catalogs))
	for _, item := range plan.Plan.Catalogs {
		if item.Catalog == "" {
			return target{}, fmt.Errorf("catalog has no ID")
		}
		if _, exists := entry.catalogs[item.Catalog]; exists {
			return target{}, fmt.Errorf("duplicate catalog %q", item.Catalog)
		}
		indexed, err := indexCatalog(item)
		if err != nil {
			return target{}, fmt.Errorf("catalog %q: %w", item.Catalog, err)
		}
		entry.catalogs[item.Catalog] = indexed
	}
	return entry, nil
}

func indexCatalog(plan CatalogPlan) (catalog, error) {
	entry := catalog{
		plan:         plan,
		requirements: make(map[requirementID]RequirementPlan, len(plan.Requirements)),
	}
	for _, requirement := range plan.Requirements {
		id := requirementID{control: requirement.Control, id: requirement.Requirement}
		if id.control == "" || id.id == "" {
			return catalog{}, fmt.Errorf("requirement is missing its control or requirement ID")
		}
		if _, exists := entry.requirements[id]; exists {
			return catalog{}, fmt.Errorf("duplicate requirement %q in control %q", id.id, id.control)
		}
		switch requirement.Status {
		case PlanRuns, PlanNotApplicable, PlanNoSteps, PlanInvalid:
		default:
			return catalog{}, fmt.Errorf("requirement %q in control %q has unknown status %q", id.id, id.control, requirement.Status)
		}
		entry.requirements[id] = requirement
	}
	return entry, nil
}
