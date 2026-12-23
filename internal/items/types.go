package items

// Common frontmatter keys are id, title, aliases and tags.

// Source says where a requirement came from.
type Source struct {
	Type string `yaml:"type" json:"type"` // user | doc | code | inferred
	Ref  string `yaml:"ref,omitempty" json:"ref,omitempty"`
	By   string `yaml:"by,omitempty" json:"by,omitempty"`
}

// Verify says how a criterion is decided.
type Verify struct {
	Method string `yaml:"method" json:"method"` // test | manual | inspection | analysis
	Level  string `yaml:"level" json:"level"`   // unit | integration | e2e | golden | int | system | acceptance | manual
}

// Criterion is an acceptance criterion with its own identifier.
type Criterion struct {
	ID      string   `yaml:"id" json:"id"`
	Text    string   `yaml:"text" json:"text"`
	Aliases []string `yaml:"aliases,omitempty" json:"aliases,omitempty"` // source identifiers of an adopted criterion
	Verify  Verify   `yaml:"verify" json:"verify"`
}

// Links of a requirement.
type Links struct {
	Specs     []string `yaml:"specs,omitempty" json:"specs,omitempty"`
	Decisions []string `yaml:"decisions,omitempty" json:"decisions,omitempty"`
}

// Requirement is a functional or constraint requirement (AR-REQ) or a non-functional requirement (AR-NFR).
type Requirement struct {
	ID               string      `yaml:"id" json:"id"`
	Kind             string      `yaml:"kind" json:"kind"` // functional | constraint | nonfunctional
	Title            string      `yaml:"title" json:"title"`
	Aliases          []string    `yaml:"aliases,omitempty" json:"aliases,omitempty"`
	Tags             []string    `yaml:"tags,omitempty" json:"tags,omitempty"`
	Statement        string      `yaml:"statement" json:"statement"`
	Priority         string      `yaml:"priority" json:"priority"` // must | should | could | wont
	Status           string      `yaml:"status" json:"status"`     // draft | proposed | approved | deprecated
	Area             string      `yaml:"area,omitempty" json:"area,omitempty"`
	Project          string      `yaml:"project,omitempty" json:"project,omitempty"`
	Source           Source      `yaml:"source" json:"source"`
	Rationale        string      `yaml:"rationale,omitempty" json:"rationale,omitempty"`
	Baseline         string      `yaml:"baseline,omitempty" json:"baseline,omitempty"` // new | existing | partial
	DependsOn        []string    `yaml:"depends_on,omitempty" json:"depends_on,omitempty"`
	Subject          []string    `yaml:"subject,omitempty" json:"subject,omitempty"`
	Acceptance       []Criterion `yaml:"acceptance,omitempty" json:"acceptance,omitempty"`
	Links            Links       `yaml:"links,omitempty" json:"links,omitempty"`
	DeprecatedReason string      `yaml:"deprecated_reason,omitempty" json:"deprecated_reason,omitempty"`
	// Non-functional requirements only.
	Category    string `yaml:"category,omitempty" json:"category,omitempty"`
	Metric      string `yaml:"metric,omitempty" json:"metric,omitempty"`
	Target      string `yaml:"target,omitempty" json:"target,omitempty"`
	Measurement string `yaml:"measurement,omitempty" json:"measurement,omitempty"`

	Body string `yaml:"-" json:"-"`
	Meta `yaml:"-" json:"-"`
}

// Component is one entry of the architecture specification's component registry.
type Component struct {
	ID             string   `json:"id"`
	Responsibility string   `json:"responsibility"`
	DependsOn      []string `json:"depends_on,omitempty"`
	Paths          []string `json:"paths,omitempty"`
}

