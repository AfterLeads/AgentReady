package cli_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// reviewProject is a feature whose only task is done and whose feature verify passed, with an implementer runner
// and a reviewer runner, each bound to its own session.
type reviewProject struct {
	*doneProject
	impl, rev     *testkit.Runner
	implID, revID string
}

func newReviewProject(t *testing.T, limits string, setup ...func(dir string)) *reviewProject {
	t.Helper()
	return reviewProjectFrom(t, newDoneProject(t, limits, setup...))
}

// reviewProjectFrom finishes the feature's task of a done project and starts the reviewer session.
func reviewProjectFrom(t *testing.T, p *doneProject) *reviewProject {
	t.Helper()
	r, dir := p.r, p.dir
	tap(t, dir, "ok 1 - "+testName(p.ac))
	testkit.WriteFile(t, dir, "internal/auth/session.go", "package auth\n\n// Start starts a session.\nfunc Start() {}\n")
	testkit.WriteFile(t, dir, "docs/auth.md", "# Sign-in\n\nA session starts when the user signs in.\n")
	commit(t, dir, "feat(auth): start a session", p.task)
	r.Must(t, "evidence", "add", "--criterion", p.manual, "--note", "read the form with a screen reader")
	r.Must(t, "task", "done", p.task)
	r.Must(t, "feature", "verify", p.feat)
	st := data(t, r.Must(t, "status", "--json"))
	rp := &reviewProject{doneProject: p, implID: st["sessions"].([]any)[0].(map[string]any)["id"].(string)}
	rp.impl = rp.runner(rp.implID)
	rp.revID = rp.reviewer(t)
	rp.rev = rp.runner(rp.revID)
	return rp
}

func (p *reviewProject) runner(session string) *testkit.Runner {
	return &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": session}}
}

// reviewer starts another reviewer session and returns its identifier.
func (p *reviewProject) reviewer(t *testing.T) string {
	t.Helper()
	r := &testkit.Runner{Dir: p.dir, Clock: p.clock}
	res := r.Must(t, "session", "start", "--tool", "other-tool", "--model", "other-model", "--role", "reviewer", "--json")
	return data(t, res)["session"].(string)
}

// request asks for the next round and returns the review identifier.
func (p *reviewProject) request(t *testing.T) string {
	t.Helper()
	return data(t, p.impl.Must(t, "review", "request", p.feat, "--json"))["id"].(string)
}

// start starts a reviewer part and returns its token and lenses.
func start(t *testing.T, r *testkit.Runner, id string, lenses ...string) (string, []string) {
	t.Helper()
	args := []string{"review", "start", id, "--json"}
	for _, l := range lenses {
		args = append(args, "--lens", l)
	}
	d := data(t, r.Must(t, args...))
	parts := d["parts"].([]any)
	var mine []string
	for _, l := range parts[len(parts)-1].(map[string]any)["lenses"].([]any) {
		mine = append(mine, l.(string))
	}
	return d["token"].(string), mine
}

