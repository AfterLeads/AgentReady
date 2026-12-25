package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/testkit"
)

// project is a vault with one approved plan: one requirement, one feature and one task, ready to start.
type project struct {
	r                                     *testkit.Runner
	dir                                   string
	plan, req, ac, feat, task             string
	planFile, reqFile, featFile, taskFile string
	clock                                 *core.FixedClock
	branch                                string
}

func newProject(t *testing.T, approve bool) *project {
	t.Helper()
	testkit.Isolate(t)
	p := &project{dir: testkit.ExistingProject(t), clock: &core.FixedClock{T: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)}}
	r := &testkit.Runner{Dir: p.dir, Clock: p.clock}
	p.r = r
	r.Must(t, "init")
	p.plan, p.planFile = created(t, r.Must(t, "new", "plan", "--mode", "new", "--title", "Version 1", "--goal", "A first release", "--workflow", "product", "--reason", "a new product in an empty folder", "--json"))
	p.req, p.reqFile = created(t, r.Must(t, "new", "req", "--title", "Sign in", "--priority", "must", "--statement", "The system shall let a user sign in.",
		"--ac", "Given an account, when the user signs in, then a session starts.", "--json"))
	fill(t, p.dir, p.reqFile, "status", "approved")
	p.ac = regexp.MustCompile(`AR-AC-\d+`).FindString(vaultFile(t, p.dir, p.reqFile))
	p.feat, p.featFile = created(t, r.Must(t, "new", "feature", "--epic", "AR-EPIC-0001", "--title", "Sign in", "--json"))
	fill(t, p.dir, p.featFile, "requirements", "["+p.req+"]")
	fill(t, p.dir, p.featFile, "acceptance", "["+p.ac+"]")
	fill(t, p.dir, p.featFile, "scope", `["internal/auth/**", "docs/**"]`)
	fill(t, p.dir, p.featFile, "human_test", `{none: "covered by the integration test"}`)
	p.branch = strings.Trim(regexp.MustCompile(`(?m)^branch: (.*)$`).FindStringSubmatch(vaultFile(t, p.dir, p.featFile))[1], `"`)
	p.task, p.taskFile = created(t, r.Must(t, "new", "task", "--feature", p.feat, "--title", "Session on sign-in", "--json"))
	fill(t, p.dir, p.taskFile, "acceptance", "["+p.ac+"]")
	fill(t, p.dir, p.taskFile, "scope", `{paths: ["internal/auth/**"], max_files: 12, max_lines: 400}`)
	r.Must(t, "plan", "check")
	if approve {
		r.Must(t, "plan", "propose", "--reason", "first complete plan")
		testkit.ApprovePlan(t, p.dir, p.clock, p.plan)
	}
	return p
}

func (p *project) session(t *testing.T) string {
	t.Helper()
	res := p.r.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer", "--json")
	return res.JSON(t)["data"].(map[string]any)["session"].(string)
}

func data(t *testing.T, res testkit.Result) map[string]any {
	t.Helper()
	d, _ := res.JSON(t)["data"].(map[string]any)
	return d
}

