package cli_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/testkit"
)

func TestAR_AC_04182_ABudgetInBlockModeBlocksTheTaskAndTokenUsageIsStored(t *testing.T) {
	p := newRequestProject(t)
	r, dir := p.r, p.dir
	setTop(t, dir, "budgets", "budgets:\n    mode: block\n    minutes: 120\n    commands: 1\n    changed_files: 40\n    changed_lines: 1500")
	r.Must(t, "run", "--", "true")
	r.Run("run", "--", "true") // the second command goes over the command budget
	show := data(t, r.Must(t, "task", "show", p.task, "--json"))
	esc, _ := show["escalation"].(string)
	if show["work"] != "blocked" || esc == "" {
		t.Fatalf("the task is blocked with an escalation: %v %v", show["work"], show["escalation"])
	}
	opened := r.Must(t, "log", "show", "--type", "escalation.opened", "--json").JSON(t)["data"].([]any)
	x := opened[len(opened)-1].(map[string]any)["data"].(map[string]any)
	if x["kind"] != "budget" || !strings.Contains(x["detail"].(string), "command budget: 2 of 1") {
		t.Fatalf("a budget escalation: %v", x)
	}
	if res := r.Run("task", "start", p.task); res.Code == 0 {
		t.Fatal("a blocked task cannot be started")
	}
	// Token usage the tool reports is stored on the session, by the command and by a stop hook payload.
	sid := data(t, r.Must(t, "status", "--json"))["sessions"].([]any)[0].(map[string]any)["id"].(string)
	r.Must(t, "session", "usage", "--input-tokens", "1200", "--output-tokens", "300", "--source", "test")
	r.Input = `{"hook_event_name":"Stop","session_id":"x","usage":{"input_tokens":800,"output_tokens":100}}`
	if res := r.Run("hook", "agent", "--tool", "claude-code", "--event", "stop"); res.Code != 0 {
		t.Fatalf("stop hook: %d %s", res.Code, res.Stderr)
	}
	r.Input = ""
	s := data(t, r.Must(t, "session", "show", sid, "--json"))
	if s["tokens_in"] != float64(2000) || s["tokens_out"] != float64(400) || s["usage_reports"] != float64(2) {
		t.Fatalf("usage on the session: %v", s)
	}
	if out := r.Must(t, "session", "show", sid).Stdout; !strings.Contains(out, "Tokens   2000 in, 400 out (2 reports)") {
		t.Fatalf("session show:\n%s", out)
	}
	if res := r.Run("session", "usage"); res.Code != 2 {
		t.Fatalf("no counts is a usage error: %d", res.Code)
	}
}

func TestAR_AC_10082_AScopeRequestWidensTheScopeForTheGuardAndTheCommitCheck(t *testing.T) {
	p := newRequestProject(t)
	r, dir := p.r, p.dir
	setTop(t, dir, "scope", "scope:\n    enforcement: block")
	write := func() testkit.Result {
		// The path as the agent sends it on this system (backslashes on Windows), encoded as JSON.
		payload, err := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Write",
			"tool_input": map[string]string{"file_path": filepath.Join(dir, "internal", "report", "report.go"), "content": "package report\n"}})
		if err != nil {
			t.Fatal(err)
		}
		r.Input = string(payload)
		defer func() { r.Input = "" }()
		return r.Run("hook", "agent", "--tool", "claude-code", "--event", "pre-tool")
	}
	if res := write(); !strings.Contains(res.Stdout, `"permissionDecision":"deny"`) || !strings.Contains(res.Stdout, "request scope internal/report/report.go") {
		t.Fatalf("the guard refuses a write outside the scope: %s", res.Stdout)
	}
	testkit.WriteFile(t, dir, "internal/report/report.go", "package report\n")
	testkit.Git(t, dir, "add", "internal/report/report.go")
	if res := r.Run("hook", "pre-commit"); res.Code == 0 || !strings.Contains(res.Stderr, "AR-E0961") || !strings.Contains(res.Stderr, "internal/report/report.go") {
		t.Fatalf("the commit check agrees with the guard: %d %s", res.Code, res.Stderr)
	}
	// Patterns are checked when filed.
	for _, bad := range []string{"**", "../x", "/abs/path", ".agentready/x", "**/*", "*/**", "**/**", ".AgentReady/x", ".GIT/hooks/x"} {
		if res := r.Run("request", "scope", bad, "--reason", "x"); res.Code != 3 {
			t.Fatalf("%s is refused: %d %s", bad, res.Code, res.Stderr)
		}
	}
	if res := r.Run("request", "scope", "internal/auth/session.go", "--reason", "x", "--json"); res.Code == 0 {
		t.Fatal("a path already in scope needs no request")
	}
	id, card := p.file(t, "scope", "internal/report/**", "--reason", "the export needs a report module")
	if !strings.Contains(card, "add internal/report/** to the scope of") {
		t.Fatalf("the card names the extension:\n%s", card)
	}
	if res := r.Run("hook", "pre-commit"); res.Code == 0 {
		t.Fatal("still refused while the request is pending")
	}
	p.approve(t, id)
	if res := write(); strings.Contains(res.Stdout, `"deny"`) {
		t.Fatalf("after approval the guard allows the write: %s", res.Stdout)
	}
	if res := r.Run("hook", "pre-commit"); res.Code != 0 {
		t.Fatalf("after approval the commit check agrees: %d %s", res.Code, res.Stderr)
	}
	// The alias files the same request.
	if res := r.Run("scope", "request", "tools/report.sh", "--reason", "a report script", "--json"); res.Code != 0 {
		t.Fatalf("scope request: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	// Warn mode never refuses the commit.
	testkit.WriteFile(t, dir, "elsewhere.txt", "x\n")
	testkit.Git(t, dir, "add", "elsewhere.txt")
	setTop(t, dir, "scope", "scope:\n    enforcement: warn")
	if res := r.Run("hook", "pre-commit"); res.Code != 0 {
		t.Fatalf("warn mode: %d %s", res.Code, res.Stderr)
	}
}

// TestAnApprovedScopeRequestOutlivesTheApprovalExpiry: the expiry bounds how long a request waits for the human;
// once approved, a scope extension lasts while the feature is open (docs/requests.md), so a later changing command
// does not end it.
func TestAnApprovedScopeRequestOutlivesTheApprovalExpiry(t *testing.T) {
	p := newRequestProject(t)
	r, dir := p.r, p.dir
	setTop(t, dir, "scope", "scope:\n    enforcement: block")
	id, _ := p.file(t, "scope", "internal/report/**", "--reason", "the export needs a report module")
	p.approve(t, id)
	p.clock.Advance(100 * time.Hour) // past approval.expiry_hours (72)
	r.Must(t, "run", "--", "true")   // a changing command sweeps the approvals
	if st := p.status(t, id); st != "approved" {
		t.Fatalf("the approved scope request ended: %s", st)
	}
	testkit.WriteFile(t, dir, "internal/report/report.go", "package report\n")
	testkit.Git(t, dir, "add", "internal/report/report.go")
	if res := r.Run("hook", "pre-commit"); res.Code != 0 {
		t.Fatalf("the extension still holds for the commit check: %d %s", res.Code, res.Stderr)
	}
}