// answer answers every item of the lenses with pass, and the adversarial questions when adversarial is true.
func answer(t *testing.T, r *testkit.Runner, id string, lenses []string, adversarial bool) {
	t.Helper()
	v := data(t, r.Must(t, "review", "show", id, "--json"))
	for _, c := range v["checklists"].([]any) {
		cl := c.(map[string]any)
		lens := cl["lens"].(string)
		if lens == "adversarial" && !adversarial || lens != "adversarial" && !contains(lenses, lens) {
			continue
		}
		for _, it := range cl["items"].([]any) {
			n := strconv.Itoa(int(it.(map[string]any)["n"].(float64)))
			args := []string{"review", "checklist", "answer", "--review", id, "--lens", lens, "--item", n, "--note", "checked the diff and the tests for this item"}
			if lens != "adversarial" {
				args = append(args, "--result", "pass")
			}
			r.Must(t, args...)
		}
	}
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// submit submits a verdict and returns the exit code, the error code and the message.
func submit(t *testing.T, r *testkit.Runner, verdict, token string, extra ...string) (int, string, string, map[string]any) {
	t.Helper()
	res := r.Run(append([]string{"review", "submit", "--verdict", verdict, "--token", token, "--summary", "checked", "--json"}, extra...)...)
	env := res.JSON(t)
	d, _ := env["data"].(map[string]any)
	code, msg := "", ""
	if e, ok := env["error"].(map[string]any); ok {
		code, _ = e["code"].(string)
		msg, _ = e["what"].(string)
		if why, _ := e["why"].(string); why != "" {
			msg += " | " + why
		}
	}
	return res.Code, code, msg, d
}

func errOf(t *testing.T, res testkit.Result) (string, string) {
	t.Helper()
	env := res.JSON(t)
	e, _ := env["error"].(map[string]any)
	if e == nil {
		return "", ""
	}
	code, _ := e["code"].(string)
	msg, _ := e["what"].(string)
	if why, _ := e["why"].(string); why != "" {
		msg += " | " + why
	}
	return code, msg
}

func TestAR_AC_07011_ReviewSubmitNeedsTheRoleTokenAndTheTokenWorksOnce(t *testing.T) {
	p := newReviewProject(t, "")
	id := p.request(t)
	token, lenses := start(t, p.rev, id)
	if !strings.HasPrefix(token, "art_") {
		t.Fatalf("token: %q", token)
	}
	if strings.Contains(vaultFile(t, p.dir, "records/reviews/"+id+".md"), token) {
		t.Fatal("the token is stored in the record; only its hash may be")
	}
	if code, ecode, _, _ := submit(t, p.rev, "pass", ""); code != 1 || ecode != "AR-E0904" {
		t.Fatalf("without the token: %d %s", code, ecode)
	}
	if code, ecode, _, _ := submit(t, p.rev, "pass", "art_00000000000000000000000000000000"); code != 1 || ecode != "AR-E0904" {
		t.Fatalf("a wrong token: %d %s", code, ecode)
	}
	p.rev.Must(t, "verify", "--review", id)
	answer(t, p.rev, id, lenses, true)
	if code, ecode, msg, _ := submit(t, p.rev, "pass", token); code != 0 {
		t.Fatalf("pass with the token: %d %s %s", code, ecode, msg)
	}
	if code, ecode, _, _ := submit(t, p.rev, "pass", token); code != 1 || ecode != "AR-E0911" {
		t.Fatalf("a token works once: %d %s", code, ecode)
	}
	v := data(t, p.r.Must(t, "review", "show", id, "--json"))
	if v["status"] != "submitted" || v["verdict"] != "pass" {
		t.Fatalf("review: %v %v", v["status"], v["verdict"])
	}
	st := data(t, p.impl.Run("feature", "status", p.feat, "--json"))
	// F4 (a human approval) is still missing, so the feature is not yet eligible.
	if f3 := st["prerequisites"].([]any)[2].(map[string]any); f3["id"] != "F3" || f3["pass"] != true || st["eligible"] != false {
		t.Fatalf("F3 after PASS: %v", st)
	}
}

func TestAR_AC_07031_PassNeedsAPassingRunByTheReviewerAtTheReviewedHead(t *testing.T) {
	p := newReviewProject(t, "")
	id := p.request(t)
	token, lenses := start(t, p.rev, id)
	answer(t, p.rev, id, lenses, true)
	code, ecode, msg, _ := submit(t, p.rev, "pass", token)
	if code != 1 || ecode != "AR-E0905" || !strings.Contains(msg, "no passing run by this reviewer session") {
		t.Fatalf("pass without the reviewer's run: %d %s %s", code, ecode, msg)
	}
	// The implementer's feature verify does not count: the reviewer runs it itself.
	rec := data(t, p.rev.Must(t, "verify", "--review", id, "--json"))
	if rec["review"] != id || rec["profile"] != "feature" || rec["feature"] != p.feat {
		t.Fatalf("reviewer run: %v", rec)
	}
	if code, ecode, msg, _ := submit(t, p.rev, "pass", token); code != 0 {
		t.Fatalf("pass after the reviewer's run: %d %s %s", code, ecode, msg)
	}
	if res := p.impl.Run("verify", "--review", id); res.Code == 0 {
		t.Fatal("an implementer session has no reviewer part to verify for")
	}
}

func TestAR_AC_07041_AFindingWithoutSeverityLensOrLocationIsRejected(t *testing.T) {
	p := newReviewProject(t, "")
	id := p.request(t)
	start(t, p.rev, id)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--lens", "tests", "--file", "internal/auth/session.go", "--text", "x"}, "--severity"},
		{[]string{"--severity", "major", "--file", "internal/auth/session.go", "--text", "x"}, "--lens"},
		{[]string{"--severity", "major", "--lens", "tests", "--text", "x"}, "--file"},
		{[]string{"--severity", "major", "--lens", "tests", "--file", "internal/auth/session.go"}, "--text"},
	} {
		res := p.rev.Run(append([]string{"review", "finding", "add", "--json"}, c.args...)...)
		if code, msg := errOf(t, res); res.Code != 2 || code != "AR-E0909" || !strings.Contains(msg, c.want) {
			t.Fatalf("missing %s: %d %s %s", c.want, res.Code, code, msg)
		}
	}
	res := p.rev.Run("review", "finding", "add", "--severity", "huge", "--lens", "tests", "--file", "a.go", "--text", "x", "--json")
	if code, _ := errOf(t, res); res.Code != 2 || code != "AR-E0908" {
		t.Fatalf("unknown severity: %d %s", res.Code, code)
	}
	res = p.rev.Run("review", "finding", "add", "--severity", "major", "--lens", "api", "--file", "a.go", "--text", "x", "--json")
	if code, _ := errOf(t, res); code != "AR-E0906" {
		t.Fatalf("a lens outside the part: %d %s", res.Code, code)
	}
	f := data(t, p.rev.Must(t, "review", "finding", "add", "--severity", "minor", "--lens", "quality", "--file", "internal/auth/session.go", "--line", "3", "--text", "the comment repeats the name", "--json"))
	if f["status"] != "open" || f["review"] != id || f["feature"] != p.feat || f["line"].(float64) != 3 {
		t.Fatalf("finding: %v", f)
	}
}

