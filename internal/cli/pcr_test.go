package cli_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// changeProject is a project whose plan has an approved baseline, a second task in the same feature, and an
// implementer session.
type changeProject struct {
	*project
	task2, task2File string
	impl             *testkit.Runner
}

func newChangeProject(t *testing.T) *changeProject {
	t.Helper()
	p := newProject(t, false)
	task2, task2File := created(t, p.r.Must(t, "new", "task", "--feature", p.feat, "--title", "Session on sign-out", "--json"))
	fill(t, p.dir, task2File, "acceptance", "["+p.ac+"]")
	fill(t, p.dir, task2File, "scope", `{paths: ["internal/auth/**"], max_files: 12, max_lines: 400}`)
	p.r.Must(t, "plan", "check")
	p.r.Must(t, "plan", "propose", "--reason", "first complete plan")
	testkit.ApprovePlan(t, p.dir, p.clock, p.plan)
	id := p.session(t)
	impl := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": id}}
	return &changeProject{project: p, task2: task2, task2File: task2File, impl: impl}
}

func (p *changeProject) planStatus(t *testing.T) map[string]any {
	t.Helper()
	// plan status exits 1 while the plan has drift; its data is complete either way.
	return data(t, p.r.Run("plan", "status", p.plan, "--json"))
}

// proposeAndPass proposes the open change request, passes its plan review and requests the approval.
func (p *changeProject) proposeAndPass(t *testing.T) (proposal map[string]any, review map[string]any, apr string) {
	t.Helper()
	proposal = data(t, p.impl.Must(t, "pcr", "propose", "--json"))
	if res := p.impl.Run("approval", "request", "--plan", p.plan, "--json"); res.Code != 1 {
		t.Fatalf("approval without a plan review: %d", res.Code)
	} else if c, _ := errOf(t, res); c != "AR-E0924" {
		t.Fatalf("code %s", c)
	}
	review = data(t, p.impl.Must(t, "review", "request", "--plan", p.plan, "--json"))
	id := review["id"].(string)
	rp := &reviewProject{doneProject: &doneProject{project: p.project}}
	rev := rp.runner(rp.reviewer(t))
	token, lenses := start(t, rev, id)
	answer(t, rev, id, lenses, false)
	if code, _, msg, _ := submit(t, rev, "pass", token); code != 0 {
		t.Fatalf("plan review pass: %d %s", code, msg)
	}
	apr = data(t, p.impl.Must(t, "approval", "request", "--plan", p.plan, "--json"))["id"].(string)
	return proposal, review, apr
}

func TestAR_AC_02072_AR_AC_02082_AnApprovedPlanChangesOnlyThroughOneOpenChangeRequest(t *testing.T) {
	p := newChangeProject(t)
	fill(t, p.dir, p.reqFile, "statement", "The system shall let a user sign in with a passkey.")
	res := p.impl.Run("plan", "propose", "--reason", "passkeys", "--json")
	if res.Code != 1 {
		t.Fatalf("propose on an approved baseline: exit %d", res.Code)
	}
	if c, msg := errOf(t, res); c != "AR-E0841" || !strings.Contains(res.Stdout+res.Stderr+msg, "pcr open") {
		t.Fatalf("refusal names pcr open: %s %s\n%s", c, msg, res.Stdout)
	}
	if b, _ := json.Marshal(p.planStatus(t)["drift"]); !strings.Contains(string(b), p.reqFile) {
		t.Fatalf("without a change request the edit is drift: %s", b)
	}
	opened := data(t, p.impl.Must(t, "pcr", "open", "--plan", p.plan, "--reason", "passkeys", "--json"))
	ch := opened["change"].(map[string]any)
	id := ch["id"].(string)
	if b, _ := json.Marshal(ch["files_at_open"]); !strings.Contains(string(b), p.reqFile) {
		t.Fatalf("the earlier edit is attributed to the request: %s", b)
	}
	// A later edit belongs to the request too, and nothing is reported as drift.
	fill(t, p.dir, p.taskFile, "title", "Session on sign-in with a passkey")
	st := p.planStatus(t)
	under, _ := json.Marshal(st["under_change"])
	drift, _ := json.Marshal(st["drift"])
	if st["change_request"] != id || !strings.Contains(string(under), p.reqFile) || !strings.Contains(string(under), p.taskFile) || string(drift) != "[]" {
		t.Fatalf("under change, not drift: %v %s %s", st["change_request"], under, drift)
	}
	if d := drift2(t, p.r); strings.Contains(d, "DRF-01") {
		t.Fatalf("trace reports the change as drift: %s", d)
	}
	res = p.impl.Run("pcr", "open", "--plan", p.plan, "--reason", "again", "--json")
	if res.Code != 7 {
		t.Fatalf("a second change request: exit %d", res.Code)
	}
	if c, _ := errOf(t, res); c != "AR-E0843" {
		t.Fatalf("code %s", c)
	}
}

