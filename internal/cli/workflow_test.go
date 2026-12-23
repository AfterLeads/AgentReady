package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// suggest runs plan suggest and returns the pick, the question and the alternatives.
func suggest(t *testing.T, r *testkit.Runner, words string, signals ...string) (string, string, []any) {
	t.Helper()
	args := []string{"plan", "suggest", words, "--json"}
	for _, s := range signals {
		args = append(args, "--signal", s)
	}
	v := data(t, r.Must(t, args...))
	ask, _ := v["ask"].(string)
	return v["pick"].(string), ask, v["also"].([]any)
}

// TestPlanSuggestPicksAWorkflowFromWhatThePersonSaid: the agent reads the words in any language and passes signals;
// the engine adds the project's facts and applies the rules in order, asking one question only when two are close.
func TestPlanSuggestPicksAWorkflowFromWhatThePersonSaid(t *testing.T) {
	testkit.Isolate(t)
	empty := &testkit.Runner{Dir: t.TempDir()}
	empty.Must(t, "init")
	if pick, _, _ := suggest(t, empty, "عايز أعمل تطبيق لحجز مواعيد الدكتور", "new-product"); pick != "product" {
		t.Fatalf("a new product in an empty project: %s", pick)
	}
	if pick, _, _ := suggest(t, empty, "a todo list", "new-capability"); pick != "product" {
		t.Fatalf("the first capability of an empty project sets it up: %s", pick)
	}

	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	cases := []struct {
		words   string
		signals []string
		pick    string
		asks    bool
	}{
		{"the login page crashes when the password is empty", []string{"wrong-behaviour"}, "bugfix", false},
		{"fix the typo in the footer", []string{"small"}, "quick", false},
		{"add dark mode", []string{"new-capability"}, "feature", false},
		{"ضيف زرار تصدير PDF في صفحة الفواتير", []string{"new-capability", "small"}, "quick", false},
		{"teams, billing and an admin panel", []string{"several"}, "release", false},
		{"the totals are wrong and add CSV export", []string{"wrong-behaviour", "new-capability"}, "release", false},
		{"move us from MySQL to Postgres", []string{"same-behaviour"}, "refactor", false},
		{"should we use Stripe or Paddle?", []string{"question"}, "investigate", false},
		{"make it better", []string{"vague"}, "clarify", false},
		{"build v2 as a whole new app", []string{"new-product"}, "release", true},
		{"something about the app", nil, "feature", true},
	}
	for _, c := range cases {
		pick, ask, _ := suggest(t, r, c.words, c.signals...)
		if pick != c.pick || (ask != "") != c.asks {
			t.Errorf("%q %v: got %s (ask %q), want %s (asks %v)", c.words, c.signals, pick, ask, c.pick, c.asks)
		}
	}
	// Nothing approved yet: a change request is not the route, the next rule decides.
	if pick, _, _ := suggest(t, r, "the session limit should be 3", "changes-approved", "small"); pick != "quick" {
		t.Fatalf("changes-approved without an approved plan: %s", pick)
	}
	// Plan documents written with Spec Kit are found and imported first.
	testkit.WriteFile(t, dir, "specs/001-sign-in/spec.md", "# Feature Specification: Sign in\n")
	if pick, _, _ := suggest(t, r, "here is my spec", "documents"); pick != "adopt" {
		t.Fatalf("plan documents: %s", pick)
	}
	if res := r.Run("plan", "suggest", "x", "--signal", "urgent"); res.Code != 2 {
		t.Fatalf("an unknown signal is a usage error: %d", res.Code)
	}
}

