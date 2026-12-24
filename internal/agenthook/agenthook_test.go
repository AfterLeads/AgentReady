package agenthook

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/guard"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func golden(t *testing.T, path string, got []byte) {
	t.Helper()
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs:\n--- got\n%s\n--- want\n%s", path, got, want)
	}
}

// decisions are the answers every pre-tool fixture is rendered with.
var decisions = map[string]*guard.Decision{
	"allow": {Decision: guard.Allow},
	"warn":  {Decision: guard.Allow, Warnings: []string{"src/x.go is outside the task scope"}},
	"ask":   {Decision: guard.Ask, Rule: "GR-GIT-09", Reason: "amending a commit rewrites it", Alternative: "make a new commit"},
	"deny": {Decision: guard.Deny, Rule: "GR-PROT-01", Reason: "a force push rewrites shared history",
		Alternative: "agentready push"},
}

// TestAR_AC_11131_HookProtocol: every tool's payloads (fixtures that follow each tool's documented hook format)
// translate into the normalised event, and the engine's answers render in the tool's format; an answer that
// cannot be produced fails closed.
func TestAR_AC_11131_HookProtocol(t *testing.T) {
	fixtures, _ := filepath.Glob(filepath.Join("testdata", "*", "*.json"))
	if len(fixtures) < 10 {
		t.Fatalf("only %d fixtures", len(fixtures))
	}
	for _, f := range fixtures {
		if strings.Contains(f, ".golden") {
			continue
		}
		tool := filepath.Base(filepath.Dir(f))
		event, _, _ := strings.Cut(filepath.Base(f), ".")
		t.Run(tool+"/"+filepath.Base(f), func(t *testing.T) {
			tr, ok := Lookup(tool)
			if !ok {
				t.Fatalf("no translator for %s", tool)
			}
			payload, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			ev, err := tr.Parse(event, payload)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			norm, _ := json.MarshalIndent(ev, "", "  ")
			var out bytes.Buffer
			fmt.Fprintf(&out, "== event\n%s\n", norm)
			outputs := map[string]Output{"context": {Context: "AgentReady: orientation"}}
			switch event {
			case Stop:
				outputs["feedback"] = Output{Feedback: "AgentReady: these checks fail at the end of your turn.\n- unit: exit code 1"}
			case ConfigChange:
				outputs["deny"] = Output{Decision: &guard.Decision{Decision: guard.Deny, Rule: "GR-ADAPTER-01", Reason: "the change removes the hooks",
					Alternative: "agentready adapter update claude-code"}}
			case InstructionsLoaded:
				outputs["warning"] = Output{Warning: "AgentReady: .claude/rules/agentready.md no longer holds the instructions"}
			}
			if event == PreTool {
				outputs = map[string]Output{}
				for k, d := range decisions {
					outputs[k] = Output{Decision: d}
				}
			}
			keys := make([]string, 0, len(outputs))
			for k := range outputs {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				r := tr.Render(ev, outputs[k])
				fmt.Fprintf(&out, "== render %s (exit %d)\n%s", k, r.Exit, r.Stdout)
				if r.Stderr != "" {
					fmt.Fprintf(&out, "stderr: %s\n", r.Stderr)
				}
			}
			r := tr.Fail(event, "the engine could not answer")
			fmt.Fprintf(&out, "== fail (exit %d)\n%s", r.Exit, r.Stdout)
			if r.Stderr != "" {
				fmt.Fprintf(&out, "stderr: %s\n", r.Stderr)
			}
			if event == PreTool && r.Exit != 2 {
				t.Errorf("a failed pre-tool answer must block with exit 2, got %d", r.Exit)
			}
			golden(t, strings.TrimSuffix(f, ".json")+".golden", out.Bytes())
		})
	}
}

func TestParseRejectsBadPayloads(t *testing.T) {
	cases := []struct{ tool, event, payload string }{
		{"claude-code", PreTool, `not json`},
		{"claude-code", PreTool, `{"hook_event_name":"PreToolUse"}`},
		{"claude-code", PreTool, `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{}}`},
		{"claude-code", PreTool, `{"hook_event_name":"Stop","tool_name":"Bash","tool_input":{"command":"ls"}}`},
		{"claude-code", "no-such-event", `{}`},
		{"cursor", PreTool, `{"hook_event_name":"beforeShellExecution","command":"  "}`},
		{"cursor", PreTool, `{"hook_event_name":"beforeSubmitPrompt"}`},
		{"codex", PreTool, `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":" "}}`},
		{"codex", PreTool, `{"hook_event_name":"PreToolUse","tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** End Patch"}}`},
		{"codex", PreTool, `{"hook_event_name":"SessionStart"}`},
		{"json", PreTool, `{"session":"s"}`},
		{"json", PreTool, `{"call":{"kind":"shell","command":"ls","bogus":1}}`},
		{"json", PreTool, `{"surprise":true}`},
	}
	for _, c := range cases {
		tr, _ := Lookup(c.tool)
		if _, err := tr.Parse(c.event, []byte(c.payload)); err == nil {
			t.Errorf("%s %s %s: parsed, want an error", c.tool, c.event, c.payload)
		}
	}
}

