package cli_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

func TestAR_AC_10101_DenialsRequestsDecisionsAndHookBlocksAreAudited(t *testing.T) {
	p := newRequestProject(t)
	// A guard denial.
	p.r.Input = `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"git push --force origin main"}}`
	if res := p.r.Run("hook", "agent", "--tool", "claude-code", "--event", "pre-tool"); !strings.Contains(res.Stdout, `"permissionDecision":"deny"`) {
		t.Fatalf("force push: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	p.r.Input = ""
	// A request, its decision and its use.
	id, _ := p.file(t, "command", "--reason", "count the runs", "--", "true")
	p.approve(t, id)
	p.r.Must(t, "request", "run", id)
	// A hook block: a commit on the protected default branch.
	testkit.Git(t, p.dir, "switch", "-q", "main")
	if err := os.WriteFile(filepath.Join(p.dir, "direct.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testkit.Git(t, p.dir, "add", "direct.txt")
	if res := p.r.Run("hook", "pre-commit"); res.Code == 0 {
		t.Fatalf("a commit on the protected branch is blocked: %s", res.Stdout)
	}
	testkit.Git(t, p.dir, "reset", "-q", "direct.txt")
	res := p.r.Must(t, "report", "audit", "--json")
	d := data(t, res)
	counts := d["counts"].(map[string]any)
	for _, typ := range []string{"guard.decision", "approval.requested", "approval.decided", "approval.consumed", "request.ran", "hook.blocked"} {
		if counts[typ] == nil {
			t.Errorf("%s is missing from the audit: %v", typ, counts)
		}
	}
	if d["intact"] != true {
		t.Fatalf("the worklog is intact: %v", d)
	}
	text := p.r.Must(t, "report", "audit").Stdout
	for _, want := range []string{"decision=deny", "hook=pre-commit", "Worklog intact"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the audit text shows %q:\n%s", want, text)
		}
	}
	// --type narrows; --since skips earlier events.
	only := data(t, p.r.Must(t, "report", "audit", "--type", "guard", "--json"))["entries"].([]any)
	if len(only) == 0 || only[0].(map[string]any)["type"] != "guard.decision" || len(only) != int(counts["guard.decision"].(float64)) {
		t.Fatalf("--type guard: %v", only)
	}
	entries := d["entries"].([]any)
	last := entries[len(entries)-1].(map[string]any)["seq"].(float64)
	since := data(t, p.r.Must(t, "report", "audit", "--since", strconv.FormatInt(int64(last), 10), "--json"))["entries"].([]any)
	if len(since) != 1 {
		t.Fatalf("--since the last event: %v", since)
	}
	if res := p.r.Run("report", "audit", "--since", "yesterday"); res.Code != 2 {
		t.Fatalf("an invalid --since is a usage error: %d %s", res.Code, res.Stderr)
	}
	p.r.Must(t, "log", "verify")
}