// TestNewPlanRecordsTheWorkflowAndPlanCheckHoldsItsShape: the plan carries the workflow and its reason, a route or a
// missing reason is refused, a plan without a workflow cannot be proposed, and a plan that outgrew its workflow is
// refused until the workflow switches.
func TestNewPlanRecordsTheWorkflowAndPlanCheckHoldsItsShape(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	if res := r.Run("new", "plan", "--title", "x", "--workflow", "change", "--reason", "r", "--json"); errCode(t, res) != "AR-E0715" {
		t.Fatalf("a route starts no plan: %s", res.Stdout)
	}
	if res := r.Run("new", "plan", "--title", "x", "--workflow", "bugfix", "--json"); errCode(t, res) != "AR-E0717" {
		t.Fatalf("a workflow needs its reason: %s", res.Stdout)
	}
	plan, planFile := created(t, r.Must(t, "new", "plan", "--title", "Empty password", "--workflow", "quick",
		"--reason", "a one-line guard on the login form", "--json"))
	text := vaultFile(t, dir, planFile)
	if !strings.Contains(text, "mode: existing\nworkflow: quick\nworkflow_reason: \"a one-line guard on the login form\"") || strings.Contains(text, "Bootstrap") {
		t.Fatalf("plan.yaml:\n%s", text)
	}
	f1, _ := created(t, r.Must(t, "new", "feature", "--epic", "AR-EPIC-0001", "--title", "Guard", "--json"))
	created(t, r.Must(t, "new", "feature", "--epic", "AR-EPIC-0001", "--title", "Message", "--json"))
	res := r.Run("plan", "check", "--json")
	if res.Code != 1 || !strings.Contains(res.Stdout, "PLC-09") || !strings.Contains(res.Stdout, "2 features (a Quick change has 1)") {
		t.Fatalf("a quick change with two features: %d %s", res.Code, res.Stdout)
	}
	impl := &testkit.Runner{Dir: dir}
	id := data(t, impl.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer", "--json"))["session"].(string)
	impl.Env = map[string]string{"AGENTREADY_SESSION": id}
	impl.Must(t, "plan", "workflow", "feature", "--plan", plan, "--reason", "a guard and a message: two slices of one feature")
	if res := r.Run("plan", "check", "--json"); strings.Contains(res.Stdout, "PLC-09") {
		t.Fatalf("after the switch: %s", res.Stdout)
	}
	if log := r.Must(t, "log", "show", "--type", "plan.workflow").Stdout; !strings.Contains(log, "plan.workflow") {
		t.Fatalf("the worklog records the switch:\n%s", log)
	}
	_ = f1

	// A plan without a workflow cannot be proposed: the card must say which the agent chose.
	_, bare := created(t, r.Must(t, "new", "plan", "--title", "Bare", "--json"))
	if res := r.Run("plan", "check", "--json"); !strings.Contains(res.Stdout, "PLC-11") || !strings.Contains(res.Stdout, filepath.ToSlash(bare)) {
		t.Fatalf("a plan without a workflow: %s", res.Stdout)
	}

	// An empty project's first product plan starts with Bootstrap.
	empty := &testkit.Runner{Dir: t.TempDir()}
	empty.Must(t, "init")
	_, f := created(t, empty.Must(t, "new", "plan", "--title", "Clinic", "--workflow", "product", "--reason", "a new product in an empty folder", "--json"))
	if text := vaultFile(t, empty.Dir, f); !strings.Contains(text, "title: Bootstrap") || !strings.Contains(text, "mode: new\nworkflow: product") {
		t.Fatalf("a new product's plan:\n%s", text)
	}
	if _, err := os.Stat(filepath.Join(empty.Dir, ".agentready")); err != nil {
		t.Fatal(err)
	}
}

// TestPlanCardShowsTheWorkflowAndAnApprovedOneChangesOnlyThroughAChangeRequest.
func TestPlanCardShowsTheWorkflowAndAnApprovedOneChangesOnlyThroughAChangeRequest(t *testing.T) {
	p, impl, apr := planApproval(t)
	card := p.r.Must(t, "approval", "show", apr).Stdout
	for _, want := range []string{"Workflow: New product (product) — a new product in an empty folder", "\"bigger\", \"smaller\""} {
		if !strings.Contains(card, want) {
			t.Fatalf("the card misses %q:\n%s", want, card)
		}
	}
	h := &testkit.Runner{Dir: p.dir, Clock: p.clock}
	if res := h.RunHuman("approve", apr); res.Code != 0 {
		t.Fatalf("human: %d %s", res.Code, res.Stderr)
	}
	if res := impl.Run("plan", "workflow", "release", "--plan", p.plan, "--reason", "more than one capability", "--json"); errCode(t, res) != "AR-E0716" {
		t.Fatalf("an approved plan's workflow: %s", res.Stdout)
	}
	impl.Must(t, "pcr", "open", "--plan", p.plan, "--reason", "it grew")
	impl.Must(t, "plan", "workflow", "release", "--plan", p.plan, "--reason", "more than one capability")
}

// TestLazyInterviewCarriesProductAreasToTheNextPlan: product areas the person saw in an approved plan are not asked
// again in the next plan; the card of the next plan lists them, and areas settled as not applying.
func TestLazyInterviewCarriesProductAreasToTheNextPlan(t *testing.T) {
	p, impl, apr := lazyPlanApproval(t)
	h := &testkit.Runner{Dir: p.dir, Clock: p.clock}
	if res := h.RunHuman("approve", apr); res.Code != 0 {
		t.Fatalf("human: %d %s", res.Code, res.Stderr)
	}
	plan2, _ := created(t, impl.Must(t, "new", "plan", "--title", "Empty password", "--mode", "existing", "--workflow", "bugfix",
		"--reason", "the sign-in crashes on an empty password", "--json"))
	v := data(t, p.r.Must(t, "interview", "status", "--plan", plan2, "--json"))
	if gaps := v["gaps"].([]any); len(gaps) != 0 {
		t.Fatalf("the product areas carry over: %v", gaps)
	}
	if carried := v["carried"].([]any); len(carried) == 0 || !strings.Contains(carried[0].(string), "(from "+p.plan+")") {
		t.Fatalf("carried: %v", v["carried"])
	}
}