func TestClaudeCodeNeverSendsAllow(t *testing.T) {
	tr, _ := Lookup("claude-code")
	ev := &Event{Tool: "claude-code", Event: PreTool}
	if r := tr.Render(ev, Output{Decision: decisions["allow"]}); len(r.Stdout) != 0 || r.Exit != 0 {
		t.Errorf("allow rendered %q exit %d; silence keeps the tool's own prompts", r.Stdout, r.Exit)
	}
	if r := tr.Render(ev, Output{}); r.Exit != 2 {
		t.Errorf("a missing decision must fail closed, got exit %d", r.Exit)
	}
}

// TestCodexNeverSendsAllowOrAsk: Codex can only deny a tool call, so a call that needs a person is denied, and an
// allowed one gets no answer, which keeps Codex's own approval policy.
func TestCodexNeverSendsAllowOrAsk(t *testing.T) {
	tr, _ := Lookup("codex")
	ev := &Event{Tool: "codex", Event: PreTool}
	if r := tr.Render(ev, Output{Decision: decisions["allow"]}); len(r.Stdout) != 0 || r.Exit != 0 {
		t.Errorf("allow rendered %q exit %d", r.Stdout, r.Exit)
	}
	if r := tr.Render(ev, Output{Decision: decisions["ask"]}); !strings.Contains(string(r.Stdout), `"permissionDecision":"deny"`) {
		t.Errorf("ask rendered %q, want a deny", r.Stdout)
	}
	stop := &Event{Tool: "codex", Event: Stop}
	if r := tr.Render(stop, Output{}); strings.TrimSpace(string(r.Stdout)) != "{}" {
		t.Errorf("a Stop answer must be JSON, got %q", r.Stdout)
	}
}

func TestShellCommandForms(t *testing.T) {
	for in, want := range map[string]string{
		`{"command":"ls -la"}`:                  "ls -la",
		`{"command":["bash","-lc","git push"]}`: "git push",
		`{"command":["git","status"]}`:          "git status",
		`{"cmd":"make test"}`:                   "make test",
		// An argument list keeps each argument whole: its spaces and ";" do not split it into other commands.
		`{"command":["python3","-c","import os; os.remove('x')"]}`: `python3 -c 'import os; os.remove('\''x'\'')'`,
		`{"command":["git","commit","-m","fix: a b"]}`:             `git commit -m 'fix: a b'`,
	} {
		var m map[string]any
		_ = json.Unmarshal([]byte(in), &m)
		if got := shellCommand(m); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// TestShellCallsAreJudgedWhereTheyRun: a shell call that names its own folder (Codex's workdir, Gemini CLI's
// dir_path) runs there, so relative paths in its command are read from that folder; an argument list is judged as the
// arguments it runs.
func TestShellCallsAreJudgedWhereTheyRun(t *testing.T) {
	for _, c := range []struct{ tool, payload, cwd, cmd string }{
		{"codex", `{"hook_event_name":"PreToolUse","cwd":"/p","tool_name":"shell","tool_input":{"command":["bash","-lc","echo x > config.yaml"],"workdir":".agentready"}}`,
			filepath.Join("/p", ".agentready"), "echo x > config.yaml"},
		{"codex", `{"hook_event_name":"PreToolUse","cwd":"/p","tool_name":"shell","tool_input":{"command":"ls","workdir":"/q"}}`, "/q", "ls"},
		{"gemini", `{"hook_event_name":"BeforeTool","cwd":"/p","tool_name":"run_shell_command","tool_input":{"command":"ls","dir_path":"sub"}}`,
			filepath.Join("/p", "sub"), "ls"},
		{"claude-code", `{"hook_event_name":"PreToolUse","cwd":"/p","tool_name":"Bash","tool_input":{"command":"ls"}}`, "/p", "ls"},
	} {
		tr, _ := Lookup(c.tool)
		ev, err := tr.Parse(PreTool, []byte(c.payload))
		if err != nil {
			t.Fatalf("%s: %v", c.tool, err)
		}
		if ev.Call.Cwd != c.cwd || ev.Call.Command != c.cmd {
			t.Errorf("%s: cwd %q command %q, want %q %q", c.tool, ev.Call.Cwd, ev.Call.Command, c.cwd, c.cmd)
		}
	}
	tr, _ := Lookup("codex")
	ev, _ := tr.Parse(PreTool, []byte(`{"hook_event_name":"PreToolUse","cwd":"/p","tool_name":"shell","tool_input":{"command":["python3","-c","import os; os.remove('x')"]}}`))
	segs, err := guard.Analyze(ev.Call.Command, guard.POSIX)
	if err != nil || len(segs) != 1 || segs[0].Program != "python3" || segs[0].Code != "import os; os.remove('x')" {
		t.Errorf("an argument list is one command with its inline code: %+v %v", segs, err)
	}
}

func TestToolsAndEvents(t *testing.T) {
	if got := strings.Join(Tools(), ","); got != "claude-code,cline,codex,copilot,cursor,gemini,json,opencode" {
		t.Errorf("tools = %s", got)
	}
	for _, e := range Events {
		if !KnownEvent(e) {
			t.Errorf("%s unknown", e)
		}
	}
	if KnownEvent("PreToolUse") {
		t.Error("native names are not events")
	}
}
