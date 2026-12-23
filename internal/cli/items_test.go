package cli_test

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"

	"github.com/afterleads/agentready/internal/testkit"
)

var update = flag.Bool("update", false, "rewrite golden files")

func vaultFile(t *testing.T, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, ".agentready", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeVault(t *testing.T, dir, rel, text string) {
	t.Helper()
	testkit.WriteFile(t, filepath.Join(dir, ".agentready"), rel, text)
}

func created(t *testing.T, res testkit.Result) (string, string) {
	t.Helper()
	d := res.JSON(t)["data"].(map[string]any)
	return d["id"].(string), d["file"].(string)
}

// fill replaces a frontmatter line that starts with key: in a vault file.
func fill(t *testing.T, dir, rel, key, value string) {
	t.Helper()
	text := vaultFile(t, dir, rel)
	re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `:.*$`)
	if !re.MatchString(text) {
		t.Fatalf("%s has no %s", rel, key)
	}
	writeVault(t, dir, rel, re.ReplaceAllLiteralString(text, key+": "+value))
}

func TestAR_AC_02041_NewPlanStartsWithBootstrapAndPassesPlanCheckOnceFilled(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	plan, planFile := created(t, r.Must(t, "new", "plan", "--mode", "new", "--title", "Version 1", "--goal", "A first release", "--workflow", "product", "--reason", "a first release of a new product", "--json"))
	py := vaultFile(t, dir, planFile)
	for _, want := range []string{"title: Bootstrap", "root commit", "toolchain", "CI runs", "hooks and gates"} {
		if !strings.Contains(py, want) {
			t.Fatalf("bootstrap phase: missing %q\n%s", want, py)
		}
	}
	if res := r.Run("plan", "check"); res.Code != 0 {
		t.Fatalf("an empty plan has nothing to fail: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	req, reqFile := created(t, r.Must(t, "new", "req", "--title", "Sign in", "--priority", "must", "--statement", "The system shall let a user sign in.",
		"--ac", "Given an account, when the user signs in, then a session starts.", "--json"))
	fill(t, dir, reqFile, "status", "approved")
	ac := regexp.MustCompile(`AR-AC-\d+`).FindString(vaultFile(t, dir, reqFile))
	// The approved requirement is not allocated yet: plan check fails and names it.
	if res := r.Run("plan", "check", plan); res.Code != 1 || !strings.Contains(res.Stdout, "PLC-01") || !strings.Contains(res.Stdout, req) {
		t.Fatalf("unallocated: %d\n%s", res.Code, res.Stdout)
	}
	feat, featFile := created(t, r.Must(t, "new", "feature", "--epic", "AR-EPIC-0001", "--title", "Sign in", "--json"))
	if !strings.Contains(vaultFile(t, dir, planFile), "features: ["+feat+"]") {
		t.Fatalf("the feature is listed in its epic:\n%s", vaultFile(t, dir, planFile))
	}
	fill(t, dir, featFile, "requirements", "["+req+"]")
	fill(t, dir, featFile, "acceptance", "["+ac+"]")
	fill(t, dir, featFile, "scope", `["internal/auth/**"]`)
	fill(t, dir, featFile, "human_test", `{none: "covered by the integration test"}`)
	_, taskFile := created(t, r.Must(t, "new", "task", "--feature", feat, "--title", "Session on sign-in", "--json"))
	fill(t, dir, taskFile, "acceptance", "["+ac+"]")
	fill(t, dir, taskFile, "scope", `{paths: ["internal/auth/**"], max_files: 12, max_lines: 400}`)
	if !strings.Contains(vaultFile(t, dir, taskFile), `gates: ["build", "lint", "unit"]`) {
		t.Fatalf("task gates come from the task profile:\n%s", vaultFile(t, dir, taskFile))
	}
	if res := r.Run("plan", "check"); res.Code != 0 {
		t.Fatalf("filled plan: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	r.Must(t, "lint")
}

func TestAR_AC_02021_TwoPlansKeepSeparateItems(t *testing.T) {
	testkit.Isolate(t)
	r := &testkit.Runner{Dir: t.TempDir()}
	r.Must(t, "init")
	r.Must(t, "new", "plan", "--title", "Product")
	r.Must(t, "new", "plan", "--title", "Website", "--mode", "existing")
	if res := r.Run("new", "phase", "--title", "x"); res.Code != 2 || !strings.Contains(res.Stderr, "--plan") {
		t.Fatalf("two plans need --plan: %d %s", res.Code, res.Stderr)
	}
	r.Must(t, "new", "feature", "--epic", "AR-EPIC-0001", "--title", "Checkout")
	r.Must(t, "new", "feature", "--epic", "AR-EPIC-0002", "--title", "Landing page")
	res := r.Must(t, "plan", "list")
	if !strings.Contains(res.Stdout, "AR-PLAN-0001") || !strings.Contains(res.Stdout, "AR-PLAN-0002") {
		t.Fatal(res.Stdout)
	}
	list := r.Must(t, "plan", "list", "--json").JSON(t)["data"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["features"].(float64) != 1 || list[1].(map[string]any)["priority"].(float64) != 2 {
		t.Fatalf("plan list: %v", list)
	}
	one := r.Must(t, "plan", "show", "AR-PLAN-0001").Stdout
	two := r.Must(t, "plan", "show", "AR-PLAN-0002").Stdout
	if !strings.Contains(one, "Checkout") || strings.Contains(one, "Landing") || !strings.Contains(two, "Landing") || strings.Contains(two, "Checkout") {
		t.Fatalf("plans mix items:\n%s\n%s", one, two)
	}
	if res := r.Run("plan", "show", "AR-PLAN-0009"); res.Code != 9 {
		t.Fatalf("missing plan: %d", res.Code)
	}
}

func TestAR_AC_02181_PlanCheckReportsEachProblemAndExits1(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	r.Must(t, "new", "plan", "--title", "P")
	_, f1 := created(t, r.Must(t, "new", "req", "--title", "A", "--priority", "must", "--ac", "a1", "--ac", "a2", "--json"))
	_, f2 := created(t, r.Must(t, "new", "req", "--title", "B", "--priority", "must", "--ac", "b1", "--json"))
	_, f3 := created(t, r.Must(t, "new", "req", "--title", "C", "--priority", "must", "--ac", "c1", "--json"))
	for _, f := range []string{f1, f2, f3} {
		fill(t, dir, f, "status", "approved")
	}
	// AR-REQ-0001 is allocated; AR-REQ-0002 is not; AR-REQ-0003's AR-AC-0004
	// is listed by the feature without the requirement.
	_, ff := created(t, r.Must(t, "new", "feature", "--epic", "AR-EPIC-0001", "--title", "F", "--json"))
	fill(t, dir, ff, "requirements", "[AR-REQ-0001]")
	fill(t, dir, ff, "acceptance", "[AR-AC-0001, AR-AC-0002, AR-AC-0004]")
	fill(t, dir, ff, "scope", `["src/**"]`)
	fill(t, dir, ff, "human_test", `{none: "unit only"}`)
	_, tf := created(t, r.Must(t, "new", "task", "--feature", "AR-FEAT-0001", "--title", "T", "--json"))
	fill(t, dir, tf, "acceptance", "[AR-AC-0001]")
	res := r.Run("plan", "check")
	if res.Code != 1 {
		t.Fatalf("exit %d\n%s", res.Code, res.Stdout)
	}
	for _, want := range []string{"PLC-01 AR-REQ-0002", "PLC-02 AR-FEAT-0001", "AR-AC-0004", "PLC-03", "AR-AC-0002", "AR-TASK-0001"} {
		if !strings.Contains(res.Stdout, want) {
			t.Fatalf("missing %q:\n%s", want, res.Stdout)
		}
	}
	if !regexp.MustCompile(`(?m)(ITM-REQUIRED|PLC-04) AR-TASK-0001: .*scope`).MatchString(res.Stdout) {
		t.Fatalf("task without scope:\n%s", res.Stdout)
	}
	j := r.Run("plan", "check", "--json").JSON(t)
	if j["ok"] != false || j["error"].(map[string]any)["code"] != "AR-E0705" {
		t.Fatalf("json: %v", j)
	}
}

func TestAR_AC_03151_QuestionAnswerRecordsWhoAndWhenAndClearsTheBlock(t *testing.T) {
	testkit.Isolate(t)
	clock := &core.FixedClock{T: time.Date(2026, 12, 11, 9, 30, 0, 0, time.UTC)}
	r := &testkit.Runner{Dir: t.TempDir(), Clock: clock}
	r.Must(t, "init")
	r.Must(t, "new", "plan", "--title", "P")
	r.Must(t, "new", "feature", "--epic", "AR-EPIC-0001", "--title", "Mail")
	r.Must(t, "new", "task", "--feature", "AR-FEAT-0001", "--title", "Send mail")
	r.Must(t, "question", "add", "--question", "Which provider, if any?", "--blocks", "AR-FEAT-0001", "--option", "Postmark, or SES", "--option", "none")
	list := r.Must(t, "question", "list").Stdout
	if !strings.Contains(list, "AR-Q-0001 [open]") || !strings.Contains(list, "blocks AR-FEAT-0001") {
		t.Fatal(list)
	}
	q := vaultFile(t, r.Dir, "specs/registers/questions.yaml")
	if !strings.Contains(q, "- Postmark, or SES\n") {
		t.Fatalf("an option with a comma is kept whole:\n%s", q)
	}
	if !strings.Contains(r.Must(t, "next").Stdout, "R4 open question AR-Q-0001 blocks AR-FEAT-0001") {
		t.Fatal("the question must block its feature")
	}
	r.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "reviewer")
	if res := r.Run("question", "add", "--question", "x"); res.Code != 1 || !strings.Contains(res.Stderr, "AR-E0503") {
		t.Fatalf("a reviewer may not add questions: %d %s", res.Code, res.Stderr)
	}
	r.Must(t, "question", "answer", "AR-Q-0001", "--answer", "Postmark")
	q = vaultFile(t, r.Dir, "specs/registers/questions.yaml")
	for _, want := range []string{"status: answered", "answer: Postmark", "answered_by: AR-SES-0001", "answered_at: \"2026-12-11T09:30:00"} {
		if !strings.Contains(q, want) {
			t.Fatalf("missing %q:\n%s", want, q)
		}
	}
	if strings.Contains(r.Must(t, "next").Stdout, "AR-Q-0001") {
		t.Fatal("an answered question blocks nothing")
	}
	if res := r.Run("question", "answer", "AR-Q-0001", "--answer", "SES"); res.Code != 3 || !strings.Contains(res.Stderr, "already answered") {
		t.Fatalf("answering twice: %d %s", res.Code, res.Stderr)
	}
	if res := r.Run("question", "answer", "AR-Q-0009", "--answer", "x"); res.Code != 9 {
		t.Fatalf("missing question: %d %s", res.Code, res.Stderr)
	}
	log := r.Must(t, "log", "show", "--type", "register").Stdout
	if !strings.Contains(log, "register.updated") {
		t.Fatal(log)
	}
}

func TestRegistersAssumptionsAndRisks(t *testing.T) {
	testkit.Isolate(t)
	r := &testkit.Runner{Dir: t.TempDir()}
	r.Must(t, "init")
	r.Must(t, "assumption", "add", "--text", "One account per user", "--basis", "interviews", "--risk-if-false", "a merge flow is needed")
	if res := r.Run("assumption", "add", "--text", "x"); res.Code != 2 {
		t.Fatalf("basis is required: %d", res.Code)
	}
	if res := r.Run("assumption", "validate", "AR-ASM-0001", "--outcome", "maybe"); res.Code != 2 {
		t.Fatalf("bad outcome: %d", res.Code)
	}
	r.Must(t, "assumption", "validate", "AR-ASM-0001", "--outcome", "invalidated", "--note", "shared accounts are common")
	a := vaultFile(t, r.Dir, "specs/registers/assumptions.yaml")
	if !strings.Contains(a, "status: invalidated") || !strings.Contains(a, "outcome: shared accounts are common") {
		t.Fatal(a)
	}
	r.Must(t, "risk", "add", "--description", "Rate limits", "--category", "technical", "--likelihood", "high", "--impact", "high", "--mitigation", "queue")
	if res := r.Run("risk", "add", "--description", "x", "--mitigation", "y", "--impact", "huge"); res.Code != 2 {
		t.Fatalf("bad impact: %d", res.Code)
	}
	if res := r.Run("risk", "update", "AR-RISK-0001"); res.Code != 2 {
		t.Fatalf("nothing to update: %d", res.Code)
	}
	r.Must(t, "risk", "update", "AR-RISK-0001", "--status", "mitigated", "--likelihood", "low")
	rk := vaultFile(t, r.Dir, "specs/registers/risks.yaml")
	if !strings.Contains(rk, "status: mitigated") || !strings.Contains(rk, "likelihood: low") {
		t.Fatal(rk)
	}
	r.Must(t, "lint")
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		testkit.WriteFile(t, to, filepath.ToSlash(rel), string(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAR_AC_03171_TraceListsGapsAndWritesTheMatrix(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	copyTree(t, filepath.Join("..", "items", "testdata", "clean"), filepath.Join(dir, ".agentready"))
	res := r.Run("trace")
	if res.Code != 0 {
		t.Fatalf("clean fixture: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	got := vaultFile(t, dir, "views/TRACEABILITY.md")
	golden := filepath.Join("testdata", "trace-clean.golden.md")
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("matrix differs from %s (go test ./internal/cli -run 03171 -update):\n%s", golden, got)
	}
	// Gaps: a requirement without criteria, a criterion without a feature, a feature criterion without a task.
	writeVault(t, dir, "specs/requirements/AR-REQ-0002.md", "---\nid: AR-REQ-0002\nkind: functional\ntitle: Audit\nstatement: \"x\"\npriority: must\nstatus: approved\nsource: {type: user}\n---\n")
	writeVault(t, dir, "specs/requirements/AR-REQ-0003.md", "---\nid: AR-REQ-0003\nkind: functional\ntitle: Export\nstatement: \"x\"\npriority: should\nstatus: approved\nsource: {type: user}\n"+
		"acceptance:\n  - {id: AR-AC-0031, text: \"y\", verify: {method: test, level: unit}}\n  - {id: AR-AC-0032, text: \"z\", verify: {method: test, level: unit}}\n---\n")
	ff := "plans/AR-PLAN-0001-core/features/AR-FEAT-0001.md"
	fill(t, dir, ff, "acceptance", "[AR-AC-0001, AR-AC-0002, AR-AC-0032]")
	res = r.Run("trace")
	if res.Code != 1 {
		t.Fatalf("gaps: exit %d\n%s", res.Code, res.Stdout)
	}
	for _, want := range []string{"TRC-01 AR-REQ-0002", "TRC-02 AR-AC-0031", "TRC-03 AR-AC-0032"} {
		if !strings.Contains(res.Stdout, want) {
			t.Fatalf("missing %q:\n%s", want, res.Stdout)
		}
	}
	if !strings.Contains(vaultFile(t, dir, "views/TRACEABILITY.md"), "## Gaps") {
		t.Fatal("the matrix lists the gaps")
	}
}

func TestLintPathsAndNewRefusals(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	r.Must(t, "new", "plan", "--title", "P")
	r.Must(t, "new", "feature", "--epic", "AR-EPIC-0001", "--title", "F")
	if res := r.Run("lint", "specs"); res.Code != 0 {
		t.Fatalf("specs only: %d %s", res.Code, res.Stdout)
	}
	if res := r.Run("lint", ".agentready/plans"); res.Code != 3 || !strings.Contains(res.Stdout, "AR-FEAT-0001") {
		t.Fatalf("plans: %d %s", res.Code, res.Stdout)
	}
	for _, c := range []struct {
		args []string
		code int
		msg  string
	}{
		{[]string{"new", "req"}, 2, "--title"},
		{[]string{"new", "spec", "--title", "x"}, 2, "--type"},
		{[]string{"new", "spec", "--title", "x", "--type", "poem"}, 2, "architecture"},
		{[]string{"new", "req", "--title", "x", "--priority", "urgent"}, 2, "must"},
		{[]string{"new", "epic", "--title", "x", "--phase", "AR-PHASE-0042"}, 9, "AR-PHASE-0042"},
		{[]string{"new", "feature", "--title", "x"}, 2, "--epic"},
		{[]string{"new", "feature", "--title", "x", "--epic", "AR-EPIC-0001", "--branch", "Bad Branch"}, 2, "branch"},
		{[]string{"new", "task", "--title", "x", "--feature", "AR-FEAT-0077"}, 9, "AR-FEAT-0077"},
	} {
		res := r.Run(c.args...)
		if res.Code != c.code || !strings.Contains(res.Stderr, c.msg) {
			t.Errorf("%v: %d %s", c.args, res.Code, res.Stderr)
		}
	}
	// A hand-written item reserves its number; an Arabic title still gets a file name.
	writeVault(t, dir, "specs/decisions/AR-ADR-0007-manual.md", "---\nid: AR-ADR-0007\ntitle: Manual\nstatus: proposed\ndate: \"2026-12-01\"\n---\n")
	id, file := created(t, r.Must(t, "new", "adr", "--title", "قرار التخزين", "--json"))
	if id != "AR-ADR-0008" || !strings.HasSuffix(file, "AR-ADR-0008-decision.md") {
		t.Fatalf("%s %s", id, file)
	}
	if !strings.Contains(vaultFile(t, dir, file), "title: \"قرار التخزين\"") {
		t.Fatal(vaultFile(t, dir, file))
	}
	// Removing a file the engine created is reported: identifiers are permanent.
	if err := os.Remove(filepath.Join(dir, ".agentready", filepath.FromSlash(file))); err != nil {
		t.Fatal(err)
	}
	if res := r.Run("lint"); res.Code != 3 || !strings.Contains(res.Stdout, "ITM-PERM AR-ADR-0008") {
		t.Fatalf("permanence: %d %s", res.Code, res.Stdout)
	}
}
