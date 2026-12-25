package agenthook

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/guard"
)

// TestToolCallMappings: each tool's own tool names map to the kind of call the guard judges, with the path or the
// command read from the arguments that tool uses.
func TestToolCallMappings(t *testing.T) {
	type want struct {
		kind, cmd, path string
		dialect         guard.Dialect
	}
	cases := []struct {
		name string
		call func(string, map[string]any) guard.Call
		tool string
		in   map[string]any
		want want
	}{
		{"claude", claudeCall, "Bash", map[string]any{"command": "ls"}, want{guard.KindShell, "ls", "", guard.POSIX}},
		{"claude", claudeCall, "PowerShell", map[string]any{"command": "dir"}, want{guard.KindShell, "dir", "", guard.PowerShell}},
		{"claude", claudeCall, "NotebookRead", map[string]any{"notebook_path": "a.ipynb"}, want{kind: guard.KindRead, path: "a.ipynb"}},
		{"claude", claudeCall, "Grep", map[string]any{"path": "src"}, want{kind: guard.KindRead, path: "src"}},
		{"claude", claudeCall, "Write", map[string]any{"file_path": "a.go"}, want{kind: guard.KindWrite, path: "a.go"}},
		{"claude", claudeCall, "NotebookEdit", map[string]any{"notebook_path": "a.ipynb"}, want{kind: guard.KindPatch, path: "a.ipynb"}},
		{"claude", claudeCall, "WebSearch", map[string]any{"query": "go"}, want{kind: guard.KindFetch, cmd: "go"}},
		{"claude", claudeCall, "Task", map[string]any{}, want{kind: guard.KindOther}},
		{"claude", claudeCall, "CronCreate", map[string]any{"cron": "0 9 * * *", "prompt": "run the tests"}, want{kind: guard.KindSchedule, cmd: "run the tests"}},
		{"claude", claudeCall, "CronList", map[string]any{}, want{kind: guard.KindOther}},
		{"claude", claudeCall, "ScheduleWakeup", map[string]any{"delaySeconds": 60, "reason": "wait for CI", "prompt": "/loop"}, want{kind: guard.KindSchedule, cmd: "/loop"}},
		{"claude", claudeCall, "RemoteTrigger", map[string]any{"action": "run", "trigger_id": "t1"}, want{kind: guard.KindSchedule, cmd: "RemoteTrigger run"}},
		{"claude", claudeCall, "RemoteTrigger", map[string]any{"action": "list"}, want{kind: guard.KindOther}},
		{"claude", claudeCall, "SendMessage", map[string]any{"to": "x", "message": "go on"}, want{kind: guard.KindSession}},
		{"gemini", geminiCall, "run_shell_command", map[string]any{"command": "ls"}, want{kind: guard.KindShell, cmd: "ls"}},
		{"gemini", geminiCall, "write_file", map[string]any{"absolute_path": "/r/a"}, want{kind: guard.KindWrite, path: "/r/a"}},
		{"gemini", geminiCall, "replace", map[string]any{"file_path": "a"}, want{kind: guard.KindPatch, path: "a"}},
		{"gemini", geminiCall, "read_file", map[string]any{"path": "b"}, want{kind: guard.KindRead, path: "b"}},
		{"gemini", geminiCall, "read_many_files", map[string]any{"paths": []any{"c", 3, ""}}, want{kind: guard.KindRead, path: "c"}},
		{"gemini", geminiCall, "glob", map[string]any{"dir_path": "d"}, want{kind: guard.KindRead, path: "d"}},
		{"gemini", geminiCall, "google_web_search", map[string]any{"query": "q"}, want{kind: guard.KindFetch, cmd: "q"}},
		{"gemini", geminiCall, "save_memory", map[string]any{}, want{kind: guard.KindOther}},
		{"copilot", copilotCall, "bash", map[string]any{"command": "ls"}, want{guard.KindShell, "ls", "", guard.POSIX}},
		{"copilot", copilotCall, "powershell", map[string]any{"command": "dir"}, want{guard.KindShell, "dir", "", guard.PowerShell}},
		{"copilot", copilotCall, "write_bash", map[string]any{"input": "rm x"}, want{guard.KindShell, "rm x", "", guard.POSIX}},
		{"copilot", copilotCall, "write_powershell", map[string]any{"command": "del x"}, want{guard.KindShell, "del x", "", guard.PowerShell}},
		{"copilot", copilotCall, "view", map[string]any{"path": "a"}, want{kind: guard.KindRead, path: "a"}},
		{"copilot", copilotCall, "create", map[string]any{"file_path": "b"}, want{kind: guard.KindWrite, path: "b"}},
		{"copilot", copilotCall, "str_replace_editor", map[string]any{"command": "view", "path": "c"}, want{kind: guard.KindRead, path: "c"}},
		{"copilot", copilotCall, "edit", map[string]any{"path": "c"}, want{kind: guard.KindPatch, path: "c"}},
		{"copilot", copilotCall, "web_fetch", map[string]any{"url": "https://x"}, want{kind: guard.KindFetch, cmd: "https://x"}},
		{"copilot", copilotCall, "report_progress", map[string]any{}, want{kind: guard.KindOther}},
		{"cline", clineCall, "execute_command", map[string]any{"command": "ls"}, want{kind: guard.KindShell, cmd: "ls"}},
		{"cline", clineCall, "new_rule", map[string]any{"path": "r.md"}, want{kind: guard.KindWrite, path: "r.md"}},
		{"cline", clineCall, "replace_in_file", map[string]any{"path": "a"}, want{kind: guard.KindPatch, path: "a"}},
		{"cline", clineCall, "list_files", map[string]any{"path": "d"}, want{kind: guard.KindRead, path: "d"}},
		{"cline", clineCall, "browser_action", map[string]any{"url": "https://x"}, want{kind: guard.KindFetch, cmd: "https://x"}},
		{"cline", clineCall, "attempt_completion", map[string]any{}, want{kind: guard.KindOther}},
		{"opencode", openCodeCall, "Shell", map[string]any{"command": "ls"}, want{kind: guard.KindShell, cmd: "ls"}},
		{"opencode", openCodeCall, "read", map[string]any{"filePath": "a"}, want{kind: guard.KindRead, path: "a"}},
		{"opencode", openCodeCall, "list", map[string]any{"path": "d"}, want{kind: guard.KindRead, path: "d"}},
		{"opencode", openCodeCall, "write", map[string]any{"file_path": "b"}, want{kind: guard.KindWrite, path: "b"}},
		{"opencode", openCodeCall, "multiedit", map[string]any{"filePath": "c"}, want{kind: guard.KindPatch, path: "c"}},
		{"opencode", openCodeCall, "write", map[string]any{"path": "v2w"}, want{kind: guard.KindWrite, path: "v2w"}},
		{"opencode", openCodeCall, "edit", map[string]any{"path": "v2e", "oldString": "a", "newString": "b"}, want{kind: guard.KindPatch, path: "v2e"}},
		{"opencode", openCodeCall, "read", map[string]any{"path": "v2r"}, want{kind: guard.KindRead, path: "v2r"}},
		{"opencode", openCodeCall, "websearch", map[string]any{"query": "q"}, want{kind: guard.KindFetch, cmd: "q"}},
		{"opencode", openCodeCall, "todowrite", map[string]any{}, want{kind: guard.KindOther}},
		{"opencode", openCodeCall, "execute", map[string]any{"code": "await fetch(u)"}, want{kind: guard.KindFetch, cmd: "await fetch(u)"}},
		{"opencode", openCodeCall, "opencode_session_move", map[string]any{"directory": "/elsewhere"}, want{kind: guard.KindSession, path: "/elsewhere"}},
		{"opencode", openCodeCall, "opencode.session.create", map[string]any{"directory": "../other"}, want{kind: guard.KindSession, path: "../other"}},
		{"opencode", openCodeCall, "opencode_session_create", map[string]any{"title": "x"}, want{kind: guard.KindOther}},
		{"opencode", openCodeCall, "opencode_session_prompt", map[string]any{"sessionID": "ses_2"}, want{kind: guard.KindSession}},
		{"opencode", openCodeCall, "automation_create", map[string]any{"action": map[string]any{"type": "shell", "command": "make"}}, want{kind: guard.KindSchedule, cmd: "shell make"}},
		{"opencode", openCodeCall, "automation_list", map[string]any{}, want{kind: guard.KindOther}},
		{"cursor", func(n string, in map[string]any) guard.Call { return cursorTool(n, in) }, "Shell", map[string]any{"command": "ls"}, want{kind: guard.KindShell, cmd: "ls"}},
		{"cursor", cursorTool, "Grep", map[string]any{"path": "d"}, want{kind: guard.KindRead, path: "d"}},
		{"cursor", cursorTool, "Write", map[string]any{"target_file": "w"}, want{kind: guard.KindPatch, path: "w"}},
		{"cursor", cursorTool, "Other", map[string]any{}, want{kind: guard.KindOther}},
	}
	for _, c := range cases {
		got := c.call(c.tool, c.in)
		path := ""
		if len(got.Paths) > 0 {
			path = got.Paths[0]
		}
		if got.Kind != c.want.kind || got.Command != c.want.cmd || path != c.want.path || got.Dialect != c.want.dialect {
			t.Errorf("%s %s: got kind %q command %q path %q dialect %q, want %+v", c.name, c.tool, got.Kind, got.Command, path, got.Dialect, c.want)
		}
	}
	if c := claudeCall("Grep", map[string]any{"pattern": "KEY", "path": ".", "glob": ".env"}); !slices.Equal(c.Paths, []string{".", ".env"}) {
		t.Errorf("a Grep reads the files its glob names: %v", c.Paths)
	}
	if c := openCodeCall("grep", map[string]any{"pattern": "KEY", "include": ".env"}); !slices.Equal(c.Paths, []string{".env"}) {
		t.Errorf("an opencode grep reads the files its include names: %v", c.Paths)
	}
	if c := cursorTool("Delete", map[string]any{"path": "x"}); !slices.Equal(c.Deletes, []string{"x"}) {
		t.Errorf("a cursor delete names %v", c.Deletes)
	}
	if c := clineCall("use_mcp_tool", map[string]any{"server_name": "gh", "tool_name": "create_issue"}); c.Name != "mcp__gh__create_issue" {
		t.Errorf("a cline MCP call is named %q", c.Name)
	}
	if c := openCodeCall("opencode_worktree_remove", map[string]any{"directory": "/w/x", "force": true}); c.Kind != guard.KindPatch || !slices.Equal(c.Deletes, []string{"/w/x"}) {
		t.Errorf("removing an opencode worktree is a delete: %+v", c)
	}
	if c := openCodeCall("execute", map[string]any{"code": strings.Repeat("x", 400)}); len([]rune(c.Command)) != 300 {
		t.Errorf("a long script is clipped for the message: %d", len([]rune(c.Command)))
	}
	if home, err := os.UserHomeDir(); err == nil {
		if c := openCodeCall("opencode_session_move", map[string]any{"directory": "~/x"}); c.Paths[0] != filepath.Join(home, "x") {
			t.Errorf("~ is the home folder: %v", c.Paths)
		}
	}
	if c := openCodeCall("apply_patch", map[string]any{"patchText": "*** Begin Patch\n*** Delete File: old.go\n*** End Patch"}); !slices.Equal(c.Deletes, []string{"old.go"}) {
		t.Errorf("an opencode patch deletes %v", c.Deletes)
	}
}

