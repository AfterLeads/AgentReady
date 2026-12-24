package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// compact removes the spaces that pretty-printed JSON puts after a colon.
func compact(s string) string { return strings.ReplaceAll(s, `": `, `":`) }

// passReview takes a review project to a PASS review at head.
func (p *reviewProject) passReview(t *testing.T) string {
	t.Helper()
	id := p.request(t)
	token, lenses := start(t, p.rev, id)
	p.rev.Must(t, "verify", "--review", id)
	answer(t, p.rev, id, lenses, true)
	if code, ecode, msg, _ := submit(t, p.rev, "pass", token); code != 0 {
		t.Fatalf("pass: %d %s %s", code, ecode, msg)
	}
	return id
}

// approvalProject is a feature with a PASS review and a pending merge approval.
type approvalProject struct {
	*reviewProject
	review, approval string
	card             string
}

func newApprovalProject(t *testing.T, limits string) *approvalProject {
	t.Helper()
	p := newReviewProject(t, limits)
	rev := p.passReview(t)
	res := p.impl.Must(t, "approval", "request", "--feature", p.feat, "--json")
	d := data(t, res)
	return &approvalProject{reviewProject: p, review: rev, approval: d["id"].(string), card: d["card"].(string)}
}

// human is a runner for the person at the terminal: no session, no agent marker.
func (p *reviewProject) human() *testkit.Runner {
	return &testkit.Runner{Dir: p.dir, Clock: p.clock}
}

func (p *approvalProject) approvalView(t *testing.T) map[string]any {
	t.Helper()
	return data(t, p.r.Must(t, "approval", "show", p.approval, "--json"))
}

func (p *reviewProject) approved(t *testing.T) bool {
	t.Helper()
	v := data(t, p.r.Must(t, "task", "show", p.task, "--json"))
	return v["approval"].(map[string]any)["approved"].(bool)
}

func prereq(t *testing.T, r *testkit.Runner, feature, id string) map[string]any {
	t.Helper()
	st := data(t, r.Run("feature", "status", feature, "--json"))
	for _, x := range st["prerequisites"].([]any) {
		if m := x.(map[string]any); m["id"] == id {
			return m
		}
	}
	t.Fatalf("no prerequisite %s", id)
	return nil
}

// decidedEvents counts the decisions on approvals other than the policy approvals the test set-up made.
func decidedEvents(t *testing.T, r *testkit.Runner) int {
	t.Helper()
	n := 0
	for _, x := range r.Must(t, "log", "show", "--type", "approval.decided", "--json").JSON(t)["data"].([]any) {
		if d, _ := x.(map[string]any)["data"].(map[string]any); d["kind"] != "policy" {
			n++
		}
	}
	return n
}

