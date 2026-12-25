package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/testkit"
)

// mergeProject is a feature with a PASS review and a human approval of its head: ready to merge.
type mergeProject struct {
	*approvalProject
}

func newMergeProject(t *testing.T) *mergeProject {
	t.Helper()
	p := newApprovalProject(t, "")
	if res := p.human().RunHuman("approve", p.approval); res.Code != 0 {
		t.Fatalf("approve: %d %s", res.Code, res.Stderr)
	}
	return &mergeProject{approvalProject: p}
}

// git runs git in the project and returns its trimmed output.
func (p *reviewProject) git(t *testing.T, args ...string) string {
	t.Helper()
	return strings.TrimSpace(testkit.Git(t, p.dir, args...))
}

// onMain commits a change on main the way a person bypassing the hooks would, and switches back. It returns the new
// commit. It stands for a change that reached the target after the feature branched off from elsewhere: another remote
// has it on its main, so the consistency check (C13) accounts for it as remote history.
func (p *reviewProject) onMain(t *testing.T, change func(dir string), msg string) string {
	t.Helper()
	back := p.git(t, "branch", "--show-current")
	p.git(t, "switch", "-q", "main")
	change(p.dir)
	commit(t, p.dir, msg, "")
	oid := p.git(t, "rev-parse", "main")
	p.fromUpstream(t, oid)
	p.git(t, "switch", "-q", back)
	return oid
}

// fromUpstream puts the commit on the main of a second, trusted remote and fetches it.
func (p *reviewProject) fromUpstream(t *testing.T, oid string) {
	t.Helper()
	if !strings.Contains(p.git(t, "remote"), "upstream") {
		bare := filepath.Join(t.TempDir(), "upstream.git")
		testkit.Git(t, filepath.Dir(bare), "init", "-q", "--bare", "-b", "main", bare)
		p.git(t, "remote", "add", "upstream", bare)
		trustRemote(t, p.dir, "upstream", p.r.Clock)
	}
	p.git(t, "-c", "core.hooksPath="+os.DevNull, "push", "-q", "upstream", oid+":refs/heads/main")
	p.git(t, "fetch", "-q", "upstream")
}

// trustRemote records a remote added after init, as a person does in their terminal.
func trustRemote(t *testing.T, dir, name string, clock core.Clock) {
	t.Helper()
	r := &testkit.Runner{Dir: dir, Clock: clock, Env: map[string]string{"AGENTREADY_AGENT": "", "CLAUDECODE": "", "AGENTREADY_SESSION": ""}}
	if res := r.RunHuman("remote", "trust", name); res.Code != 0 {
		t.Fatalf("remote trust %s: %d %s%s", name, res.Code, res.Stdout, res.Stderr)
	}
}