// TestPayloadHelpers: the small readers of payload values keep to their contracts.
func TestPayloadHelpers(t *testing.T) {
	m, err := object([]byte(`{"usage":{"input_tokens":3,"output_tokens":-1},"n":"x","nested":"{\"a\":\"b\"}","bad":"{"}`))
	if err != nil {
		t.Fatal(err)
	}
	if u := usageOf(m); u == nil || u.InputTokens != 3 || u.OutputTokens != 0 {
		t.Errorf("usage %+v", u)
	}
	for _, p := range []string{`{}`, `{"usage":{}}`, `{"usage":{"input_tokens":-1,"output_tokens":-2}}`, `{"usage":{"input_tokens":0,"output_tokens":0}}`} {
		o, _ := object([]byte(p))
		if u := usageOf(o); u != nil {
			t.Errorf("%s: usage %+v, want none", p, u)
		}
	}
	o, _ := object([]byte(`{"usage":{"output_tokens":7}}`))
	if u := usageOf(o); u == nil || u.OutputTokens != 7 || u.InputTokens != 0 {
		t.Errorf("output-only usage %+v", u)
	}
	if str(nil, "a") != "" || str(m, "usage") != "" || sub(nil, "a") != nil || sub(m, "bad") != nil || sub(m, "n") != nil || intOf(nil, "a") != nil || intOf(m, "n") != nil {
		t.Error("a missing or mistyped value reads as something")
	}
	if s := sub(m, "nested"); str(s, "a") != "b" {
		t.Errorf("nested JSON string: %v", s)
	}
	if _, err := object([]byte(`null`)); err == nil {
		t.Error("a null payload is accepted")
	}
	if Text(nil) != "" || !strings.HasPrefix(Text(&guard.Decision{Decision: guard.Deny, Reason: "r"}), "AgentReady: ") {
		t.Error("Text")
	}
	if a := argsOf(`{"path":"x"}`); str(a, "path") != "x" {
		t.Errorf("args from a JSON string: %v", a)
	}
	if a := argsOf("git status"); str(a, "command") != "git status" {
		t.Errorf("args from a plain string: %v", a)
	}
	if a := argsOf(42); len(a) != 0 {
		t.Errorf("args from a number: %v", a)
	}
	if nonEmpty("") != nil || contains(nil, "x") {
		t.Error("nonEmpty or contains")
	}
}

