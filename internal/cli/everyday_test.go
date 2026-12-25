package cli_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// TestAR_AC_01350_UndoPutsBackAFeatureUpdate: undo moves the branch back to where the update found it and keeps the
// review and approval stale; running it again finds nothing; undoing the undo does the update again; a branch that
// moved since is never moved back.
func TestAR_AC_01350_UndoPutsBackAFeatureUpdate(t *testing.T) {
	p := newMergeProject(t)
	if res := p.impl.Run("undo", "--json"); res.Code != 9 || errCode(t, res) != "AR-E0980" {
		t.Fatalf("nothing to undo: %d %s", res.Code, res.Stdout)
	}
	p.onMain(t, func(dir string) { testkit.WriteFile(t, dir, "docs/other.md", "# Other\n") }, "docs: another page")
	head := p.git(t, "rev-parse", p.branch)
	p.impl.Must(t, "feature", "update", p.feat)
	updated := p.git(t, "rev-parse", p.branch)
	list := p.impl.Must(t, "undo", "--list").Stdout
	if !strings.Contains(list, "the update of "+p.feat+" from main") || !strings.Contains(list, ": can be undone") {
		t.Fatalf("list:\n%s", list)
	}
	res := p.impl.Run("undo", "--json")
	if res.Code != 0 {
		t.Fatalf("undo: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if now := p.git(t, "rev-parse", p.branch); now != head {
		t.Fatalf("the branch is at %s, want %s", now, head)
	}
	if v := p.approvalView(t); v["status"] != "invalidated" {
		t.Fatalf("the approval came back: %v", v["status"])
	}
	undoSeq := int64(data(t, res)["seq"].(float64))
	if res := p.impl.Run("undo", "--json"); res.Code != 9 {
		t.Fatalf("a second undo: %d %s", res.Code, res.Stdout)
	}
	if list := p.impl.Must(t, "undo", "--list").Stdout; !strings.Contains(list, "already undone by entry "+strconv.FormatInt(undoSeq, 10)) {
		t.Fatalf("list after the undo:\n%s", list)
	}
	p.impl.Must(t, "undo", strconv.FormatInt(undoSeq, 10))
	if now := p.git(t, "rev-parse", p.branch); now != updated {
		t.Fatalf("redo: the branch is at %s, want %s", now, updated)
	}
	// The branch moves on; the update can no longer be undone.
	testkit.WriteFile(t, p.dir, "later.txt", "later\n")
	p.git(t, "add", "-A")
	p.git(t, "-c", "core.hooksPath="+os.DevNull, "commit", "-qm", "later work")
	list = p.impl.Must(t, "undo", "--list", "--json").Stdout
	if !strings.Contains(list, "has moved since") {
		t.Fatalf("a moved branch: %s", list)
	}
	last := p.git(t, "rev-parse", p.branch)
	for _, args := range [][]string{{"undo", "--json"}, {"undo", "1", "--json"}, {"undo", "x", "--json"}, {"undo", "1", "2"}} {
		if res := p.impl.Run(args...); res.Code == 0 {
			t.Fatalf("%v succeeded: %s", args, res.Stdout)
		}
	}
	if now := p.git(t, "rev-parse", p.branch); now != last {
		t.Fatal("later work was thrown away")
	}
}

// TestAR_AC_01350_UndoOfAnImportNeedsAPerson: an import into config.yaml is undone only by a person, brings the earlier
// file back, and is refused once config.yaml has changed since.
func TestAR_AC_01350_UndoOfAnImportNeedsAPerson(t *testing.T) {
	r, dir := verifyProject(t)
	cfgPath := filepath.Join(dir, ".agentready", "config.yaml")
	before, _ := os.ReadFile(cfgPath)
	testkit.WriteFile(t, dir, ".repowill/policy.toml", "[project]\nname = \"shop\"\n")
	if res := r.RunHuman("import", "repowill", "--write"); res.Code != 0 {
		t.Fatalf("%d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	imported, _ := os.ReadFile(cfgPath)
	if list := r.Must(t, "undo", "--list").Stdout; !strings.Contains(list, "can be undone by a person") {
		t.Fatalf("list:\n%s", list)
	}
	agent := &testkit.Runner{Dir: dir, Env: map[string]string{"CLAUDECODE": "1"}}
	if res := agent.RunHuman("undo"); res.Code == 0 || !strings.Contains(res.Stderr, "AR-E0401") {
		t.Fatalf("an agent undid an import: %d %s", res.Code, res.Stderr)
	}
	if res := r.RunHuman("undo"); res.Code != 0 || !strings.Contains(res.Stdout, "Undid the import") {
		t.Fatalf("undo: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if now, _ := os.ReadFile(cfgPath); string(now) != string(before) {
		t.Fatal("config.yaml is not the earlier file")
	}
	newest := r.Must(t, "undo", "--list", "--json").JSON(t)["data"].([]any)[0].(map[string]any)
	undoSeq := strconv.FormatInt(int64(newest["seq"].(float64)), 10)
	if res := r.RunHuman("undo", undoSeq); res.Code != 0 {
		t.Fatalf("%d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if now, _ := os.ReadFile(cfgPath); string(now) != string(imported) {
		t.Fatal("the redo did not bring the import back")
	}
	if err := os.WriteFile(cfgPath, append(imported, "# edited by hand\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := r.RunHuman("undo"); res.Code != 7 || !strings.Contains(res.Stderr, "AR-E0988") || !strings.Contains(res.Stderr, "has changed since") {
		t.Fatalf("a changed config.yaml: %d %s", res.Code, res.Stderr)
	}
}

// TestAR_AC_01350_UndoOfAWeakeningImport: an import that weakens the approved policy blocks further work, and undoing it
// is how the weakening is removed, so the undo is not refused for it; doing the import again loosens the policy, which
// an agent may not and a person confirms with the code, after seeing what loosens.
func TestAR_AC_01350_UndoOfAWeakeningImport(t *testing.T) {
	r, dir := verifyProject(t)
	cfgPath := filepath.Join(dir, ".agentready", "config.yaml")
	testkit.AcceptPolicy(t, dir, r.Clock)
	// init adopts no policy: the first changing command does, so there is an approved policy to weaken.
	r.Must(t, "adapter", "install", "generic")
	before, _ := os.ReadFile(cfgPath)
	testkit.WriteFile(t, dir, ".repowill/policy.toml", "[dependencies.licenses]\nallowed = [\"MIT\", \"Zlib\"]\n")
	if res := r.Run("import", "repowill"); !strings.Contains(res.Stdout, "weakens the approved policy (deps.licences now contains Zlib)") {
		t.Fatalf("the plan does not say it weakens the policy: %d %s", res.Code, res.Stdout)
	}
	if res := r.RunHuman("import", "repowill", "--write"); res.Code != 0 {
		t.Fatalf("%d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if res := r.Run("checkpoint", "list"); res.Code != 0 {
		t.Fatalf("reading still works: %d %s", res.Code, res.Stderr)
	}
	if res := r.RunHuman("undo"); res.Code != 0 || !strings.Contains(res.Stdout, "Undid the import") {
		t.Fatalf("undo of a weakening: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if now, _ := os.ReadFile(cfgPath); string(now) != string(before) {
		t.Fatal("config.yaml is not the earlier file")
	}
	newest := r.Must(t, "undo", "--list", "--json").JSON(t)["data"].([]any)[0].(map[string]any)
	undoSeq := strconv.FormatInt(int64(newest["seq"].(float64)), 10)
	if res := r.Run("undo", undoSeq); res.Code == 0 {
		t.Fatalf("the redo of a weakening without a person: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if now, _ := os.ReadFile(cfgPath); string(now) != string(before) {
		t.Fatal("a refused redo changed config.yaml")
	}
	if res := r.RunHuman("undo", undoSeq); res.Code != 0 || !strings.Contains(res.Stderr, "deps.licences now contains Zlib") {
		t.Fatalf("the redo of a weakening by a person: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	r.Must(t, "new", "adr", "--title", "work goes on under the policy the person confirmed")
}

// TestAR_AC_01351_OverlapNamesFeaturesThatChangeTheSameFiles: overlap and feature status name the other features in
// flight that change the same files, even when they merge cleanly.
func TestAR_AC_01351_OverlapNamesFeaturesThatChangeTheSameFiles(t *testing.T) {
	p := newParallelProject(t)
	if out := p.r.Must(t, "overlap").Stdout; !strings.Contains(out, "No two features in flight change the same files") {
		t.Fatalf("nothing shared yet:\n%s", out)
	}
	wt1, wt2 := p.worktreeOf(t, p.feat), p.worktreeOf(t, p.feat2)
	testkit.WriteFile(t, wt1, "notes.md", "# Notes\n\none\n")
	commit(t, wt1, "one", "")
	testkit.WriteFile(t, wt2, "notes.md", "# Notes\n\none\n") // the same change: shared, but no conflict
	commit(t, wt2, "two", "")
	out := p.r.Must(t, "overlap").Stdout
	if !strings.Contains(out, p.feat+" ("+p.branch+") and "+p.feat2+" ("+p.branch2+"): notes.md") || strings.Count(out, "notes.md") != 1 {
		t.Fatalf("overlap:\n%s", out)
	}
	d := data(t, p.r.Run("feature", "status", p.feat, "--json"))
	if o := d["overlaps"].([]any); len(o) != 1 || o[0].(map[string]any)["with"] != p.feat2 || len(d["conflicts"].([]any)) != 0 {
		t.Fatalf("feature status: overlaps %v conflicts %v", d["overlaps"], d["conflicts"])
	}
	if out := p.r.Run("feature", "status", p.feat).Stdout; !strings.Contains(out, "Also changed by "+p.feat2+" ("+p.branch2+"): notes.md") {
		t.Fatalf("feature status:\n%s", out)
	}
	if res := p.r.Run("overlap", "extra"); res.Code != 2 {
		t.Fatalf("an extra argument: %d", res.Code)
	}
}

// TestAR_AC_01352_MergePreviewChangesNothing: --preview lists the commits, files, gates, blockers and message, exits 0
// when the merge could run and 1 when it could not, and moves no ref.
func TestAR_AC_01352_MergePreviewChangesNothing(t *testing.T) {
	p := newMergeProject(t)
	mainBefore, headBefore := p.git(t, "rev-parse", "main"), p.git(t, "rev-parse", p.branch)
	res := p.impl.Run("merge", p.feat, "--preview")
	if res.Code != 0 {
		t.Fatalf("preview: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	for _, want := range []string{"Preview: merge " + p.feat, "commits  :", "gates    : ", "AgentReady-Feature: " + p.feat,
		"AgentReady-Approval: " + p.approval, "Ready: 'agentready merge " + p.feat + "' would run now."} {
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("the preview has no %q:\n%s", want, res.Stdout)
		}
	}
	d := data(t, p.impl.Run("merge", p.feat, "--preview", "--json"))
	if d["ready"] != true || len(d["files"].([]any)) == 0 || len(d["commits"].([]any)) == 0 {
		t.Fatalf("preview data: %v", d)
	}
	if p.git(t, "rev-parse", "main") != mainBefore || p.git(t, "rev-parse", p.branch) != headBefore || eventCount(t, p.r, "merge.started") != 0 {
		t.Fatal("the preview changed something")
	}
	p.onMain(t, func(dir string) { testkit.WriteFile(t, dir, "docs/other.md", "# Other\n") }, "docs: another page")
	p.impl.Must(t, "feature", "update", p.feat)
	res = p.impl.Run("merge", p.feat, "--preview", "--json")
	if res.Code != 1 || errCode(t, res) != "AR-E0989" {
		t.Fatalf("a stale approval: %d %s", res.Code, res.Stdout)
	}
	if res := p.impl.Run("merge", "AR-FEAT-9999", "--preview"); res.Code != 9 {
		t.Fatalf("an unknown feature: %d", res.Code)
	}
}

// TestAR_AC_01353_ExplainShowsAMessage: explain prints a catalog entry with its exit code whatever the prefix or
// case, and refuses a code that does not exist.
func TestAR_AC_01353_ExplainShowsAMessage(t *testing.T) {
	r := &testkit.Runner{Dir: t.TempDir()}
	for _, code := range []string{"AR-E0950", "e0950", "0950"} {
		out := r.Must(t, "explain", code).Stdout
		if !strings.HasPrefix(out, "AR-E0950 · blocked (exit 1)\n") || !strings.Contains(out, "what: {branch} is a protected branch") || !strings.Contains(out, "do:   ") {
			t.Fatalf("%s:\n%s", code, out)
		}
	}
	if d := data(t, r.Must(t, "explain", "AR-E0004", "--json")); d["exit"] != float64(2) || d["category"] != "usage" {
		t.Fatalf("json: %v", d)
	}
	for _, args := range [][]string{{"explain", "AR-E0000"}, {"explain", "nope"}, {"explain"}, {"explain", "0950", "x"}} {
		if res := r.Run(args...); res.Code != 2 {
			t.Fatalf("%v: %d %s", args, res.Code, res.Stderr)
		}
	}
}

// TestAR_AC_01354_StatusLineFitsAStatusBar: status --line prints one line with the branch, the active task and what
// waits; outside a project it prints nothing and succeeds.
func TestAR_AC_01354_StatusLineFitsAStatusBar(t *testing.T) {
	outside := &testkit.Runner{Dir: t.TempDir()}
	if res := outside.Run("status", "--line"); res.Code != 0 || res.Stdout != "" {
		t.Fatalf("outside a project: %d %q %s", res.Code, res.Stdout, res.Stderr)
	}
	p := newDoneProject(t, "")
	out := p.r.Must(t, "status", "--line").Stdout
	if strings.Count(out, "\n") != 1 || !strings.HasPrefix(out, "AgentReady · ") || !strings.Contains(out, p.task) {
		t.Fatalf("status line: %q", out)
	}
	if d := data(t, p.r.Must(t, "status", "--line", "--json")); !strings.Contains(d["line"].(string), p.task) {
		t.Fatalf("json: %v", d)
	}
}