func TestAR_AC_08021_ApproveNeedsTheHumanChannelAndRecordsASealedDecision(t *testing.T) {
	p := newApprovalProject(t, "")
	for _, want := range []string{"AgentReady approval needed — " + p.approval + " (merge " + p.feat + " → main)", "Covers  : " + p.task,
		"Review  : " + p.review + " PASS (round 1)", "Approve : in your own terminal →  agentready approve " + p.approval,
		"Deny    : in your own terminal →  agentready deny " + p.approval + " --note \"what you saw\"", "Expires : 2026-12-14 09:00 UTC"} {
		if !strings.Contains(p.card, want) {
			t.Fatalf("the card lacks %q:\n%s", want, p.card)
		}
	}
	h := p.human()
	// No terminal.
	if res := h.Run("approve", p.approval); res.Code != 5 || !strings.Contains(res.Stderr, "AR-E0401") {
		t.Fatalf("no terminal: %d %s", res.Code, res.Stderr)
	}
	// Git Bash's MinTTY window is not a terminal either; the person there is told where to run it.
	mintty := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"MSYSTEM": "MINGW64", "TERM_PROGRAM": "mintty"}}
	if res := mintty.Run("approve", p.approval); res.Code != 5 || !strings.Contains(res.Stderr, "AR-E0404") || !strings.Contains(res.Stderr, "winpty agentready approve "+p.approval) {
		t.Fatalf("MinTTY: %d %s", res.Code, res.Stderr)
	}
	// A terminal, but an agent marker in the environment.
	marked := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"CLAUDECODE": "1"}}
	if res := marked.RunHuman("approve", p.approval); res.Code != 5 || !strings.Contains(res.Stderr, "AR-E0401") {
		t.Fatalf("agent marker: %d %s", res.Code, res.Stderr)
	}
	// A terminal and a wrong code.
	wrong := &testkit.Runner{Dir: p.dir, Clock: p.clock, TTY: true, Input: "ZZZZ\n"}
	if res := wrong.Run("approve", p.approval); res.Code != 5 || !strings.Contains(res.Stderr, "AR-E0403") {
		t.Fatalf("wrong code: %d %s", res.Code, res.Stderr)
	}
	if n := decidedEvents(t, p.r); n != 0 || p.approvalView(t)["effective"] != "pending" || p.approved(t) {
		t.Fatalf("nothing may be recorded: %d events", n)
	}
	// The human at the terminal sees the card and types the code.
	res := h.RunHuman("approve", p.approval)
	if res.Code != 0 || !strings.Contains(res.Stderr, "AgentReady approval needed") || !strings.Contains(res.Stdout, "Next    : the agent continues with 'agentready merge "+p.feat+"'") {
		t.Fatalf("human approve: %d\n%s\n%s", res.Code, res.Stdout, res.Stderr)
	}
	v := p.approvalView(t)
	d := v["decision"].(map[string]any)
	if v["effective"] != "approved" || v["sealed"] != true || d["channel"] != "tty" || d["by"] != "human" || d["approved"] != true || len(v["mac"].(string)) != 64 {
		t.Fatalf("sealed decision: %v", v)
	}
	if n := decidedEvents(t, p.r); n != 1 {
		t.Fatalf("one decision event: %d", n)
	}
	if !strings.Contains(compact(p.r.Must(t, "log", "show", "--type", "approval.decided", "--json").Stdout), `"role":"human"`) {
		t.Fatal("the decision is the human's, not the live session's")
	}
}

func TestAR_AC_04022_AnApprovalSetsApprovedOnExactlyTheCoveredTasks(t *testing.T) {
	p := newApprovalProject(t, "")
	v := p.approvalView(t)
	if got := strings.Join(strs(v["subject"].(map[string]any)["tasks"]), ","); got != p.task {
		t.Fatalf("covered tasks: %s", got)
	}
	if p.approved(t) {
		t.Fatal("a pending approval approves nothing")
	}
	p.human().RunHuman("approve", p.approval)
	if !p.approved(t) {
		t.Fatal("the covered task is approved")
	}
	tv := data(t, p.r.Must(t, "task", "show", p.task, "--json"))
	if tv["status"] != "approved" || tv["approval"].(map[string]any)["approval"] != p.approval {
		t.Fatalf("task view: %v %v", tv["status"], tv["approval"])
	}
	if f4 := prereq(t, p.impl, p.feat, "F4"); f4["pass"] != true {
		t.Fatalf("F4: %v", f4)
	}
	if st := data(t, p.impl.Run("feature", "status", p.feat, "--json")); st["eligible"] != true {
		t.Fatalf("eligible after approval: %v", st)
	}
}

func TestAR_AC_08011_AnApprovalStoresItsBinding(t *testing.T) {
	p := newApprovalProject(t, "")
	raw := vaultFile(t, p.dir, "records/approvals/"+p.approval+".json")
	var rec map[string]any
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		t.Fatal(err)
	}
	s := rec["subject"].(map[string]any)
	head := strings.TrimSpace(testkit.Git(t, p.dir, "rev-parse", p.branch))
	tree := strings.TrimSpace(testkit.Git(t, p.dir, "rev-parse", p.branch+"^{tree}"))
	if s["branch"] != p.branch || s["head"] != head || s["tree"] != tree || s["target"] != "main" || s["plan"] != p.plan ||
		s["plan_revision"].(float64) != 1 || !strings.HasPrefix(s["plan_hash"].(string), "sha256:") ||
		len(strs(s["reviews"])) != 1 || len(strs(s["runs"])) < 2 || rec["kind"] != "merge" || rec["status"] != "pending" {
		t.Fatalf("binding: %v", rec)
	}
}