func TestAR_AC_07051_PassIsRefusedOnBlockingFindingsUnansweredChecklistsADirtyTreeAndAMovedHead(t *testing.T) {
	p := newReviewProject(t, "")
	id := p.request(t)
	token, lenses := start(t, p.rev, id)
	p.rev.Must(t, "verify", "--review", id)
	t.Run("unanswered checklists", func(t *testing.T) {
		code, ecode, msg, _ := submit(t, p.rev, "pass", token)
		if code != 1 || ecode != "AR-E0905" || !strings.Contains(msg, "the spec checklist has unanswered items") {
			t.Fatalf("%d %s %s", code, ecode, msg)
		}
	})
	answer(t, p.rev, id, lenses, true)
	t.Run("an open major finding", func(t *testing.T) {
		f := data(t, p.rev.Must(t, "review", "finding", "add", "--severity", "major", "--lens", "tests", "--file", "internal/auth/session.go",
			"--text", "Start has no test", "--fix", "add a test", "--json"))
		code, ecode, msg, _ := submit(t, p.rev, "pass", token)
		if code != 1 || ecode != "AR-E0905" || !strings.Contains(msg, f["id"].(string)+" (major, open)") {
			t.Fatalf("%d %s %s", code, ecode, msg)
		}
		p.rev.Must(t, "review", "finding", "update", f["id"].(string), "--status", "withdrawn", "--note", "the test is in check.sh")
	})
	t.Run("a dirty tree", func(t *testing.T) {
		testkit.WriteFile(t, p.dir, "scratch.txt", "x\n")
		code, ecode, msg, _ := submit(t, p.rev, "pass", token)
		if code != 1 || ecode != "AR-E0905" || !strings.Contains(msg, "scratch.txt") {
			t.Fatalf("%d %s %s", code, ecode, msg)
		}
		_ = os.Remove(filepath.Join(p.dir, "scratch.txt"))
	})
	t.Run("a moved head", func(t *testing.T) {
		testkit.WriteFile(t, p.dir, "internal/auth/more.go", "package auth\n")
		commit(t, p.dir, "feat(auth): more", p.task)
		code, ecode, msg, _ := submit(t, p.rev, "pass", token)
		if code != 1 || ecode != "AR-E0910" || !strings.Contains(msg, "stale") {
			t.Fatalf("%d %s %s", code, ecode, msg)
		}
		if v := data(t, p.r.Must(t, "review", "show", id, "--json")); v["status"] != "stale" || v["stale"] != true {
			t.Fatalf("review after the head moved: %v %v", v["status"], v["stale"])
		}
	})
}

