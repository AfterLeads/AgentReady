package plan_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/plan"
	"github.com/afterleads/agentready/internal/state"
)

// shaped builds a plan of the given workflow with phases and features of the given kinds.
func shaped(workflow string, phases int, kinds ...string) *items.Set {
	p := &items.Plan{ID: "AR-PLAN-0001", Mode: "existing", Workflow: workflow, WorkflowReason: "test", Meta: items.Meta{File: "plans/one/plan.yaml"}}
	s := &items.Set{Plans: map[string]*items.Plan{p.ID: p}, Features: map[string]*items.Feature{}, Tasks: map[string]*items.Task{},
		Requirements: map[string]*items.Requirement{}, Criteria: map[string]*items.CriterionRef{}, Phases: map[string]string{}}
	for i := 0; i < phases; i++ {
		id := "AR-PHASE-000" + string(rune('1'+i))
		p.Roadmap = append(p.Roadmap, items.Phase{Phase: id, Title: "P", ExitCriteria: []string{"x"}})
		s.Phases[id] = p.ID
	}
	s.Criteria["AR-AC-0001"] = &items.CriterionRef{Criterion: items.Criterion{ID: "AR-AC-0001", Verify: items.Verify{Method: "test"}}}
	for i, k := range kinds {
		id := "AR-FEAT-000" + string(rune('1'+i))
		s.Features[id] = &items.Feature{ID: id, Kind: k, Plan: p.ID, Phase: "AR-PHASE-0001", Acceptance: []string{"AR-AC-0001"}, Meta: items.Meta{File: "f.md"}}
	}
	return s
}

func shapeRules(d []items.Diag, sev string) string {
	var out []string
	for _, x := range d {
		if strings.HasPrefix(x.Rule, "PLC-09") || strings.HasPrefix(x.Rule, "PLC-10") || strings.HasPrefix(x.Rule, "PLC-11") {
			if sev == "" || x.Severity == sev {
				out = append(out, x.Rule)
			}
		}
	}
	return strings.Join(out, ",")
}

func TestWorkflowShapeRefusesOnlyContradictions(t *testing.T) {
	cases := []struct {
		name, workflow string
		phases         int
		kinds          []string
		errors, warns  string
	}{
		{"quick fits", "quick", 1, []string{"feat"}, "", ""},
		{"quick with two features", "quick", 1, []string{"feat", "feat"}, "PLC-09", ""},
		{"quick with two phases", "quick", 2, []string{"feat"}, "PLC-09", ""},
		{"bugfix fits", "bugfix", 1, []string{"fix"}, "", ""},
		{"bugfix with a feature", "bugfix", 1, []string{"fix", "feat"}, "PLC-09", ""},
		{"feature in slices", "feature", 1, []string{"feat", "feat", "feat"}, "", ""},
		{"feature too wide", "feature", 1, []string{"feat", "feat", "feat", "feat"}, "", "PLC-10"},
		{"feature over phases", "feature", 2, []string{"feat"}, "PLC-09", ""},
		{"release with one feature", "release", 1, []string{"feat"}, "", "PLC-10"},
		{"release mixing a fix", "release", 3, []string{"fix", "feat"}, "", ""},
		{"product on existing code", "product", 3, []string{"feat", "feat"}, "", "PLC-10"},
		{"refactor fits", "refactor", 2, []string{"refactor", "perf", "test"}, "", ""},
		{"refactor adding a feature", "refactor", 1, []string{"refactor", "feat"}, "PLC-09", ""},
	}
	for _, c := range cases {
		d := plan.Check(shaped(c.workflow, c.phases, c.kinds...), &state.Snapshot{})
		if got := shapeRules(d, items.Error); got != c.errors {
			t.Errorf("%s: errors %q, want %q (%+v)", c.name, got, c.errors, d)
		}
		if got := shapeRules(d, items.Warn); got != c.warns {
			t.Errorf("%s: warnings %q, want %q (%+v)", c.name, got, c.warns, d)
		}
	}
}

func TestPlanWithoutWorkflowCannotBeProposedButApprovedOnesKeepWorking(t *testing.T) {
	s := shaped("", 1, "feat")
	if got := shapeRules(plan.Check(s, &state.Snapshot{}), items.Error); got != "PLC-11" {
		t.Fatalf("a plan not yet approved must name its workflow: %q", got)
	}
	approved := &state.Snapshot{Plans: map[string]*state.Plan{"AR-PLAN-0001": {ID: "AR-PLAN-0001", Baseline: 1}}}
	if got := shapeRules(plan.Check(s, approved), items.Error); got != "" {
		t.Fatalf("an approved plan from before workflows is not blocked: %q", got)
	}
	if got := shapeRules(plan.Check(s, approved), items.Warn); got != "PLC-11" {
		t.Fatalf("an approved plan without workflow is still named: %q", got)
	}
}

func TestOutgrownApprovedPlanSwitchesInsideAChangeRequest(t *testing.T) {
	s := shaped("quick", 1, "feat", "feat")
	approved := &state.Snapshot{Plans: map[string]*state.Plan{"AR-PLAN-0001": {ID: "AR-PLAN-0001", Baseline: 1}}}
	for _, d := range plan.Check(s, approved) {
		if d.Rule == "PLC-09" && !strings.Contains(d.Message, "pcr open") {
			t.Fatalf("an approved plan switches its workflow only through a change request: %s", d.Message)
		}
	}
}

func TestAFixWithoutATestedCriterionIsNamedInEveryWorkflow(t *testing.T) {
	s := shaped("release", 1, "fix", "feat")
	s.Criteria["AR-AC-0001"].Verify.Method = "manual"
	found := false
	for _, d := range plan.Check(s, &state.Snapshot{}) {
		if d.Rule == "PLC-10" && strings.Contains(d.Message, "AR-FEAT-0001 is a fix") {
			found = true
		}
	}
	if !found {
		t.Fatal("a fix without a criterion verified by test is not named")
	}
}