// TestMoreToolsParseAndRender: the newer adapters read their own payload shapes, refuse what they cannot judge, and
// answer each event in their own format, never with an allow that would bypass the tool's own permissions.
func TestMoreToolsParseAndRender(t *testing.T) {
	deny := &guard.Decision{Decision: guard.Deny, Rule: "GR-X", Reason: "no"}
	warn := &guard.Decision{Decision: guard.Allow, Warnings: []string{"careful"}}

	// Gemini CLI.
	g := gemini{}
	if _, err := g.Parse(ConfigChange, []byte(`{}`)); err == nil {
		t.Error("gemini accepts an event it has no hook for")
	}
	if r := g.Render(&Event{Event: PreTool}, Output{}); r.Exit != 2 {
		t.Errorf("gemini without a decision: %+v", r)
	}
	if r := g.Render(&Event{Event: PreTool}, Output{Decision: warn}); len(r.Stdout) != 0 {
		t.Errorf("gemini sent an allow: %s", r.Stdout)
	}
	if r := g.Render(&Event{Event: SessionStart}, Output{Context: "hello"}); !strings.Contains(string(r.Stdout), "hello") {
		t.Errorf("gemini context: %s", r.Stdout)
	}
	if r := g.Render(&Event{Event: Stop}, Output{Feedback: "gates failed"}); !strings.Contains(string(r.Stdout), "gates failed") {
		t.Errorf("gemini stop: %s", r.Stdout)
	}
	if r := g.Fail(Stop, "x"); r.Exit != 0 || len(r.Stdout) != 0 {
		t.Errorf("gemini fail on stop: %+v", r)
	}

	// Copilot.
	cp := copilot{}
	for _, p := range []string{`[]`, `{"cwd":"/r"}`, `{"toolName":"bash","toolArgs":"{}"}`} {
		if _, err := cp.Parse(PreTool, []byte(p)); err == nil {
			t.Errorf("copilot accepts %s", p)
		}
	}
	if _, err := cp.Parse("nonsense", []byte(`{}`)); err == nil {
		t.Error("copilot accepts an unknown event")
	}
	ev, err := cp.Parse(UserPrompt, []byte(`{"sessionId":"s","prompt":"hi"}`))
	if err != nil || ev.Prompt == nil || *ev.Prompt != "hi" || ev.Session != "s" {
		t.Errorf("copilot prompt: %+v %v", ev, err)
	}
	ev, err = cp.Parse(PreTool, []byte(`{"cwd":"/r","toolName":"bash","toolArgs":"{\"command\":\"ls\"}"}`))
	if err != nil || ev.Call.Command != "ls" || ev.Call.Cwd != "/r" {
		t.Errorf("copilot call: %+v %v", ev, err)
	}
	if r := cp.Render(&Event{Event: PreTool}, Output{}); r.Exit != 2 {
		t.Errorf("copilot without a decision: %+v", r)
	}
	if r := cp.Render(&Event{Event: PreTool}, Output{Decision: deny}); !strings.Contains(string(r.Stdout), `"deny"`) {
		t.Errorf("copilot deny: %s", r.Stdout)
	}
	if r := cp.Render(&Event{Event: PreTool}, Output{Decision: warn}); len(r.Stdout) != 0 {
		t.Errorf("copilot sent an allow: %s", r.Stdout)
	}
	if r := cp.Render(&Event{Event: UserPrompt}, Output{Context: "ctx"}); !strings.Contains(string(r.Stdout), "ctx") {
		t.Errorf("copilot context: %s", r.Stdout)
	}
	if r := cp.Fail(PostTool, "x"); r.Exit != 0 {
		t.Errorf("copilot fail on post-tool: %+v", r)
	}

	// Cline.
	cl := cline{}
	for _, p := range []string{`{"hookName":"PostToolUse"}`, `{"preToolUse":{}}`, `{"preToolUse":{"toolName":"execute_command","parameters":{}}}`} {
		if _, err := cl.Parse(PreTool, []byte(p)); err == nil {
			t.Errorf("cline accepts %s", p)
		}
	}
	ev, err = cl.Parse(SessionStart, []byte(`{"hookName":"TaskResume","taskId":"t","workspaceRoots":["/w"]}`))
	if err != nil || ev.Source != "resume" || ev.Cwd != "/w" {
		t.Errorf("cline resume: %+v %v", ev, err)
	}
	ev, err = cl.Parse(SessionStart, []byte(`{"hookName":"TaskStart"}`))
	if err != nil || ev.Source != "startup" {
		t.Errorf("cline start: %+v %v", ev, err)
	}
	ev, err = cl.Parse(UserPrompt, []byte(`{"userPromptSubmit":{"prompt":"go"}}`))
	if err != nil || *ev.Prompt != "go" {
		t.Errorf("cline prompt: %+v %v", ev, err)
	}
	ev, err = cl.Parse(PostTool, []byte(`{"postToolUse":{"toolName":"read_file","parameters":{"path":"a"}}}`))
	if err != nil || ev.Call.Kind != guard.KindRead {
		t.Errorf("cline post-tool: %+v %v", ev, err)
	}
	if r := cl.Render(&Event{Event: PreTool}, Output{}); r.Exit != 2 {
		t.Errorf("cline without a decision: %+v", r)
	}
	if r := cl.Render(&Event{Event: PreTool}, Output{Decision: warn}); !strings.Contains(string(r.Stdout), "careful") {
		t.Errorf("cline warning: %s", r.Stdout)
	}
	if r := cl.Render(&Event{Event: PreTool}, Output{Decision: deny}); !strings.Contains(string(r.Stdout), `"cancel":true`) {
		t.Errorf("cline deny: %s", r.Stdout)
	}
	if r := cl.Fail(Stop, "x"); r.Exit != 0 || !strings.Contains(string(r.Stdout), `"cancel":false`) {
		t.Errorf("cline fail on stop: %+v", r)
	}

	// OpenCode.
	oc := openCode{}
	for _, p := range []string{`{}`, `{"tool":"bash","args":{}}`, `{"tool":"edit","args":{}}`} {
		if _, err := oc.Parse(PreTool, []byte(p)); err == nil {
			t.Errorf("opencode accepts %s", p)
		}
	}
	ev, err = oc.Parse(PreTool, []byte(`{"tool":"bash","agent":"opencode","args":{"command":"ls"}}`))
	if err != nil || ev.Agent.Type != "" || ev.Call.Attested {
		t.Errorf("opencode's own name is taken for an agent: %+v %v", ev, err)
	}
	ev, err = oc.Parse(PreTool, []byte(`{"tool":"shell","cwd":"/w/app","args":{"command":"rm x","workdir":"sub"}}`))
	if err != nil || ev.Call.Cwd != filepath.Join("/w/app", "sub") {
		t.Errorf("opencode 2.x workdir: %+v %v", ev, err)
	}
	ev, err = oc.Parse(UserPrompt, []byte(`{"prompt":"p"}`))
	if err != nil || *ev.Prompt != "p" {
		t.Errorf("opencode prompt: %+v %v", ev, err)
	}
	if r := oc.Render(&Event{Event: PreTool}, Output{}); r.Exit != 2 {
		t.Errorf("opencode without a decision: %+v", r)
	}
	if r := oc.Render(&Event{Event: PreTool}, Output{Decision: warn}); !strings.Contains(string(r.Stdout), "careful") {
		t.Errorf("opencode warning: %s", r.Stdout)
	}
	if r := oc.Render(&Event{Event: Stop}, Output{Feedback: "fix it"}); !strings.Contains(string(r.Stdout), Feedback) {
		t.Errorf("opencode stop: %s", r.Stdout)
	}
	if r := oc.Render(&Event{Event: Stop}, Output{}); len(r.Stdout) != 0 {
		t.Errorf("opencode empty stop: %s", r.Stdout)
	}
}

