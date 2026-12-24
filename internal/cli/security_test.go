package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// leaks reports the places a value shows: command output, files of the vault and of the project's .agentready
// folders (outside the user's own git configuration) and the vault's whole history.
func leaks(t *testing.T, dir string, outputs map[string]testkit.Result, values ...string) []string {
	t.Helper()
	var found []string
	has := func(s string) string {
		for _, v := range values {
			if strings.Contains(s, v) {
				return v[:6] + "…"
			}
		}
		return ""
	}
	for name, res := range outputs {
		if v := has(res.Stdout + res.Stderr); v != "" {
			found = append(found, "output of "+name+" ("+v+")")
		}
	}
	vault := filepath.Join(dir, ".agentready")
	_ = filepath.Walk(vault, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if b, _ := os.ReadFile(p); has(string(b)) != "" {
			rel, _ := filepath.Rel(dir, p)
			found = append(found, "file "+filepath.ToSlash(rel))
		}
		return nil
	})
	if v := has(testkit.Git(t, vault, "log", "-p", "--all")); v != "" {
		found = append(found, "vault history ("+v+")")
	}
	return found
}

// TestAR_AC_00102_CanarySecretsNeverReachLogsEventsViewsOrErrors plants canary tokens where an agent session puts
// them in practice (a shell command the guard checks and the post-tool hook records, a prompt, a gate's output, an
// argument that a refusal quotes) and checks every output, the worklog, the views and the vault history.
func TestAR_AC_00102_CanarySecretsNeverReachLogsEventsViewsOrErrors(t *testing.T) {
	p := newProject(t, true)
	session := p.session(t)
	p.r.Must(t, "feature", "start", p.feat)
	p.r.Must(t, "task", "start", p.task)
	out := map[string]testkit.Result{}

	hook := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": session, "AGENTREADY_AGENT": "claude-code"}}
	command := "curl -H 'Authorization: token " + canaryGitHub + "' https://api.example.com/user && AWS_ACCESS_KEY_ID=" + canaryAWS + " make deploy"
	for _, c := range []struct {
		event   string
		payload map[string]any
	}{
		{"pre-tool", map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": map[string]string{"command": command}}},
		{"post-tool", map[string]any{"hook_event_name": "PostToolUse", "tool_name": "Bash", "tool_input": map[string]string{"command": command},
			"tool_response": map[string]any{"stdout": canaryGitHub, "stderr": "", "interrupted": false}}},
		{"user-prompt", map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": "deploy with " + canaryAWS}},
	} {
		b, _ := json.Marshal(c.payload)
		hook.Input = string(b)
		out["hook "+c.event] = hook.Run("hook", "agent", "--tool", "claude-code", "--event", c.event)
	}
	if !strings.Contains(out["hook pre-tool"].Stdout, "[redacted SEC-GITHUB-TOKEN]") {
		t.Fatalf("the guard still names the command, with the value redacted: %s", out["hook pre-tool"].Stdout)
	}
	out["checkpoint"] = p.r.Must(t, "checkpoint", "--json")

	// A gate that prints a token: the run is stored, with the value redacted in its log.
	t.Setenv("CANARY_TOKEN", canaryGitHub)
	setTop(t, p.dir, "gates", `gates:
    - {id: unit, run: 'echo "token: $CANARY_TOKEN"; echo "<out>$CANARY_TOKEN</out>" > "$AGENTREADY_REPORT_DIR/report.xml"', tags: [unit]}`)
	setTop(t, p.dir, "gate_profiles", "gate_profiles:\n    task: [unit]")
	testkit.AcceptPolicy(t, p.dir, p.clock)
	out["verify"] = p.r.Must(t, "verify", "--json")
	logs, _ := filepath.Glob(filepath.Join(p.dir, ".agentready", "state", "runs", "*", "unit.log"))
	if len(logs) != 1 {
		t.Fatalf("one gate log: %v", logs)
	}
	if b, _ := os.ReadFile(logs[0]); !strings.Contains(string(b), "token: [redacted SEC-GITHUB-TOKEN]") {
		t.Fatalf("gate log: %s", b)
	}

	// A recorded command with a token in its arguments and its output: the output passes through to the terminal
	// (not checked here), the record and the log in the vault keep the value redacted.
	p.r.Must(t, "run", "--", "sh", "-c", "echo token "+canaryGitHub)
	// An imported report keeps the test output; its copy in the vault is redacted.
	testkit.WriteFile(t, p.dir, "ci.xml", `<testsuite><testcase name="TestX"><system-out>token `+canaryGitHub+`</system-out></testcase></testsuite>`)
	out["import"] = p.r.Must(t, "evidence", "import", "ci.xml", "--json")
	if err := os.Remove(filepath.Join(p.dir, "ci.xml")); err != nil {
		t.Fatal(err)
	}

	// Refusals that quote what was passed.
	out["refused level"] = p.r.Run("evidence", "import", "report.json", "--level", canaryGitHub, "--json")
	out["refused id"] = p.r.Run("item", "show", canaryAWS)
	out["refused note"] = p.r.Run("memory", "note", "rotate "+canaryAWS)
	for _, name := range []string{"refused level", "refused id", "refused note"} {
		if out[name].Code == 0 {
			t.Fatalf("%s: expected a refusal", name)
		}
	}
	// Views and reports.
	for _, args := range [][]string{{"status"}, {"next"}, {"log", "show"}, {"log", "show", "--json"}, {"vault", "log"}, {"report", "progress", "--since", "plan/AR-PLAN-0001/r0001"},
		{"report", "audit"}, {"evidence", "list"}, {"session", "show", session}, {"task", "show", p.task}, {"context"}} {
		res := p.r.Run(args...)
		if res.Code != 0 {
			t.Fatalf("%v: exit %d\n%s", args, res.Code, res.Stderr)
		}
		out[strings.Join(args, " ")] = res
	}
	if !strings.Contains(out["log show --json"].Stdout, "[redacted SEC-AWS-KEY]") {
		t.Fatal("the worklog keeps the recorded command, with the value redacted")
	}
	if found := leaks(t, p.dir, out, canaryGitHub, canaryAWS); len(found) > 0 {
		t.Fatalf("canaries leaked:\n  %s", strings.Join(found, "\n  "))
	}
}

// lastEventFile is the newest daily file of the worklog.
func lastEventFile(t *testing.T, dir string) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, ".agentready", "state", "events", "*", "*", "*.jsonl"))
	if len(files) == 0 {
		t.Fatal("no worklog file")
	}
	sort.Strings(files)
	return files[len(files)-1]
}

