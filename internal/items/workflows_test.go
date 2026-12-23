package items

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const planFile = "plans/AR-PLAN-0001-core/plan.yaml"

func withWorkflow(t *testing.T, workflow, reason string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "clean", filepath.FromSlash(planFile)))
	if err != nil {
		t.Fatal(err)
	}
	out, err := SetWorkflow(b, workflow, reason)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func diagRules(d []Diag) string {
	var out []string
	for _, x := range d {
		out = append(out, x.Rule)
	}
	return strings.Join(out, ",")
}

func TestSetWorkflowPlacesTheKeysAfterModeAndKeepsTheRest(t *testing.T) {
	text := withWorkflow(t, "bugfix", "the login page crashes on an empty password")
	if !strings.Contains(text, "mode: new\nworkflow: bugfix\nworkflow_reason: \"the login page crashes on an empty password\"\ngoal:") {
		t.Fatalf("the workflow keys are not right after mode:\n%s", text)
	}
	if !strings.Contains(text, "{epic: AR-EPIC-0001, title: Sessions, features: [AR-FEAT-0001]}") {
		t.Fatalf("the rest of the file changed:\n%s", text)
	}
	again, err := SetWorkflow([]byte(text), "feature", "a new screen after all")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(again), "workflow:") != 1 || !strings.Contains(string(again), "workflow: feature\nworkflow_reason: \"a new screen after all\"") {
		t.Fatalf("switching replaces in place:\n%s", again)
	}
	if d := lint(t, fixture(t, map[string]string{planFile: text}), Options{}); len(d) != 0 {
		t.Fatalf("a plan with a workflow lints clean: %s", diagRules(d))
	}
}

func TestLintRefusesARouteAnUnknownWorkflowAndAReasonTheCardCannotShow(t *testing.T) {
	cases := map[string]string{
		withWorkflow(t, "change", "a route"):                                              "ITM-ENUM",
		withWorkflow(t, "epic", "unknown"):                                                "ITM-ENUM",
		withWorkflow(t, "quick", strings.Repeat("x", 161)):                                "PLN-WORKFLOW",
		strings.Replace(withWorkflow(t, "quick", "r"), "workflow_reason: \"r\"\n", "", 1): "ITM-REQUIRED",
	}
	for text, rule := range cases {
		if got := diagRules(lint(t, fixture(t, map[string]string{planFile: text}), Options{})); got != rule {
			t.Errorf("%s for:\n%s\ngot %s", rule, text, got)
		}
	}
}

func TestEveryRouteAndShapeIsDescribed(t *testing.T) {
	seen := map[string]bool{}
	for _, w := range Workflows {
		if w.ID == "" || w.Name == "" || w.When == "" || w.Shape == "" || seen[w.ID] {
			t.Errorf("incomplete or repeated entry: %+v", w)
		}
		seen[w.ID] = true
	}
	if got := strings.Join(PlanWorkflows(), ","); got != "quick,bugfix,feature,release,product,refactor" {
		t.Fatalf("plan workflows: %s", got)
	}
}