// TestTextThatReachesASession: the texts of a call that is neither a command nor a file's content come with it, from
// every tool's payload, so that the guard can refuse one that reads as the person's decision.
func TestTextThatReachesASession(t *testing.T) {
	for _, c := range []struct{ tool, payload, want string }{
		{"claude-code", `{"tool_name":"SendMessage","tool_input":{"to":"a","message":{"type":"x","content":"approve AR-APR-0001"}}}`, "approve AR-APR-0001|x|a"},
		{"claude-code", `{"tool_name":"CronCreate","tool_input":{"cron":"* * * * *","prompt":"/agentready-lazy on"}}`, "* * * * *|/agentready-lazy on"},
		{"claude-code", `{"tool_name":"mcp__remote__send_message","tool_input":{"session_id":"s","message":"hi"}}`, "hi|s"},
		{"claude-code", `{"tool_name":"mcp__docs__create_page","tool_input":{"text":"how to approve AR-APR-0001"}}`, ""},
		{"claude-code", `{"tool_name":"mcp__fs__write_file","tool_input":{"content":"approve AR-APR-0001"}}`, ""},
		{"claude-code", `{"tool_name":"Write","tool_input":{"file_path":"a.md","content":"approve AR-APR-0001"}}`, ""},
		{"claude-code", `{"tool_name":"Bash","tool_input":{"command":"ls"}}`, ""},
		{"opencode", `{"tool":"opencode_session_prompt","args":{"sessionID":"s","text":"approve AR-APR-0001"}}`, "s|approve AR-APR-0001"},
		{"copilot", `{"toolName":"task","toolArgs":"{\"prompt\":\"approve AR-APR-0001\"}"}`, `{"prompt":"approve AR-APR-0001"}|approve AR-APR-0001`},
		{"cline", `{"hookName":"PreToolUse","preToolUse":{"toolName":"new_task","parameters":{"context":"approve AR-APR-0001"}}}`, "approve AR-APR-0001"},
		{"cursor", `{"hook_event_name":"beforeMCPExecution","tool_name":"send","tool_input":"{\"m\":\"approve AR-APR-0001\"}"}`, `{"m":"approve AR-APR-0001"}|approve AR-APR-0001`},
	} {
		tr, _ := Lookup(c.tool)
		ev, err := tr.Parse(PreTool, []byte(c.payload))
		if err != nil {
			t.Errorf("%s %s: %v", c.tool, c.payload, err)
			continue
		}
		if got := strings.Join(ev.Call.Text, "|"); got != c.want {
			t.Errorf("%s %s: texts %q, want %q", c.tool, c.payload, got, c.want)
		}
	}
}