// Spec is a specification (AR-SPEC).
type Spec struct {
	ID         string   `yaml:"id" json:"id"`
	Type       string   `yaml:"type" json:"type"`
	Title      string   `yaml:"title" json:"title"`
	Aliases    []string `yaml:"aliases,omitempty" json:"aliases,omitempty"`
	Tags       []string `yaml:"tags,omitempty" json:"tags,omitempty"`
	Status     string   `yaml:"status" json:"status"`
	Project    string   `yaml:"project,omitempty" json:"project,omitempty"`
	Satisfies  []string `yaml:"satisfies,omitempty" json:"satisfies,omitempty"`
	Components []any    `yaml:"components,omitempty" json:"-"`

	Registry []Component `yaml:"-" json:"components,omitempty"` // architecture specifications
	Uses     []string    `yaml:"-" json:"uses,omitempty"`       // other types: component identifiers
	Sections []Section   `yaml:"-" json:"-"`
	Body     string      `yaml:"-" json:"-"`
	Meta     `yaml:"-" json:"-"`
}

// ADR is an architecture decision record.
type ADR struct {
	ID           string   `yaml:"id" json:"id"`
	Title        string   `yaml:"title" json:"title"`
	Aliases      []string `yaml:"aliases,omitempty" json:"aliases,omitempty"`
	Tags         []string `yaml:"tags,omitempty" json:"tags,omitempty"`
	Status       string   `yaml:"status" json:"status"` // proposed | accepted | superseded | rejected
	Date         string   `yaml:"date,omitempty" json:"date,omitempty"`
	Deciders     []string `yaml:"deciders,omitempty" json:"deciders,omitempty"`
	Supersedes   []string `yaml:"supersedes,omitempty" json:"supersedes,omitempty"`
	SupersededBy []string `yaml:"superseded_by,omitempty" json:"superseded_by,omitempty"`
	Relates      []string `yaml:"relates,omitempty" json:"relates,omitempty"`

	Sections []Section `yaml:"-" json:"-"`
	Meta     `yaml:"-" json:"-"`
}

// Epic groups features inside a phase.
type Epic struct {
	Epic     string   `yaml:"epic" json:"epic"`
	Title    string   `yaml:"title" json:"title"`
	Features []string `yaml:"features" json:"features"`
}

// Phase is a roadmap phase.
type Phase struct {
	Phase        string   `yaml:"phase" json:"phase"`
	Title        string   `yaml:"title" json:"title"`
	Goal         string   `yaml:"goal,omitempty" json:"goal,omitempty"`
	ExitCriteria []string `yaml:"exit_criteria" json:"exit_criteria"`
	Profile      string   `yaml:"profile,omitempty" json:"profile,omitempty"` // verification profile; default "phase"
	Epics        []Epic   `yaml:"epics" json:"epics"`
}

// Plan is plans/<plan>/plan.yaml.
type Plan struct {
	ID      string   `yaml:"id" json:"id"`
	Title   string   `yaml:"title" json:"title"`
	Aliases []string `yaml:"aliases,omitempty" json:"aliases,omitempty"`
	Tags    []string `yaml:"tags,omitempty" json:"tags,omitempty"`
	Project string   `yaml:"project,omitempty" json:"project,omitempty"`
	Mode    string   `yaml:"mode" json:"mode"` // new | existing
	// Workflow is the shape the planning agent chose for the plan (PlanWorkflows), and WorkflowReason why, in one
	// line; both are part of the hashed revision, so the approval seals them.
	Workflow       string   `yaml:"workflow,omitempty" json:"workflow,omitempty"`
	WorkflowReason string   `yaml:"workflow_reason,omitempty" json:"workflow_reason,omitempty"`
	Goal           string   `yaml:"goal" json:"goal"`
	DependsOn      []string `yaml:"depends_on,omitempty" json:"depends_on,omitempty"`
	Priority       int      `yaml:"priority" json:"priority"`
	Roadmap        []Phase  `yaml:"roadmap" json:"roadmap"`

	Dir  string `yaml:"-" json:"dir"` // vault-relative
	Meta `yaml:"-" json:"-"`
}

// Step is a checkpoint unit inside a task.
type Step struct {
	ID   string `yaml:"id" json:"id"`
	Text string `yaml:"text" json:"text"`
}

// HumanTest is a feature's manual check: steps, or a reason for none.
type HumanTest struct {
	Steps []struct {
		Do     string `yaml:"do" json:"do"`
		Expect string `yaml:"expect" json:"expect"`
	} `yaml:"steps,omitempty" json:"steps,omitempty"`
	None string `yaml:"none,omitempty" json:"none,omitempty"`
}