func rewriteLines(t *testing.T, path string, edit func([]string) []string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := edit(strings.Split(strings.TrimRight(string(b), "\n"), "\n"))
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestAR_AC_00211_TamperedWorklogIsDetected edits, removes, reorders and forges worklog events: each breaks the
// chain, and log verify, doctor and the consistency check name the first broken event for a human to decide.
func TestAR_AC_00211_TamperedWorklogIsDetected(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func([]string) []string
		want string
	}{
		{"edited", func(l []string) []string { l[1] = strings.Replace(l[1], `"ts":"2026`, `"ts":"2025`, 1); return l }, "hash does not match"},
		{"removed", func(l []string) []string { return append(l[:1:1], l[2:]...) }, "expected sequence number"},
		{"reordered", func(l []string) []string { l[1], l[2] = l[2], l[1]; return l }, "expected sequence number"},
		{"forged", func(l []string) []string {
			var ev map[string]any
			_ = json.Unmarshal([]byte(l[len(l)-1]), &ev)
			ev["seq"] = ev["seq"].(float64) + 1
			ev["type"] = "approval.decided"
			ev["prev"] = ev["hash"]
			b, _ := json.Marshal(ev)
			return append(l, string(b))
		}, "hash does not match"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newProject(t, true)
			p.session(t)
			rewriteLines(t, lastEventFile(t, p.dir), c.edit)
			res := p.r.Run("log", "verify")
			if res.Code == 0 || !strings.Contains(res.Stdout+res.Stderr, c.want) {
				t.Fatalf("log verify: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
			}
			if doc := p.r.Run("doctor"); doc.Code == 0 || !strings.Contains(doc.Stdout, "FAIL  worklog") {
				t.Fatalf("doctor: %d\n%s", doc.Code, doc.Stdout)
			}
			if res := p.r.Run("resume", "--check", "--json"); res.Code == 0 || !strings.Contains(res.Stdout, "integrity problems") {
				t.Fatalf("resume --check: %d\n%s", res.Code, res.Stdout)
			}
		})
	}
}