func TestAR_AC_07061_AR_AC_07071_RoundsCarryFindingsAndCoverTheDelta(t *testing.T) {
	p := newReviewProject(t, "")
	first := p.request(t)
	token, lenses := start(t, p.rev, first)
	p.rev.Must(t, "verify", "--review", first)
	answer(t, p.rev, first, lenses, true)
	if code, ecode, _, _ := submit(t, p.rev, "request_changes", token); code != 1 || ecode != "AR-E0905" {
		t.Fatalf("request_changes needs a blocker or major finding: %d %s", code, ecode)
	}
	fnd := data(t, p.rev.Must(t, "review", "finding", "add", "--severity", "major", "--lens", "tests", "--file", "internal/auth/session.go",
		"--line", "4", "--ac", p.ac, "--text", "Start has no test", "--fix", "add TestStart", "--json"))["id"].(string)
	if code, ecode, msg, d := submit(t, p.rev, "request_changes", token); code != 0 || d["verdict"] != "request_changes" {
		t.Fatalf("request_changes: %d %s %s %v", code, ecode, msg, d)
	}
	if res := p.impl.Run("review", "request", p.feat, "--json"); res.Code != 1 {
		t.Fatalf("no new round at the head that got request_changes: %d", res.Code)
	} else if c, msg := errOf(t, res); c != "AR-E0910" || !strings.Contains(msg, "REQUEST_CHANGES") {
		t.Fatalf("%s %s", c, msg)
	}

	// The implementer fixes the finding with a new commit and resolves it.
	testkit.WriteFile(t, p.dir, "internal/auth/session_test.go", "package auth\n")
	commit(t, p.dir, "test(auth): TestStart", p.task)
	if res := p.impl.Run("finding", "resolve", fnd, "--commit", "main", "--json"); res.Code == 0 {
		t.Fatal("a commit outside the feature branch resolves nothing")
	}
	p.impl.Must(t, "finding", "resolve", fnd, "--commit", "HEAD", "--note", "TestStart added")
	if res := p.impl.Run("review", "request", p.feat, "--json"); res.Code != 1 {
		t.Fatalf("F2 is required at the new head: %d", res.Code)
	}
	p.impl.Must(t, "feature", "verify", p.feat)
	second := p.request(t)
	if second == first {
		t.Fatal("a new round has a new identifier")
	}
	v := data(t, p.r.Must(t, "review", "show", second, "--json"))
	if v["round"].(float64) != 2 || v["previous"] != first || strings.Join(strs(v["delta"]), ",") != "internal/auth/session_test.go" || !contains(strs(v["carried"]), fnd) {
		t.Fatalf("round 2: round %v previous %v delta %v carried %v", v["round"], v["previous"], v["delta"], v["carried"])
	}
	if old := data(t, p.r.Must(t, "review", "show", first, "--json")); old["stale"] != true {
		t.Fatalf("the previous verdict is stale after new commits: %v", old["stale"])
	}

	// The reviewer of round 2 sees the resolution and must confirm it before a PASS.
	token2, lenses2 := start(t, p.rev, second)
	p.rev.Must(t, "verify", "--review", second)
	answer(t, p.rev, second, lenses2, true)
	if code, _, msg, _ := submit(t, p.rev, "pass", token2); code != 1 || !strings.Contains(msg, fnd+" (major, resolved) is not confirmed fixed") ||
		!strings.Contains(msg, "agentready review finding update "+fnd+" --status confirmed") {
		t.Fatalf("an unconfirmed resolution stops PASS: %d %s", code, msg)
	}
	f := data(t, p.rev.Must(t, "review", "finding", "update", fnd, "--status", "confirmed", "--note", "TestStart runs", "--json"))
	if f["id"] != fnd || f["status"] != "confirmed" || len(f["history"].([]any)) != 3 {
		t.Fatalf("the finding keeps its identifier and history: %v", f)
	}
	if code, _, msg, _ := submit(t, p.rev, "pass", token2); code != 0 {
		t.Fatalf("pass in round 2: %d %s", code, msg)
	}
	rows := p.r.Must(t, "review", "list", "--subject", p.feat).Stdout
	if !strings.Contains(rows, first) || !strings.Contains(rows, second) || !strings.Contains(rows, "REQUEST_CHANGES") || !strings.Contains(rows, "PASS") {
		t.Fatalf("both rounds persist:\n%s", rows)
	}
	// The card counts the confirmed major apart, so a PASS does not read as an open major.
	if card := p.impl.Run("approval", "request", "--feature", p.feat).Stdout; !strings.Contains(card, "0 blocker · 0 major · 0 minor · 1 fixed") {
		t.Fatalf("the card's review line:\n%s", card)
	}
}

