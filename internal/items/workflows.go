package items

import "strings"

// A workflow is the shape a plan takes, chosen by the planning agent from what the person describes, so the person
// never has to name one. Six workflows are plan shapes, recorded in plan.yaml (workflow, workflow_reason); four are
// routes that do not start a plan of their own (a change request, an import, an investigation, a question back).
// The engine checks only what contradicts a shape's structure; size beyond that is the reviewer's judgment.

// Workflow describes one entry of the catalogue.
type Workflow struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Route bool   `json:"route"` // a route starts no plan of its own
	// When is the rule the agent applies, in one line.
	When string `json:"when"`
	// Shape says what the plan looks like; for a route, what happens instead.
	Shape string `json:"shape"`
	// MaxPhases and MaxFeatures are structural limits (0 = none); a plan above them contradicts its workflow.
	MaxPhases   int `json:"max_phases,omitempty"`
	MaxFeatures int `json:"max_features,omitempty"`
	// Kinds are the feature kinds the workflow allows (nil = any).
	Kinds []string `json:"kinds,omitempty"`
}

// MaxWorkflowReason is the longest workflow_reason accepted, in characters: the reason is printed on the approval card.
const MaxWorkflowReason = 160

// Workflows is the catalogue, from the smallest plan shape to the largest, then the routes.
var Workflows = []Workflow{
	{ID: "quick", Name: "Quick change", When: "a small, clear change with nothing to reproduce: wording, a setting, one spot in the code",
		Shape: "one phase, one feature, one or two tasks", MaxPhases: 1, MaxFeatures: 1},
	{ID: "bugfix", Name: "Bug fix", When: "something behaves wrongly and a test can show it: an error, a crash, a wrong result, a regression",
		Shape:     "one phase; features of kind fix, each with a criterion verified by a test that first reproduces the bug, and what must not change",
		MaxPhases: 1, Kinds: []string{"fix"}},
	{ID: "feature", Name: "One feature", When: "one new capability in an existing product",
		Shape: "one phase; one feature, or two or three vertical slices of it", MaxPhases: 1},
	{ID: "release", Name: "Several features", When: "several capabilities delivered together in an existing product, or a fix and a feature asked together",
		Shape: "phases as needed, features grouped in epics; any fix keeps the bug fix rules"},
	{ID: "product", Name: "New product", When: "a new product, or a separate one, built from nothing",
		Shape: "a roadmap of phases, the first of which sets up the repository, toolchain, CI and guardrails (Bootstrap) when the repository is empty"},
	{ID: "refactor", Name: "Same behaviour", When: "what users see must not change: restructure, rename, upgrade, migrate, speed up, add tests or CI",
		Shape: "a constraint stating the behaviour that must stay, verified by test; features of kinds refactor, perf, test, build, ci, chore or docs; small safe steps",
		Kinds: []string{"refactor", "perf", "test", "build", "ci", "chore", "docs"}},
	{ID: "change", Name: "Change an approved plan", Route: true, When: "the words change something an approved plan already holds",
		Shape: "no new plan: 'agentready pcr open', change the items, 'agentready pcr propose'"},
	{ID: "adopt", Name: "Bring in plan documents", Route: true, When: "the person points to plan documents written elsewhere (Spec Kit, OpenSpec, requirement tables)",
		Shape: "'agentready adopt import', then plan the imported requirements in the shape that fits"},
	{ID: "investigate", Name: "Find out first", Route: true, When: "the person asks a question, or the right build depends on something nobody knows yet",
		Shape: "no plan: research with sources in analysis/research.md and a decision record ('agentready new adr') for the person to decide; then choose again"},
	{ID: "clarify", Name: "Ask what they want", Route: true, When: "the words name no goal a test could decide (\"make it better\")",
		Shape: "no plan yet: one question with three or four concrete options found while orienting; without an answer, investigate"},
}

// PlanWorkflows are the workflow identifiers a plan.yaml may name.
func PlanWorkflows() []string {
	var out []string
	for _, w := range Workflows {
		if !w.Route {
			out = append(out, w.ID)
		}
	}
	return out
}

// WorkflowByID returns the catalogue entry, or nil.
func WorkflowByID(id string) *Workflow {
	for i := range Workflows {
		if Workflows[i].ID == id {
			return &Workflows[i]
		}
	}
	return nil
}

// WorkflowLabel is the name a person reads: "Bug fix (bugfix)".
func WorkflowLabel(id string) string {
	if w := WorkflowByID(id); w != nil {
		return w.Name + " (" + w.ID + ")"
	}
	return id
}

// workflowReasonOK reports whether a reason fits on one card line.
func workflowReasonOK(r string) bool {
	return !strings.ContainsAny(r, "\r\n") && len([]rune(r)) <= MaxWorkflowReason
}