// TestAnEditedSnapshotIsCaughtAndRebuiltFromTheWorklog: a hand edit of state.json that keeps its sequence number and
// hash is reported by doctor and resume --check, and resume rebuilds the state from the worklog.
func TestAnEditedSnapshotIsCaughtAndRebuiltFromTheWorklog(t *testing.T) {
	p := newProject(t, true)
	p.session(t)
	p.r.Must(t, "feature", "start", p.feat)
	p.r.Must(t, "task", "start", p.task)
	sp := filepath.Join(p.dir, ".agentready", "state", "state.json")
	b, err := os.ReadFile(sp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"work": "active"`) {
		t.Fatalf("the snapshot records the active task:\n%s", b)
	}
	if err := os.WriteFile(sp, []byte(strings.Replace(string(b), `"work": "active"`, `"work": "done"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if doc := p.r.Run("doctor"); !strings.Contains(doc.Stdout, "differs from a rebuild from the worklog") {
		t.Fatalf("doctor:\n%s", doc.Stdout)
	}
	if res := p.r.Run("resume", "--check", "--json"); res.Code == 0 || !strings.Contains(res.Stdout, "differs from a rebuild") {
		t.Fatalf("resume --check: %d\n%s", res.Code, res.Stdout)
	}
	p.r.Run("resume")
	if v := data(t, p.r.Must(t, "task", "show", p.task, "--json")); v["work"] != "active" {
		t.Fatalf("the task's state comes from the worklog again: %v", v["work"])
	}
	if doc := p.r.Run("doctor"); !strings.Contains(doc.Stdout, "agrees with a rebuild") {
		t.Fatalf("doctor after the rebuild:\n%s", doc.Stdout)
	}
}

// TestAFlippedDenialApprovesNothing: a denied approval rewritten by hand as approved loses its seal and approves
// nothing; doctor names the record.
func TestAFlippedDenialApprovesNothing(t *testing.T) {
	p := newApprovalProject(t, "")
	p.human().RunHuman("deny", p.approval, "--note", "not yet")
	path := "records/approvals/" + p.approval + ".json"
	text := vaultFile(t, p.dir, path)
	if !strings.Contains(text, `"denied"`) {
		t.Fatalf("the record holds the denial:\n%s", text)
	}
	writeVault(t, p.dir, path, strings.ReplaceAll(text, `"denied"`, `"approved"`))
	if v := p.approvalView(t); v["effective"] == "approved" || v["sealed"] != false {
		t.Fatalf("a flipped record: %v %v", v["effective"], v["sealed"])
	}
	if p.approved(t) {
		t.Fatal("a flipped record approves nothing")
	}
	if doc := p.r.Run("doctor").Stdout; !strings.Contains(doc, p.approval) {
		t.Fatalf("doctor names the record:\n%s", doc)
	}
}

// TestAR_AC_00111_WithNetworkingDeniedEveryNonNetworkCommandSucceeds runs a working day with every route out closed:
// proxies that go nowhere and git limited to local files. Once a remote is configured, the commands that sync with
// it (push, and feature start's fetch of the base) fail fast with a network refusal instead of hanging.
func TestAR_AC_00111_WithNetworkingDeniedEveryNonNetworkCommandSucceeds(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(k, "http://127.0.0.1:9")
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	p := newProject(t, true)
	session := p.session(t)
	setTop(t, p.dir, "gates", `gates:
    - {id: build, run: 'echo built'}
    - {id: lint, run: 'echo clean'}
    - {id: unit, run: 'echo ok', tags: [unit]}`)
	setTop(t, p.dir, "gate_profiles", "gate_profiles:\n    task: [build, lint, unit]")
	testkit.AcceptPolicy(t, p.dir, p.clock)
	for _, args := range [][]string{
		{"status"}, {"next"}, {"detect"}, {"config", "validate"}, {"plan", "check"}, {"lint"}, {"trace"},
		{"feature", "start", p.feat}, {"task", "start", p.task}, {"context"}, {"verify"}, {"checkpoint"},
		{"memory", "note", "networking is denied in this test"}, {"memory", "search", "networking"}, {"secrets", "scan"},
		{"evidence", "list"}, {"log", "verify"}, {"vault", "log"}, {"report", "audit"}, {"session", "show", session},
		{"resume", "--check"}, {"session", "end"},
	} {
		if res := p.r.Run(args...); res.Code != 0 {
			t.Fatalf("%v with networking denied: exit %d\n%s%s", args, res.Code, res.Stdout, res.Stderr)
		}
	}
	testkit.Git(t, p.dir, "remote", "add", "origin", "https://unreachable.invalid/demo.git")
	p.session(t)
	for _, args := range [][]string{{"push", p.branch, "--json"}} {
		if res := p.r.Run(args...); res.Code != 6 || !strings.Contains(res.Stdout, "to origin failed") {
			t.Fatalf("%v needs the network and says so: %d\n%s", args, res.Code, res.Stdout)
		}
	}
}
