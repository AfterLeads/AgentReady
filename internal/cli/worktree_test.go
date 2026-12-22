package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/testkit"
)

// parallelProject is an approved plan with two features of disjoint scope, one task each, and a unit gate whose
// script lives outside the repository so that every worktree runs the same one.
type parallelProject struct {
	*project
	feat2, task2, ac2, branch2 string
}

func newParallelProject(t *testing.T) *parallelProject {
	t.Helper()
	p := newProject(t, false)
	r := p.r
	fill(t, p.dir, p.featFile, "scope", `["internal/auth/**"]`)
	req2, req2File := created(t, r.Must(t, "new", "req", "--title", "Sign out", "--priority", "must", "--statement", "The system shall let a user sign out.",
		"--ac", "Given a session, when the user signs out, then it ends.", "--json"))
	fill(t, p.dir, req2File, "status", "approved")
	pp := &parallelProject{project: p}
	pp.ac2 = regexp.MustCompile(`AR-AC-\d+`).FindString(vaultFile(t, p.dir, req2File))
	var f2File, t2File string
	pp.feat2, f2File = created(t, r.Must(t, "new", "feature", "--epic", "AR-EPIC-0001", "--title", "Sign out", "--json"))
	fill(t, p.dir, f2File, "requirements", "["+req2+"]")
	fill(t, p.dir, f2File, "acceptance", "["+pp.ac2+"]")
	fill(t, p.dir, f2File, "scope", `["internal/signout/**"]`)
	fill(t, p.dir, f2File, "human_test", `{none: "covered by the integration test"}`)
	pp.branch2 = strings.Trim(regexp.MustCompile(`(?m)^branch: (.*)$`).FindStringSubmatch(vaultFile(t, p.dir, f2File))[1], `"`)
	pp.task2, t2File = created(t, r.Must(t, "new", "task", "--feature", pp.feat2, "--title", "End the session", "--json"))
	fill(t, p.dir, t2File, "acceptance", "["+pp.ac2+"]")
	fill(t, p.dir, t2File, "scope", `{paths: ["internal/signout/**"], max_files: 12, max_lines: 400}`)
	for _, f := range []string{p.taskFile, t2File} {
		fill(t, p.dir, f, "gates", "[unit]")
	}
	script := filepath.Join(t.TempDir(), "check.sh")
	if err := os.WriteFile(script, []byte("echo '1..2'\necho 'ok 1 - "+testName(p.ac)+"'\necho 'ok 2 - "+testName(pp.ac2)+"'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	setTop(t, p.dir, "gates", "gates:\n    - {id: unit, run: \"sh "+filepath.ToSlash(script)+"\", parser: tap, tags: [unit]}")
	setTop(t, p.dir, "gate_profiles", "gate_profiles:\n    task: [unit]\n    feature: [unit]")
	r.Must(t, "plan", "check")
	r.Must(t, "plan", "propose", "--reason", "two features")
	testkit.ApprovePlan(t, p.dir, p.clock, p.plan)
	p.session(t)
	return pp
}

// worktreeOf starts a feature in its own worktree and returns the worktree's path.
func (p *parallelProject) worktreeOf(t *testing.T, feature string) string {
	t.Helper()
	d := data(t, p.r.Must(t, "feature", "start", feature, "--worktree", "--json"))
	wt, _ := d["worktree"].(string)
	if wt == "" {
		t.Fatalf("feature start --worktree made no worktree: %v", d)
	}
	return wt
}

func worktrees(t *testing.T, r *testkit.Runner) map[string]map[string]any {
	t.Helper()
	res := r.Must(t, "worktree", "list", "--json")
	out := map[string]map[string]any{}
	for _, w := range res.JSON(t)["data"].([]any) {
		m := w.(map[string]any)
		out[m["name"].(string)] = m
	}
	return out
}

func TestAR_AC_02112_TwoSessionsCompleteParallelUnitsInSeparateWorktrees(t *testing.T) {
	p := newParallelProject(t)
	units := data(t, p.r.Must(t, "next", "--parallel", "2", "--json"))["parallel"].([]any)
	if len(units) != 2 {
		t.Fatalf("next --parallel 2 returns both features' tasks: %v", units)
	}
	wt1, wt2 := p.worktreeOf(t, p.feat), p.worktreeOf(t, p.feat2)
	work := []struct {
		dir, task, file, doc string
	}{
		{wt1, p.task, "internal/auth/session.go", "docs/auth.md"},
		{wt2, p.task2, "internal/signout/signout.go", "docs/signout.md"},
	}
	runners := make([]*testkit.Runner, len(work))
	// Each worktree runs its own session and takes its own unit; neither lease gets in the other's way.
	for i, w := range work {
		r := &testkit.Runner{Dir: w.dir, Clock: p.clock}
		r.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer")
		r.Must(t, "task", "start", w.task)
		runners[i] = r
	}
	list := worktrees(t, p.r)
	for i, w := range work {
		m := list[filepath.Base(w.dir)]
		if m == nil || len(m["sessions"].([]any)) != 1 || m["leases"].([]any)[0] != w.task {
			t.Fatalf("worktree %d shows its own session and lease: %v", i, m)
		}
	}
	for i, w := range work {
		r := runners[i]
		for _, s := range []string{"S1", "S2", "S3"} {
			r.Must(t, "step", "done", w.task, s)
		}
		pkg := filepath.Base(filepath.Dir(w.file))
		testkit.WriteFile(t, w.dir, w.file, "package "+pkg+"\n\n// Run does the work.\nfunc Run() {}\n")
		testkit.WriteFile(t, w.dir, w.doc, "# "+pkg+"\n\nWhat the feature does.\n")
		commit(t, w.dir, "feat("+pkg+"): do the work", w.task)
	}
	for i, w := range work {
		if res := runners[i].Run("task", "done", w.task); res.Code != 0 {
			t.Fatalf("task done in worktree %d: %d\n%s%s", i, res.Code, res.Stdout, res.Stderr)
		}
	}
	st := data(t, p.r.Must(t, "status", "--json"))
	if n, _ := st["tasks"].(map[string]any)["done"].(float64); n != 2 {
		t.Fatalf("both tasks are done in the shared vault: %v", st["tasks"])
	}
}

func TestAR_AC_09031_WorktreesShareTheVaultAndRetireOnlyMergedCleanWork(t *testing.T) {
	p := newParallelProject(t)
	setTop(t, p.dir, "worktrees", "worktrees:\n    location: inside\n    cleanup: request")
	wt1, wt2 := p.worktreeOf(t, p.feat), p.worktreeOf(t, p.feat2)
	if !platform.Within(filepath.Join(p.dir, ".agentready", "worktrees"), wt1) {
		t.Fatalf("worktrees.location inside: %s", wt1)
	}
	// The worktree shares the vault: a session started there is the one main sees.
	in := &testkit.Runner{Dir: wt2, Clock: p.clock}
	sid := data(t, in.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer", "--json"))["session"].(string)
	if _, err := os.Stat(filepath.Join(wt2, ".agentready")); !os.IsNotExist(err) {
		t.Fatalf("a worktree has no vault of its own: %v", err)
	}
	list := worktrees(t, p.r)
	if w := list[filepath.Base(wt2)]; w["feature"] != p.feat2 || w["sessions"].([]any)[0] != sid || w["merged"] != true || w["main"] != false {
		t.Fatalf("worktree list: %v", w)
	}
	if list["main"]["main"] != true {
		t.Fatalf("the main working tree is listed: %v", list)
	}
	// Unmerged work is never removed.
	testkit.WriteFile(t, wt1, "internal/auth/session.go", "package auth\n")
	commit(t, wt1, "wip", "")
	if res := p.r.Run("worktree", "retire", p.feat); res.Code != 1 || !strings.Contains(res.Stderr, "not merged into main") {
		t.Fatalf("an unmerged worktree is refused: %d %s", res.Code, res.Stderr)
	}
	// Nor is uncommitted work, or a worktree a live session works in.
	if res := p.r.Run("worktree", "retire", p.branch2); res.Code != 1 || !strings.Contains(res.Stderr, sid+" is working in it") {
		t.Fatalf("a worktree with a live session is refused: %d %s", res.Code, res.Stderr)
	}
	in.Must(t, "session", "end")
	testkit.WriteFile(t, wt2, "notes.txt", "scratch\n")
	if res := p.r.Run("worktree", "retire", wt2); res.Code != 1 || !strings.Contains(res.Stderr, "1 changed or untracked files in it are not committed") {
		t.Fatalf("a dirty worktree is refused: %d %s", res.Code, res.Stderr)
	}
	if res := p.r.Run("worktree", "retire", "main"); res.Code != 1 || !strings.Contains(res.Stderr, "main working tree") {
		t.Fatalf("the main working tree is refused: %d %s", res.Code, res.Stderr)
	}
	if err := os.Remove(filepath.Join(wt2, "notes.txt")); err != nil {
		t.Fatal(err)
	}
	// A worktree-remove request cannot be filed by hand.
	if res := p.r.Run("request", "worktree-remove"); res.Code != 2 || !strings.Contains(res.Stderr, "worktree retire") {
		t.Fatalf("request worktree-remove by hand: %d %s", res.Code, res.Stderr)
	}
	// With cleanup: request, retire files the request; nothing is removed before the human approves.
	d := data(t, p.r.Must(t, "worktree", "retire", p.feat2, "--json"))
	rq := d["request"].(map[string]any)
	id := rq["id"].(string)
	if d["removed"] != false || !strings.Contains(rq["card"].(string), "git worktree remove") {
		t.Fatalf("retire files a worktree-remove request: %v", d)
	}
	if _, err := os.Stat(wt2); err != nil {
		t.Fatalf("the worktree stays until the request runs: %v", err)
	}
	if res := p.r.Run("request", "run", id); res.Code != 5 {
		t.Fatalf("a pending request does not run: %d %s", res.Code, res.Stderr)
	}
	if res := p.r.RunHuman("approve", id); res.Code != 0 {
		t.Fatalf("approve: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	run := data(t, p.r.Must(t, "request", "run", id, "--json"))
	if !strings.Contains(run["outcome"].(string), "removed the worktree") {
		t.Fatalf("request run removes the worktree: %v", run)
	}
	if _, err := os.Stat(wt2); !os.IsNotExist(err) {
		t.Fatalf("the worktree is gone: %v", err)
	}
	if ok := testkit.Git(t, p.dir, "branch", "--list", p.branch2); !strings.Contains(ok, p.branch2) {
		t.Fatalf("the branch stays: %q", ok)
	}
	if _, ok := worktrees(t, p.r)[filepath.Base(wt2)]; ok {
		t.Fatal("worktree list no longer shows it")
	}
	// The feature can have a worktree again for its existing branch; with after-merge, retire removes it at once.
	setTop(t, p.dir, "worktrees", "worktrees:\n    location: sibling\n    cleanup: after-merge")
	add := data(t, p.r.Must(t, "worktree", "add", p.feat2, "--json"))
	again := add["worktree"].(string)
	if add["started"] != false || !strings.HasSuffix(filepath.Dir(again), filepath.Base(p.dir)+".worktrees") {
		t.Fatalf("worktree add for a started feature: %v", add)
	}
	if res := p.r.Run("resume", "--check"); strings.Contains(res.Stdout, "recorded worktrees that git no longer lists") {
		t.Fatalf("the state follows the worktree: %s", res.Stdout)
	}
	out := p.r.Must(t, "worktree", "retire", p.feat2).Stdout
	if !strings.Contains(out, "Removed the worktree") {
		t.Fatalf("after-merge retire: %s", out)
	}
	if _, err := os.Stat(again); !os.IsNotExist(err) {
		t.Fatalf("removed: %v", err)
	}
}

func TestAR_AC_09111_FeatureStatusReportsConflictsWithTheTargetAndOtherFeatures(t *testing.T) {
	p := newParallelProject(t)
	wt1, wt2 := p.worktreeOf(t, p.feat), p.worktreeOf(t, p.feat2)
	// The first feature and the target both change main.go; both features change go.mod.
	testkit.WriteFile(t, wt1, "main.go", "package main\n\nfunc main() { println(1) }\n")
	testkit.WriteFile(t, wt1, "go.mod", "module example.com/demo\n\ngo 1.23\n")
	commit(t, wt1, "one", "")
	testkit.WriteFile(t, wt2, "go.mod", "module example.com/demo\n\ngo 1.24\n")
	commit(t, wt2, "two", "")
	testkit.WriteFile(t, p.dir, "main.go", "package main\n\nfunc main() { println(2) }\n")
	commit(t, p.dir, "target", "")
	d := data(t, p.r.Run("feature", "status", p.feat, "--json"))
	got := d["conflicts"].([]any)
	if len(got) != 2 {
		t.Fatalf("two conflicts: %v", got)
	}
	target, other := got[0].(map[string]any), got[1].(map[string]any)
	if target["with"] != "main" || target["files"].([]any)[0] != "main.go" || len(target["files"].([]any)) != 1 {
		t.Fatalf("conflict with the target: %v", target)
	}
	if other["with"] != p.feat2 || other["feature"] != true || other["files"].([]any)[0] != "go.mod" {
		t.Fatalf("conflict with the other feature: %v", other)
	}
	out := p.r.Run("feature", "status", p.feat).Stdout
	if !strings.Contains(out, "Conflicts with the target main: main.go") || !strings.Contains(out, "Conflicts with "+p.feat2+" ("+p.branch2+", in flight): go.mod") {
		t.Fatalf("feature status:\n%s", out)
	}
	// The second feature sees the first; a clean pair reports nothing.
	d = data(t, p.r.Run("feature", "status", p.feat2, "--json"))
	if c := d["conflicts"].([]any); len(c) != 1 || c[0].(map[string]any)["with"] != p.feat {
		t.Fatalf("the other side: %v", c)
	}
}
