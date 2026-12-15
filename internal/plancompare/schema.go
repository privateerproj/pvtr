package plancompare

const (
	ConfigurationSource = "configuration"
	EvaluationSource    = "evaluation"

	PlanRuns          = "runs"
	PlanNotApplicable = "not-applicable"
	PlanNoSteps       = "no-steps"
	PlanInvalid       = "invalid"
)

// TargetPlan is one entry in a plan snapshot. An omitted source identifies
// an evaluation snapshot produced by a plugin that supports planning.
type TargetPlan struct {
	Target string `json:"target"`
	Plugin string `json:"plugin"`
	Source string `json:"source,omitempty"`
	Plan   *Plan  `json:"plan,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Plan retains the config and evaluation fields needed for comparison.
// Configuration snapshots contain requested policy, including unresolved
// catalog names, and leave evaluation-specific fields empty.
type Plan struct {
	Plugin              string           `json:"plugin,omitempty"`
	PluginVersion       string           `json:"plugin-version,omitempty"`
	Target              string           `json:"target"`
	Applicability       []string         `json:"applicability"`
	UnusedApplicability []string         `json:"unused-applicability,omitempty"`
	Requested           []string         `json:"requested-catalogs"`
	Available           []string         `json:"available-catalogs,omitempty"`
	Catalogs            []CatalogPlan    `json:"catalogs,omitempty"`
	Skipped             []SkippedCatalog `json:"skipped-catalogs,omitempty"`
	Warnings            []string         `json:"warnings,omitempty"`
	Error               string           `json:"error,omitempty"`
}

type CatalogPlan struct {
	Catalog      string            `json:"catalog"`
	Requested    string            `json:"requested"`
	Requirements []RequirementPlan `json:"requirements"`
	Error        string            `json:"error,omitempty"`
}

type RequirementPlan struct {
	Control       string   `json:"control"`
	ControlTitle  string   `json:"control-title,omitempty"`
	Requirement   string   `json:"requirement"`
	Text          string   `json:"text,omitempty"`
	Applicability []string `json:"applicability"`
	Status        string   `json:"status"`
	Result        string   `json:"result,omitempty"`
	Reason        string   `json:"reason,omitempty"`
	Steps         []string `json:"steps,omitempty"`
}

type SkippedCatalog struct {
	Requested string   `json:"requested"`
	Reason    string   `json:"reason"`
	Matches   []string `json:"matches,omitempty"`
}
