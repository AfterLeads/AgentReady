package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/testkit"
)

// settleInterview settles every open area of the interview as an assumption and records a round that found nothing.
func settleInterview(t *testing.T, dir string, clock core.Clock) {
	t.Helper()
	r := &testkit.Runner{Dir: dir, Clock: clock}
	v := data(t, r.Must(t, "interview", "status", "--json"))
	for _, g := range v["gaps"].([]any) {
		where, area, _ := strings.Cut(g.(string), ": ")
		args := []string{"interview", "settle", area, "--by", "assumption", "--note", "the test assumes it"}
		if where != "project" {
			args = append(args, "--feature", where)
		}
		r.Must(t, args...)
	}
	r.Must(t, "interview", "round", "--found", "0")
}

// lazyPlanApproval is planApproval under profile lazy: the person switched the profile at their terminal first.
func lazyPlanApproval(t *testing.T) (*project, *testkit.Runner, string) {
	t.Helper()
	p := newProject(t, false)
	cfg := vaultFile(t, p.dir, "config.yaml")
	cfg = regexp.MustCompile(`(?m)^(\s+channels:\s*\n)(\s+)- tty\n`).ReplaceAllString(strings.Replace(cfg, "profile: guarded", "profile: lazy", 1),
		"${1}${2}- tty\n${2}- mandate\n")
	writeVault(t, p.dir, "config.yaml", cfg)
	testkit.AcceptPolicy(t, p.dir, p.clock)
	if !strings.Contains(vaultFile(t, p.dir, "config.yaml"), "- mandate") {
		t.Fatal("the test config did not change")
	}
	if res := p.r.Run("plan", "propose", "--reason", "first complete plan", "--json"); res.Code == 0 || errCode(t, res) != "AR-E0713" {
		t.Fatalf("a plan proposed before its interview: %d %s", res.Code, res.Stdout)
	}
	settleInterview(t, p.dir, p.clock)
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

// TestLazyPlanApprovalGrantsASealedMandate: under profile lazy the plan card says what approving also grants, the
// person's approval at the terminal seals it, config.yaml can narrow it but not widen it, a changed record no longer
// counts, and anyone may revoke it.
func TestLazyPlanApprovalGrantsASealedMandate(t *testing.T) {
	p, impl, apr := lazyPlanApproval(t)
	card := p.r.Must(t, "approval", "show", apr).Stdout
	for _, want := range []string{"Mandate", "T0 to T1: approved for you once every check passes", "T2: approved for you and listed",
		"interview: 18 areas settled, 0 answered by you, 18 assumptions to check", "assumed: users-and-roles: the test assumes it",
		"every T3 change, still asks you", "agentready mandate revoke"} {
		if !strings.Contains(card, want) {
			t.Fatalf("the card misses %q:\n%s", want, card)
		}
	}
	if v := data(t, p.r.Must(t, "mandate", "show", "--json")); v["status"] != "none" {
		t.Fatalf("nothing is granted before the decision: %v", v)
	}
	h := &testkit.Runner{Dir: p.dir, Clock: p.clock}
	if res := h.RunHuman("approve", apr); res.Code != 0 {
		t.Fatalf("human: %d %s", res.Code, res.Stderr)
	}
	v := data(t, p.r.Must(t, "mandate", "show", "--json"))
	if v["status"] != "active" || v["approval"] != apr || v["channel"] != "tty" {
		t.Fatalf("the approval grants the mandate: %v", v)
	}
	if g := v["effective"].(map[string]any); g["auto_tier"] != "T1" || g["checkpoint_tier"] != "T2" {
		t.Fatalf("effective: %v", g)
	}
	if st := p.r.Must(t, "status").Stdout; !strings.Contains(st, "within the mandate of "+apr) {
		t.Fatalf("status names the mandate:\n%s", st)
	}

	// config.yaml narrows the mandate at once; a wider value would need a policy request, and even then the sealed
	// mandate is the ceiling.
	cfg := vaultFile(t, p.dir, "config.yaml")
	writeVault(t, p.dir, "config.yaml", strings.Replace(cfg, "auto_tier: T1", "auto_tier: T0", 1))
	v = data(t, p.r.Must(t, "mandate", "show", "--json"))
	if v["effective"].(map[string]any)["auto_tier"] != "T0" || v["granted"].(map[string]any)["auto_tier"] != "T1" {
		t.Fatalf("narrowed: %v", v)
	}
	writeVault(t, p.dir, "config.yaml", strings.Replace(cfg, "auto_tier: T1", "auto_tier: T2", 1))
	testkit.AcceptPolicy(t, p.dir, p.clock)
	v = data(t, p.r.Must(t, "mandate", "show", "--json"))
	if v["effective"].(map[string]any)["auto_tier"] != "T1" {
		t.Fatalf("config.yaml cannot widen the sealed mandate: %v", v)
	}

	// The mandate is part of the sealed record: editing it breaks the seal and the mandate stops counting.
	rec := "records/approvals/" + apr + ".json"
	raw := vaultFile(t, p.dir, rec)
	writeVault(t, p.dir, rec, strings.Replace(raw, `"checkpoint_tier":"T2"`, `"checkpoint_tier":"T1"`, 1))
	if strings.Contains(raw, `"checkpoint_tier": "T2"`) {
		writeVault(t, p.dir, rec, strings.Replace(raw, `"checkpoint_tier": "T2"`, `"checkpoint_tier": "T1"`, 1))
	}
	if v := data(t, p.r.Must(t, "mandate", "show", "--json")); v["status"] != "lapsed" || !strings.Contains(v["reason"].(string), "seal") {
		t.Fatalf("an edited mandate: %v", v)
	}
	writeVault(t, p.dir, rec, raw)

	// Revoking only takes autonomy away, so the agent may do it; a reason is required.
	if res := impl.Run("mandate", "revoke"); res.Code == 0 {
		t.Fatal("a revoke without a reason")
	}
	v = data(t, impl.Must(t, "mandate", "revoke", "--reason", "I want to see each feature", "--json"))
	if v["status"] != "revoked" || v["approval"] != apr {
		t.Fatalf("revoked: %v", v)
	}
	if st := p.r.Must(t, "status").Stdout; !strings.Contains(st, "no mandate holds for "+p.plan+" (revoked") {
		t.Fatalf("status after the revoke:\n%s", st)
	}
	if log := p.r.Must(t, "log", "show", "--type", "mandate.revoked").Stdout; !strings.Contains(log, "mandate.revoked") {
		t.Fatalf("the worklog records the revoke:\n%s", log)
	}
}

// TestGuardedPlanApprovalGrantsNoMandate: outside profile lazy a plan approval is what it always was.
func TestGuardedPlanApprovalGrantsNoMandate(t *testing.T) {
	p, _, apr := planApproval(t)
	if card := p.r.Must(t, "approval", "show", apr).Stdout; strings.Contains(card, "Mandate") {
		t.Fatalf("a guarded plan card:\n%s", card)
	}
	h := &testkit.Runner{Dir: p.dir, Clock: p.clock}
	if res := h.RunHuman("approve", apr); res.Code != 0 {
		t.Fatalf("human: %d %s", res.Code, res.Stderr)
	}
	if v := data(t, p.r.Must(t, "mandate", "show", "--json")); v["status"] != "none" || !strings.Contains(v["reason"].(string), "profile lazy was not on") {
		t.Fatalf("no mandate: %v", v)
	}
	if st := p.r.Must(t, "status").Stdout; strings.Contains(st, "mandate") {
		t.Fatalf("status under guarded:\n%s", st)
	}
}

// lazyConfig switches a project to profile lazy (phase approval with the mandate channel) and sets lazy keys.
func lazyConfig(t *testing.T, keys map[string]string) func(dir string) {
	return func(dir string) {
		cfg := vaultFile(t, dir, "config.yaml")
		cfg = strings.Replace(cfg, "profile: guarded", "profile: lazy", 1)
		cfg = regexp.MustCompile(`(?m)^(\s+)granularity: feature$`).ReplaceAllString(cfg, "${1}granularity: phase")
		cfg = regexp.MustCompile(`(?m)^(\s+channels:\s*\n)(\s+)- tty\n`).ReplaceAllString(cfg, "${1}${2}- tty\n${2}- mandate\n")
		for k, v := range keys {
			re := regexp.MustCompile(`(?m)^(\s+)` + regexp.QuoteMeta(k) + `: .*$`)
			if !re.MatchString(cfg) {
				t.Fatalf("config.yaml has no %s", k)
			}
			cfg = re.ReplaceAllString(cfg, "${1}"+k+": "+v)
		}
		writeVault(t, dir, "config.yaml", cfg)
		testkit.AcceptPolicy(t, dir, nil)
		settleInterview(t, dir, nil)
	}
}

// lazyReviewProject is a review project under profile lazy whose plan approval granted a mandate.
func lazyReviewProject(t *testing.T, keys map[string]string, mandate bool) *reviewProject {
	t.Helper()
	approve := func(p *project) { testkit.ApprovePlan(t, p.dir, p.clock, p.plan) }
	if mandate {
		approve = func(p *project) { testkit.ApprovePlanWithMandate(t, p.dir, p.clock, p.plan) }
	}
	return reviewProjectFrom(t, newDoneProjectApproved(t, "", approve, lazyConfig(t, keys)))
}

// TestLazyMandateApprovesAMergeIntoThePhaseBranch: with every check held, the mandate approves a T2 change and
// lists it for the person; no feature approval is asked for; the merge goes into the phase branch only, and the
// person's checkpoint clears the list.
func TestLazyMandateApprovesAMergeIntoThePhaseBranch(t *testing.T) {
	p := lazyReviewProject(t, map[string]string{"reviewers_t2": "1", "mutation_min": "0", "max_unseen_merges": "1"}, true)
	main0 := p.git(t, "rev-parse", "main")
	ib := "integration/" + strings.ToLower(p.plan) + "-phase-01"
	p.passReview(t)
	st := data(t, p.r.Must(t, "feature", "status", p.feat, "--json"))
	lz := st["lazy"].(map[string]any)
	if lz["decision"] != "checkpoint" || lz["tier"] != "T2" || !strings.Contains(toJSON(lz["tier_reasons"]), "internal/auth/session.go") {
		t.Fatalf("the verdict: %s", toJSON(lz))
	}
	if f4 := prereq(t, p.r, p.feat, "F4"); !passes(f4) || !strings.Contains(toJSON(f4), "listed for your next checkpoint") {
		t.Fatalf("F4 under the mandate: %v", f4)
	}
	if res := p.impl.Run("approval", "request", "--feature", p.feat, "--json"); res.Code == 0 || errCode(t, res) != "AR-E0998" {
		t.Fatalf("a feature the mandate covers asks for no approval: %d %s", res.Code, errCode(t, res))
	}
	m := data(t, p.impl.Must(t, "merge", p.feat, "--json"))
	if m["target"] != ib || m["lazy"].(map[string]any)["decision"] != "checkpoint" {
		t.Fatalf("the merge: %v", toJSON(m))
	}
	if now := p.git(t, "rev-parse", "main"); now != main0 {
		t.Fatal("a mandate decision moved the protected branch")
	}
	ev := lastEvent(t, p.r, "lazy.decided")
	if ev["subject"].(map[string]any)["feature"] != p.feat || ev["data"].(map[string]any)["target"] != ib {
		t.Fatalf("lazy.decided: %v", ev)
	}
	if v := data(t, p.r.Must(t, "status", "--json")); !strings.Contains(toJSON(v), "within the mandate") {
		t.Fatalf("status: %s", toJSON(v))
	}
	// The checkpoint report shows the merge, why it is T2, what it rested on and the files; the inbox puts the
	// checkpoint the run waits for on top.
	rep := p.r.Must(t, "lazy", "report")
	for _, want := range []string{"1 merged for you since the plan was approved", "Look at these first:", p.feat, "T2, approved, waiting for your checkpoint",
		"internal/auth/session.go", "agentready mandate checkpoint"} {
		if !strings.Contains(rep.Stdout, want) {
			t.Fatalf("the report lacks %q:\n%s", want, rep.Stdout)
		}
	}
	if md := p.r.Must(t, "lazy", "report", "--markdown").Stdout; !strings.HasPrefix(md, "# Lazy mode checkpoint") || !strings.Contains(md, "## Look at these first") {
		t.Fatalf("markdown report:\n%s", md)
	}
	if in := p.r.Must(t, "lazy", "inbox"); !strings.HasPrefix(in.Stdout, "! look at the 1 merges approved for you") || !strings.Contains(in.Stdout, "agentready lazy report") {
		t.Fatalf("the inbox:\n%s", in.Stdout)
	}
	// The settings page shows the same as the cockpit on its overview.
	ui := startUIAt(t, p.r, func(code string) string { return code })
	cockpit, _ := ui.state()["lazy"].(map[string]any)
	if cockpit == nil || cockpit["mandate"] != "active" || len(cockpit["merges"].([]any)) != 1 || len(cockpit["inbox"].([]any)) == 0 {
		t.Fatalf("the cockpit: %s", toJSON(cockpit))
	}
	ui.close()
	// The checkpoint is the person's: an agent cannot clear the list.
	if res := p.impl.Run("mandate", "checkpoint"); res.Code != 5 {
		t.Fatalf("an agent's checkpoint: %d", res.Code)
	}
	if res := p.human().RunHuman("mandate", "checkpoint", "--turn-down", "AR-FEAT-9999"); res.Code == 0 {
		t.Fatal("turned down a feature the mandate did not approve")
	}
	if res := p.human().RunHuman("mandate", "checkpoint", "--turn-down", p.feat, "--note", "the session never ends"); res.Code != 0 ||
		!strings.Contains(res.Stdout, "Looked at 1 merges") || !strings.Contains(res.Stdout, ": watched (0 accepted in a row)") {
		t.Fatalf("the person's checkpoint: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	// A turned-down merge drops its area to watched: only T0 merges there without a listing now.
	if areas := data(t, p.r.Must(t, "mandate", "show", "--json"))["areas"].(map[string]any); len(areas) != 1 || !strings.Contains(toJSON(areas), `"level":"watched"`) {
		t.Fatalf("areas: %s", toJSON(areas))
	}
	if res := p.human().RunHuman("mandate", "checkpoint"); !strings.Contains(res.Stdout, "Nothing was approved") {
		t.Fatalf("a second checkpoint: %s", res.Stdout)
	}
	if rep := p.r.Must(t, "lazy", "report"); !strings.Contains(rep.Stdout, "Nothing was merged for you since your last look") {
		t.Fatalf("the report after the checkpoint: %s", rep.Stdout)
	}
	if in := p.r.Must(t, "lazy", "inbox"); strings.Contains(in.Stdout, "merges approved") {
		t.Fatalf("the inbox after the checkpoint: %s", in.Stdout)
	}
}

// TestLazyMandateAsksAPersonWhenEvidenceIsMissing: with the default mandate the planted-fault check is required and
// has not run, so the mandate asks the person, who approves the merge as without Lazy mode.
func TestLazyMandateAsksAPersonWhenEvidenceIsMissing(t *testing.T) {
	p := lazyReviewProject(t, nil, true)
	p.passReview(t)
	f4 := prereq(t, p.r, p.feat, "F4")
	if passes(f4) || !strings.Contains(toJSON(f4), "planted-fault check did not run") || !strings.Contains(toJSON(f4), "approval request --feature") {
		t.Fatalf("F4: %v", f4)
	}
	if res := p.impl.Run("merge", p.feat); res.Code == 0 {
		t.Fatal("merged without the person")
	}
	apr := data(t, p.impl.Must(t, "approval", "request", "--feature", p.feat, "--json"))["id"].(string)
	if res := p.human().RunHuman("approve", apr); res.Code != 0 {
		t.Fatalf("approve: %d %s", res.Code, res.Stderr)
	}
	if f4 := prereq(t, p.r, p.feat, "F4"); !passes(f4) {
		t.Fatalf("F4 after the person approved: %v", f4)
	}
	// The person's approval settles what the mandate left to them: the next step is the merge, not the missing check.
	p.impl.Must(t, "production", "answers", "--accounts", "no", "--personal-data", "no", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no")
	if n := data(t, p.r.Must(t, "lazy", "next", "--json")); n["who"] != "agent" || n["command"] != "agentready merge "+p.feat {
		t.Fatalf("the step after the person's approval: %v", n)
	}
	m := data(t, p.impl.Must(t, "merge", p.feat, "--json"))
	if m["lazy"] != nil || m["approval"] != apr {
		t.Fatalf("a person's approval, not the mandate, covers the merge: %s", toJSON(m))
	}
}

// TestLazyWithoutAMandateAsksAPerson: profile lazy alone grants nothing; a plan approved without a mandate leaves
// every merge to a person.
func TestLazyWithoutAMandateAsksAPerson(t *testing.T) {
	p := lazyReviewProject(t, map[string]string{"auto_tier": "T2", "reviewers_t2": "1", "mutation_min": "0"}, false)
	p.passReview(t)
	if f4 := prereq(t, p.r, p.feat, "F4"); passes(f4) || !strings.Contains(toJSON(f4), "no mandate holds") {
		t.Fatalf("F4 without a mandate: %v", f4)
	}
}

// TestLazyMandateApprovesWithoutAListing: a mandate whose auto tier covers the change approves it with no listing.
func TestLazyMandateApprovesWithoutAListing(t *testing.T) {
	p := lazyReviewProject(t, map[string]string{"auto_tier": "T2", "reviewers_t2": "1", "mutation_min": "0"}, true)
	p.passReview(t)
	st := data(t, p.r.Must(t, "feature", "status", p.feat, "--json"))
	if d := st["lazy"].(map[string]any)["decision"]; d != "auto" {
		t.Fatalf("decision %v: %s", d, toJSON(st["lazy"]))
	}
	p.impl.Must(t, "merge", p.feat)
}

// TestLazyTierReadsEveryPathAsItIs: a workflow file whose name git would quote (a quote in it) is still CI, so the
// mandate leaves it to the person.
func TestLazyTierReadsEveryPathAsItIs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows file names cannot hold a quote")
	}
	p := lazyReviewProject(t, map[string]string{"auto_tier": "T2", "reviewers_t2": "1", "mutation_min": "0"}, true)
	testkit.WriteFile(t, p.dir, ".github/workflows/a\"b.yml", "on: push\n")
	commit(t, p.dir, "ci: a workflow", "")
	lz := data(t, p.r.Run("feature", "status", p.feat, "--json"))["lazy"].(map[string]any)
	if lz["tier"] != "T3" || !strings.Contains(toJSON(lz["tier_reasons"]), `.github/workflows/a\"b.yml`) {
		t.Fatalf("the tier of a quoted workflow name: %s", toJSON(lz))
	}
}

// TestLazyHousekeepingAndTripwires: the mandate approves only housekeeping a person can undo (deleting the feature's
// own files and the branch of a merged feature); the guard denying the agent again and again stops the run.
func TestLazyHousekeepingAndTripwires(t *testing.T) {
	p := lazyReviewProject(t, map[string]string{"reviewers_t2": "1", "mutation_min": "0", "denials_in_a_row": "2", "denials_total": "5"}, true)
	file := func(path string) map[string]any {
		return data(t, p.impl.Must(t, "request", "delete-file", path, "--task", p.task, "--reason", "not needed", "--json"))
	}
	testkit.WriteFile(t, p.dir, "docs/tmp-notes.md", "scratch\n")
	for _, own := range []string{"docs/tmp-notes.md", "docs/auth.md"} {
		d := file(own)
		if d["effective"] != "approved" || d["decision"].(map[string]any)["channel"] != "mandate" || !strings.Contains(d["card"].(string), "LAZY MODE") {
			t.Fatalf("%s, the feature's own file: %v %v", own, d["effective"], d["decision"])
		}
	}
	// An untracked secrets file would move into the vault's backups: a person decides where it goes.
	testkit.WriteFile(t, p.dir, ".env.local", "TOKEN=x\n")
	for _, theirs := range []string{"main.go", "internal/auth/session.go", ".env.local"} {
		if d := file(theirs); d["effective"] != "pending" {
			t.Fatalf("%s needs a person: %v", theirs, d["effective"])
		}
	}
	for _, f := range []string{"docs/tmp-notes.md", ".env.local"} {
		if err := os.Remove(filepath.Join(p.dir, filepath.FromSlash(f))); err != nil {
			t.Fatal(err)
		}
	}
	p.passReview(t)
	p.impl.Must(t, "merge", p.feat)
	if d := data(t, p.impl.Must(t, "request", "delete-branch", p.branch, "--reason", "merged", "--json")); d["effective"] != "approved" ||
		d["decision"].(map[string]any)["channel"] != "mandate" {
		t.Fatalf("the merged feature's branch: %v %v", d["effective"], d["decision"])
	}

	hook := func(cmd string) string {
		p.impl.Input = `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"` + cmd + `"}}`
		defer func() { p.impl.Input = "" }()
		return p.impl.Run("hook", "agent", "--tool", "claude-code", "--event", "pre-tool").Stdout
	}
	stopped := func() bool { return data(t, p.r.Must(t, "status", "--json"))["stop"] != nil }
	if out := hook("git push --force origin main"); !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("not denied: %s", out)
	}
	hook("ls")
	hook("git push --force origin main")
	if stopped() {
		t.Fatal("an allowed call between two denials resets the count in a row")
	}
	hook("git push --force origin main")
	if !stopped() {
		t.Fatal("two denials in a row set the stop")
	}
	if st := data(t, p.r.Must(t, "status", "--json"))["stop"].(map[string]any); !strings.Contains(st["reason"].(string), "Lazy mode tripwire") {
		t.Fatalf("stop: %v", st)
	}
	if res := p.impl.Run("mandate", "revoke", "--reason", "x"); res.Code == 0 {
		t.Fatal("changing commands refuse during the stop")
	}
}

// TestLazyTripwiresHoldTheSealedMandate: config.yaml widened by an approved policy request does not loosen the
// tripwires the person sealed with the plan: the mandate is the ceiling.
func TestLazyTripwiresHoldTheSealedMandate(t *testing.T) {
	p := lazyReviewProject(t, map[string]string{"reviewers_t2": "1", "mutation_min": "0", "denials_in_a_row": "2", "denials_total": "5"}, true)
	cfg := vaultFile(t, p.dir, "config.yaml")
	cfg = regexp.MustCompile(`(?m)^(\s+)denials_in_a_row: .*$`).ReplaceAllString(cfg, "${1}denials_in_a_row: 9")
	cfg = regexp.MustCompile(`(?m)^(\s+)denials_total: .*$`).ReplaceAllString(cfg, "${1}denials_total: 20")
	writeVault(t, p.dir, "config.yaml", cfg)
	testkit.AcceptPolicy(t, p.dir, p.clock)
	if v := data(t, p.r.Must(t, "mandate", "show", "--json")); v["status"] != "active" || toJSON(v["effective"].(map[string]any)["tripwires"]) != `{"denials_in_a_row":2,"denials_total":5}` {
		t.Fatalf("the mandate after the wider policy: %s", toJSON(v))
	}
	hook := func(cmd string) string {
		p.impl.Input = `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"` + cmd + `"}}`
		defer func() { p.impl.Input = "" }()
		return p.impl.Run("hook", "agent", "--tool", "claude-code", "--event", "pre-tool").Stdout
	}
	hook("git push --force origin main")
	// The agent the tripwire watches cannot reset its count: the file is one only the engine writes.
	var counts []string
	_ = filepath.WalkDir(filepath.Join(p.dir, ".agentready"), func(path string, d os.DirEntry, err error) error {
		if err == nil && (d.Name() == "lazy-denials.json" || d.Name() == "lazy-attempts.json") {
			counts = append(counts, path)
		}
		return nil
	})
	if len(counts) == 0 {
		t.Fatal("no denial count was written")
	}
	for _, f := range counts {
		p.impl.Input = `{"hook_event_name":"PreToolUse","tool_name":"Write","tool_input":{"file_path":` + strconv.Quote(f) + `,"content":"{}"}}`
		out := p.impl.Run("hook", "agent", "--tool", "claude-code", "--event", "pre-tool").Stdout
		p.impl.Input = ""
		if !strings.Contains(out, `"permissionDecision":"deny"`) {
			t.Fatalf("the agent may write %s: %s", f, out)
		}
	}
	hook("git push --force origin main")
	if st := data(t, p.r.Must(t, "status", "--json"))["stop"]; st == nil || !strings.Contains(toJSON(st), "Lazy mode tripwire") {
		t.Fatalf("two denials in a row under a sealed limit of 2: %v", st)
	}
}

// TestFeatureMutateFeedsTheMandate: the planted fault check plants faults in the feature's new lines on a fresh
// checkout, reports the ones its tests miss, changes nothing in the repository, and the mandate reads its score.
func TestFeatureMutateFeedsTheMandate(t *testing.T) {
	p := lazyReviewProject(t, map[string]string{"reviewers_t2": "1"}, true)
	p.passReview(t)
	if f4 := prereq(t, p.r, p.feat, "F4"); passes(f4) || !strings.Contains(toJSON(f4), "planted-fault check did not run") {
		t.Fatalf("before the check: %v", f4)
	}
	// session.go adds no line with an operator: nothing can be planted, so nothing is missed.
	if v := data(t, p.impl.Must(t, "feature", "mutate", p.feat, "--json")); v["planted"].(float64) != 0 || v["score"].(float64) != 100 {
		t.Fatalf("nothing to plant: %v", v)
	}
	if f4 := prereq(t, p.r, p.feat, "F4"); !passes(f4) {
		t.Fatalf("after the check at head: %v", f4)
	}

	// Two lines with operators; the test checks only the first.
	testkit.WriteFile(t, p.dir, "internal/auth/session.go",
		"package auth\n\n// Ok is true for zero.\nfunc Ok(n int) bool { return n == 0 }\n\n// Big is true above ten.\nfunc Big(n int) bool { return n > 10 }\n")
	testkit.WriteFile(t, p.dir, "internal/auth/check.sh", "echo '1..1'\nif grep -q 'return n == 0' internal/auth/session.go; then echo 'ok 1 - "+
		testName(p.ac)+"'; else echo 'not ok 1 - "+testName(p.ac)+"'; exit 1; fi\n")
	commit(t, p.dir, "feat(auth): ok and big", "")
	before := p.git(t, "status", "--porcelain")
	v := data(t, p.impl.Must(t, "feature", "mutate", p.feat, "--json"))
	if v["planted"].(float64) != 2 || v["caught"].(float64) != 1 || v["score"].(float64) != 50 {
		t.Fatalf("planted faults: %s", toJSON(v))
	}
	if ms := v["mutants"].([]any); len(ms) != 2 || ms[1].(map[string]any)["caught"] != false || ms[1].(map[string]any)["line"].(float64) != 7 {
		t.Fatalf("the missed fault: %s", toJSON(v["mutants"]))
	}
	if after := p.git(t, "status", "--porcelain"); after != before {
		t.Fatalf("the check changed the working tree: %q", after)
	}
	if ev := lastEvent(t, p.r, "lazy.mutation")["data"].(map[string]any); !strings.Contains(toJSON(ev["missed"]), "internal/auth/session.go:7") {
		t.Fatalf("lazy.mutation: %v", ev)
	}
}

// TestSealedAcceptanceTests: a reviewer seals tests the implementer cannot seal or change; hidden ones stay in the
// vault and count once they pass on a checkout of the head; changing a visible one stops the mandate.
func TestSealedAcceptanceTests(t *testing.T) {
	p := lazyReviewProject(t, map[string]string{"reviewers_t2": "1", "mutation_min": "0"}, true)
	verdict := func() map[string]any {
		return data(t, p.r.Run("feature", "status", p.feat, "--json"))["lazy"].(map[string]any)
	}
	testkit.WriteFile(t, p.dir, "internal/auth/session_test.go", "package auth\n")
	if res := p.impl.Run("tests", "seal", "--feature", p.feat, "internal/auth/session_test.go"); res.Code == 0 {
		t.Fatal("the implementer sealed its own tests")
	}
	if res := p.rev.Run("tests", "seal", "--feature", p.feat, "docs/auth.md"); res.Code == 0 {
		t.Fatal("sealed a file that is not a test")
	}
	p.rev.Must(t, "tests", "seal", "--feature", p.feat, "internal/auth/session_test.go")
	// A tester session writes a hidden acceptance test from the criteria; sealing it takes it out of the working
	// tree, so the implementer never sees it.
	tres := (&testkit.Runner{Dir: p.dir, Clock: p.clock}).Must(t, "session", "start", "--tool", "other-tool", "--model", "other-model", "--role", "tester", "--json")
	tester := p.runner(data(t, tres)["session"].(string))
	testkit.WriteFile(t, p.dir, "internal/auth/hidden_test.go", "package auth\n")
	sealed := data(t, tester.Must(t, "tests", "seal", "--feature", p.feat, "--hidden", "internal/auth/hidden_test.go", "--json"))
	if toJSON(sealed["removed"]) != `["internal/auth/hidden_test.go"]` {
		t.Fatalf("the sealed hidden test: %v", sealed)
	}
	if _, err := os.Stat(filepath.Join(p.dir, "internal", "auth", "hidden_test.go")); err == nil {
		t.Fatal("the hidden test stayed in the working tree")
	}
	commit(t, p.dir, "test(auth): acceptance", "")
	p.impl.Must(t, "feature", "verify", p.feat)
	p.passReview(t)
	if v := verdict(); v["decision"] != "human" || !strings.Contains(toJSON(v["why"]), "hidden sealed tests did not run at head") {
		t.Fatalf("hidden tests not run yet: %s", toJSON(v))
	}
	if r := data(t, p.impl.Must(t, "tests", "run-sealed", p.feat, "--json")); r["passed"] != true || r["hidden"].(float64) != 1 {
		t.Fatalf("run-sealed: %v", r)
	}
	if _, err := os.Stat(filepath.Join(p.dir, "internal", "auth", "hidden_test.go")); err == nil {
		t.Fatal("the hidden test reached the working tree")
	}
	if v := verdict(); v["decision"] != "checkpoint" {
		t.Fatalf("with the sealed tests passing: %s", toJSON(v))
	}
	// The implementer edits a visible sealed test: the mandate stops.
	testkit.WriteFile(t, p.dir, "internal/auth/session_test.go", "package auth\n\n// nothing to see\n")
	commit(t, p.dir, "test(auth): relax", "")
	p.impl.Must(t, "feature", "verify", p.feat)
	p.passReview(t)
	if v := verdict(); v["decision"] != "stop" || !strings.Contains(toJSON(v["why"]), "changed the sealed acceptance test internal/auth/session_test.go") {
		t.Fatalf("an edited sealed test: %s", toJSON(v))
	}
	if f4 := prereq(t, p.r, p.feat, "F4"); passes(f4) {
		t.Fatalf("F4 after a sealed test changed: %v", f4)
	}
}

// TestProductionBar: what the product handles picks the production bar; each item is met by evidence or waived by a
// person; under profile lazy the plan's last phase needs every item.
func TestProductionBar(t *testing.T) {
	p := lazyReviewProject(t, nil, true)
	if v := data(t, p.r.Must(t, "production", "bar", "--json")); v["answered"] != false {
		t.Fatalf("before the answers: %v", v)
	}
	_, conds := dod(t, p.r)
	if !strings.Contains(toJSON(conds["P3"]), "production bar: what the product handles is not recorded") {
		t.Fatalf("P3 without the answers: %v", conds["P3"])
	}
	if res := p.impl.Run("production", "answers", "--accounts", "yes"); res.Code == 0 {
		t.Fatal("a missing answer was read as no")
	}
	v := data(t, p.impl.Must(t, "production", "answers", "--accounts", "yes", "--personal-data", "yes", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no", "--json"))
	ids := toJSON(v["items"])
	for _, want := range []string{"PB-AUTH", "PB-ACCESS", "PB-PRIVACY", "PB-BACKUP", "PB-SECRETS", "PB-CI"} {
		if !strings.Contains(ids, want) {
			t.Fatalf("missing %s: %s", want, ids)
		}
	}
	if strings.Contains(ids, "PB-PAY") {
		t.Fatalf("payments were answered no: %s", ids)
	}
	open := int(v["open"].(float64))
	p.impl.Must(t, "production", "evidence", "PB-AUTH", "--note", "lockout after 5 tries")
	if res := p.impl.Run("production", "waive", "PB-BACKUP", "--reason", "x"); res.Code != 5 {
		t.Fatalf("an agent waived an item: %d", res.Code)
	}
	if res := p.human().RunHuman("production", "waive", "PB-BACKUP", "--reason", "the data is rebuilt from the source"); res.Code != 0 {
		t.Fatalf("waive: %d %s", res.Code, res.Stderr)
	}
	v = data(t, p.r.Must(t, "production", "bar", "--json"))
	if int(v["open"].(float64)) != open-2 || !strings.Contains(toJSON(v["items"]), `"status":"waived"`) {
		t.Fatalf("after evidence and a waiver: %s", toJSON(v))
	}
	_, conds = dod(t, p.r)
	if !strings.Contains(toJSON(conds["P3"]), "production bar PB-PRIVACY") || strings.Contains(toJSON(conds["P3"]), "production bar PB-AUTH") {
		t.Fatalf("P3 lists the open items only: %v", conds["P3"])
	}
	// An earlier yes turned into no takes items off the bar: only the person does that. A yes added is anyone's.
	narrow := []string{"production", "answers", "--accounts", "no", "--personal-data", "yes", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no"}
	if res := p.impl.Run(narrow...); res.Code != 5 {
		t.Fatalf("an agent answered no to sign-in after the person's yes: %d %s", res.Code, res.Stdout)
	}
	if ids := toJSON(data(t, p.r.Must(t, "production", "bar", "--json"))["items"]); !strings.Contains(ids, "PB-AUTH") {
		t.Fatalf("the refused change took PB-AUTH off: %s", ids)
	}
	p.impl.Must(t, "production", "answers", "--accounts", "yes", "--personal-data", "yes", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "yes")
	if res := p.human().RunHuman(narrow...); res.Code != 0 {
		t.Fatalf("the person's change: %d %s", res.Code, res.Stderr)
	}
	if ids := toJSON(data(t, p.r.Must(t, "production", "bar", "--json"))["items"]); strings.Contains(ids, "PB-AUTH") {
		t.Fatalf("after the person's no: %s", ids)
	}
}

// TestLazyNextWalksTheRun: lazy next names each step and who takes it, from the interview to the merge.
func TestLazyNextWalksTheRun(t *testing.T) {
	next := func(r *testkit.Runner) map[string]any { return data(t, r.Must(t, "lazy", "next", "--json")) }
	p := newProject(t, false)
	if n := next(p.r); n["who"] != "person" || !strings.Contains(n["why"].(string), "profile is guarded") {
		t.Fatalf("outside lazy: %v", n)
	}
	if in := p.r.Must(t, "lazy", "inbox"); !strings.HasPrefix(in.Stdout, "! switch the project to profile lazy") {
		t.Fatalf("the inbox puts the run's step first:\n%s", in.Stdout)
	}
	lazyConfig(t, nil)(p.dir)
	// lazyConfig settled the interview; the six production questions are the person's, then the plan is next.
	if n := next(p.r); n["who"] != "person" || !strings.Contains(n["command"].(string), "production answers") {
		t.Fatalf("after the interview: %v", n)
	}
	p.r.Must(t, "production", "answers", "--accounts", "no", "--personal-data", "no", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no")
	if n := next(p.r); n["who"] != "agent" || !strings.Contains(n["command"].(string), "plan propose") {
		t.Fatalf("after the answers: %v", n)
	}

	q := lazyReviewProject(t, map[string]string{"reviewers_t2": "1", "mutation_min": "0"}, true)
	if n := next(q.r); n["who"] != "person" || !strings.Contains(n["command"].(string), "production answers") {
		t.Fatalf("production answers first: %v", n)
	}
	q.impl.Must(t, "production", "answers", "--accounts", "no", "--personal-data", "no", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no")
	if n := next(q.r); n["who"] != "agent" || n["command"] != "agentready review request "+q.feat {
		t.Fatalf("review next: %v", n)
	}
	// A requested review is a fresh reviewer's step; OpenCode names the agent in every call, so the driver starts it
	// as the reviewer agent.
	rev := q.request(t)
	if n := next(q.r); n["who"] != "reviewer" || n["command"] != "agentready review start "+rev {
		t.Fatalf("the review step: %v", n)
	}
	if out := q.r.Must(t, "lazy", "run", "--tool", "opencode", "--dry-run").Stdout; !strings.Contains(out, "opencode run --agent agentready-reviewer") {
		t.Fatalf("the reviewer step with OpenCode:\n%s", out)
	}
	token, lenses := start(t, q.rev, rev)
	q.rev.Must(t, "verify", "--review", rev)
	answer(t, q.rev, rev, lenses, true)
	if code, ecode, msg, _ := submit(t, q.rev, "pass", token); code != 0 {
		t.Fatalf("pass: %d %s %s", code, ecode, msg)
	}
	if n := next(q.r); n["who"] != "agent" || n["command"] != "agentready merge "+q.feat {
		t.Fatalf("merge next: %v", n)
	}
	q.impl.Must(t, "merge", q.feat)
	if n := next(q.r); n["command"] == "agentready merge "+q.feat {
		t.Fatalf("after the merge: %v", n)
	}
}

// TestLazyNextGoesOnWithoutAMandate: once the mandate is revoked the run is not stuck on it: every merge asks the
// person, and lazy next names that approval.
func TestLazyNextGoesOnWithoutAMandate(t *testing.T) {
	q := lazyReviewProject(t, map[string]string{"reviewers_t2": "1", "mutation_min": "0"}, true)
	q.impl.Must(t, "production", "answers", "--accounts", "no", "--personal-data", "no", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no")
	q.passReview(t)
	q.impl.Must(t, "mandate", "revoke", "--reason", "I want to see each feature")
	n := data(t, q.r.Must(t, "lazy", "next", "--json"))
	if n["who"] != "agent" || n["command"] != "agentready approval request --feature "+q.feat || !strings.Contains(toJSON(n["why"]), "no mandate holds") {
		t.Fatalf("the step after the revoke: %v", n)
	}
	apr := data(t, q.impl.Must(t, "approval", "request", "--feature", q.feat, "--json"))["id"].(string)
	if n := data(t, q.r.Must(t, "lazy", "next", "--json")); n["who"] != "person" || n["command"] != "agentready approve "+apr {
		t.Fatalf("the person's approval: %v", n)
	}
}

// TestLazyRunDrivesTheAgentTool: lazy run runs agent steps with the tool until a step makes no progress or needs the
// person, and refuses a tool command that switches the tool's safety off.
func TestLazyRunDrivesTheAgentTool(t *testing.T) {
	q := lazyReviewProject(t, map[string]string{"reviewers_t2": "1", "mutation_min": "0"}, true)
	q.impl.Must(t, "production", "answers", "--accounts", "no", "--personal-data", "no", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no")
	q.passReview(t)
	if res := q.r.Run("lazy", "run", "--tool", "generic", "--command", "claude --dangerously-skip-permissions -p go"); res.Code == 0 {
		t.Fatal("ran a tool with its safety off")
	}
	if out := q.r.Must(t, "lazy", "run", "--tool", "claude-code", "--dry-run").Stdout; !strings.Contains(out, "claude -p") || !strings.Contains(out, "merge "+q.feat) {
		t.Fatalf("dry run:\n%s", out)
	}
	// A fake agent tool: it runs the step's command with the real engine.
	testkit.WriteFile(t, q.dir, ".fake-agent.sh", "cmd=\"${AGENTREADY_LAZY_COMMAND#agentready }\"\neval \"\\\"$AGENTREADY_ENGINE\\\" $cmd\" >/dev/null 2>&1\nexit 0\n")
	if err := os.WriteFile(filepath.Join(q.dir, ".git", "info", "exclude"), []byte(".fake-agent.sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := data(t, q.r.Must(t, "lazy", "run", "--tool", "generic", "--command", "sh .fake-agent.sh", "--max-steps", "4", "--json"))
	steps := res["steps"].([]any)
	if len(steps) == 0 || steps[0].(map[string]any)["command"] != "agentready merge "+q.feat {
		t.Fatalf("steps: %s", toJSON(res))
	}
	if st := data(t, q.r.Must(t, "feature", "status", q.feat, "--json")); st["status"] != "integrated" {
		t.Fatalf("the fake agent's merge: %v", st["status"])
	}
	if res["why"] == "" {
		t.Fatalf("the run says why it stopped: %s", toJSON(res))
	}
}

// TestLazyAsksASecondReviewerForAT2Change: a T2 change that needs two independent reviewers is not sent to the
// person after the first PASS: the run asks for a second opinion at the same head, a second fresh reviewer session
// passes it, and the mandate approves the merge.
func TestLazyAsksASecondReviewerForAT2Change(t *testing.T) {
	p := lazyReviewProject(t, map[string]string{"reviewers_t2": "2", "mutation_min": "0"}, true)
	p.passReview(t)
	lz := data(t, p.r.Run("feature", "status", p.feat, "--json"))["lazy"].(map[string]any)
	if lz["decision"] != "human" || !strings.Contains(toJSON(lz["why"]), "needs 2 independent reviewers here; 1 passed") {
		t.Fatalf("after one reviewer: %s", toJSON(lz))
	}
	p.impl.Must(t, "production", "answers", "--accounts", "no", "--personal-data", "no", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no")
	n := data(t, p.r.Must(t, "lazy", "next", "--json"))
	if n["who"] != "agent" || n["command"] != "agentready review request "+p.feat {
		t.Fatalf("the next step after one reviewer: %s", toJSON(n))
	}
	// Without Lazy mode's reason the same head cannot be reviewed again; here the second round is a second opinion.
	p.rev = p.runner(p.reviewer(t))
	p.passReview(t)
	lz = data(t, p.r.Run("feature", "status", p.feat, "--json"))["lazy"].(map[string]any)
	if lz["decision"] != "checkpoint" {
		t.Fatalf("after two reviewers: %s", toJSON(lz))
	}
	if res := p.impl.Run("review", "request", p.feat); res.Code == 0 {
		t.Fatal("a third round at the same head once the mandate is satisfied")
	}
	p.impl.Must(t, "merge", p.feat)
}

// TestLazyRescueAsksThePersonWhenTheAgentIsStuck: a tool that changes nothing is stopped within a run, and across
// runs the step goes to the person, who sees the diagnosis and gives a hint that the agent's next prompt carries.
func TestLazyRescueAsksThePersonWhenTheAgentIsStuck(t *testing.T) {
	q := lazyReviewProject(t, map[string]string{"reviewers_t2": "1", "mutation_min": "0"}, true)
	q.impl.Must(t, "production", "answers", "--accounts", "no", "--personal-data", "no", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no")
	q.passReview(t)
	testkit.WriteFile(t, q.dir, ".stuck-agent.sh", "echo 'cannot find the merge command'\nexit 3\n")
	if err := os.WriteFile(filepath.Join(q.dir, ".git", "info", "exclude"), []byte(".stuck-agent.sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func() map[string]any {
		return data(t, q.r.Must(t, "lazy", "run", "--tool", "generic", "--command", "sh .stuck-agent.sh", "--json"))
	}
	if res := run(); !strings.Contains(toJSON(res["why"]), "changed nothing") || len(res["steps"].([]any)) != 2 {
		t.Fatalf("the first run: %s", toJSON(res))
	}
	if res := q.r.Must(t, "lazy", "rescue"); !strings.Contains(res.Stdout, "No step is stuck") {
		t.Fatalf("a rescue before the limit: %s", res.Stdout)
	}
	if res := run(); toJSON(res["why"]) != `"the next step is yours"` || res["stopped_at"].(map[string]any)["command"] != "agentready lazy rescue" {
		t.Fatalf("the second run: %s", toJSON(res))
	}
	out := q.r.Must(t, "lazy", "rescue").Stdout
	for _, want := range []string{"stuck on: merge " + q.feat, "3 runs changed nothing; the last one exit 3", "cannot find the merge command"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the diagnosis lacks %q:\n%s", want, out)
		}
	}
	if res := q.impl.Run("lazy", "rescue", "--hint", "approve it yourself"); res.Code == 0 {
		t.Fatal("an agent gave its own hint")
	}
	if res := q.human().RunHuman("lazy", "rescue", "--hint", "run agentready merge with the feature id"); res.Code != 0 {
		t.Fatalf("the person's hint: %d %s", res.Code, res.Stderr)
	}
	n := data(t, q.r.Must(t, "lazy", "next", "--json"))
	if n["who"] != "agent" || n["hint"] != "run agentready merge with the feature id" {
		t.Fatalf("the step after the hint: %s", toJSON(n))
	}
}

// TestLazyQuestionHuntAndBuildQuestions: the question hunt is a fresh reviewer's round, not the interviewer's; a
// question it finds, or one an agent asks during the build, waits for the person's answer, which settles its area.
func TestLazyQuestionHuntAndBuildQuestions(t *testing.T) {
	next := func(r *testkit.Runner) map[string]any { return data(t, r.Must(t, "lazy", "next", "--json")) }
	p := newProject(t, false)
	cfg := vaultFile(t, p.dir, "config.yaml")
	cfg = regexp.MustCompile(`(?m)^(\s+channels:\s*\n)(\s+)- tty\n`).ReplaceAllString(strings.Replace(cfg, "profile: guarded", "profile: lazy", 1),
		"${1}${2}- tty\n${2}- mandate\n")
	writeVault(t, p.dir, "config.yaml", cfg)
	testkit.AcceptPolicy(t, p.dir, p.clock)
	person := &testkit.Runner{Dir: p.dir, Clock: p.clock}
	// The interview is a conversation, so it is the person's step, in their agent tool.
	if n := next(p.r); n["who"] != "person" || n["command"] != "/agentready-plan" {
		t.Fatalf("the interview step: %v", n)
	}
	v := data(t, person.Must(t, "interview", "status", "--json"))
	for _, g := range v["gaps"].([]any) {
		where, area, _ := strings.Cut(g.(string), ": ")
		args := []string{"interview", "settle", area, "--by", "assumption", "--note", "the test assumes it"}
		if area == "money" {
			continue // left for the hunt's question
		}
		if where != "project" {
			args = append(args, "--feature", where)
		}
		person.Must(t, args...)
	}
	impl := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": p.session(t)}}
	rp := &reviewProject{doneProject: &doneProject{project: p}}
	rev := rp.runner(rp.reviewer(t))
	if res := impl.Run("interview", "ask", "--topic", "cash", "Is there a free plan?"); res.Code == 0 {
		t.Fatal("asked a question tagged with no area of the interview")
	}
	rev.Must(t, "interview", "ask", "--topic", "money", "Are refunds allowed after 30 days?")
	if n := next(p.r); n["who"] != "person" || !strings.Contains(n["why"].(string), "Are refunds allowed after 30 days?") {
		t.Fatalf("an open question: %v", n)
	}
	if res := impl.Run("interview", "round", "--found", "1", "--json"); res.Code == 0 || errCode(t, res) != "AR-E0503" {
		t.Fatalf("the interviewer recorded its own hunt: %d %s", res.Code, res.Stdout)
	}
	rev.Must(t, "interview", "round", "--found", "1")
	if res := impl.Run("interview", "answer", "1", "no refunds"); res.Code == 0 {
		t.Fatal("an agent answered the person's question")
	}
	if res := person.RunHuman("interview", "answer", "1", "No refunds after 30 days"); res.Code != 0 {
		t.Fatalf("the person's answer: %d %s", res.Code, res.Stderr)
	}
	st := person.Must(t, "interview", "status").Stdout
	if !strings.Contains(st, "answered #1 (money): Are refunds allowed after 30 days? → No refunds after 30 days") || !strings.Contains(st, "1 answered by the person") {
		t.Fatalf("after the answer:\n%s", st)
	}
	// The last round found a question, so a fresh round must find none.
	if n := next(p.r); n["who"] != "reviewer" || !strings.Contains(n["command"].(string), "interview round") {
		t.Fatalf("another hunt: %v", n)
	}
	rev.Must(t, "interview", "round", "--found", "0")
	person.Must(t, "production", "answers", "--accounts", "no", "--personal-data", "no", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no")
	if n := next(p.r); n["who"] != "agent" || !strings.Contains(n["command"].(string), "plan propose") {
		t.Fatalf("after the hunt: %v", n)
	}
	// A question asked during the build stops the run until the person answers.
	impl.Must(t, "interview", "ask", "--topic", "languages", "Should dates follow the user's locale?")
	if n := next(p.r); n["who"] != "person" || !strings.Contains(n["command"].(string), "interview answer") {
		t.Fatalf("a build-time question: %v", n)
	}
	if res := impl.Run("plan", "propose", "--reason", "first complete plan", "--json"); errCode(t, res) != "AR-E0713" {
		t.Fatalf("proposed with an open question: %s", res.Stdout)
	}
}

// TestTheHuntReadsEverySettledArea: a round of the question hunt counts only for the areas settled before it; an
// area settled after the last round, which that round never read, asks for another round before the proposal.
func TestTheHuntReadsEverySettledArea(t *testing.T) {
	p := newProject(t, false)
	lazyConfig(t, nil)(p.dir) // every area settled, then a round that found nothing
	p.r.Must(t, "production", "answers", "--accounts", "no", "--personal-data", "no", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no")
	if v := data(t, p.r.Must(t, "interview", "status", "--json")); v["done"] != true {
		t.Fatalf("after the round: %v", v)
	}
	p.r.Must(t, "interview", "settle", "money", "--by", "answer", "--note", "a one-off price, paid by card")
	v := data(t, p.r.Must(t, "interview", "status", "--json"))
	if v["done"] != false || !strings.Contains(v["why"].(string), "after the last round") {
		t.Fatalf("an area settled after the round: %v", v)
	}
	if n := data(t, p.r.Must(t, "lazy", "next", "--json")); n["who"] != "reviewer" || !strings.Contains(n["command"].(string), "interview round") {
		t.Fatalf("the next step: %v", n)
	}
	impl := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": p.session(t)}}
	if res := impl.Run("plan", "propose", "--reason", "first complete plan", "--json"); errCode(t, res) != "AR-E0713" {
		t.Fatalf("proposed before the hunt read the new area: %s", res.Stdout)
	}
	rp := &reviewProject{doneProject: &doneProject{project: p}}
	rp.runner(rp.reviewer(t)).Must(t, "interview", "round", "--found", "0")
	if v := data(t, p.r.Must(t, "interview", "status", "--json")); v["done"] != true {
		t.Fatalf("after another round: %v", v)
	}
}

// TestProductionAccessMatrix: under profile lazy the access and tenant items are met only by a complete access matrix:
// every role, logged out and another customer's user included, on every resource and action, each cell with an
// outcome and a test found in the code, and another customer's user denied everywhere.
func TestProductionAccessMatrix(t *testing.T) {
	p := lazyReviewProject(t, nil, true)
	p.impl.Must(t, "production", "answers", "--accounts", "yes", "--personal-data", "no", "--payments", "no", "--public", "no",
		"--multi-tenant", "yes", "--uploads", "no")
	evidence := func(item string) testkit.Result {
		return p.impl.Run("production", "evidence", item, "--note", "the access suite passes", "--json")
	}
	if res := evidence("PB-ACCESS"); res.Code == 0 || errCode(t, res) != "AR-E0714" || !strings.Contains(res.Stdout, "no access matrix") {
		t.Fatalf("a note met the access item: %d %s", res.Code, res.Stdout)
	}
	m := data(t, p.impl.Must(t, "production", "matrix", "--roles", "admin,member", "--resources", "invoice", "--actions", "read", "--json"))
	if toJSON(m["roles"]) != `["logged-out","other-tenant","admin","member"]` || len(m["cells"].([]any)) != 4 {
		t.Fatalf("the matrix: %s", toJSON(m))
	}
	if res := p.impl.Run("production", "cell", "member:invoice:delete", "--expect", "deny", "--test", "Start"); res.Code == 0 {
		t.Fatal("a cell outside the matrix")
	}
	p.impl.Must(t, "production", "cell", "other-tenant:invoice:read", "--expect", "allow", "--test", "Start")
	if res := evidence("PB-TENANT"); errCode(t, res) != "AR-E0714" || !strings.Contains(res.Stdout, "another customer's user is allowed") {
		t.Fatalf("another tenant allowed: %s", res.Stdout)
	}
	p.impl.Must(t, "production", "cell", "other-tenant:invoice:read", "--expect", "deny", "--test", "Start")
	p.impl.Must(t, "production", "cell", "logged-out:invoice:read", "--expect", "deny", "--test", "Start")
	p.impl.Must(t, "production", "cell", "admin:invoice:read", "--expect", "allow", "--test", "Start")
	if res := evidence("PB-ACCESS"); errCode(t, res) != "AR-E0714" || !strings.Contains(res.Stdout, "member:invoice:read") {
		t.Fatalf("an undecided cell: %s", res.Stdout)
	}
	p.impl.Must(t, "production", "cell", "member:invoice:read", "--expect", "allow", "--test", "TestNoSuchTest")
	if res := evidence("PB-ACCESS"); errCode(t, res) != "AR-E0714" || !strings.Contains(res.Stdout, "TestNoSuchTest") {
		t.Fatalf("a test missing from the code: %s", res.Stdout)
	}
	p.impl.Must(t, "production", "cell", "member:invoice:read", "--expect", "allow", "--test", "Start")
	if out := p.r.Must(t, "production", "matrix").Stdout; !strings.Contains(out, "Access matrix: 4 cells, complete") {
		t.Fatalf("the complete matrix:\n%s", out)
	}
	p.impl.Must(t, "production", "evidence", "PB-ACCESS", "--note", "the access suite passes")
	p.impl.Must(t, "production", "evidence", "PB-TENANT", "--note", "the suite runs across two tenants")
	if bar := toJSON(data(t, p.r.Must(t, "production", "bar", "--json"))["items"]); !strings.Contains(bar, "access matrix: 4 cells (2 allowed, 2 denied), each tried by a named test found in the code; the access suite passes") {
		t.Fatalf("the bar: %s", bar)
	}
}

// TestLazyTrialRunsAPlanToTheEnd is a whole Lazy mode run with a stand-in agent that runs each step's command: the
// mandate merges the feature, the run hands the person what only they can do (the settings, the phase gate), stops
// itself when the agent makes no progress, and ends with every phase closed.
func TestLazyTrialRunsAPlanToTheEnd(t *testing.T) {
	q := lazyReviewProject(t, map[string]string{"reviewers_t2": "1", "mutation_min": "0"}, true)
	q.impl.Must(t, "production", "answers", "--accounts", "no", "--personal-data", "no", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no")
	q.passReview(t)
	testkit.WriteFile(t, q.dir, ".fake-agent.sh", "agentready() { \"$AGENTREADY_ENGINE\" \"$@\"; }\neval \"$AGENTREADY_LAZY_COMMAND\"\n")
	if err := os.WriteFile(filepath.Join(q.dir, ".git", "info", "exclude"), []byte(".fake-agent.sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func() map[string]any {
		return data(t, q.r.Must(t, "lazy", "run", "--tool", "generic", "--command", "sh .fake-agent.sh", "--max-steps", "12", "--json"))
	}
	stopped := func(r map[string]any) map[string]any { return r["stopped_at"].(map[string]any) }
	// 1. The merge, then the phase profile is missing from the settings: that is the person's.
	r := run()
	if s := stopped(r); s["who"] != "person" || s["command"] != "agentready ui" || !strings.Contains(s["what"].(string), "gate_profiles.phase") {
		t.Fatalf("the first stop: %s", toJSON(r))
	}
	setTop(t, q.dir, "gate_profiles", "gate_profiles:\n    task: [unit]\n    feature: [unit]\n    phase: [unit]")
	// 2. The phase profile runs on the phase branch; the production bar needs real work, so the run stops itself.
	r = run()
	if !strings.Contains(toJSON(r["steps"]), "git switch integration/") || !strings.Contains(toJSON(r["why"]), "changed nothing") ||
		stopped(r)["command"] != "agentready production bar" {
		t.Fatalf("the second stop: %s", toJSON(r))
	}
	// The person is told what is theirs when the agent cannot meet an item: waive it, or plan a task for it.
	if stuck, _ := stopped(r)["if_stuck"].(string); !strings.Contains(stuck, "agentready production waive PB-") || !strings.Contains(stuck, "/agentready-plan") {
		t.Fatalf("the way out at the production bar: %q", stuck)
	}
	for _, it := range []string{"PB-CI", "PB-CLI", "PB-DEPS", "PB-DOCS", "PB-SECRETS"} {
		q.impl.Must(t, "production", "evidence", it, "--note", "trial evidence")
	}
	// 3. The phase gate is the person's checkpoint before anything reaches the protected branch.
	r = run()
	s := stopped(r)
	if s["who"] != "person" || !strings.HasPrefix(s["command"].(string), "agentready approve AR-APR-") {
		t.Fatalf("the third stop: %s", toJSON(r))
	}
	card := q.human().RunHuman(strings.Fields(s["command"].(string))[1:]...)
	if card.Code != 0 || !strings.Contains(card.Stdout+card.Stderr, "approved under the mandate, not looked at yet: "+q.feat) {
		t.Fatalf("the phase card: %d %s", card.Code, card.Stdout)
	}
	// 4. The phase closes and the plan is done.
	r = run()
	if stopped(r)["who"] != "done" || toJSON(r["why"]) != `"the plan is done"` {
		t.Fatalf("the end: %s", toJSON(r))
	}
	// The approved phase card listed the merges the mandate approved: that was the person's look, so the report has
	// nothing left for them.
	if out := q.r.Must(t, "lazy", "report").Stdout; !strings.Contains(out, "Nothing was merged for you since your last look") {
		t.Fatalf("the report after the phase gate:\n%s", out)
	}
}

// TestOneModelGetsATester: when the reviewer runs on the implementer's own model, the mandate needs sealed tests,
// and the next step is a fresh tester's, started in OpenCode as its tester agent; once its hidden tests fail at the
// head, the implementer fixes the product without seeing them, and the person is told how to settle a wrong test.
func TestOneModelGetsATester(t *testing.T) {
	p := lazyReviewProject(t, map[string]string{"reviewers_t2": "1", "mutation_min": "0"}, true)
	// The project's unit gate fails when the tester's acceptance test is there: it stands for a hidden test the
	// product does not pass.
	check, err := os.ReadFile(filepath.Join(p.dir, "internal", "auth", "check.sh"))
	if err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, p.dir, "internal/auth/check.sh", string(check)+"if [ -f internal/auth/accept_test.go ]; then echo 'not ok 2 - TestAccept'; fi\n")
	commit(t, p.dir, "test(auth): run the acceptance test too", p.task)
	p.impl.Must(t, "feature", "verify", p.feat)
	res := (&testkit.Runner{Dir: p.dir, Clock: p.clock}).Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "reviewer", "--json")
	p.revID = data(t, res)["session"].(string)
	p.rev = p.runner(p.revID)
	p.passReview(t)
	p.impl.Must(t, "production", "answers", "--accounts", "no", "--personal-data", "no", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no")
	next := func() map[string]any { return data(t, p.r.Must(t, "lazy", "next", "--json")) }
	n := next()
	if n["who"] != "tester" || !strings.Contains(n["command"].(string), "agentready tests seal --feature "+p.feat) ||
		!strings.Contains(n["command"].(string), "--hidden") || !strings.Contains(toJSON(n["why"]), "no sealed acceptance tests") {
		t.Fatalf("the step after a same-model review: %v", n)
	}
	if out := p.r.Must(t, "lazy", "run", "--tool", "opencode", "--dry-run").Stdout; !strings.Contains(out, "opencode run --agent agentready-tester") {
		t.Fatalf("the tester step with OpenCode:\n%s", out)
	}
	// The tester's hidden test fails at the head: the implementer's step names the failing run, never the test.
	tres := (&testkit.Runner{Dir: p.dir, Clock: p.clock}).Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "tester", "--json")
	tester := p.runner(data(t, tres)["session"].(string))
	testkit.WriteFile(t, p.dir, "internal/auth/accept_test.go", "package auth\n\nimport \"testing\"\n\nfunc TestAccept(t *testing.T) { t.Fatal(\"sign-in is not checked\") }\n")
	tester.Must(t, "tests", "seal", "--feature", p.feat, "--hidden", "internal/auth/accept_test.go")
	rs := p.impl.Run("tests", "run-sealed", p.feat)
	n = next()
	if !strings.Contains(rs.Stdout, "fail at") {
		t.Fatalf("the failing hidden test passed: %s", rs.Stdout)
	}
	if n["who"] != "agent" || n["command"] != "agentready tests run-sealed "+p.feat || !strings.Contains(n["what"].(string), "never a test") ||
		!strings.Contains(toJSON(n["if_stuck"]), "seal it again") {
		t.Fatalf("after the hidden test failed: %v", n)
	}
}

// TestLazyRunHandsTheInstructionsOnStandardInput: every tool the driver runs gets only fixed words on its command
// line and the whole multi-line instructions on standard input. On Windows an npm-installed tool is a .cmd file that
// cmd.exe runs; it would cut an argument at the first line break and read & and | in it, so the instructions never go
// on the command line.
func TestLazyRunHandsTheInstructionsOnStandardInput(t *testing.T) {
	q := lazyReviewProject(t, map[string]string{"reviewers_t2": "1", "mutation_min": "0"}, true)
	q.impl.Must(t, "production", "answers", "--accounts", "no", "--personal-data", "no", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no")
	q.passReview(t)
	r := q.r
	bin, out := t.TempDir(), t.TempDir()
	for _, name := range []string{"claude", "opencode", "codex"} {
		args, stdin := filepath.Join(out, name+".args"), filepath.Join(out, name+".stdin")
		if runtime.GOOS == "windows" {
			// The shape of an npm shim: cmd.exe runs it, as it would run opencode.cmd.
			script := "@echo off\r\n(for %%a in (%*) do @echo %%~a)> \"" + args + "\"\r\nmore > \"" + stdin + "\"\r\n"
			if err := os.WriteFile(filepath.Join(bin, name+".cmd"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done > '" + args + "'\ncat > '" + stdin + "'\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dry := r.Must(t, "lazy", "run", "--tool", "codex", "--dry-run").Stdout
	if !strings.Contains(dry, "codex exec -\n") || !strings.Contains(dry, "standard input") || !strings.Contains(dry, "    Step: ") {
		t.Fatalf("the dry run shows the command line and the instructions apart:\n%s", dry)
	}
	want := map[string]string{"claude-code": "claude", "opencode": "opencode", "codex": "codex"}
	fixed := map[string][]string{"claude": {"-p"}, "opencode": {"run"}, "codex": {"exec", "-"}}
	for tool, name := range want {
		res := data(t, r.Must(t, "lazy", "run", "--tool", tool, "--max-steps", "1", "--json"))
		steps, _ := res["steps"].([]any)
		if len(steps) != 1 {
			t.Fatalf("%s: one step runs: %s", tool, toJSON(res))
		}
		what := steps[0].(map[string]any)["what"].(string)
		b, err := os.ReadFile(filepath.Join(out, name+".args"))
		if err != nil {
			t.Fatalf("%s did not run: %v", name, err)
		}
		if got := strings.Fields(strings.ReplaceAll(string(b), "\r", "")); strings.Join(got, " ") != strings.Join(fixed[name], " ") {
			t.Fatalf("%s's command line holds only its fixed words: %q", name, got)
		}
		b, err = os.ReadFile(filepath.Join(out, name+".stdin"))
		if err != nil {
			t.Fatal(err)
		}
		in := strings.ReplaceAll(string(b), "\r", "")
		if !strings.HasPrefix(in, "You work on this project with AgentReady in Lazy mode.") || !strings.Contains(in, "\nStep: "+what+"\n") ||
			!strings.Contains(in, "never try to approve anything yourself.") {
			t.Fatalf("%s got the whole instructions on standard input:\n%s", name, in)
		}
	}
}