// Feature is a feature item (one branch, one review, one approval, one merge).
type Feature struct {
	ID           string     `yaml:"id" json:"id"`
	Title        string     `yaml:"title" json:"title"`
	Aliases      []string   `yaml:"aliases,omitempty" json:"aliases,omitempty"`
	Tags         []string   `yaml:"tags,omitempty" json:"tags,omitempty"`
	Kind         string     `yaml:"kind" json:"kind"`
	Branch       string     `yaml:"branch" json:"branch"`
	DependsOn    []string   `yaml:"depends_on,omitempty" json:"depends_on,omitempty"`
	Requirements []string   `yaml:"requirements" json:"requirements"`
	Acceptance   []string   `yaml:"acceptance" json:"acceptance"`
	Risk         string     `yaml:"risk" json:"risk"`
	Lenses       []string   `yaml:"lenses,omitempty" json:"lenses,omitempty"`
	Scope        []string   `yaml:"scope" json:"scope"`
	HumanTest    *HumanTest `yaml:"human_test" json:"human_test"`
	// RebuildReason records why the feature rebuilds a capability the inventory classifies as existing.
	RebuildReason string `yaml:"rebuild_reason,omitempty" json:"rebuild_reason,omitempty"`

	Plan  string `yaml:"-" json:"plan"`
	Phase string `yaml:"-" json:"phase,omitempty"`
	Epic  string `yaml:"-" json:"epic,omitempty"`
	Body  string `yaml:"-" json:"-"`
	Meta  `yaml:"-" json:"-"`
}

// TaskScope is where a task may change files and how much.
type TaskScope struct {
	Paths    []string `yaml:"paths" json:"paths"`
	MaxFiles int      `yaml:"max_files,omitempty" json:"max_files,omitempty"`
	MaxLines int      `yaml:"max_lines,omitempty" json:"max_lines,omitempty"`
}

// Budget limits a task's attempts and time.
type Budget struct {
	Attempts int `yaml:"attempts,omitempty" json:"attempts,omitempty"`
	Minutes  int `yaml:"minutes,omitempty" json:"minutes,omitempty"`
}

// Task is a task item: an atomic, independently verified change.
type Task struct {
	ID          string    `yaml:"id" json:"id"`
	Feature     string    `yaml:"feature" json:"feature"`
	Title       string    `yaml:"title" json:"title"`
	Aliases     []string  `yaml:"aliases,omitempty" json:"aliases,omitempty"`
	Tags        []string  `yaml:"tags,omitempty" json:"tags,omitempty"`
	DependsOn   []string  `yaml:"depends_on,omitempty" json:"depends_on,omitempty"`
	Acceptance  []string  `yaml:"acceptance" json:"acceptance"`
	Components  []string  `yaml:"components,omitempty" json:"components,omitempty"`
	Scope       TaskScope `yaml:"scope" json:"scope"`
	Steps       []Step    `yaml:"steps" json:"steps"`
	Gates       []string  `yaml:"gates,omitempty" json:"gates,omitempty"`
	Budget      Budget    `yaml:"budget,omitempty" json:"budget,omitempty"`
	Cites       []string  `yaml:"cites,omitempty" json:"cites,omitempty"`
	VerifyFacts []string  `yaml:"verify_facts,omitempty" json:"verify_facts,omitempty"`
	Docs        any       `yaml:"docs,omitempty" json:"docs,omitempty"` // "required" or {none: reason}

	Plan string `yaml:"-" json:"plan"`
	Body string `yaml:"-" json:"-"`
	Meta `yaml:"-" json:"-"`
}

// DocsWaiver returns the reason when the task needs no documentation, or "".
func (t *Task) DocsWaiver() string {
	if m, ok := t.Docs.(map[string]any); ok {
		if r, ok := m["none"].(string); ok {
			return r
		}
	}
	return ""
}