func TestAR_AC_02061_ProposeRecordsRevisionsWithManifestAndDiff(t *testing.T) {
	p := newProject(t, false)
	r := p.r
	if res := r.Run("plan", "propose"); res.Code != 2 {
		t.Fatalf("a revision needs a reason: %d %s", res.Code, res.Stderr)
	}
	res := r.Must(t, "plan", "propose", "--reason", "first complete plan", "--json")
	m := data(t, res)["manifest"].(map[string]any)
	if m["revision"].(float64) != 1 || m["reason"] != "first complete plan" || m["status"] != "proposed" {
		t.Fatalf("revision 1: %v", m)
	}
	itemsMap := m["items"].(map[string]any)
	for _, f := range []string{p.reqFile, p.featFile, p.taskFile, p.planFile} {
		if h, _ := itemsMap[f].(string); !strings.HasPrefix(h, "sha256:") {
			t.Fatalf("manifest misses %s: %v", f, itemsMap)
		}
	}
	file := data(t, res)["file"].(string)
	if !strings.HasSuffix(file, "/revisions/r0001.json") {
		t.Fatal(file)
	}
	if res := r.Run("plan", "propose", "--reason", "again"); res.Code != 3 || !strings.Contains(res.Stderr, "nothing changed since revision 1") {
		t.Fatalf("no change, no revision: %d %s", res.Code, res.Stderr)
	}
	// Change an item: revision 2 records the difference.
	fill(t, p.dir, p.taskFile, "title", "Session on sign-in, with expiry")
	res = r.Must(t, "plan", "propose", "--reason", "expiry is part of the task", "--json")
	m = data(t, res)["manifest"].(map[string]any)
	diff := m["diff"].(map[string]any)
	if m["revision"].(float64) != 2 || len(diff["changed"].([]any)) != 1 || diff["changed"].([]any)[0] != p.taskFile {
		t.Fatalf("revision 2 diff: %v", m)
	}
	if data(t, res)["withdrew"].(float64) != 1 {
		t.Fatalf("the earlier proposal is withdrawn: %v", data(t, res))
	}
	out := r.Must(t, "plan", "diff", "--from", "1", "--to", "2", "--patch").Stdout
	if !strings.Contains(out, "changed  "+p.taskFile) || !strings.Contains(out, "-title: \"Session on sign-in\"\n") || !strings.Contains(out, "+title: Session on sign-in, with expiry") {
		t.Fatalf("plan diff:\n%s", out)
	}
	out = r.Must(t, "plan", "show", p.plan, "--rev", "1", "--file", p.taskFile).Stdout
	if !strings.Contains(out, "title: \"Session on sign-in\"\n") || strings.Contains(out, "with expiry") {
		t.Fatalf("plan show --rev 1 returns the earlier content:\n%s", out)
	}
	st := data(t, r.Must(t, "plan", "status", "--json"))
	revs := st["revisions"].([]any)
	if st["status"] != "proposed" || len(revs) != 2 || revs[0].(map[string]any)["status"] != "withdrawn" || revs[1].(map[string]any)["status"] != "proposed" {
		t.Fatalf("plan status: %v", st)
	}
}