func TestAR_AC_08061_ANewCommitAndANewPlanRevisionInvalidateTheApproval(t *testing.T) {
	t.Run("new commit", func(t *testing.T) {
		p := newApprovalProject(t, "")
		p.human().RunHuman("approve", p.approval)
		testkit.WriteFile(t, p.dir, "internal/auth/extra.go", "package auth\n")
		commit(t, p.dir, "feat(auth): extra", p.task)
		if p.approved(t) {
			t.Fatal("a new commit clears approval.approved")
		}
		if v := p.approvalView(t); v["effective"] != "invalidated" || !strings.Contains(v["problem"].(string), "a new commit on "+p.branch) {
			t.Fatalf("invalidated: %v %v", v["effective"], v["problem"])
		}
		p.impl.Must(t, "checkpoint", "--note", "after the extra commit") // any changing command records it
		if !strings.Contains(p.r.Must(t, "log", "show", "--type", "approval.invalidated").Stdout, p.approval) {
			t.Fatal("the invalidation is recorded")
		}
		if f4 := prereq(t, p.impl, p.feat, "F4"); f4["pass"] != false {
			t.Fatalf("F4 after a new commit: %v", f4)
		}
	})
	t.Run("new plan revision", func(t *testing.T) {
		p := newApprovalProject(t, "")
		p.human().RunHuman("approve", p.approval)
		p.impl.Must(t, "pcr", "open", "--plan", p.plan, "--reason", "rename the feature")
		fill(t, p.dir, p.featFile, "title", "Sign in with a password")
		p.impl.Must(t, "pcr", "propose")
		if p.approved(t) {
			t.Fatal("a new plan revision clears approval.approved")
		}
		v := p.approvalView(t)
		if v["effective"] != "invalidated" || !strings.Contains(v["problem"].(string), "revision 2 of "+p.plan) {
			t.Fatalf("invalidated by the revision: %v %v", v["effective"], v["problem"])
		}
	})
}

func TestAR_AC_08051_AMissingOrAlteredSealIsIgnoredAndReported(t *testing.T) {
	p := newApprovalProject(t, "")
	p.human().RunHuman("approve", p.approval)
	key := filepath.Join(os.Getenv("AGENTREADY_HOME"), "approval.key")
	st, err := os.Stat(key)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("key mode %o", st.Mode().Perm())
	}
	if rel, err := filepath.Rel(p.dir, key); err == nil && !strings.HasPrefix(rel, "..") {
		t.Fatalf("the key lies inside the repository: %s", key)
	}
	path := "records/approvals/" + p.approval + ".json"
	var rec map[string]any
	if err := json.Unmarshal([]byte(vaultFile(t, p.dir, path)), &rec); err != nil {
		t.Fatal(err)
	}
	rec["decision"].(map[string]any)["note"] = "changed by hand"
	b, _ := json.Marshal(rec)
	writeVault(t, p.dir, path, string(b))
	if v := p.approvalView(t); v["effective"] != "unsealed" || v["sealed"] != false {
		t.Fatalf("an altered record is ignored: %v %v", v["effective"], v["sealed"])
	}
	if p.approved(t) {
		t.Fatal("an altered record approves nothing")
	}
	doc := p.r.Run("doctor").Stdout
	if !strings.Contains(doc, p.approval) || !strings.Contains(doc, "seal") {
		t.Fatalf("doctor reports the record:\n%s", doc)
	}
	// A record without its mac is ignored too.
	delete(rec, "mac")
	b, _ = json.Marshal(rec)
	writeVault(t, p.dir, path, string(b))
	if v := p.approvalView(t); v["effective"] != "unsealed" {
		t.Fatalf("a record without a seal: %v", v["effective"])
	}
}