// Question is an entry of questions.yaml.
type Question struct {
	ID             string   `yaml:"id" json:"id"`
	Question       string   `yaml:"question" json:"question"`
	Context        string   `yaml:"context,omitempty" json:"context,omitempty"`
	Options        []string `yaml:"options,omitempty" json:"options,omitempty"`
	Recommended    string   `yaml:"recommended,omitempty" json:"recommended,omitempty"`
	DefaultApplied string   `yaml:"default_applied,omitempty" json:"default_applied,omitempty"`
	Blocks         []string `yaml:"blocks,omitempty" json:"blocks,omitempty"`
	Status         string   `yaml:"status" json:"status"` // open | answered | obsolete
	Answer         string   `yaml:"answer,omitempty" json:"answer,omitempty"`
	AnsweredBy     string   `yaml:"answered_by,omitempty" json:"answered_by,omitempty"`
	AnsweredAt     string   `yaml:"answered_at,omitempty" json:"answered_at,omitempty"`
	Line           int      `yaml:"-" json:"-"`
}

// Assumption is an entry of assumptions.yaml.
type Assumption struct {
	ID          string   `yaml:"id" json:"id"`
	Text        string   `yaml:"text" json:"text"`
	Basis       string   `yaml:"basis" json:"basis"`
	RiskIfFalse string   `yaml:"risk_if_false" json:"risk_if_false"`
	ValidateBy  string   `yaml:"validate_by,omitempty" json:"validate_by,omitempty"`
	Status      string   `yaml:"status" json:"status"` // open | validated | invalidated
	Affects     []string `yaml:"affects,omitempty" json:"affects,omitempty"`
	ValidatedBy string   `yaml:"validated_by,omitempty" json:"validated_by,omitempty"`
	ValidatedAt string   `yaml:"validated_at,omitempty" json:"validated_at,omitempty"`
	Outcome     string   `yaml:"outcome,omitempty" json:"outcome,omitempty"`
	Line        int      `yaml:"-" json:"-"`
}

// Risk is an entry of risks.yaml.
type Risk struct {
	ID          string `yaml:"id" json:"id"`
	Description string `yaml:"description" json:"description"`
	Category    string `yaml:"category" json:"category"`     // technical | architectural | security | delivery | operational
	Likelihood  string `yaml:"likelihood" json:"likelihood"` // low | medium | high
	Impact      string `yaml:"impact" json:"impact"`         // low | medium | high
	Mitigation  string `yaml:"mitigation" json:"mitigation"`
	Owner       string `yaml:"owner,omitempty" json:"owner,omitempty"`
	Status      string `yaml:"status" json:"status"` // open | mitigated | accepted | closed
	Line        int    `yaml:"-" json:"-"`
}

// Parameter is an entry of parameters.yaml: the single place for a numeric or enumerated fact.
type Parameter struct {
	Key         string `yaml:"key" json:"key"`
	Value       any    `yaml:"value" json:"value"`
	Unit        string `yaml:"unit,omitempty" json:"unit,omitempty"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	Source      string `yaml:"source,omitempty" json:"source,omitempty"`
	Line        int    `yaml:"-" json:"-"`
}

// Term is an entry of glossary.yaml.
type Term struct {
	Term       string   `yaml:"term" json:"term"`
	Definition string   `yaml:"definition" json:"definition"`
	Aliases    []string `yaml:"aliases,omitempty" json:"aliases,omitempty"`
	Line       int      `yaml:"-" json:"-"`
}

// Capability is an entry of inventory.yaml (existing-project mode).
type Capability struct {
	ID             string   `yaml:"id" json:"id"`
	Capability     string   `yaml:"capability" json:"capability"`
	Classification string   `yaml:"classification" json:"classification"` // existing | partial | missing | deprecated
	Evidence       []string `yaml:"evidence,omitempty" json:"evidence,omitempty"`
	Notes          string   `yaml:"notes,omitempty" json:"notes,omitempty"`
	Requirements   []string `yaml:"requirements,omitempty" json:"requirements,omitempty"`
	Line           int      `yaml:"-" json:"-"`
}

// Meta is where an item was read from.
type Meta struct {
	File  string         // vault-relative, slash-separated
	Hash  string         // sha256 of the normalised bytes
	Lines map[string]int // top-level key → file line
}

// Line returns the file line of a top-level key, or the first frontmatter line.
func (m Meta) Line(key string) int {
	if n, ok := m.Lines[key]; ok {
		return n
	}
	return 1
}