func strs(v any) []string {
	var out []string
	if xs, ok := v.([]any); ok {
		for _, x := range xs {
			out = append(out, x.(string))
		}
	}
	return out
}

func TestAR_AC_07081_TheReviewRecordsMergeBaseHeadAndChangedFiles(t *testing.T) {
	p := newReviewProject(t, "")
	id := p.request(t)
	v := data(t, p.r.Must(t, "review", "show", id, "--json"))
	base := strings.TrimSpace(testkit.Git(t, p.dir, "merge-base", "main", p.branch))
	head := strings.TrimSpace(testkit.Git(t, p.dir, "rev-parse", p.branch))
	if v["merge_base"] != base || v["head"] != head || v["branch"] != p.branch {
		t.Fatalf("range: %v %v %v want %s %s", v["merge_base"], v["head"], v["branch"], base, head)
	}
	want := strings.Fields(testkit.Git(t, p.dir, "diff", "--name-only", base, head))
	if strings.Join(strs(v["files"]), " ") != strings.Join(want, " ") {
		t.Fatalf("files: %v want %v", v["files"], want)
	}
	if !contains(strs(v["tasks"]), p.task) || !contains(strs(v["criteria"]), p.ac) || !contains(strs(v["requirements"]), p.req) {
		t.Fatalf("scope: %v %v %v", v["tasks"], v["criteria"], v["requirements"])
	}
}

func TestAR_AC_07091_LensPartsAggregateIntoOneVerdict(t *testing.T) {
	p := newReviewProject(t, "")
	id := p.request(t)
	tokA, lensA := start(t, p.rev, id, "spec", "tests", "quality")
	revB := p.reviewer(t)
	b := p.runner(revB)
	tokB, lensB := start(t, b, id)
	if contains(lensB, "spec") || !contains(lensB, "security") {
		t.Fatalf("the second part takes the lenses left: %v", lensB)
	}
	if res := p.reviewer(t); res != "" {
		c := p.runner(res)
		if r := c.Run("review", "start", id, "--json"); r.Code == 0 {
			t.Fatal("a third part has no lens left")
		}
	}
	p.rev.Must(t, "verify", "--review", id)
	answer(t, p.rev, id, lensA, false)
	if code, _, msg, d := submit(t, p.rev, "pass", tokA); code != 0 || d["verdict"] != nil && d["verdict"] != "" || d["status"] == "submitted" {
		t.Fatalf("the first part alone does not decide: %d %s %v %v", code, msg, d["verdict"], d["status"])
	}
	b.Must(t, "verify", "--review", id)
	answer(t, b, id, lensB, false)
	if code, _, msg, _ := submit(t, b, "pass", tokB); code != 1 || !strings.Contains(msg, "adversarial") {
		t.Fatalf("the part that completes the review answers the adversarial checklist: %d %s", code, msg)
	}
	answer(t, b, id, nil, true)
	if code, _, msg, d := submit(t, b, "pass", tokB); code != 0 || d["verdict"] != "pass" {
		t.Fatalf("both parts pass: %d %s %v", code, msg, d["verdict"])
	}
}

func TestAR_AC_07111_TheRecordListsRunsCommandsAndCommits(t *testing.T) {
	p := newReviewProject(t, "")
	id := p.request(t)
	token, lenses := start(t, p.rev, id)
	run := data(t, p.rev.Must(t, "verify", "--review", id, "--json"))["id"].(string)
	answer(t, p.rev, id, lenses, true)
	if code, _, msg, _ := submit(t, p.rev, "pass", token); code != 0 {
		t.Fatalf("%d %s", code, msg)
	}
	rec := vaultFile(t, p.dir, "records/reviews/"+id+".md")
	head := strings.TrimSpace(testkit.Git(t, p.dir, "rev-parse", p.branch))
	for _, want := range []string{"review: " + id, "verdict: pass", "- " + run, "unit: sh internal/auth/check.sh", head, "feat(auth): start a session", "## Checklists"} {
		if !strings.Contains(rec, want) {
			t.Fatalf("the record lacks %q:\n%s", want, rec)
		}
	}
}

