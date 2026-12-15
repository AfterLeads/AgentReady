package trace_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/state"
	"github.com/afterleads/agentready/internal/trace"
)

// set builds a small vault: REQ-1 (two criteria, linked to a spec and a decision), REQ-2 depending on REQ-1,
// a feature and a task verifying AC-11, and a task citing the decision.
func set() *items.Set {
	r1 := &items.Requirement{ID: "AR-REQ-0001", Acceptance: []items.Criterion{{ID: "AR-AC-00011"}, {ID: "AR-AC-00012"}},
		Links: items.Links{Specs: []string{"AR-SPEC-0001"}, Decisions: []string{"AR-ADR-0001"}}}
	r2 := &items.Requirement{ID: "AR-REQ-0002", DependsOn: []string{"AR-REQ-0001"}, Acceptance: []items.Criterion{{ID: "AR-AC-00021"}}}
	return &items.Set{
		Requirements: map[string]*items.Requirement{r1.ID: r1, r2.ID: r2},
		Criteria: map[string]*items.CriterionRef{
			"AR-AC-00011": {Criterion: r1.Acceptance[0], Requirement: r1.ID},
			"AR-AC-00012": {Criterion: r1.Acceptance[1], Requirement: r1.ID},
			"AR-AC-00021": {Criterion: r2.Acceptance[0], Requirement: r2.ID}},
		Specs:    map[string]*items.Spec{"AR-SPEC-0001": {ID: "AR-SPEC-0001"}},
		ADRs:     map[string]*items.ADR{"AR-ADR-0001": {ID: "AR-ADR-0001"}},
		Features: map[string]*items.Feature{"AR-FEAT-0001": {ID: "AR-FEAT-0001", Plan: "AR-PLAN-0001", Acceptance: []string{"AR-AC-00011"}}},
		Tasks: map[string]*items.Task{
			"AR-TASK-0001": {ID: "AR-TASK-0001", Feature: "AR-FEAT-0001", Acceptance: []string{"AR-AC-00011"}},
			"AR-TASK-0002": {ID: "AR-TASK-0002", Feature: "AR-FEAT-0009", Cites: []string{"AR-ADR-0001"}}},
		Aliases: map[string]string{"sign-in": "AR-REQ-0001"},
	}
}

func TestImpactOfASingleCriterionLeavesItsSiblings(t *testing.T) {
	im := trace.ImpactOf(set(), &state.Snapshot{}, []string{"AR-AC-00011"})
	// AR-AC-00021 comes in through AR-REQ-0002, which depends on the changed requirement; the sibling AR-AC-00012 does not.
	if !reflect.DeepEqual(im.Criteria, []string{"AR-AC-00011", "AR-AC-00021"}) {
		t.Fatalf("criteria %v: naming one criterion pulled in its siblings", im.Criteria)
	}
	if !reflect.DeepEqual(im.Requirements, []string{"AR-REQ-0001", "AR-REQ-0002"}) || !reflect.DeepEqual(im.Specs, []string{"AR-SPEC-0001"}) {
		t.Fatalf("requirements %v specs %v", im.Requirements, im.Specs)
	}
	if !reflect.DeepEqual(im.Tasks, []string{"AR-TASK-0001"}) || !reflect.DeepEqual(im.Features, []string{"AR-FEAT-0001"}) {
		t.Fatalf("features %v tasks %v", im.Features, im.Tasks)
	}
}

func TestImpactOfADecisionReachesCitersAndDependents(t *testing.T) {
	im := trace.ImpactOf(set(), &state.Snapshot{}, []string{"AR-ADR-0001", "nope"})
	for _, want := range []string{"AR-REQ-0001", "AR-REQ-0002"} {
		if !contains(im.Requirements, want) {
			t.Errorf("requirements %v lack %s", im.Requirements, want)
		}
	}
	if !contains(im.Tasks, "AR-TASK-0002") || !contains(im.Criteria, "AR-AC-00021") {
		t.Errorf("tasks %v criteria %v", im.Tasks, im.Criteria)
	}
	if !reflect.DeepEqual(im.Unknown, []string{"nope"}) || !strings.Contains(trace.FormatImpact(im), "unknown: nope") {
		t.Errorf("unknown %v", im.Unknown)
	}
	spec := trace.ImpactOf(set(), &state.Snapshot{}, []string{"AR-SPEC-0001"})
	if !contains(spec.Specs, "AR-SPEC-0001") || !contains(spec.Requirements, "AR-REQ-0001") {
		t.Errorf("a specification's impact: %+v", spec)
	}
	alias := trace.ImpactOf(set(), &state.Snapshot{}, []string{" sign-in "})
	if !reflect.DeepEqual(alias.Items, []string{"AR-REQ-0001"}) {
		t.Errorf("an alias did not resolve: %v", alias.Items)
	}
}

func contains(l []string, x string) bool {
	for _, y := range l {
		if y == x {
			return true
		}
	}
	return false
}
