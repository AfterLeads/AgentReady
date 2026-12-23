package cli_test

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// laterPhase adds a second phase to the project's plan with one feature planned to feature level only.
func laterPhase(t *testing.T, p *project) (phase, feat string) {
	t.Helper()
	r := p.r
	phase, _ = created(t, r.Must(t, "new", "phase", "--plan", p.plan, "--title", "Exports", "--exit", "Sessions export to CSV.", "--json"))
	epic, _ := created(t, r.Must(t, "new", "epic", "--phase", phase, "--title", "Exports", "--json"))
	feat, featFile := created(t, r.Must(t, "new", "feature", "--epic", epic, "--title", "Export sessions", "--json"))
	fill(t, p.dir, featFile, "requirements", "["+p.req+"]")
	fill(t, p.dir, featFile, "acceptance", "["+p.ac+"]")
	fill(t, p.dir, featFile, "scope", `["internal/export/**"]`)
	fill(t, p.dir, featFile, "human_test", `{none: "covered by the integration test"}`)
	return phase, feat
}

// writeTask writes a task of feat covering the project's criterion.
func writeTask(t *testing.T, p *project, feat, title string) string {
	t.Helper()
	id, file := created(t, p.r.Must(t, "new", "task", "--feature", feat, "--title", title, "--json"))
	fill(t, p.dir, file, "acceptance", "["+p.ac+"]")
	fill(t, p.dir, file, "scope", `{paths: ["internal/export/**"], max_files: 12, max_lines: 400}`)
	return id
}

func TestAR_AC_02091_ElaborationThatOnlyAddsTasksIsAcceptedAutomatically(t *testing.T) {
	p := newProject(t, false)
	phase, feat := laterPhase(t, p)
	p.r.Must(t, "plan", "propose", "--reason", "phase 2 at feature level")
	testkit.ApprovePlan(t, p.dir, p.clock, p.plan)

	if res := p.r.Run("plan", "elaborate", phase); res.Code != 1 || !strings.Contains(res.Stderr, "AR-E0849") {
		t.Fatalf("nothing written yet: %d %s", res.Code, res.Stderr)
	}
	task := writeTask(t, p, feat, "Write the export")
	d := data(t, p.r.Must(t, "plan", "elaborate", phase, "--json"))
	if d["accepted"] != true || d["revision"].(float64) != 2 {
		t.Fatalf("tasks only: accepted as revision 2: %v", d)
	}
	if b, _ := json.Marshal(d["tasks"]); string(b) != `["`+task+`"]` {
		t.Fatalf("the tasks it adds: %s", b)
	}
	st := data(t, p.r.Must(t, "plan", "status", p.plan, "--json"))
	if b, _ := json.Marshal(st); !strings.Contains(string(b), `"baseline":2`) || strings.Contains(string(b), task+".md") && strings.Contains(string(b), `"drift":["`) {
		t.Fatalf("revision 2 is the baseline without drift: %s", b)
	}
	if out := p.r.Must(t, "log", "show", "--type", "plan.elaborated").Stdout; !strings.Contains(out, phase) {
		t.Fatalf("the elaboration is an event: %s", out)
	}

	// A task plus a changed requirement is a change request that needs approval.
	writeTask(t, p, feat, "Document the export")
	fill(t, p.dir, p.reqFile, "statement", "The system shall let a user sign in and export sessions.")
	d = data(t, p.r.Must(t, "plan", "elaborate", phase, "--json"))
	why, _ := json.Marshal(d["why_review"])
	if d["accepted"] != false || !strings.Contains(string(why), p.reqFile+" is changed") || d["change_request"] == nil {
		t.Fatalf("a changed requirement needs approval: %v", d)
	}
	pcr := d["change_request"].(map[string]any)["change"].(map[string]any)["id"].(string)
	if st := data(t, p.r.Run("plan", "status", p.plan, "--json")); st["change_request"] != pcr {
		t.Fatalf("the plan is under change: %v", st["change_request"])
	}
	p.r.Must(t, "pcr", "cancel", pcr, "--reason", "split it")

	// With elaboration_approval: human every elaboration is a change request.
	setConfigLine(t, p.dir, `elaboration_approval: auto`, "elaboration_approval: human")
	writeTask(t, p, feat, "Document the export")
	d = data(t, p.r.Must(t, "plan", "elaborate", phase, "--json"))
	if why, _ := json.Marshal(d["why_review"]); d["accepted"] != false || !strings.Contains(string(why), "elaboration_approval is human") {
		t.Fatalf("human approval: %v", d)
	}
}

