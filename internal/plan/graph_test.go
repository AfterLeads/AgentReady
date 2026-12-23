package plan_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/plan"
	"github.com/afterleads/agentready/internal/state"
)

// cyclic builds two plans that wait for each other and a phase whose own feature waits for the phase.
func cyclic() *items.Set {
	p1 := &items.Plan{ID: "AR-PLAN-0001", Workflow: "release", WorkflowReason: "test", DependsOn: []string{"AR-PLAN-0002"}, Meta: items.Meta{File: "plans/one/plan.yaml"},
		Roadmap: []items.Phase{{Phase: "AR-PHASE-0001", Epics: []items.Epic{{Epic: "AR-EPIC-0001", Features: []string{"AR-FEAT-0001"}}}}}}
	p2 := &items.Plan{ID: "AR-PLAN-0002", Workflow: "release", WorkflowReason: "test", DependsOn: []string{"AR-PLAN-0001"}, Meta: items.Meta{File: "plans/two/plan.yaml"}}
	return &items.Set{
		Plans:    map[string]*items.Plan{p1.ID: p1, p2.ID: p2},
		Phases:   map[string]string{"AR-PHASE-0001": p1.ID},
		Features: map[string]*items.Feature{"AR-FEAT-0001": {ID: "AR-FEAT-0001", Plan: p1.ID, DependsOn: []string{"AR-PHASE-0001"}, Meta: items.Meta{File: "plans/one/features/AR-FEAT-0001.md"}}},
		Tasks:    map[string]*items.Task{"AR-TASK-0001": {ID: "AR-TASK-0001", Feature: "AR-FEAT-0001", Plan: p1.ID}},
		Defined:  map[string]string{"AR-PLAN-0001": "", "AR-PLAN-0002": "", "AR-PHASE-0001": "", "AR-FEAT-0001": "", "AR-TASK-0001": ""},
	}
}

func TestCyclesThroughPlansAndPhasesNameTheirFile(t *testing.T) {
	s := cyclic()
	files := map[string]string{}
	for _, d := range plan.NewGraph(s).Validate() {
		if d.Rule == "GRF-CYCLE" {
			files[d.Item] = d.File
		}
	}
	if files["AR-PLAN-0001"] != "plans/one/plan.yaml" {
		t.Errorf("the plan cycle's file: %v", files)
	}
	if files["AR-FEAT-0001"] == "" && files["AR-PHASE-0001"] != "plans/one/plan.yaml" {
		t.Errorf("the phase cycle's file: %v", files)
	}
	g := plan.NewGraph(s)
	if !g.Reaches("AR-PLAN-0001", "AR-PLAN-0001") || g.Reaches("AR-TASK-0001", "AR-PLAN-0002") {
		t.Error("Reaches does not follow the edges, or walks forever in a cycle")
	}
}

func TestCheckLimitedToOnePlan(t *testing.T) {
	s := cyclic()
	all := plan.Check(s, &state.Snapshot{})
	one := plan.Check(s, &state.Snapshot{}, "AR-PLAN-0001")
	if len(all) == 0 || len(one) != len(all) {
		t.Fatalf("every finding belongs to AR-PLAN-0001: %d of %d", len(one), len(all))
	}
	// A task, a feature and a phase belong to their plan, so a check of the other plan shows none of them.
	if two := plan.Check(s, &state.Snapshot{}, "AR-PLAN-0002"); len(two) != 0 {
		t.Fatalf("findings of another plan leaked in: %+v", two)
	}
}

func TestAllowedFromNoStatusStartsAtDraft(t *testing.T) {
	if got, want := strings.Join(plan.Allowed(""), ","), strings.Join(plan.Allowed(plan.StatusDraft), ","); got != want || got == "" {
		t.Fatalf("Allowed(\"\") = %q, want %q", got, want)
	}
}