func TestAR_AC_02081_DriftBlocksAffectedItemsOnly(t *testing.T) {
	p := newProject(t, false)
	r := p.r
	// A second feature with its own requirement and task, unaffected by the drift below.
	req2, req2File := created(t, r.Must(t, "new", "req", "--title", "Sign out", "--priority", "must", "--statement", "The system shall let a user sign out.",
		"--ac", "Given a session, when the user signs out, then it ends.", "--json"))
	fill(t, p.dir, req2File, "status", "approved")
	ac2 := regexp.MustCompile(`AR-AC-\d+`).FindString(vaultFile(t, p.dir, req2File))
	f2, f2File := created(t, r.Must(t, "new", "feature", "--epic", "AR-EPIC-0001", "--title", "Sign out", "--json"))
	fill(t, p.dir, f2File, "requirements", "["+req2+"]")
	fill(t, p.dir, f2File, "acceptance", "["+ac2+"]")
	fill(t, p.dir, f2File, "scope", `["internal/signout/**"]`)
	fill(t, p.dir, f2File, "human_test", `{none: "covered by the integration test"}`)
	_, t2File := created(t, r.Must(t, "new", "task", "--feature", f2, "--title", "End the session", "--json"))
	fill(t, p.dir, t2File, "acceptance", "["+ac2+"]")
	fill(t, p.dir, t2File, "scope", `{paths: ["internal/signout/**"], max_files: 12, max_lines: 400}`)
	r.Must(t, "plan", "propose", "--reason", "two features")
	testkit.ApprovePlan(t, p.dir, p.clock, p.plan)
	r.Must(t, "plan", "status")
	original := vaultFile(t, p.dir, p.reqFile)
	// Edit an approved requirement without a new revision.
	fill(t, p.dir, p.reqFile, "title", "Sign in with a password")
	res := r.Run("plan", "status")
	if res.Code != 1 || !strings.Contains(res.Stdout, p.reqFile) {
		t.Fatalf("plan status names the drift: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	res = r.Run("feature", "start", p.feat)
	if res.Code != 1 || !strings.Contains(res.Stdout, p.reqFile+" changed since the approved revision") {
		t.Fatalf("the affected feature is refused: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	r.Must(t, "feature", "start", f2)
	// Restoring the file ends the drift.
	writeVault(t, p.dir, p.reqFile, original)
	r.Must(t, "plan", "status")
}

func TestAR_AC_02141_IllegalLifecycleTransitionIsRefused(t *testing.T) {
	p := newProject(t, false)
	p.session(t)
	// Work does not start under a revision that is not approved.
	res := p.r.Run("feature", "start", p.feat)
	if res.Code != 1 || !strings.Contains(res.Stdout, "R1 plan "+p.plan+" is draft") {
		t.Fatalf("draft plan: %d\n%s", res.Code, res.Stdout)
	}
	res = p.r.Run("task", "start", p.task, "--json")
	if res.Code != 1 || !strings.Contains(res.Stdout, "R1 plan "+p.plan+" is draft") {
		t.Fatalf("task start under a draft plan: %d\n%s", res.Code, res.Stdout)
	}
	// Approving a plan that was never proposed is an illegal move.
	e := openEngine(t, p.dir, p.clock)
	err := e.Mutate("test", func(tx *engineTx) error { return e.TransitionPlan(tx, p.plan, "approved", nil) })
	if ce := core.As(err); ce == nil || ce.Code != "AR-E0812" || ce.Category.ExitCode() != 1 || !strings.Contains(ce.Why, "proposed") {
		t.Fatalf("draft → approved: %v", err)
	}
}

func TestAR_AC_03041_TaskStartNamesEachUnmetCondition(t *testing.T) {
	p := newProject(t, false)
	r := p.r
	p.session(t)
	// Break one condition of each kind.
	dep, depFile := created(t, r.Must(t, "new", "task", "--feature", p.feat, "--title", "Prepare the store", "--json"))
	fill(t, p.dir, depFile, "acceptance", "["+p.ac+"]")
	fill(t, p.dir, depFile, "scope", `{paths: ["internal/store/**"], max_files: 12, max_lines: 400}`)
	fill(t, p.dir, p.taskFile, "depends_on", "["+dep+"]")
	fill(t, p.dir, p.reqFile, "status", "draft")
	r.Must(t, "question", "add", "--question", "Which hash?", "--blocks", p.task)
	text := vaultFile(t, p.dir, p.reqFile)
	writeVault(t, p.dir, p.reqFile, strings.Replace(text, "method: test", "method: \"\"", 1))
	fill(t, p.dir, p.taskFile, "scope", `{paths: [], max_files: 12, max_lines: 400}`)
	res := r.Run("task", "start", p.task)
	for _, want := range []string{"R1 plan " + p.plan + " is draft", "R2 feature " + p.feat + " is not started", "R2 waits for " + dep + " to be done",
		"R3 " + p.req + " is draft", "R4 open question AR-Q-0001 blocks " + p.task, "R5 " + p.ac + " has no verification method", "R6 no scope paths"} {
		if !strings.Contains(res.Stdout, want) {
			t.Fatalf("missing %q (exit %d):\n%s%s", want, res.Code, res.Stdout, res.Stderr)
		}
	}
	if res.Code != 1 || !strings.Contains(res.Stderr, "AR-E0801") {
		t.Fatalf("exit %d\n%s", res.Code, res.Stderr)
	}
	// Meet them all.
	fill(t, p.dir, p.taskFile, "depends_on", "[]")
	writeVault(t, p.dir, p.reqFile, text)
	fill(t, p.dir, p.reqFile, "status", "approved")
	r.Must(t, "question", "answer", "AR-Q-0001", "--answer", "argon2id")
	fill(t, p.dir, p.taskFile, "scope", `{paths: ["internal/auth/**"], max_files: 12, max_lines: 400}`)
	r.Must(t, "plan", "propose", "--reason", "ready")
	testkit.ApprovePlan(t, p.dir, p.clock, p.plan)
	r.Must(t, "feature", "start", p.feat)
	res = r.Must(t, "task", "start", p.task)
	if !strings.Contains(res.Stdout, "leased until") || !strings.Contains(res.Stdout, "Next: work on S1") {
		t.Fatal(res.Stdout)
	}
	if st := data(t, r.Must(t, "plan", "status", "--json")); st["status"] != "active" {
		t.Fatalf("the first task start makes the plan active: %v", st["status"])
	}
}

func TestAR_AC_04012_EventGitPositionMatchesRepository(t *testing.T) {
	p := newProject(t, true)
	p.session(t)
	p.r.Must(t, "feature", "start", p.feat)
	p.r.Must(t, "task", "start", p.task)
	head := testkit.Git(t, p.dir, "rev-parse", "HEAD")
	branch := testkit.Git(t, p.dir, "branch", "--show-current")
	if branch != p.branch {
		t.Fatalf("feature start switched to %q, want %q", branch, p.branch)
	}
	events := readEvents(t, p.dir)
	last := events[len(events)-1]
	g := last["git"].(map[string]any)
	if g["branch"] != branch || g["head"] != head {
		t.Fatalf("event git %v, repository %s %s", g, branch, head)
	}
	// The caller cannot pass a timestamp or a commit: no such flag exists on any command.
	for _, args := range [][]string{{"task", "start", p.task, "--at", "2020-01-01T00:00:00Z"}, {"step", "done", p.task, "S1", "--commit", head}} {
		if res := p.r.Run(args...); res.Code != 2 {
			t.Fatalf("%v: exit %d", args, res.Code)
		}
	}
}

type engineTx = engine.Tx

func openEngine(t *testing.T, dir string, clock core.Clock) *engine.Engine {
	t.Helper()
	e, err := engine.Open(engine.Env{Cwd: dir, Getenv: func(string) string { return "" }, Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func readEvents(t *testing.T, dir string) []map[string]any {
	t.Helper()
	var files []string
	_ = filepath.WalkDir(filepath.Join(dir, ".agentready", "state", "events"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".jsonl") {
			files = append(files, path)
		}
		return nil
	})
	sort.Strings(files)
	var out []map[string]any
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			var m map[string]any
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				t.Fatal(err)
			}
			out = append(out, m)
		}
	}
	return out
}

func TestAR_AC_04021_TaskShowFacetsChangeOnlyThroughTheirGate(t *testing.T) {
	p := newProject(t, true)
	p.session(t)
	facets := func() map[string]any {
		d := data(t, p.r.Must(t, "task", "show", p.task, "--json"))
		return map[string]any{"impl": d["implementation"].(map[string]any)["done"], "review": d["review"].(map[string]any)["status"],
			"approval": d["approval"].(map[string]any)["approved"], "merged": d["merge"].(map[string]any)["merged"], "status": d["status"]}
	}
	before := facets()
	if before["status"] != "planned" || before["impl"] != false || before["review"] != "none" || before["approval"] != false || before["merged"] != false {
		t.Fatalf("initial facets: %v", before)
	}
	// Each command of this stage changes the work, never a facet that belongs to another gate.
	for _, args := range [][]string{{"feature", "start", p.feat}, {"task", "start", p.task}, {"step", "done", p.task, "S1"}, {"checkpoint"}, {"run", "--", "git", "status"}} {
		p.r.Must(t, args...)
		f := facets()
		if f["impl"] != false || f["review"] != "none" || f["approval"] != false || f["merged"] != false {
			t.Fatalf("%v changed a facet: %v", args, f)
		}
	}
	d := data(t, p.r.Must(t, "task", "show", p.task, "--json"))
	if d["status"] != "in_progress" || d["work"] != "active" || d["next_step"] != "S2" || d["cursor"] != "S1" {
		t.Fatalf("summary: %v", d)
	}
	hist := d["history"].([]any)
	if len(hist) < 4 {
		t.Fatalf("history: %v", hist)
	}
}

func TestAR_AC_04031_StepsCompleteInOrderUnlessSkipped(t *testing.T) {
	p := newProject(t, true)
	p.session(t)
	p.r.Must(t, "feature", "start", p.feat)
	p.r.Must(t, "task", "start", p.task)
	res := p.r.Run("step", "done", p.task, "S2")
	if res.Code != 1 || !strings.Contains(res.Stderr, "complete S1 first") {
		t.Fatalf("out of order: %d %s", res.Code, res.Stderr)
	}
	if res := p.r.Run("step", "done", p.task, "S9"); res.Code != 9 {
		t.Fatalf("unknown step: %d", res.Code)
	}
	p.r.Must(t, "step", "done", p.task, "S1")
	if d := data(t, p.r.Must(t, "task", "show", p.task, "--json")); d["next_step"] != "S2" {
		t.Fatalf("resume cursor: %v", d["next_step"])
	}
	res = p.r.Must(t, "step", "done", p.task, "S3", "--skip-reason", "S2 moved to a later task", "--json")
	if sk := data(t, res)["skipped"].([]any); len(sk) != 1 || sk[0] != "S2" {
		t.Fatalf("skipped: %v", data(t, res))
	}
	d := data(t, p.r.Must(t, "task", "show", p.task, "--json"))
	steps := d["steps"].([]any)
	if steps[1].(map[string]any)["skipped"] != "S2 moved to a later task" || d["next_step"] != "S2" {
		t.Fatalf("the skip is recorded and S2 stays the first incomplete step: %v", d)
	}
	if res := p.r.Must(t, "step", "done", p.task, "S1"); !strings.Contains(res.Stdout, "already done") {
		t.Fatal(res.Stdout)
	}
}

func TestAR_AC_04071_LeaseConflictExpiryAndRelease(t *testing.T) {
	p := newProject(t, true)
	first := p.session(t)
	p.r.Must(t, "feature", "start", p.feat)
	p.r.Must(t, "task", "start", p.task)
	// A second live session, in its own worktree, is refused and told who holds the lease.
	wt := filepath.Join(t.TempDir(), "wt2")
	testkit.Git(t, p.dir, "worktree", "add", "-q", "-b", "scratch", wt, "main")
	p2 := &testkit.Runner{Dir: wt, Clock: p.clock}
	p2.Must(t, "session", "start", "--tool", "t2", "--model", "m", "--role", "implementer")
	res := p2.Run("task", "start", p.task)
	if res.Code != 7 || !strings.Contains(res.Stderr, "leased by "+first) {
		t.Fatalf("conflict: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	// After expiry the lease is taken over; the second session works on the feature branch in its worktree.
	p.clock.Advance(31 * time.Minute)
	testkit.Git(t, p.dir, "switch", "-q", "main")
	testkit.Git(t, wt, "switch", "-q", p.branch)
	res = p2.Must(t, "task", "start", p.task, "--json")
	if data(t, res)["took_over_from"] != first {
		t.Fatalf("takeover: %v", data(t, res))
	}
	// session end releases the lease and records a checkpoint.
	res = p2.Must(t, "session", "end")
	if !strings.Contains(res.Stdout, "Released "+p.task) {
		t.Fatal(res.Stdout)
	}
	d := data(t, p.r.Must(t, "task", "show", p.task, "--json"))
	if d["lease"] != nil {
		t.Fatalf("lease after session end: %v", d["lease"])
	}
}

func TestAR_AC_09021_FeatureStartFetchesFastForwardsAndValidatesName(t *testing.T) {
	p := newProject(t, true)
	remote := filepath.Join(t.TempDir(), "remote.git")
	testkit.Git(t, p.dir, "init", "-q", "--bare", remote)
	testkit.Git(t, p.dir, "remote", "add", "origin", remote)
	trustRemote(t, p.dir, "origin", p.r.Clock)
	testkit.Git(t, p.dir, "push", "-q", "origin", "main")
	// Someone else pushes to main.
	other := filepath.Join(t.TempDir(), "other")
	testkit.Git(t, p.dir, "clone", "-q", remote, other)
	testkit.WriteFile(t, other, "README.md", "# demo\n")
	testkit.Git(t, other, "add", "-A")
	testkit.Git(t, other, "commit", "-q", "-m", "docs: readme")
	testkit.Git(t, other, "push", "-q", "origin", "main")
	tip := testkit.Git(t, other, "rev-parse", "HEAD")
	// A name that violates the pattern is refused.
	original := vaultFile(t, p.dir, p.featFile)
	fill(t, p.dir, p.featFile, "branch", "Sign_In")
	if res := p.r.Run("feature", "start", p.feat); res.Code != 1 && res.Code != 3 {
		t.Fatalf("bad name: %d %s", res.Code, res.Stderr)
	} else if !strings.Contains(res.Stderr+res.Stdout, "Sign_In") {
		t.Fatalf("names the branch: %s%s", res.Stdout, res.Stderr)
	}
	writeVault(t, p.dir, p.featFile, original)
	res := p.r.Must(t, "feature", "start", p.feat, "--json")
	d := data(t, res)
	if d["fetched"] != true || d["base_updated"] != true || d["base_commit"] != tip {
		t.Fatalf("fetch and fast-forward: %v", d)
	}
	if got := testkit.Git(t, p.dir, "rev-parse", "HEAD"); got != tip {
		t.Fatalf("branch created from the base tip %s, got %s", tip, got)
	}
	if res := p.r.Must(t, "feature", "start", p.feat, "--json"); data(t, res)["already_started"] != true {
		t.Fatal("feature start is idempotent")
	}
}

func TestAR_AC_04041_CheckpointRecordsResumePoint(t *testing.T) {
	p := newProject(t, true)
	p.session(t)
	p.r.Must(t, "feature", "start", p.feat)
	p.r.Must(t, "task", "start", p.task)
	testkit.WriteFile(t, p.dir, "internal/auth/auth.go", "package auth\n")
	res := p.r.Must(t, "step", "done", p.task, "S1", "--json")
	ck := data(t, res)["checkpoint"].(map[string]any)
	if ck["trigger"] != "step" || ck["branch"] != p.branch || ck["cursor"] != "S1" || ck["next_step"] != "S2" {
		t.Fatalf("step checkpoint: %v", ck)
	}
	dirty := ck["dirty"].([]any)
	if len(dirty) != 1 || dirty[0].(map[string]any)["path"] != "internal/auth/auth.go" || dirty[0].(map[string]any)["hash"] == "" {
		t.Fatalf("dirty files with hashes: %v", dirty)
	}
	p.r.Must(t, "run", "--", "git", "status")
	ck = data(t, p.r.Must(t, "checkpoint", "--note", "parser half done", "--json"))
	if ck["trigger"] != "request" || ck["note"] != "parser half done" || !strings.HasPrefix(ck["last_run"].(string), "AR-RUN-") || ck["task"] != p.task {
		t.Fatalf("checkpoint on request: %v", ck)
	}
	if _, err := os.Stat(filepath.Join(p.dir, ".agentready", "state", "checkpoints", ck["id"].(string)+".json")); err != nil {
		t.Fatal(err)
	}
	p.r.Must(t, "session", "end")
	var ends int
	for _, ev := range readEvents(t, p.dir) {
		if ev["type"] == "checkpoint.created" && ev["data"].(map[string]any)["trigger"] == "session-end" {
			ends++
		}
	}
	if ends != 1 {
		t.Fatalf("session end records a checkpoint: %d", ends)
	}
}

func TestAR_AC_04091_RunRecordsCommandAndReturnsExitCode(t *testing.T) {
	p := newProject(t, true)
	p.session(t)
	res := p.r.Run("run", "--", "git", "rev-parse", "--verify", "no-such-ref")
	if res.Code != 128 {
		t.Fatalf("run returns the command's exit code: %d\n%s", res.Code, res.Stderr)
	}
	if !strings.Contains(res.Stderr, "recorded AR-RUN-0001 (exit 128") {
		t.Fatal(res.Stderr)
	}
	var rec map[string]any
	b, err := os.ReadFile(filepath.Join(p.dir, ".agentready", "state", "runs", "AR-RUN-0001", "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	if rec["exit_code"].(float64) != 128 || rec["argv"].([]any)[0] != "git" || rec["duration_ms"] == nil {
		t.Fatalf("record: %v", rec)
	}
	out, _ := os.ReadFile(filepath.Join(p.dir, ".agentready", "state", "runs", "AR-RUN-0001", "output.log"))
	if !strings.Contains(string(out), "no-such-ref") && !strings.Contains(string(out), "Needed a single revision") {
		t.Fatalf("output kept: %q", out)
	}
	if res := p.r.Run("run"); res.Code != 2 {
		t.Fatalf("nothing to run: %d", res.Code)
	}
	if res := p.r.Run("run", "--", "no-such-program-xyz"); res.Code != 4 {
		t.Fatalf("missing program: %d", res.Code)
	}
	if res := p.r.Must(t, "run", "--json", "--", "git", "--version"); data(t, res)["exit_code"].(float64) != 0 {
		t.Fatal(res.Stdout)
	}
}

// A command a signal ends has no exit code of its own; run must not report it as a timeout (124).
func TestRunReportsACommandEndedByASignalAsAFailureNotATimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("signals end processes on Unix only")
	}
	p := newProject(t, true)
	p.session(t)
	res := p.r.Run("run", "--", "sh", "-c", "kill -9 $$")
	if res.Code != 1 {
		t.Fatalf("a command ended by a signal: exit %d, want 1\n%s", res.Code, res.Stderr)
	}
}
