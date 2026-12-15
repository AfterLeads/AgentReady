package items

// Enumerations of the item schemas and the catalogs.
var (
	ReqKinds        = []string{"functional", "constraint"}
	Priorities      = []string{"must", "should", "could", "wont"}
	ItemStatuses    = []string{"draft", "proposed", "approved", "deprecated"}
	DerivedStatuses = []string{"implemented", "verified"}
	SourceTypes     = []string{"user", "doc", "code", "inferred"}
	Baselines       = []string{"new", "existing", "partial"}
	VerifyMethods   = []string{"test", "manual", "inspection", "analysis"}
	TestLevels      = []string{"unit", "int", "integration", "e2e", "golden", "system", "acceptance", "contract", "performance", "manual"}
	NFRCategories   = []string{"performance", "scalability", "reliability", "accessibility", "maintainability", "security",
		"privacy", "compatibility", "usability", "portability", "observability", "cost"}
	ADRStatuses    = []string{"proposed", "accepted", "superseded", "rejected"}
	FeatureKinds   = []string{"feat", "fix", "chore", "refactor", "docs", "test", "perf", "build", "ci", "release"}
	Risks3         = []string{"low", "medium", "high"}
	RiskCategories = []string{"technical", "architectural", "security", "delivery", "operational"}
	RiskStatuses   = []string{"open", "mitigated", "accepted", "closed"}
	QStatuses      = []string{"open", "answered", "obsolete"}
	ASMStatuses    = []string{"open", "validated", "invalidated"}
	Classes        = []string{"existing", "partial", "missing", "deprecated"}
	PlanModes      = []string{"new", "existing"}
	FeatureLenses  = []string{"spec", "tests", "quality", "architecture", "security", "performance", "regression",
		"dependencies", "docs", "git", "data", "api", "ui"}
)

// SpecSections lists the sections each specification type must contain, each non-empty.
var SpecSections = map[string][]string{
	"architecture":  {"Context", "Components", "Responsibilities", "Dependencies", "Data flow", "Deployment", "Cross-cutting concerns"},
	"technical":     {"Purpose", "Behaviour", "Inputs and outputs", "Error handling", "Constraints", "Alternatives considered"},
	"data":          {"Entities", "Relationships", "Indexes", "Constraints", "Migrations", "Retention"},
	"api":           {"Operations", "Inputs", "Outputs", "Errors", "Authorisation", "Versioning", "Examples"},
	"ui":            {"Screens", "States", "Navigation", "Interactions", "Responsive behaviour", "Accessibility"},
	"test-strategy": {"Levels", "Environments", "Fixtures and data", "Coverage targets", "Gates", "Non-functional tests"},
	"security":      {"Assets", "Threats", "Controls", "Secrets handling", "Residual risks"},
	"operations":    {"Environments", "Build and release", "Configuration", "Observability", "Backup and recovery", "Rollback"},
	"integration":   {"Counterpart", "Contract", "Authentication", "Failure modes", "Limits", "Test approach"},
}

// SpecTypes lists the specification types in catalog order.
var SpecTypes = []string{"architecture", "technical", "data", "api", "ui", "test-strategy", "security", "operations", "integration"}

// ADRSections are the sections of a decision record.
var ADRSections = []string{"Context", "Decision", "Alternatives", "Consequences", "Revisit when"}

// ProjectTypeSpecs lists the specification types each project type requires. Conditional entries
// ("data if a data store is detected") are listed as required for the types whose signature implies them.
var ProjectTypeSpecs = map[string][]string{
	"application":    {"architecture", "test-strategy", "operations"},
	"website":        {"architecture", "ui", "test-strategy"},
	"library":        {"architecture", "api", "test-strategy"},
	"api":            {"architecture", "api", "data", "security", "test-strategy", "operations"},
	"cli":            {"architecture", "api", "test-strategy"},
	"monorepo":       {"architecture", "test-strategy"},
	"infrastructure": {"architecture", "operations", "security", "test-strategy"},
	"mobile":         {"architecture", "ui", "api", "test-strategy"},
	"data":           {"architecture", "data", "test-strategy", "operations"},
	"documentation":  {"test-strategy"},
}

func in(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