// setConfigLine replaces one line of config.yaml.
func setConfigLine(t *testing.T, dir, pattern, line string) {
	t.Helper()
	path := filepath.Join(dir, ".agentready", "config.yaml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)` + pattern)
	if !re.Match(b) {
		t.Fatalf("config.yaml has no line matching %s", pattern)
	}
	if err := os.WriteFile(path, re.ReplaceAll(b, []byte(line)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func errCode(t *testing.T, res testkit.Result) string {
	t.Helper()
	env := res.JSON(t)
	if e, ok := env["error"].(map[string]any); ok {
		c, _ := e["code"].(string)
		return c
	}
	return ""
}

func eventCount(t *testing.T, r *testkit.Runner, typ string) int {
	t.Helper()
	return len(r.Must(t, "log", "show", "--type", typ, "--json").JSON(t)["data"].([]any))
}

func lastEvent(t *testing.T, r *testkit.Runner, typ string) map[string]any {
	t.Helper()
	list := r.Must(t, "log", "show", "--type", typ, "--json").JSON(t)["data"].([]any)
	if len(list) == 0 {
		t.Fatalf("no %s event", typ)
	}
	return list[len(list)-1].(map[string]any)
}

func TestAR_AC_09101_MergeCreatesATwoParentCommitWithTrailersAndConsumesTokenAndApproval(t *testing.T) {
	p := newMergeProject(t)
	before := p.git(t, "rev-parse", "main")
	head := p.git(t, "rev-parse", p.branch)
	res := p.impl.Run("merge", p.feat, "--json")
	if res.Code != 0 {
		t.Fatalf("merge: %d\n%s\n%s", res.Code, res.Stdout, res.Stderr)
	}
	d := data(t, res)
	commitOid := p.git(t, "rev-parse", "main")
	if d["commit"] != commitOid || commitOid == before {
		t.Fatalf("main did not move to the merge commit: %v / %s", d["commit"], commitOid)
	}
	parents := strings.Fields(p.git(t, "rev-list", "--parents", "-n", "1", commitOid))[1:]
	if len(parents) != 2 || parents[0] != before || parents[1] != head {
		t.Fatalf("parents %v, want [%s %s]", parents, before, head)
	}
	msg := p.git(t, "log", "-1", "--format=%B", commitOid)
	for _, want := range []string{"Merge " + p.feat + " into main", "AgentReady-Feature: " + p.feat, "AgentReady-Review: " + p.review,
		"AgentReady-Approval: " + p.approval, "Reviewed-by: " + p.revID, "Approved-by: human (tty)"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("the message lacks %q:\n%s", want, msg)
		}
	}
	// Token: issued for the target and consumed.
	toks, _ := filepath.Glob(filepath.Join(p.dir, ".agentready", "state", "tokens", "*.json"))
	consumed := 0
	for _, f := range toks {
		b, _ := os.ReadFile(f)
		if strings.Contains(string(b), `"refs/heads/main"`) {
			if !strings.Contains(string(b), `"consumed"`) {
				t.Fatalf("a merge token is not consumed: %s", b)
			}
			consumed++
		}
	}
	if consumed != 1 {
		t.Fatalf("one consumed token for main, found %d", consumed)
	}
	if v := p.approvalView(t); v["status"] != "consumed" {
		t.Fatalf("the approval is %v, want consumed", v["status"])
	}
	for _, typ := range []string{"merge.started", "merge.completed", "approval.consumed"} {
		if eventCount(t, p.r, typ) < 1 {
			t.Fatalf("no %s event", typ)
		}
	}
	ev := lastEvent(t, p.r, "merge.completed")["data"].(map[string]any)
	if ev["commit"] != commitOid || ev["post_result"] != "pass" {
		t.Fatalf("merge.completed: %v", ev)
	}
	st := data(t, p.r.Must(t, "feature", "status", p.feat, "--json"))
	if st["status"] != "integrated" {
		t.Fatalf("the feature is %v, want integrated", st["status"])
	}
	task := data(t, p.r.Must(t, "task", "show", p.task, "--json"))
	if task["merge"].(map[string]any)["merged"] != true {
		t.Fatalf("the task is not merged: %v", task["merge"])
	}
	// The working tree is back on the feature branch and clean.
	if cur := p.git(t, "branch", "--show-current"); cur != p.branch {
		t.Fatalf("on %s, want back on %s", cur, p.branch)
	}
	if out := p.git(t, "status", "--porcelain"); out != "" {
		t.Fatalf("the tree is not clean:\n%s", out)
	}
}

func TestAR_AC_08131_AMergeConsumesItsApprovalAndASecondMergeIsRefused(t *testing.T) {
	p := newMergeProject(t)
	p.impl.Must(t, "merge", p.feat)
	main := p.git(t, "rev-parse", "main")
	res := p.impl.Run("merge", p.feat, "--json")
	if res.Code != 5 || errCode(t, res) != "AR-E0974" {
		t.Fatalf("second merge: %d %s", res.Code, res.Stdout)
	}
	if !strings.Contains(res.Stdout, p.approval+" is consumed") {
		t.Fatalf("the refusal names the consumed approval: %s", res.Stdout)
	}
	if p.git(t, "rev-parse", "main") != main || eventCount(t, p.r, "merge.completed") != 1 {
		t.Fatal("the second merge changed something")
	}
}

func TestAR_AC_01131_WithoutPublicTitlesTheMergeMessageCarriesIdentifiersOnly(t *testing.T) {
	p := newMergeProject(t)
	p.impl.Must(t, "merge", p.feat)
	msg := p.git(t, "log", "-1", "--format=%B", "main")
	if !strings.Contains(msg, p.feat) || !strings.Contains(msg, p.task) {
		t.Fatalf("identifiers missing:\n%s", msg)
	}
	for _, title := range []string{"Sign in", "Readable sign-in", "Version 1", "screen reader"} {
		if strings.Contains(msg, title) {
			t.Fatalf("the message carries vault text %q:\n%s", title, msg)
		}
	}
}

func TestAR_AC_00193_AFullCycleInPrivateModeTracksNoEngineFileAndNoVaultText(t *testing.T) {
	p := newMergeProject(t)
	p.impl.Must(t, "merge", p.feat)
	tracked := strings.Fields(p.git(t, "ls-files", "--with-tree", "main"))
	want := map[string]bool{"go.mod": true, "main.go": true, "internal/auth/check.sh": true, "internal/auth/session.go": true, "docs/auth.md": true}
	for _, f := range tracked {
		if !want[f] {
			t.Fatalf("the repository tracks %s, which the test did not write", f)
		}
	}
	if len(tracked) != len(want) {
		t.Fatalf("tracked %v", tracked)
	}
	messages := p.git(t, "log", "--all", "--format=%B")
	for _, text := range []string{"Sign in", "Readable sign-in", "Version 1", "A first release", "The system shall", "screen reader", ".agentready"} {
		if strings.Contains(messages, text) {
			t.Fatalf("a commit message carries vault text %q:\n%s", text, messages)
		}
	}
}

func TestAR_AC_09102_AMergeWithoutAValidApprovalOrPassReviewExits5AndChangesNothing(t *testing.T) {
	p := newApprovalProject(t, "")
	main := p.git(t, "rev-parse", "main")
	// The approval still waits for the human.
	res := p.impl.Run("merge", p.feat, "--json")
	if res.Code != 5 || errCode(t, res) != "AR-E0970" || !strings.Contains(res.Stdout, "F4") {
		t.Fatalf("pending approval: %d %s", res.Code, res.Stdout)
	}
	if res := p.human().RunHuman("approve", p.approval); res.Code != 0 {
		t.Fatalf("approve: %s", res.Stderr)
	}
	// A new commit after the approval: the approval is stale and the review no longer covers the head.
	testkit.WriteFile(t, p.dir, "docs/auth.md", "# Sign-in\n\nA session starts when the user signs in.\nIt ends on sign-out.\n")
	commit(t, p.dir, "docs(auth): describe sign-out", p.task)
	res = p.impl.Run("merge", p.feat, "--json")
	if res.Code != 5 || errCode(t, res) != "AR-E0970" || !strings.Contains(res.Stdout, "F3") || !strings.Contains(res.Stdout, "F4") {
		t.Fatalf("stale approval: %d %s", res.Code, res.Stdout)
	}
	if p.git(t, "rev-parse", "main") != main || eventCount(t, p.r, "merge.started") != 0 {
		t.Fatal("a refused merge changed something")
	}
	if cur := p.git(t, "branch", "--show-current"); cur != p.branch {
		t.Fatalf("the refused merge switched to %s", cur)
	}
}

func TestAR_AC_09103_AConflictAbortsTheMergeAndPointsToFeatureUpdate(t *testing.T) {
	p := newMergeProject(t)
	main := p.onMain(t, func(dir string) {
		testkit.WriteFile(t, dir, "internal/auth/session.go", "package auth\n\n// Start begins something else.\nfunc Start() { panic(1) }\n")
	}, "feat: another session")
	head := p.git(t, "rev-parse", p.branch)
	res := p.impl.Run("merge", p.feat, "--json")
	if res.Code != 7 || errCode(t, res) != "AR-E0972" || !strings.Contains(res.Stdout, "feature update") || !strings.Contains(res.Stdout, "internal/auth/session.go") {
		t.Fatalf("conflict: %d %s", res.Code, res.Stdout)
	}
	if p.git(t, "rev-parse", "main") != main || p.git(t, "rev-parse", p.branch) != head {
		t.Fatal("branch or target moved")
	}
	if cur := p.git(t, "branch", "--show-current"); cur != p.branch {
		t.Fatalf("left on %s: %v", cur, lastEvent(t, p.r, "merge.aborted"))
	}
	if out := p.git(t, "status", "--porcelain"); out != "" {
		t.Fatalf("the tree is not clean after the abort:\n%s", out)
	}
	if ok := strings.Contains(p.git(t, "rev-parse", "--git-path", "MERGE_HEAD"), "MERGE_HEAD"); ok {
		if _, err := os.Stat(filepath.Join(p.dir, p.git(t, "rev-parse", "--git-path", "MERGE_HEAD"))); err == nil {
			t.Fatal("a merge is still in progress")
		}
	}
	if ev := lastEvent(t, p.r, "merge.aborted")["data"].(map[string]any); ev["stage"] != "conflict" {
		t.Fatalf("merge.aborted: %v", ev)
	}
	if v := p.approvalView(t); v["status"] != "approved" {
		t.Fatalf("an aborted merge keeps the approval: %v", v["status"])
	}
	if pr := prereq(t, p.r, p.feat, "F6"); pr["pass"] != false {
		t.Fatalf("F6 should report the conflict: %v", pr)
	}
}

func TestAR_AC_09104_AFailingMergeProfileAbortsAndLeavesTheTargetUnchanged(t *testing.T) {
	p := newMergeProject(t)
	setTop(t, p.dir, "gates", `gates:
    - {id: unit, run: "sh internal/auth/check.sh", parser: tap, tags: [unit]}
    - {id: integration, run: "sh -c 'exit 3'", tags: [integration]}`)
	setTop(t, p.dir, "gate_profiles", "gate_profiles:\n    task: [unit]\n    feature: [unit]\n    merge: [unit, integration]")
	main := p.git(t, "rev-parse", "main")
	res := p.impl.Run("merge", p.feat, "--json")
	if res.Code != 1 || errCode(t, res) != "AR-E0973" || !strings.Contains(res.Stdout, "integration") {
		t.Fatalf("failing merge profile: %d %s", res.Code, res.Stdout)
	}
	if p.git(t, "rev-parse", "main") != main {
		t.Fatal("the target moved")
	}
	if cur := p.git(t, "branch", "--show-current"); cur != p.branch {
		t.Fatalf("left on %s: %v", cur, lastEvent(t, p.r, "merge.aborted"))
	}
	if out := p.git(t, "status", "--porcelain"); out != "" {
		t.Fatalf("the tree is not clean after the abort:\n%s", out)
	}
	if ev := lastEvent(t, p.r, "merge.aborted")["data"].(map[string]any); ev["stage"] != "gates" {
		t.Fatalf("merge.aborted: %v", ev)
	}
}

// addRemote creates a bare repository as origin and pushes main to it with the hooks bypassed.
func (p *reviewProject) addRemote(t *testing.T) string {
	t.Helper()
	bare := filepath.Join(t.TempDir(), "remote.git")
	testkit.Git(t, filepath.Dir(bare), "init", "-q", "--bare", "-b", "main", bare)
	p.git(t, "remote", "add", "origin", bare)
	p.git(t, "-c", "core.hooksPath="+os.DevNull, "push", "-q", "origin", "main")
	p.git(t, "fetch", "-q", "origin")
	trustRemote(t, p.dir, "origin", p.r.Clock)
	return bare
}

// remoteCommit adds a commit to main in the bare repository through a separate clone.
func remoteCommit(t *testing.T, bare, file, text string) string {
	t.Helper()
	clone := filepath.Join(t.TempDir(), "clone")
	testkit.Git(t, filepath.Dir(clone), "clone", "-q", bare, clone)
	testkit.WriteFile(t, clone, file, text)
	testkit.Git(t, clone, "add", "-A")
	testkit.Git(t, clone, "commit", "-q", "-m", "chore: a change from elsewhere")
	testkit.Git(t, clone, "push", "-q", "origin", "main")
	return strings.TrimSpace(testkit.Git(t, clone, "rev-parse", "HEAD"))
}

func TestAR_AC_09191_TheTargetOnlyFastForwardsFromTheRemoteAndDivergenceStops(t *testing.T) {
	p := newMergeProject(t)
	bare := p.addRemote(t)
	remoteCommit(t, bare, "NOTICE", "elsewhere\n")
	local := p.onMain(t, func(dir string) { testkit.WriteFile(t, dir, "LOCAL", "here\n") }, "chore: a local change")
	head := p.git(t, "rev-parse", p.branch)
	res := p.impl.Run("merge", p.feat, "--json")
	if res.Code != 7 || errCode(t, res) != "AR-E0808" {
		t.Fatalf("divergence: %d %s", res.Code, res.Stdout)
	}
	if p.git(t, "rev-parse", "main") != local || p.git(t, "rev-parse", p.branch) != head {
		t.Fatal("divergence must change nothing")
	}
	if ev := lastEvent(t, p.r, "merge.aborted")["data"].(map[string]any); ev["stage"] != "sync" {
		t.Fatalf("merge.aborted: %v", ev)
	}
}

func TestAR_AC_09172_PushNeverForcesAutoPushesAfterTaskDoneAndMergeNeverPushesNothing(t *testing.T) {
	p := newDoneProject(t, "")
	tap(t, p.dir, "ok 1 - "+testName(p.ac))
	testkit.WriteFile(t, p.dir, "internal/auth/session.go", "package auth\n\n// Start starts a session.\nfunc Start() {}\n")
	testkit.WriteFile(t, p.dir, "docs/auth.md", "# Sign-in\n\nA session starts when the user signs in.\n")
	commit(t, p.dir, "feat(auth): start a session", p.task)
	p.r.Must(t, "evidence", "add", "--criterion", p.manual, "--note", "read the form with a screen reader")
	bare := filepath.Join(t.TempDir(), "remote.git")
	testkit.Git(t, filepath.Dir(bare), "init", "-q", "--bare", "-b", "main", bare)
	testkit.Git(t, p.dir, "remote", "add", "origin", bare)
	// git.push: auto (the default) pushes the feature branch after task done.
	p.r.Must(t, "task", "done", p.task)
	head := strings.TrimSpace(testkit.Git(t, p.dir, "rev-parse", "HEAD"))
	if got := strings.TrimSpace(testkit.Git(t, bare, "rev-parse", "refs/heads/"+p.branch)); got != head {
		t.Fatalf("the remote has %s at %s, want %s", p.branch, got, head)
	}
	if ev := lastEvent(t, p.r, "branch.pushed")["data"].(map[string]any); ev["after"] != "task done" || ev["branch"] != p.branch {
		t.Fatalf("branch.pushed: %v", ev)
	}
	// push: no force. A remote that moved on is refused, not overwritten.
	other := filepath.Join(t.TempDir(), "clone")
	testkit.Git(t, filepath.Dir(other), "clone", "-q", "-b", p.branch, bare, other)
	testkit.WriteFile(t, other, "EXTRA", "x\n")
	testkit.Git(t, other, "add", "-A")
	testkit.Git(t, other, "commit", "-q", "-m", "chore: elsewhere")
	testkit.Git(t, other, "push", "-q", "origin", p.branch)
	remoteHead := strings.TrimSpace(testkit.Git(t, bare, "rev-parse", "refs/heads/"+p.branch))
	testkit.WriteFile(t, p.dir, "docs/auth.md", "# Sign-in\n\nA session starts when the user signs in.\nIt ends on sign-out.\n")
	commit(t, p.dir, "docs(auth): sign-out", p.task)
	res := p.r.Run("push", "--json")
	if res.Code != 6 || errCode(t, res) != "AR-E0979" {
		t.Fatalf("a non-fast-forward push: %d %s", res.Code, res.Stdout)
	}
	if got := strings.TrimSpace(testkit.Git(t, bare, "rev-parse", "refs/heads/"+p.branch)); got != remoteHead {
		t.Fatal("push overwrote the remote")
	}
	// git.push: never: nothing is pushed.
	setConfigLine(t, p.dir, `^    push: auto$`, "    push: never")
	res = p.r.Run("push", "--json")
	if res.Code != 1 || errCode(t, res) != "AR-E0977" {
		t.Fatalf("push with never: %d %s", res.Code, res.Stdout)
	}
	if got := strings.TrimSpace(testkit.Git(t, bare, "rev-parse", "refs/heads/"+p.branch)); got != remoteHead {
		t.Fatal("never pushed something")
	}
}

func TestAR_AC_09172_MergeWithPushAutoSyncsAndPushesTheTarget(t *testing.T) {
	p := newMergeProject(t)
	bare := p.addRemote(t)
	ahead := remoteCommit(t, bare, "NOTICE", "elsewhere\n")
	res := p.impl.Run("merge", p.feat, "--json")
	if res.Code != 0 {
		t.Fatalf("merge: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	d := data(t, res)
	if d["synced"] != true {
		t.Fatalf("the target was not fast-forwarded first: %v", d)
	}
	commitOid := p.git(t, "rev-parse", "main")
	if parents := strings.Fields(p.git(t, "rev-list", "--parents", "-n", "1", commitOid))[1:]; parents[0] != ahead {
		t.Fatalf("the merge is not on the synced target: %v", parents)
	}
	if got := strings.TrimSpace(testkit.Git(t, bare, "rev-parse", "refs/heads/main")); got != commitOid {
		t.Fatalf("the target was not pushed: remote %s, local %s (%v)", got, commitOid, d["warnings"])
	}
}

func TestAR_AC_09241_MergesAreSerialisedAndTheSecondVerifiesTheMovedTarget(t *testing.T) {
	p := newMergeProject(t)
	lock := filepath.Join(p.dir, ".agentready", "state", "merge.lock")
	// Another merge holds the lock (this process, so it is alive).
	if err := os.WriteFile(lock, []byte(`{"pid":`+strconv.Itoa(os.Getpid())+`,"host":"`+platform.Hostname()+`","at":"2026-12-11T09:00:00Z","command":"merge AR-FEAT-9999"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan testkit.Result, 1)
	go func() { done <- p.impl.Run("merge", p.feat, "--json") }()
	time.Sleep(1500 * time.Millisecond)
	if logContains(t, p.dir, `"merge.started"`) {
		t.Fatal("the merge started while another held the lock")
	}
	select {
	case r := <-done:
		t.Fatalf("the merge did not wait: %d %s", r.Code, r.Stdout)
	default:
	}
	// The other merge moves the target, then releases the lock.
	old := p.git(t, "rev-parse", "main")
	moved := p.git(t, "commit-tree", "main^{tree}", "-p", "main", "-m", "Merge AR-FEAT-9999 into main")
	p.git(t, "-c", "core.hooksPath="+os.DevNull, "update-ref", "refs/heads/main", moved, old)
	p.fromUpstream(t, moved) // it came from elsewhere, so C13 accounts for it
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	var res testkit.Result
	select {
	case res = <-done:
	case <-time.After(3 * time.Minute):
		t.Fatal("the merge did not finish")
	}
	if res.Code != 0 {
		t.Fatalf("merge after the wait: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	d := data(t, res)
	if parents := strings.Fields(p.git(t, "rev-list", "--parents", "-n", "1", d["commit"].(string)))[1:]; parents[0] != moved {
		t.Fatalf("the merge is not on the moved target: %v", parents)
	}
	started := lastEvent(t, p.r, "merge.started")["data"].(map[string]any)
	if started["target_head"] != moved {
		t.Fatalf("the merge saw the target at %v, want %s", started["target_head"], moved)
	}
	// The merge profile ran again, on the merged tree of the moved target.
	found := false
	for _, x := range p.r.Must(t, "log", "show", "--type", "run.completed", "--json").JSON(t)["data"].([]any) {
		m := x.(map[string]any)
		if m["subject"].(map[string]any)["run"] == d["run"] && m["data"].(map[string]any)["head"] == moved && m["data"].(map[string]any)["result"] == "pass" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no passing run %v at the moved target %s", d["run"], moved)
	}
}

func TestAR_AC_09251_FeatureUpdateMergesTheBaseWithoutRebaseAndMakesReviewAndApprovalStale(t *testing.T) {
	p := newMergeProject(t)
	main := p.onMain(t, func(dir string) {
		testkit.WriteFile(t, dir, "docs/other.md", "# Other\n")
		if err := os.Remove(filepath.Join(dir, "main.go")); err != nil {
			t.Fatal(err)
		}
	}, "docs: another page")
	head := p.git(t, "rev-parse", p.branch)
	res := p.impl.Run("feature", "update", p.feat, "--json")
	if res.Code != 0 {
		t.Fatalf("feature update: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	now := p.git(t, "rev-parse", p.branch)
	parents := strings.Fields(p.git(t, "rev-list", "--parents", "-n", "1", now))[1:]
	if len(parents) != 2 || parents[0] != head || parents[1] != main {
		t.Fatalf("not a merge of main into the branch: %v (head %s, main %s)", parents, head, main)
	}
	if !strings.Contains(p.git(t, "log", "--format=%H", p.branch), head) {
		t.Fatal("the old head is gone: the branch was rewritten")
	}
	d := data(t, res)
	stale := strings.Join(toStrings(d["stale"]), " ")
	if !strings.Contains(stale, p.review) || !strings.Contains(stale, p.approval) {
		t.Fatalf("review and approval should be stale: %v", d["stale"])
	}
	if v := p.approvalView(t); v["status"] != "invalidated" {
		t.Fatalf("the approval is %v", v["status"])
	}
	if pr := prereq(t, p.r, p.feat, "F3"); pr["pass"] != false {
		t.Fatalf("F3 still passes: %v", pr)
	}
	if res := p.impl.Run("merge", p.feat, "--json"); res.Code != 5 {
		t.Fatalf("a merge after the update needs a new review and approval: %d", res.Code)
	}
	if ev := lastEvent(t, p.r, "feature.updated")["data"].(map[string]any); ev["commit"] != now || ev["conflict"] != false {
		t.Fatalf("feature.updated: %v", ev)
	}
}

func TestAR_AC_09251_FeatureUpdateLeavesAConflictForTheAgent(t *testing.T) {
	p := newMergeProject(t)
	p.onMain(t, func(dir string) {
		testkit.WriteFile(t, dir, "internal/auth/session.go", "package auth\n\n// Start begins something else.\nfunc Start() { panic(1) }\n")
	}, "feat: another session")
	res := p.impl.Run("feature", "update", p.feat, "--json")
	if res.Code != 7 || errCode(t, res) != "AR-E0976" || !strings.Contains(res.Stdout, "internal/auth/session.go") {
		t.Fatalf("conflict: %d %s", res.Code, res.Stdout)
	}
	if _, err := os.Stat(filepath.Join(p.dir, ".git", "MERGE_HEAD")); err != nil {
		t.Fatal("the merge should stay in progress for the agent to resolve")
	}
	if res := p.impl.Run("feature", "update", p.feat, "--json"); res.Code != 7 {
		t.Fatalf("a second update while the merge is in progress: %d", res.Code)
	}
}

func TestAR_AC_09092_FeatureStatusListsEveryMergePrerequisite(t *testing.T) {
	p := newApprovalProject(t, "")
	st := data(t, p.r.Run("feature", "status", p.feat, "--json"))
	var ids []string
	for _, x := range st["prerequisites"].([]any) {
		ids = append(ids, x.(map[string]any)["id"].(string))
	}
	if strings.Join(ids, " ") != "F1 F2 F3 F4 F5 F6 F7" {
		t.Fatalf("prerequisites %v", ids)
	}
	if st["eligible"] != false || prereq(t, p.r, p.feat, "F4")["pass"] != false || prereq(t, p.r, p.feat, "F3")["pass"] != true {
		t.Fatalf("before the approval: %v", st)
	}
	out := p.r.Run("feature", "status", p.feat)
	for _, want := range []string{"F3 PASS", "F4 FAIL", "F6 PASS", "F7 PASS", "do: a human runs 'agentready approve " + p.approval + "'"} {
		if !strings.Contains(out.Stdout, want) {
			t.Fatalf("feature status lacks %q:\n%s", want, out.Stdout)
		}
	}
}

func TestAR_AC_03052_AFeatureIsMergeEligibleOnlyWithEveryPrerequisite(t *testing.T) {
	p := newApprovalProject(t, "")
	if res := p.r.Run("feature", "status", p.feat); res.Code != 1 {
		t.Fatalf("not eligible before the approval: %d", res.Code)
	}
	if res := p.human().RunHuman("approve", p.approval); res.Code != 0 {
		t.Fatalf("approve: %s", res.Stderr)
	}
	res := p.r.Run("feature", "status", p.feat, "--json")
	if res.Code != 0 || data(t, res)["eligible"] != true {
		t.Fatalf("eligible after tasks done, a fresh verify, PASS review and approval: %d %s", res.Code, res.Stdout)
	}
}

func toStrings(v any) []string {
	var out []string
	if l, ok := v.([]any); ok {
		for _, x := range l {
			out = append(out, x.(string))
		}
	}
	return out
}

// logContains reads the event log files directly, without the engine, while a command runs.
func logContains(t *testing.T, dir, text string) bool {
	t.Helper()
	found := false
	_ = filepath.WalkDir(filepath.Join(dir, ".agentready", "state", "events"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".jsonl") {
			b, _ := os.ReadFile(path)
			found = found || strings.Contains(string(b), text)
		}
		return nil
	})
	return found
}