func TestAR_AC_07121_SubmitNeedsEveryAdversarialAnswer(t *testing.T) {
	p := newReviewProject(t, "")
	id := p.request(t)
	token, lenses := start(t, p.rev, id)
	p.rev.Must(t, "verify", "--review", id)
	answer(t, p.rev, id, lenses, false)
	code, _, msg, _ := submit(t, p.rev, "pass", token)
	if code != 1 || !strings.Contains(msg, "the adversarial checklist has unanswered questions: 1, 2, 3, 4, 5, 6, 7") {
		t.Fatalf("%d %s", code, msg)
	}
	res := p.rev.Run("review", "checklist", "answer", "--lens", "adversarial", "--item", "1", "--note", "fine", "--json")
	if c, _ := errOf(t, res); res.Code != 2 || c != "AR-E0913" {
		t.Fatalf("a one-word answer is too short: %d %s", res.Code, c)
	}
	answer(t, p.rev, id, nil, true)
	if code, _, msg, _ := submit(t, p.rev, "pass", token); code != 0 {
		t.Fatalf("%d %s", code, msg)
	}
}

func TestAR_AC_07131_TheRoundAfterTheLimitIsRefusedAndEscalated(t *testing.T) {
	p := newReviewProject(t, "limits:\n    task_attempts: 3\n    review_rounds: 1\n    same_failure_repeats: 3\n    lock_wait_seconds: 30\n    lease_minutes: 30\n    checkpoint_minutes: 10")
	id := p.request(t)
	token, _ := start(t, p.rev, id)
	p.rev.Must(t, "review", "finding", "add", "--severity", "blocker", "--lens", "spec", "--file", "internal/auth/session.go", "--text", "no session is stored")
	if code, _, msg, _ := submit(t, p.rev, "request_changes", token); code != 0 {
		t.Fatalf("%d %s", code, msg)
	}
	testkit.WriteFile(t, p.dir, "internal/auth/store.go", "package auth\n")
	commit(t, p.dir, "feat(auth): store", p.task)
	p.impl.Must(t, "feature", "verify", p.feat)
	res := p.impl.Run("review", "request", p.feat, "--json")
	code, msg := errOf(t, res)
	if res.Code != 5 || code != "AR-E0902" || !strings.Contains(msg, "round limit of 1") {
		t.Fatalf("the round after the limit: %d %s %s", res.Code, code, msg)
	}
	st := data(t, p.impl.Run("feature", "status", p.feat, "--json"))
	var f5 map[string]any
	for _, x := range st["prerequisites"].([]any) {
		if x.(map[string]any)["id"] == "F5" {
			f5 = x.(map[string]any)
		}
	}
	if f5["pass"] != false || !strings.Contains(strings.Join(strs(f5["detail"]), " "), "review rounds ended without PASS") {
		t.Fatalf("the escalation is open: %v", f5)
	}
	if res := p.impl.Run("review", "request", p.feat, "--json"); res.Code != 5 {
		t.Fatalf("still refused while the escalation is open: %d", res.Code)
	}
}

