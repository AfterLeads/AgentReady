package cli_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/testkit"
)

// The fixes below come from a live run of the whole journey in OpenCode 2.6.6, with a reasoning model driving
// the planning skill, the reviewer subagent and the guard (2026-12-21).

// TestLiveRunReviewerSubagentIsToldToNameItsSession: OpenCode's reviewer subagent shares the implementer's folder.
// Without --session its commands act as the implementer, so session start says to pass --session, and the refusal
// names the live reviewer session instead of asking for a session it already has.
func TestLiveRunReviewerSubagentIsToldToNameItsSession(t *testing.T) {
	p := newProject(t, false)
	implID := p.session(t)
	impl := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": implID}}
	impl.Must(t, "plan", "propose", "--reason", "first complete plan")
	id := data(t, impl.Must(t, "review", "request", "--plan", p.plan, "--json"))["id"].(string)

	res := p.r.Must(t, "session", "start", "--tool", "opencode", "--model", "m2", "--role", "reviewer")
	revID := strings.Fields(res.Stdout)[1]
	if !strings.Contains(res.Stdout, "pass --session "+revID+" on every agentready command") {
		t.Fatalf("session start beside the implementer says to name the session:\n%s", res.Stdout)
	}
	refused := p.r.Run("review", "start", id, "--json")
	e, _ := refused.JSON(t)["error"].(map[string]any)
	if e == nil || e["code"] != "AR-E0903" || !strings.Contains(e["do"].(string), "--session "+revID) {
		t.Fatalf("the refusal names the reviewer session: %v", e)
	}
	rev := &testkit.Runner{Dir: p.dir, Clock: p.clock}
	if res := rev.Run("review", "start", id, "--session", revID, "--json"); res.Code != 0 {
		t.Fatalf("with --session the reviewer starts: %d %s", res.Code, res.Stdout)
	}
	// The only live session needs no --session, so it gets no such line.
	q := newProject(t, false)
	if out := q.r.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer").Stdout; strings.Contains(out, "Important:") {
		t.Fatalf("a lone session needs no --session:\n%s", out)
	}
}

// TestLiveRunGroupHelpListsItsCommands: "agentready review --help" and "agentready help review finding" list the
// commands of the group (the reviewer could not find 'review finding update').
func TestLiveRunGroupHelpListsItsCommands(t *testing.T) {
	r := &testkit.Runner{Dir: t.TempDir()}
	res := r.Run("review", "--help")
	if res.Code != 0 || !strings.Contains(res.Stdout, "review finding update") || !strings.Contains(res.Stdout, "review submit") {
		t.Fatalf("review --help: %d\n%s", res.Code, res.Stdout)
	}
	res = r.Must(t, "help", "review", "finding")
	if !strings.Contains(res.Stdout, "review finding add") || !strings.Contains(res.Stdout, "review finding update") || strings.Contains(res.Stdout, "review submit") {
		t.Fatalf("help review finding:\n%s", res.Stdout)
	}
	if res := r.Run("nosuch", "--help"); res.Code != 2 {
		t.Fatalf("an unknown word stays unknown: %d", res.Code)
	}
}

// TestLiveRunExplainKnowsCheckRules: a check rule such as CNS-11 or PLC-08 names the command that reports it.
func TestLiveRunExplainKnowsCheckRules(t *testing.T) {
	r := &testkit.Runner{Dir: t.TempDir()}
	for code, cmd := range map[string]string{"CNS-11": "agentready spec check", "plc-08": "agentready plan check", "ITM-REF": "agentready lint"} {
		d := data(t, r.Must(t, "explain", code, "--json"))
		if d["reported_by"] != cmd || d["kind"] != "check rule" {
			t.Fatalf("%s: %v", code, d)
		}
	}
	if res := r.Run("explain", "XYZ-1"); res.Code != 2 {
		t.Fatalf("an unknown code is refused: %d", res.Code)
	}
}

// TestLiveRunDoctorWarnsWithoutTheOpenCodePlugin: 'adapter install opencode' without --with plugin leaves OpenCode
// without the live guard; doctor says so and how to add it.
func TestLiveRunDoctorWarnsWithoutTheOpenCodePlugin(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init")
	r.Must(t, "adapter", "install", "opencode")
	if out := r.Run("doctor").Stdout; !strings.Contains(out, "the live guard plugin is not installed") || !strings.Contains(out, "adapter install opencode --with plugin") {
		t.Fatalf("doctor:\n%s", out)
	}
	stubOpenCode(t, "2", "")
	r.Must(t, "adapter", "install", "opencode", "--with", "plugin")
	if !exists(filepath.Join(dir, ".opencode", "plugins", "agentready.ts")) {
		t.Fatal("the plugin is written")
	}
	if out := r.Run("doctor").Stdout; strings.Contains(out, "the live guard plugin is not installed") {
		t.Fatalf("with the plugin doctor is quiet about it:\n%s", out)
	}
}

// TestLiveRunAnalysisIsAVaultFolder: the plan skill writes analysis/research.md and adopt writes
// analysis/adoption.json; doctor must not call that folder unexpected.
func TestLiveRunAnalysisIsAVaultFolder(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init")
	testkit.WriteFile(t, dir, ".agentready/analysis/research.md", "# Research\n")
	testkit.WriteFile(t, dir, ".agentready/stray/x.md", "x\n")
	out := r.Run("doctor").Stdout
	if !strings.Contains(out, "unexpected entries: stray") || strings.Contains(out, "analysis") {
		t.Fatalf("doctor:\n%s", out)
	}
}

// TestLiveRunRoleRefusalNamesTheLiveReviewer: when the implementer picked by default did not propose the revision,
// the role check refuses instead (AR-E0503); it too names the live reviewer session.
func TestLiveRunRoleRefusalNamesTheLiveReviewer(t *testing.T) {
	p := newProject(t, false)
	first := p.session(t)
	a := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": first}}
	a.Must(t, "plan", "propose", "--reason", "first complete plan")
	id := data(t, a.Must(t, "review", "request", "--plan", p.plan, "--json"))["id"].(string)
	a.Must(t, "session", "end")
	p.session(t) // another implementer, in the same worktree
	revID := strings.Fields(p.r.Must(t, "session", "start", "--tool", "opencode", "--model", "m2", "--role", "reviewer").Stdout)[1]
	e, _ := p.r.Run("review", "start", id, "--json").JSON(t)["error"].(map[string]any)
	if e == nil || e["code"] != "AR-E0503" || !strings.Contains(e["do"].(string), "--session "+revID) {
		t.Fatalf("the role refusal names the reviewer session: %v", e)
	}
}
