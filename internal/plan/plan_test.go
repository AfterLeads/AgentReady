package plan_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/plan"
	"github.com/afterleads/agentready/internal/state"
)

const reqs = `---
id: AR-REQ-0001
kind: functional
title: Sessions
statement: "The system shall limit sessions."
priority: must
status: approved
source: {type: user}
acceptance:
  - {id: AR-AC-0001, text: "one", verify: {method: test, level: unit}}
  - {id: AR-AC-0002, text: "two", verify: {method: test, level: unit}}
  - {id: AR-AC-0003, text: "three", verify: {method: test, level: unit}}
  - {id: AR-AC-0004, text: "four", verify: {method: test, level: unit}}
---
`

// fixture writes a vault with one plan of two phases. features maps a feature id to extra frontmatter lines;
// tasks maps a task id to "feature|extra lines".
type fx struct {
	roadmap  string
	features map[string]string
	tasks    map[string]string
	extra    map[string]string
}

func load(t *testing.T, f fx) *items.Set {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, text string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("specs/requirements/AR-REQ-0001.md", reqs)
	pd := "plans/AR-PLAN-0001-core/"
	write(pd+"plan.yaml", "id: AR-PLAN-0001\ntitle: Core\nmode: new\ngoal: g\npriority: 1\nroadmap:\n"+f.roadmap)
	for id, extra := range f.features {
		write(pd+"features/"+id+".md", "---\nid: "+id+"\ntitle: F "+id+"\nkind: feat\nbranch: feat/"+strings.ToLower(id)+
			"\nrequirements: [AR-REQ-0001]\nrisk: low\nhuman_test: {none: \"unit only\"}\n"+extra+"---\n")
	}
	for id, spec := range f.tasks {
		feature, extra, _ := strings.Cut(spec, "|")
		write(pd+"tasks/"+id+".md", "---\nid: "+id+"\nfeature: "+feature+"\ntitle: T "+id+
			"\nsteps: [{id: S1, text: do}]\ngates: [unit]\n"+extra+"---\n")
	}
	for rel, text := range f.extra {
		write(rel, text)
	}
	s, err := items.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const twoPhases = `  - phase: AR-PHASE-0001
    title: One
    exit_criteria: ["x"]
    epics: [{epic: AR-EPIC-0001, title: E, features: [AR-FEAT-0001, AR-FEAT-0002]}]
  - phase: AR-PHASE-0002
    title: Two
    exit_criteria: ["y"]
    epics: [{epic: AR-EPIC-0002, title: E2, features: [AR-FEAT-0003]}]
`

func approved() *state.Snapshot {
	s := state.New()
	s.Plans["AR-PLAN-0001"] = &state.Plan{ID: "AR-PLAN-0001", Status: "approved", Revision: 1}
	return s
}

func rules(d []items.Diag) string {
	var b strings.Builder
	for _, x := range d {
		b.WriteString(x.Rule + " " + x.Item + ": " + x.Message + "\n")
	}
	return b.String()
}

func TestAR_AC_02101_CyclesMissingReferencesAndOrderedNext(t *testing.T) {
	s := load(t, fx{roadmap: twoPhases,
		features: map[string]string{
			"AR-FEAT-0001": "acceptance: [AR-AC-0001]\nscope: [\"a/**\"]\n",
			"AR-FEAT-0002": "acceptance: [AR-AC-0002]\nscope: [\"b/**\"]\n",
			"AR-FEAT-0003": "acceptance: [AR-AC-0003]\nscope: [\"c/**\"]\n",
		},
		tasks: map[string]string{
			"AR-TASK-0001": "AR-FEAT-0001|acceptance: [AR-AC-0001]\nscope: {paths: [\"a/x/**\"]}\ndepends_on: [AR-TASK-0002]\n",
			"AR-TASK-0002": "AR-FEAT-0001|acceptance: [AR-AC-0001]\nscope: {paths: [\"a/y/**\"]}\ndepends_on: [AR-TASK-0001]\n",
			"AR-TASK-0003": "AR-FEAT-0002|acceptance: [AR-AC-0002]\nscope: {paths: [\"b/**\"]}\ndepends_on: [AR-TASK-0099]\n",
		}})
	d := plan.NewGraph(s).Validate()
	got := rules(d)
	if !strings.Contains(got, "GRF-CYCLE") || !strings.Contains(got, "AR-TASK-0001 → AR-TASK-0002 → AR-TASK-0001") {
		t.Fatalf("the cycle must be named:\n%s", got)
	}
	if !strings.Contains(got, "GRF-REF AR-TASK-0003") || !strings.Contains(got, "AR-TASK-0099") {
		t.Fatalf("the missing reference must be reported:\n%s", got)
	}

	// Without the cycle and the dangling reference, next orders by roadmap and explains the rest.
	s = load(t, fx{roadmap: twoPhases,
		features: map[string]string{
			"AR-FEAT-0001": "acceptance: [AR-AC-0001]\nscope: [\"a/**\"]\n",
			"AR-FEAT-0002": "acceptance: [AR-AC-0002]\nscope: [\"b/**\"]\n",
			"AR-FEAT-0003": "acceptance: [AR-AC-0003]\nscope: [\"c/**\"]\n",
		},
		tasks: map[string]string{
			"AR-TASK-0001": "AR-FEAT-0001|acceptance: [AR-AC-0001]\nscope: {paths: [\"a/**\"]}\ndepends_on: [AR-TASK-0002]\n",
			"AR-TASK-0002": "AR-FEAT-0001|acceptance: [AR-AC-0001]\nscope: {paths: [\"a/**\"]}\n",
			"AR-TASK-0003": "AR-FEAT-0002|acceptance: [AR-AC-0002]\nscope: {paths: [\"b/**\"]}\n",
			"AR-TASK-0004": "AR-FEAT-0003|acceptance: [AR-AC-0003]\n",
		},
		extra: map[string]string{"specs/registers/questions.yaml": "- {id: AR-Q-0001, question: \"which?\", status: open, blocks: [AR-FEAT-0002]}\n"}})
	if d := plan.NewGraph(s).Validate(); len(d) != 0 {
		t.Fatalf("unexpected graph problems:\n%s", rules(d))
	}
	res := plan.Next(s, approved(), "", 0)
	if len(res.Ready) != 1 || res.Ready[0].Task != "AR-TASK-0002" {
		t.Fatalf("ready order: %+v", res.Ready)
	}
	if res.Ready[0].Do[0] != "agentready feature start AR-FEAT-0001" {
		t.Fatalf("a feature that has not started is started first: %v", res.Ready[0].Do)
	}
	reasons := map[string]string{}
	for _, u := range res.Waiting {
		reasons[u.Task] = strings.Join(u.Reasons, "; ")
	}
	if !strings.Contains(reasons["AR-TASK-0001"], "R2 waits for AR-TASK-0002") {
		t.Fatalf("dependency reason: %q", reasons["AR-TASK-0001"])
	}
	if !strings.Contains(reasons["AR-TASK-0003"], "R4 open question AR-Q-0001 blocks AR-FEAT-0002") {
		t.Fatalf("question reason: %q", reasons["AR-TASK-0003"])
	}
	if !strings.Contains(reasons["AR-TASK-0004"], "R6 no scope paths") {
		t.Fatalf("scope reason: %q", reasons["AR-TASK-0004"])
	}
	if len(res.Waiting) != 3 || res.Waiting[0].Task != "AR-TASK-0001" || res.Waiting[2].Task != "AR-TASK-0004" {
		t.Fatalf("waiting tasks follow the roadmap order: %+v", res.Waiting)
	}
	res = plan.Next(s, state.New(), "", 0)
	if len(res.Ready) != 0 || !strings.Contains(strings.Join(res.Awaiting, "\n"), "AR-PLAN-0001 is not proposed") {
		t.Fatalf("an unapproved plan has no ready work: %+v", res)
	}
	for _, u := range res.Waiting {
		if !strings.Contains(u.Reasons[0], "R1 plan AR-PLAN-0001 is draft") {
			t.Fatalf("R1 must be named: %v", u.Reasons)
		}
	}
}

func TestAR_AC_02102_FeatureWaitsForItsPhaseDependency(t *testing.T) {
	f := fx{roadmap: twoPhases,
		features: map[string]string{
			"AR-FEAT-0001": "acceptance: [AR-AC-0001]\nscope: [\"a/**\"]\n",
			"AR-FEAT-0002": "acceptance: [AR-AC-0002]\nscope: [\"b/**\"]\n",
			"AR-FEAT-0003": "acceptance: [AR-AC-0003]\nscope: [\"c/**\"]\ndepends_on: [AR-PHASE-0001]\n",
		},
		tasks: map[string]string{
			"AR-TASK-0001": "AR-FEAT-0003|acceptance: [AR-AC-0003]\nscope: {paths: [\"c/**\"]}\n",
		}}
	s := load(t, f)
	snap := approved()
	res := plan.Next(s, snap, "", 0)
	if len(res.Ready) != 0 || len(res.Waiting) != 1 || !strings.Contains(strings.Join(res.Waiting[0].Reasons, ";"), "phase AR-PHASE-0001 to be closed") {
		t.Fatalf("the open phase must be named: %+v", res)
	}
	snap.Phases["AR-PHASE-0001"] = &state.Phase{ID: "AR-PHASE-0001", Status: "closed"}
	if res := plan.Next(s, snap, "", 0); len(res.Ready) != 1 || res.Ready[0].Task != "AR-TASK-0001" {
		t.Fatalf("ready after the phase closed: %+v", res)
	}
	// A feature that depends on its own phase is a cycle.
	f.features["AR-FEAT-0001"] = "acceptance: [AR-AC-0001]\nscope: [\"a/**\"]\ndepends_on: [AR-PHASE-0001]\n"
	got := rules(plan.NewGraph(load(t, f)).Validate())
	if !strings.Contains(got, "GRF-CYCLE") || !strings.Contains(got, "AR-FEAT-0001") || !strings.Contains(got, "AR-PHASE-0001") {
		t.Fatalf("own-phase dependency must be a cycle:\n%s", got)
	}
}

func TestAR_AC_02111_ParallelUnitsAreIndependentAndOverlapsReported(t *testing.T) {
	road := `  - phase: AR-PHASE-0001
    title: One
    exit_criteria: ["x"]
    epics: [{epic: AR-EPIC-0001, title: E, features: [AR-FEAT-0001, AR-FEAT-0002, AR-FEAT-0003, AR-FEAT-0004]}]
`
	s := load(t, fx{roadmap: road,
		features: map[string]string{
			"AR-FEAT-0001": "acceptance: [AR-AC-0001]\nscope: [\"api/**\"]\n",
			"AR-FEAT-0002": "acceptance: [AR-AC-0002]\nscope: [\"api/users/**\"]\n",
			"AR-FEAT-0003": "acceptance: [AR-AC-0003]\nscope: [\"web/**\"]\n",
			"AR-FEAT-0004": "acceptance: [AR-AC-0004]\nscope: [\"docs/**\"]\n",
		},
		tasks: map[string]string{
			"AR-TASK-0001": "AR-FEAT-0001|acceptance: [AR-AC-0001]\nscope: {paths: [\"api/**\"]}\n",
			"AR-TASK-0002": "AR-FEAT-0002|acceptance: [AR-AC-0002]\nscope: {paths: [\"api/users/**\"]}\n",
			"AR-TASK-0003": "AR-FEAT-0003|acceptance: [AR-AC-0003]\nscope: {paths: [\"web/**\"]}\n",
			"AR-TASK-0004": "AR-FEAT-0004|acceptance: [AR-AC-0004]\nscope: {paths: [\"docs/**\"]}\n",
		}})
	res := plan.Next(s, approved(), "", 3)
	if len(res.Parallel) != 3 {
		t.Fatalf("three units expected: %+v", res.Parallel)
	}
	seen := map[string]bool{}
	for _, u := range res.Parallel {
		seen[u.Feature] = true
	}
	if seen["AR-FEAT-0002"] || !seen["AR-FEAT-0001"] || !seen["AR-FEAT-0003"] || !seen["AR-FEAT-0004"] {
		t.Fatalf("the overlapping feature must be kept apart: %+v", res.Parallel)
	}
	if len(res.Overlaps) != 1 || res.Overlaps[0].B != "AR-FEAT-0002" || res.Overlaps[0].Path == "" {
		t.Fatalf("overlap report: %+v", res.Overlaps)
	}
	for i, a := range res.Parallel {
		for _, b := range res.Parallel[i+1:] {
			if p := plan.Overlap(s.Features[a.Feature].Scope, s.Features[b.Feature].Scope); p != "" {
				t.Fatalf("%s and %s overlap at %s", a.Feature, b.Feature, p)
			}
		}
	}
	// A dependency path keeps units apart too.
	s.Features["AR-FEAT-0003"].DependsOn = []string{"AR-FEAT-0004"}
	g := plan.NewGraph(s)
	if !g.Reaches("AR-FEAT-0003", "AR-FEAT-0004") {
		t.Fatal("reachability")
	}
}

func TestOverlap(t *testing.T) {
	for _, c := range []struct {
		a, b []string
		want bool
	}{
		{[]string{"api/**"}, []string{"api/users/**"}, true},
		{[]string{"api/**"}, []string{"web/**"}, false},
		{[]string{"api/x.go"}, []string{"api/x.go"}, true},
		{[]string{"api/x.go"}, []string{"api/y.go"}, false},
		{[]string{"**/*.go"}, []string{"web/**"}, true},
	} {
		if got := plan.Overlap(c.a, c.b) != ""; got != c.want {
			t.Errorf("Overlap(%v, %v) = %v", c.a, c.b, got)
		}
	}
}

func TestPlanLifecycleTransitions(t *testing.T) {
	for _, c := range []struct {
		from, to string
		ok       bool
	}{
		{"", plan.StatusProposed, true}, {plan.StatusDraft, plan.StatusApproved, false}, {plan.StatusProposed, plan.StatusApproved, true},
		{plan.StatusProposed, plan.StatusDraft, true}, {plan.StatusApproved, plan.StatusActive, true}, {plan.StatusActive, plan.StatusPaused, true},
		{plan.StatusPaused, plan.StatusActive, true}, {plan.StatusActive, plan.StatusCompleted, true}, {plan.StatusCompleted, plan.StatusActive, false},
		{plan.StatusCancelled, plan.StatusDraft, false}, {plan.StatusApproved, plan.StatusDraft, false},
	} {
		if got := plan.CanTransition(c.from, c.to); got != c.ok {
			t.Errorf("%q -> %q: %v", c.from, c.to, got)
		}
	}
	if !plan.Working(plan.StatusApproved) || !plan.Working(plan.StatusActive) || plan.Working(plan.StatusPaused) {
		t.Fatal("work happens under an approved or active plan only")
	}
	d := plan.Compare(map[string]string{"a": "1", "b": "2"}, map[string]string{"b": "3", "c": "4"})
	if strings.Join(d.Added, ",") != "c" || strings.Join(d.Removed, ",") != "a" || strings.Join(d.Changed, ",") != "b" || d.Empty() {
		t.Fatalf("compare: %+v", d)
	}
	if plan.RevisionTag("AR-PLAN-0001", 3) != "plan/AR-PLAN-0001/r0003" {
		t.Fatal(plan.RevisionTag("AR-PLAN-0001", 3))
	}
}

// TestUnapprovedRequirementOfAFeatureIsReported: a requirement a feature closes that is still draft or proposed is
// reported (PLC-08, a warning), because its tasks never become ready and, once the revision is approved, the
// requirement changes only through a change request. An approved one is not reported.
func TestUnapprovedRequirementOfAFeatureIsReported(t *testing.T) {
	feature := map[string]string{"AR-FEAT-0001": "acceptance: [AR-AC-0001]\nscope: [\"a/**\"]\n"}
	tasks := map[string]string{"AR-TASK-0001": "AR-FEAT-0001|acceptance: [AR-AC-0001]\nscope: {paths: [\"a/**\"]}\n"}
	one := "  - phase: AR-PHASE-0001\n    title: One\n    exit_criteria: [\"x\"]\n    epics: [{epic: AR-EPIC-0001, title: E, features: [AR-FEAT-0001]}]\n"
	if got := rules(plan.Check(load(t, fx{roadmap: one, features: feature, tasks: tasks}), approved())); strings.Contains(got, "PLC-08") {
		t.Fatalf("an approved requirement is not reported:\n%s", got)
	}
	for _, status := range []string{"draft", "proposed"} {
		s := load(t, fx{roadmap: one, features: feature, tasks: tasks,
			extra: map[string]string{"specs/requirements/AR-REQ-0001.md": strings.Replace(reqs, "status: approved", "status: "+status, 1)}})
		d := plan.Check(s, approved())
		got := rules(d)
		if !strings.Contains(got, "PLC-08 AR-REQ-0001: AR-REQ-0001 is "+status+" but AR-FEAT-0001 closes it") {
			t.Fatalf("%s requirement:\n%s", status, got)
		}
		for _, x := range d {
			if x.Rule == "PLC-08" && x.Severity != items.Warn {
				t.Fatalf("PLC-08 is a warning: %+v", x)
			}
		}
	}
}