func TestAR_AC_07141_APlanReviewIsBoundToTheProposedRevision(t *testing.T) {
	p := newProject(t, false)
	implID := p.session(t)
	impl := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": implID}}
	if res := impl.Run("review", "request", "--plan", p.plan, "--json"); res.Code != 1 {
		t.Fatalf("no proposed revision: %d", res.Code)
	} else if c, _ := errOf(t, res); c != "AR-E0914" {
		t.Fatalf("code %s", c)
	}
	impl.Must(t, "plan", "propose", "--reason", "first complete plan")
	v := data(t, impl.Must(t, "review", "request", "--plan", p.plan, "--json"))
	id := v["id"].(string)
	if v["kind"] != "plan" || v["revision"].(float64) != 1 || !strings.HasPrefix(v["revision_hash"].(string), "sha256:") ||
		strings.Join(strs(v["lenses"]), ",") != "completeness,consistency,feasibility,testability,traceability,risk,simplicity" {
		t.Fatalf("plan review: %v", v)
	}
	res := impl.Run("review", "start", id, "--json")
	if c, msg := errOf(t, res); c != "AR-E0903" || !strings.Contains(msg, "proposed the revision") {
		t.Fatalf("the proposer cannot review: %d %s %s", res.Code, c, msg)
	}
	rp := &reviewProject{doneProject: &doneProject{project: p}}
	rev := rp.runner(rp.reviewer(t))
	token, lenses := start(t, rev, id)
	answer(t, rev, id, lenses, false)
	if code, _, msg, d := submit(t, rev, "pass", token); code != 0 || d["verdict"] != "pass" {
		t.Fatalf("plan review pass: %d %s %v", code, msg, d)
	}
	// A newer proposed revision makes the review stale and a new review covers it.
	fill(t, p.dir, p.featFile, "title", "Sign in with a password")
	impl.Must(t, "plan", "propose", "--reason", "second look")
	if old := data(t, p.r.Must(t, "review", "show", id, "--json")); old["stale"] != true {
		t.Fatalf("a newer revision makes the review stale: %v", old["stale"])
	}
	v2 := data(t, impl.Must(t, "review", "request", "--plan", p.plan, "--json"))
	if v2["revision"].(float64) != 2 || v2["round"].(float64) != 2 {
		t.Fatalf("the review of revision 2: %v %v", v2["revision"], v2["round"])
	}
}

func TestAR_AC_07151_AnImplementerCannotReviewAndNoReviewerCommandApproves(t *testing.T) {
	p := newReviewProject(t, "")
	id := p.request(t)
	res := p.impl.Run("review", "start", id, "--json")
	if c, msg := errOf(t, res); res.Code != 1 || c != "AR-E0903" || !strings.Contains(msg, "worked on a task of the feature") {
		t.Fatalf("the implementer cannot start the review: %d %s %s", res.Code, c, msg)
	}
	token, _ := start(t, p.rev, id)
	if code, ecode, _, _ := submit(t, p.impl, "pass", token); code == 0 || ecode == "" {
		t.Fatalf("the implementer cannot submit, even with the token: %d %s", code, ecode)
	}
	help := p.r.Must(t, "help").Stdout
	for _, line := range strings.Split(help, "\n") {
		if strings.Contains(line, "approve") && strings.Contains(line, "review ") {
			t.Fatalf("a review command approves: %s", line)
		}
	}
	if res := p.rev.Run("approve", "--json"); res.Code == 0 {
		t.Fatal("a reviewer session approved something")
	}
}

// A tag named like the feature branch must not stand in for the branch: git resolves a bare name to the tag first,
// so a tag at the reviewed commit would make an unreviewed head look reviewed and verified.
func TestFeatureStatusReadsTheBranchNotATagOfTheSameName(t *testing.T) {
	p := newReviewProject(t, "")
	p.passReview(t)
	reviewed := p.git(t, "rev-parse", "refs/heads/"+p.branch)
	testkit.WriteFile(t, p.dir, "internal/auth/extra.go", "package auth\n\n// Extra was never reviewed.\nfunc Extra() {}\n")
	commit(t, p.dir, "feat(auth): unreviewed change", p.task)
	p.git(t, "tag", p.branch, reviewed)
	for _, id := range []string{"F2", "F3"} {
		if pr := prereq(t, p.impl, p.feat, id); pr["pass"] == true {
			t.Fatalf("%s passes for the unreviewed head because the tag %s stands at the reviewed commit: %v", id, p.branch, pr["detail"])
		}
	}
	if res := p.impl.Run("approval", "request", "--feature", p.feat, "--json"); res.Code == 0 {
		t.Fatalf("an approval was requested for an unreviewed head:\n%s", res.Stdout)
	}
	// The same holds for the target: a tag "main" at the feature head would leave the next round nothing to review.
	p.impl.Must(t, "feature", "verify", p.feat)
	p.git(t, "tag", "main", "refs/heads/"+p.branch)
	d := data(t, p.impl.Must(t, "review", "request", p.feat, "--json"))
	if files := strs(d["files"]); !contains(files, "internal/auth/extra.go") {
		t.Fatalf("the review range was taken from the tag main: files %v", files)
	}
}