func TestAR_AC_02171_PlanningStagesAreEventsAndResumeNamesTheNextStage(t *testing.T) {
	p := newProject(t, false)
	if res := p.r.Run("plan", "stage", "design", "--plan", p.plan); res.Code != 2 || !strings.Contains(res.Stderr, "AR-E0850") {
		t.Fatalf("unknown stage: %d %s", res.Code, res.Stderr)
	}
	p.r.Must(t, "plan", "stage", "orient", "--plan", p.plan)
	d := data(t, p.r.Must(t, "plan", "stage", "clarify", "--plan", p.plan, "--note", "3 questions answered", "--json"))
	if d["next"] != "research" {
		t.Fatalf("after clarify: %v", d)
	}
	// The session is interrupted here; resume names the next planning stage.
	res := p.r.Must(t, "resume", "--json")
	rep := data(t, res)
	pl, _ := json.Marshal(rep["planning"])
	if !strings.Contains(string(pl), `"next":"research"`) || !strings.Contains(string(pl), `"completed":["orient","clarify"]`) {
		t.Fatalf("resume reports the planning progress: %s", pl)
	}
	if !strings.Contains(rep["recommend"].(string), "stage 4 (research)") {
		t.Fatalf("recommendation: %v", rep["recommend"])
	}
	if out := p.r.Must(t, "log", "show", "--type", "plan.stage.completed").Stdout; strings.Count(out, p.plan) < 2 {
		t.Fatalf("each stage is an event: %s", out)
	}
	// An approved plan has finished planning.
	p.r.Must(t, "plan", "propose", "--reason", "complete")
	testkit.ApprovePlan(t, p.dir, p.clock, p.plan)
	if pl, _ := json.Marshal(data(t, p.r.Must(t, "resume", "--json"))["planning"]); string(pl) != "[]" {
		t.Fatalf("no planning left: %s", pl)
	}
}

func TestAR_AC_02022_AFeatureWaitsForAFeatureOfAnotherPlanOverTheSharedSpecifications(t *testing.T) {
	p := newMergeProject(t)
	r := p.impl
	plan2, plan2File := created(t, r.Must(t, "new", "plan", "--mode", "new", "--title", "Version 2", "--goal", "Exports", "--workflow", "release", "--reason", "exports for the product", "--json"))
	epic := regexp.MustCompile(`AR-EPIC-\d+`).FindString(vaultFile(t, p.dir, plan2File))
	feat, featFile := created(t, r.Must(t, "new", "feature", "--epic", epic, "--title", "Export sessions", "--json"))
	fill(t, p.dir, featFile, "requirements", "["+p.req+"]")
	fill(t, p.dir, featFile, "acceptance", "["+p.ac+"]")
	fill(t, p.dir, featFile, "scope", `["internal/export/**"]`)
	fill(t, p.dir, featFile, "human_test", `{none: "covered by the integration test"}`)
	fill(t, p.dir, featFile, "depends_on", "["+p.feat+"]")
	task := writeTask(t, p.project, feat, "Write the export")
	rev := data(t, r.Must(t, "plan", "propose", plan2, "--reason", "exports", "--json"))["manifest"].(map[string]any)
	testkit.ApprovePlan(t, p.dir, p.clock, plan2)

	// Both plans rest on the same specification baseline: the requirement file has one hash in both manifests.
	b1 := vaultFile(t, p.dir, path.Dir(p.planFile)+"/revisions/r0001.json")
	h2 := rev["items"].(map[string]any)[p.reqFile].(string)
	if !strings.Contains(b1, h2) {
		t.Fatalf("plan 2 resolves %s from the shared specification baseline (%s): %s", p.req, h2, b1)
	}

	wait := "R2 waits for " + p.feat + " to be merged"
	if out := r.Run("task", "start", task).Stdout; !strings.Contains(out, wait) {
		t.Fatalf("before the merge: %s", out)
	}
	r.Must(t, "merge", p.feat)
	if out := r.Run("task", "start", task).Stdout; strings.Contains(out, wait) {
		t.Fatalf("after the merge the dependency is met: %s", out)
	}
}