func drift2(t *testing.T, r *testkit.Runner) string {
	t.Helper()
	b, _ := json.Marshal(data(t, r.Run("trace", "--json"))["drift"])
	return string(b)
}

func TestAR_AC_02073_TasksThatDependOnItemsUnderChangeWait(t *testing.T) {
	p := newChangeProject(t)
	p.impl.Must(t, "feature", "start", p.feat)
	id := data(t, p.impl.Must(t, "pcr", "open", "--plan", p.plan, "--reason", "rename the task", "--json"))["change"].(map[string]any)["id"].(string)
	fill(t, p.dir, p.taskFile, "title", "Session on sign-in, renamed")
	res := p.impl.Run("task", "start", p.task, "--json")
	if res.Code == 0 || !strings.Contains(res.Stdout+res.Stderr, "under change in "+id) {
		t.Fatalf("a task under change starts: exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	p.impl.Must(t, "task", "start", p.task2)
	if res := p.impl.Run("task", "done", p.task2, "--json"); strings.Contains(res.Stdout, "AR-E0842") {
		t.Fatalf("an unaffected task is held by the change request:\n%s", res.Stdout)
	}
	fill(t, p.dir, p.task2File, "title", "Session on sign-out, renamed")
	res = p.impl.Run("task", "done", p.task2, "--json")
	if c, msg := errOf(t, res); res.Code != 1 || c != "AR-E0842" || !strings.Contains(msg, id) {
		t.Fatalf("task done under change: exit %d %s %s", res.Code, c, msg)
	}
}

func TestAR_AC_02071_AR_AC_07143_AR_AC_08122_AChangeRequestIsReviewedImpactAssessedAndDecidedByTheHuman(t *testing.T) {
	p := newChangeProject(t)
	human := &testkit.Runner{Dir: p.dir, Clock: p.clock}
	// Approval: the proposed revision becomes the baseline.
	id := data(t, p.impl.Must(t, "pcr", "open", "--plan", p.plan, "--reason", "passkeys", "--json"))["change"].(map[string]any)["id"].(string)
	fill(t, p.dir, p.reqFile, "statement", "The system shall let a user sign in with a passkey.")
	proposal, review, apr := p.proposeAndPass(t)
	im, _ := json.Marshal(proposal["impact"])
	for _, want := range []string{p.req, p.ac, p.feat, p.task, p.task2} {
		if !strings.Contains(string(im), want) {
			t.Fatalf("impact misses %s: %s", want, im)
		}
	}
	record := vaultFile(t, p.dir, filepath.ToSlash(filepath.Join(filepath.Dir(filepath.Dir(p.featFile)), "changes", id+".md")))
	for _, want := range []string{"## Summary", "### Changed", p.reqFile, "## Checks", "## Impact", "status: proposed"} {
		if !strings.Contains(record, want) {
			t.Fatalf("the record misses %q:\n%s", want, record)
		}
	}
	if b, _ := json.Marshal(review["criteria"]); !strings.Contains(string(b), p.ac) {
		t.Fatalf("the plan review covers the impact set: %v", review)
	}
	card := p.impl.Must(t, "approval", "show", apr)
	if !strings.Contains(card.Stdout, "change request "+id) {
		t.Fatalf("the approval card names the change request:\n%s", card.Stdout)
	}
	if res := p.impl.RunHuman("approve", apr); res.Code != 5 {
		t.Fatalf("an agent approves a change request: %d", res.Code)
	}
	if res := human.RunHuman("approve", apr); res.Code != 0 {
		t.Fatalf("approve: %d %s", res.Code, res.Stderr)
	}
	rev := proposal["proposal"].(map[string]any)["manifest"].(map[string]any)
	sub := data(t, p.r.Must(t, "approval", "show", apr, "--json"))["subject"].(map[string]any)
	if sub["plan_hash"] != rev["hash"] || sub["plan_revision"] != rev["revision"] {
		t.Fatalf("the approval binds the proposed revision: %v vs %v", sub, rev)
	}
	st := p.planStatus(t)
	if st["baseline"] != rev["revision"] || st["change_request"] != nil {
		t.Fatalf("after approval: %v", st)
	}
	if s := data(t, p.r.Must(t, "pcr", "show", id, "--json"))["change"].(map[string]any)["status"]; s != "approved" {
		t.Fatalf("change request: %v", s)
	}
	// Denial: the approved content comes back; the rejected edit stays in the vault history.
	approved := vaultFile(t, p.dir, p.reqFile)
	id2 := data(t, p.impl.Must(t, "pcr", "open", "--plan", p.plan, "--reason", "drop passkeys", "--json"))["change"].(map[string]any)["id"].(string)
	fill(t, p.dir, p.reqFile, "statement", "The system shall let a user sign in with a magic link.")
	_, _, apr2 := p.proposeAndPass(t)
	if res := human.RunHuman("deny", apr2, "--note", "keep passkeys"); res.Code != 0 {
		t.Fatalf("deny: %d %s", res.Code, res.Stderr)
	}
	if got := vaultFile(t, p.dir, p.reqFile); got != approved {
		t.Fatalf("the approved text is back:\n%s", got)
	}
	if s := data(t, p.r.Must(t, "pcr", "show", id2, "--json"))["change"].(map[string]any)["status"]; s != "rejected" {
		t.Fatalf("change request: %v", s)
	}
	if hist := testkit.Git(t, filepath.Join(p.dir, ".agentready"), "log", "-p"); !strings.Contains(hist, "magic link") {
		t.Fatal("the rejected edit is not in the vault history")
	}
	if st := p.planStatus(t); st["baseline"] != rev["revision"] {
		t.Fatalf("the baseline stays: %v", st)
	}
}

func TestAChangeRequestCanBeCancelled(t *testing.T) {
	p := newChangeProject(t)
	approved := vaultFile(t, p.dir, p.reqFile)
	if res := p.impl.Run("pcr", "propose", "--json"); res.Code == 0 {
		t.Fatal("propose without an open change request")
	}
	if res := p.impl.Run("pcr", "open", "--plan", p.plan, "--json"); res.Code != 2 {
		t.Fatalf("open without a reason: %d", res.Code)
	}
	id := data(t, p.impl.Must(t, "pcr", "open", "--plan", p.plan, "--reason", "try", "--json"))["change"].(map[string]any)["id"].(string)
	if res := p.impl.Run("pcr", "propose", id, "--json"); res.Code != 1 {
		t.Fatalf("a change request that changes nothing: %d", res.Code)
	} else if c, _ := errOf(t, res); c != "AR-E0845" {
		t.Fatalf("code %s", c)
	}
	fill(t, p.dir, p.reqFile, "statement", "The system shall let a user sign in twice.")
	extra := filepath.Join(p.dir, ".agentready", "specs", "requirements", "AR-REQ-0099.md")
	if err := os.WriteFile(extra, []byte(strings.Replace(approved, p.req, "AR-REQ-0099", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	v := data(t, p.impl.Must(t, "pcr", "cancel", id, "--reason", "not needed", "--json"))
	if v["change"].(map[string]any)["status"] != "cancelled" {
		t.Fatalf("cancel: %v", v)
	}
	if got := vaultFile(t, p.dir, p.reqFile); got != approved {
		t.Fatalf("the base text is back:\n%s", got)
	}
	if _, err := os.Stat(extra); !os.IsNotExist(err) {
		t.Fatalf("an added file stays: %v", err)
	}
	if st := p.planStatus(t); st["change_request"] != nil || len(st["drift"].([]any)) != 0 {
		t.Fatalf("after cancel: %v", st)
	}
}

// The record of the approved revision lies among the plan's files: rewriting it to match an edited item, or deleting
// it, must not hide the edit from the drift check.
func TestABaselineRecordRewrittenOrRemovedDoesNotHideDrift(t *testing.T) {
	p := newChangeProject(t)
	p.impl.Must(t, "feature", "start", p.feat)
	rev := filepath.ToSlash(filepath.Join(filepath.Dir(p.planFile), "revisions", "r0001.json"))
	fill(t, p.dir, p.taskFile, "title", "Session on sign-in, edited without a change request")
	b, _ := os.ReadFile(filepath.Join(p.dir, ".agentready", filepath.FromSlash(p.taskFile)))
	sum := sha256.Sum256(b)
	var m map[string]any
	if err := json.Unmarshal([]byte(vaultFile(t, p.dir, rev)), &m); err != nil {
		t.Fatal(err)
	}
	items := m["items"].(map[string]any)
	if _, ok := items[p.taskFile]; !ok {
		t.Fatalf("the manifest does not list %s: %v", p.taskFile, items)
	}
	items[p.taskFile] = "sha256:" + hex.EncodeToString(sum[:])
	out, _ := json.Marshal(m)
	writeVault(t, p.dir, rev, string(out))
	res := p.impl.Run("task", "start", p.task, "--json")
	if res.Code == 0 || !strings.Contains(res.Stdout, "drift") {
		t.Fatalf("a task whose approved item was edited starts once the baseline record is rewritten: exit %d\n%s", res.Code, res.Stdout)
	}
	if err := os.Remove(filepath.Join(p.dir, ".agentready", filepath.FromSlash(rev))); err != nil {
		t.Fatal(err)
	}
	res = p.impl.Run("task", "start", p.task, "--json")
	if res.Code == 0 || !strings.Contains(res.Stdout, "drift") {
		t.Fatalf("a task whose approved item was edited starts once the baseline record is gone: exit %d\n%s", res.Code, res.Stdout)
	}
}