func TestAR_AC_00101_TheKeyIsUserOnlyOutsideTheRepositoryAndRefusedWhenWider(t *testing.T) {
	p := newReviewProject(t, "")
	p.passReview(t)
	if runtime.GOOS != "windows" {
		key := filepath.Join(os.Getenv("AGENTREADY_HOME"), "approval.key")
		if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(key, []byte(strings.Repeat("ab", 32)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(key, 0o644); err != nil { // the set-up may already have made a key
			t.Fatal(err)
		}
		res := p.impl.Run("approval", "request", "--feature", p.feat, "--json")
		if c, msg := errOf(t, res); res.Code != 4 || c != "AR-E0920" || !strings.Contains(msg, "owner only") {
			t.Fatalf("a key readable by others is refused: %d %s %s", res.Code, c, msg)
		}
		if err := os.Remove(key); err != nil {
			t.Fatal(err)
		}
	}
	home := os.Getenv("AGENTREADY_HOME")
	t.Setenv("AGENTREADY_HOME", filepath.Join(p.dir, ".keys"))
	res := p.impl.Run("approval", "request", "--feature", p.feat, "--json")
	if c, msg := errOf(t, res); c != "AR-E0920" || !strings.Contains(msg, "inside the repository") {
		t.Fatalf("a key inside the repository is refused: %d %s %s", res.Code, c, msg)
	}
	t.Setenv("AGENTREADY_HOME", home)
	d := data(t, p.impl.Must(t, "approval", "request", "--feature", p.feat, "--json"))
	key := filepath.Join(os.Getenv("AGENTREADY_HOME"), "approval.key")
	st, err := os.Stat(key)
	if err != nil {
		t.Fatalf("the first request creates the key: %v", err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("new key mode %o", st.Mode().Perm())
	}
	if d["sealed"] != true {
		t.Fatalf("sealed with the new key: %v", d)
	}
}

func TestAR_AC_08052_KeyRotateNeedsTheHumanAndInvalidatesPendingApprovals(t *testing.T) {
	p := newApprovalProject(t, "")
	key := filepath.Join(os.Getenv("AGENTREADY_HOME"), "approval.key")
	before, _ := os.ReadFile(key)
	if res := p.impl.Run("key", "rotate"); res.Code != 5 {
		t.Fatalf("an agent cannot rotate: %d", res.Code)
	}
	if after, _ := os.ReadFile(key); string(after) != string(before) {
		t.Fatal("the key changed without the human")
	}
	res := p.human().RunHuman("key", "rotate")
	if res.Code != 0 || !strings.Contains(res.Stdout, p.approval) {
		t.Fatalf("human rotate: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if after, _ := os.ReadFile(key); string(after) == string(before) {
		t.Fatal("a new key replaces the old one")
	}
	v := p.approvalView(t)
	if v["effective"] != "invalidated" || v["sealed"] != true || v["end_reason"] != "the key was rotated" {
		t.Fatalf("the pending approval is invalid and sealed with the new key: %v %v %v", v["effective"], v["sealed"], v["end_reason"])
	}
	if res := p.human().RunHuman("approve", p.approval); res.Code != 7 {
		t.Fatalf("an invalidated approval cannot be approved: %d %s", res.Code, res.Stderr)
	}
	d := data(t, p.impl.Must(t, "approval", "request", "--feature", p.feat, "--json"))
	if d["id"] == p.approval || d["effective"] != "pending" {
		t.Fatalf("a new request after rotation: %v", d)
	}
}

func TestAR_AC_08071_OnlyAHumanDecisionSetsApproved(t *testing.T) {
	p := newApprovalProject(t, "")
	marked := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_AGENT": "opencode"}}
	wrong := &testkit.Runner{Dir: p.dir, Clock: p.clock, TTY: true, Input: "AAAA\n"}
	type attempt struct {
		name string
		run  func() testkit.Result
	}
	attempts := []attempt{
		{"implementer approve", func() testkit.Result { return p.impl.Run("approve", p.approval) }},
		{"reviewer approve", func() testkit.Result { return p.rev.Run("approve", p.approval) }},
		{"implementer approve at a terminal", func() testkit.Result { return p.impl.RunHuman("approve", p.approval) }},
		{"agent marker at a terminal", func() testkit.Result { return marked.RunHuman("approve", p.approval) }},
		{"wrong code", func() testkit.Result { return wrong.Run("approve", p.approval) }},
		{"json at a terminal", func() testkit.Result { return p.human().RunHuman("approve", p.approval, "--json") }},
		{"approval request again", func() testkit.Result { return p.impl.Run("approval", "request", "--feature", p.feat) }},
		{"review show", func() testkit.Result { return p.rev.Run("review", "show", p.review) }},
		{"feature status", func() testkit.Result { return p.impl.Run("feature", "status", p.feat) }},
		{"task done", func() testkit.Result { return p.impl.Run("task", "done", p.task) }},
		{"agent key rotate", func() testkit.Result { return p.impl.Run("key", "rotate") }},
	}
	for _, a := range attempts {
		a.run()
		if p.approved(t) {
			t.Fatalf("%s set approval.approved", a.name)
		}
	}
	if n := decidedEvents(t, p.r); n != 0 {
		t.Fatalf("no decision was recorded: %d", n)
	}
	if res := p.human().RunHuman("approve", p.approval); res.Code != 0 || !p.approved(t) {
		t.Fatalf("the human decision sets it: %d %s", res.Code, res.Stderr)
	}
}

func TestAR_AC_08101_ResolveRecordsTheHumanDecisionAndAppliesIt(t *testing.T) {
	limits := "limits:\n    task_attempts: 3\n    review_rounds: 1\n    same_failure_repeats: 3\n    lock_wait_seconds: 30\n    lease_minutes: 30\n    checkpoint_minutes: 10"
	escalate := func(t *testing.T) (*reviewProject, string) {
		t.Helper()
		p := newReviewProject(t, limits)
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
		code, _ := errOf(t, res)
		if code != "AR-E0902" {
			t.Fatalf("escalation expected: %s", code)
		}
		return p, res.JSON(t)["error"].(map[string]any)["details"].(map[string]any)["escalation"].(string)
	}
	t.Run("extend", func(t *testing.T) {
		p, esc := escalate(t)
		if res := p.human().RunHuman("resolve", esc, "--decision", "extend:0"); res.Code != 2 {
			t.Fatalf("extend needs 1 to 20: %d %s", res.Code, res.Stderr)
		}
		if res := p.human().RunHuman("resolve", esc, "--decision", "accept"); res.Code != 2 || !strings.Contains(res.Stderr, "AR-E0926") {
			t.Fatalf("accept is not a decision for this escalation: %d %s", res.Code, res.Stderr)
		}
		res := p.human().RunHuman("resolve", esc, "--decision", "extend:1", "--note", "one more round")
		if res.Code != 0 || !strings.Contains(res.Stdout, "1 more review rounds") {
			t.Fatalf("extend: %d %s %s", res.Code, res.Stdout, res.Stderr)
		}
		ev := compact(p.r.Must(t, "log", "show", "--type", "escalation.resolved", "--json").Stdout)
		if !strings.Contains(ev, `"decision":"extend:1"`) || !strings.Contains(ev, `"channel":"tty"`) {
			t.Fatalf("the decision is recorded: %s", ev)
		}
		if f5 := prereq(t, p.impl, p.feat, "F5"); f5["pass"] != true {
			t.Fatalf("F5 after the decision: %v", f5)
		}
		if res := p.impl.Run("review", "request", p.feat, "--json"); res.Code != 0 {
			t.Fatalf("the extension allows the next round: %d %s", res.Code, res.Stdout)
		}
		if res := p.human().RunHuman("resolve", esc, "--decision", "cancel"); res.Code != 7 {
			t.Fatalf("a resolved escalation is not decided twice: %d", res.Code)
		}
	})
	t.Run("replan", func(t *testing.T) {
		p, esc := escalate(t)
		if res := p.human().RunHuman("resolve", esc, "--decision", "replan"); res.Code != 0 {
			t.Fatalf("replan: %d %s", res.Code, res.Stderr)
		}
		if f5 := prereq(t, p.impl, p.feat, "F5"); f5["pass"] != false {
			t.Fatalf("F5 while re-planning: %v", f5)
		}
	})
	t.Run("takeover and cancel", func(t *testing.T) {
		p, esc := escalate(t)
		if res := p.human().RunHuman("resolve", esc, "--decision", "takeover", "--note", "I will finish it"); res.Code != 0 || !strings.Contains(res.Stdout, "the human continues") {
			t.Fatalf("takeover: %d %s %s", res.Code, res.Stdout, res.Stderr)
		}
		recs := strings.Count(compact(p.r.Must(t, "approval", "list", "--json").Stdout), `"kind":"escalation"`)
		if recs != 1 {
			t.Fatalf("one sealed decision record of kind escalation: %d", recs)
		}
	})
}

func TestAR_AC_04122_OnlyAHumanResolveClearsAnEscalation(t *testing.T) {
	limits := "limits:\n    task_attempts: 3\n    review_rounds: 1\n    same_failure_repeats: 3\n    lock_wait_seconds: 30\n    lease_minutes: 30\n    checkpoint_minutes: 10"
	p := newReviewProject(t, limits)
	id := p.request(t)
	token, _ := start(t, p.rev, id)
	p.rev.Must(t, "review", "finding", "add", "--severity", "blocker", "--lens", "spec", "--file", "internal/auth/session.go", "--text", "no session is stored")
	submit(t, p.rev, "request_changes", token)
	testkit.WriteFile(t, p.dir, "internal/auth/store.go", "package auth\n")
	commit(t, p.dir, "feat(auth): store", p.task)
	p.impl.Must(t, "feature", "verify", p.feat)
	res := p.impl.Run("review", "request", p.feat, "--json")
	esc := res.JSON(t)["error"].(map[string]any)["details"].(map[string]any)["escalation"].(string)
	for _, r := range []*testkit.Runner{p.impl, p.rev} {
		if res := r.Run("resolve", esc, "--decision", "extend:2"); res.Code != 5 {
			t.Fatalf("an agent cannot resolve: %d", res.Code)
		}
	}
	if f5 := prereq(t, p.impl, p.feat, "F5"); f5["pass"] != false {
		t.Fatalf("still open: %v", f5)
	}
	if res := p.human().RunHuman("resolve", esc, "--decision", "extend:2"); res.Code != 0 {
		t.Fatalf("the human resolves: %d %s", res.Code, res.Stderr)
	}
	st := data(t, p.r.Must(t, "status", "--json"))
	raw, _ := json.Marshal(st)
	if strings.Contains(string(raw), `"status":"open"`) && strings.Contains(string(raw), esc) {
		t.Fatalf("the escalation is resolved: %s", raw)
	}
}

func TestAR_AC_07142_APlanApprovalNeedsAPassPlanReviewOfTheProposedRevision(t *testing.T) {
	p := newProject(t, false)
	implID := p.session(t)
	impl := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": implID}}
	impl.Must(t, "plan", "propose", "--reason", "first complete plan")
	if res := impl.Run("approval", "request", "--plan", p.plan, "--json"); res.Code != 1 {
		t.Fatalf("no plan review: %d", res.Code)
	} else if c, _ := errOf(t, res); c != "AR-E0924" {
		t.Fatalf("code %s", c)
	}
	id := data(t, impl.Must(t, "review", "request", "--plan", p.plan, "--json"))["id"].(string)
	rp := &reviewProject{doneProject: &doneProject{project: p}}
	rev := rp.runner(rp.reviewer(t))
	token, lenses := start(t, rev, id)
	if res := impl.Run("approval", "request", "--plan", p.plan, "--json"); res.Code != 1 {
		t.Fatalf("an unfinished plan review: %d", res.Code)
	} else if _, msg := errOf(t, res); !strings.Contains(msg, "is started") {
		t.Fatalf("why: %s", msg)
	}
	answer(t, rev, id, lenses, false)
	if code, _, msg, _ := submit(t, rev, "pass", token); code != 0 {
		t.Fatalf("plan review pass: %d %s", code, msg)
	}
	res := impl.Must(t, "approval", "request", "--plan", p.plan)
	if !strings.Contains(res.Stdout, "(plan "+p.plan+" revision 1)") || !strings.Contains(res.Stdout, "Overview: ") || !strings.Contains(res.Stdout, "1 feature · 1 task") {
		t.Fatalf("plan card:\n%s", res.Stdout)
	}
}

// planApproval proposes the plan, passes its review and requests its approval.
func planApproval(t *testing.T) (*project, *testkit.Runner, string) {
	t.Helper()
	p := newProject(t, false)
	implID := p.session(t)
	impl := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": implID}}
	impl.Must(t, "plan", "propose", "--reason", "first complete plan")
	id := data(t, impl.Must(t, "review", "request", "--plan", p.plan, "--json"))["id"].(string)
	rp := &reviewProject{doneProject: &doneProject{project: p}}
	rev := rp.runner(rp.reviewer(t))
	token, lenses := start(t, rev, id)
	answer(t, rev, id, lenses, false)
	if code, _, msg, _ := submit(t, rev, "pass", token); code != 0 {
		t.Fatalf("plan review pass: %d %s", code, msg)
	}
	apr := data(t, impl.Must(t, "approval", "request", "--plan", p.plan, "--json"))["id"].(string)
	return p, impl, apr
}

func TestAR_AC_02142_AHumanApprovalOfTheProposedRevisionMovesThePlanToApproved(t *testing.T) {
	p, impl, apr := planApproval(t)
	status := func() string { return data(t, p.r.Must(t, "plan", "status", p.plan, "--json"))["status"].(string) }
	if s := status(); s != "proposed" {
		t.Fatalf("before the decision: %s", s)
	}
	for _, res := range []testkit.Result{impl.Run("approve", apr), impl.RunHuman("approve", apr)} {
		if res.Code != 5 {
			t.Fatalf("an agent approves nothing: %d", res.Code)
		}
	}
	if s := status(); s != "proposed" {
		t.Fatalf("still proposed: %s", s)
	}
	h := &testkit.Runner{Dir: p.dir, Clock: p.clock}
	if res := h.RunHuman("approve", apr); res.Code != 0 {
		t.Fatalf("human: %d %s", res.Code, res.Stderr)
	}
	ps := data(t, p.r.Must(t, "plan", "status", p.plan, "--json"))
	if ps["status"] != "approved" || ps["baseline"].(float64) != 1 || ps["proposed"].(float64) != 0 {
		t.Fatalf("approved baseline: %v", ps)
	}
	if v := data(t, p.r.Must(t, "approval", "show", apr, "--json")); v["effective"] != "consumed" {
		t.Fatalf("the plan approval is used up by the baseline: %v", v["effective"])
	}
}

func TestAR_AC_08121_APlanBaselineApprovalBindsToTheRevisionHash(t *testing.T) {
	p, _, apr := planApproval(t)
	v := data(t, p.r.Must(t, "approval", "show", apr, "--json"))
	s := v["subject"].(map[string]any)
	if s["plan_revision"].(float64) != 1 || !strings.HasPrefix(s["plan_hash"].(string), "sha256:") {
		t.Fatalf("binding: %v", s)
	}
	fill(t, p.dir, p.featFile, "title", "Sign in with a password")
	v = data(t, p.r.Must(t, "approval", "show", apr, "--json"))
	if v["effective"] != "invalidated" || !strings.Contains(v["problem"].(string), "changed after revision 1") {
		t.Fatalf("a changed item invalidates: %v %v", v["effective"], v["problem"])
	}
	h := &testkit.Runner{Dir: p.dir, Clock: p.clock}
	if res := h.RunHuman("approve", apr); res.Code != 7 {
		t.Fatalf("a stale plan approval cannot be approved: %d %s", res.Code, res.Stderr)
	}
	if st := data(t, p.r.Must(t, "plan", "status", p.plan, "--json")); st["status"] != "proposed" {
		t.Fatalf("the plan is not approved: %v", st["status"])
	}
}

func TestAR_AC_08021_ADenialBecomesABlockerFindingAndSandboxApprovesAutomatically(t *testing.T) {
	p := newApprovalProject(t, "")
	if res := p.human().RunHuman("deny", p.approval); res.Code != 2 {
		t.Fatalf("deny needs a note: %d", res.Code)
	}
	res := p.human().RunHuman("deny", p.approval, "--note", "the error message shows the password")
	if res.Code != 0 {
		t.Fatalf("deny: %d %s", res.Code, res.Stderr)
	}
	if v := p.approvalView(t); v["effective"] != "denied" {
		t.Fatalf("denied: %v", v["effective"])
	}
	rv := compact(p.r.Must(t, "review", "show", p.review, "--json").Stdout)
	if !strings.Contains(rv, `"lens":"human"`) || !strings.Contains(rv, "the error message shows the password") || !strings.Contains(rv, `"severity":"blocker"`) {
		t.Fatalf("the note is a blocker finding of the human lens:\n%s", rv)
	}
	if f4 := prereq(t, p.impl, p.feat, "F4"); f4["pass"] != false {
		t.Fatalf("F4 after a denial: %v", f4)
	}

	sb := newReviewProject(t, "")
	cfg := vaultFile(t, sb.dir, "config.yaml")
	cfg = regexp.MustCompile(`(?m)^(\s+channels:\s*\n\s+- )tty`).ReplaceAllString(strings.Replace(cfg, "profile: guarded", "profile: sandbox", 1), "${1}auto")
	writeVault(t, sb.dir, "config.yaml", cfg)
	testkit.AcceptPolicy(t, sb.dir, sb.clock)
	if !regexp.MustCompile(`channels:\s*\n\s+- auto`).MatchString(vaultFile(t, sb.dir, "config.yaml")) {
		t.Fatal("the test config did not change")
	}
	sb.passReview(t)
	d := data(t, sb.impl.Must(t, "approval", "request", "--feature", sb.feat, "--json"))
	if d["effective"] != "approved" || !strings.Contains(d["card"].(string), "SANDBOX") || d["decision"].(map[string]any)["channel"] != "auto" {
		t.Fatalf("sandbox approves automatically with a banner: %v", d)
	}
	if !sb.approved(t) {
		t.Fatal("the sandbox approval approves the covered tasks")
	}
}

// A sealed record counts only under its own identifier: the record of another approval copied over this one's file
// carries a valid seal, but it is not this approval and binds nothing of this feature.
func TestASealedRecordCopiedUnderAnotherIdentifierIsIgnored(t *testing.T) {
	p := newMergeProject(t)
	dir := filepath.Join(p.dir, ".agentready", "records", "approvals")
	var other string
	entries, _ := os.ReadDir(dir)
	for _, en := range entries {
		if id := strings.TrimSuffix(en.Name(), ".json"); id != p.approval && strings.HasSuffix(en.Name(), ".json") {
			other = id
		}
	}
	if other == "" {
		t.Fatalf("no other approval record beside %s", p.approval)
	}
	b, err := os.ReadFile(filepath.Join(dir, other+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, p.approval+".json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, p.dir, "internal/auth/after.go", "package auth\n")
	commit(t, p.dir, "feat(auth): after the approval", p.task)
	if f4 := prereq(t, p.impl, p.feat, "F4"); f4["pass"] == true {
		t.Fatalf("F4 holds through the record of %s copied over %s: %v", other, p.approval, f4["detail"])
	}
}

// A human's denial is a blocker finding that only a fix the reviewer confirms closes: a reviewer can neither withdraw
// it nor lower its severity, as it can for a finding a reviewer raised.
func TestAReviewerCannotWithdrawOrSoftenAHumanDenial(t *testing.T) {
	p := newApprovalProject(t, "")
	if res := p.human().RunHuman("deny", p.approval, "--note", "the error message shows the password"); res.Code != 0 {
		t.Fatalf("deny: %d %s", res.Code, res.Stderr)
	}
	var human string
	for _, x := range p.r.Must(t, "finding", "list", "--subject", p.feat, "--json").JSON(t)["data"].([]any) {
		if f := x.(map[string]any); f["lens"] == "human" {
			human = f["id"].(string)
		}
	}
	if human == "" {
		t.Fatal("no finding of the human lens after the denial")
	}
	testkit.WriteFile(t, p.dir, "internal/auth/message.go", "package auth\n\n// Message hides the password.\nfunc Message() {}\n")
	commit(t, p.dir, "fix(auth): hide the password", p.task)
	p.impl.Must(t, "feature", "verify", p.feat)
	id := p.request(t)
	start(t, p.rev, id)
	for _, args := range [][]string{{"--status", "withdrawn"}, {"--severity", "minor"}} {
		res := p.rev.Run(append([]string{"review", "finding", "update", human, "--note", "not a real problem", "--json"}, args...)...)
		if c, _ := errOf(t, res); res.Code == 0 || c != "AR-E0912" {
			t.Fatalf("the reviewer changed the human's finding with %v: exit %d %s\n%s", args, res.Code, c, res.Stdout)
		}
	}
}
