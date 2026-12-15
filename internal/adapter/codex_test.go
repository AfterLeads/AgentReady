package adapter_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/adapter"
)

// parseTOML reads the flat TOML the Codex agents use: key = "basic string" or key = ”'literal”'.
func parseTOML(t *testing.T, s string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for s != "" {
		key, rest, ok := strings.Cut(s, " = ")
		if !ok || strings.ContainsAny(key, " \n\"'") {
			t.Fatalf("not a key line: %q", s[:min(len(s), 60)])
		}
		switch {
		case strings.HasPrefix(rest, "'''\n"):
			body, after, ok := strings.Cut(rest[4:], "'''")
			if !ok {
				t.Fatal("an unterminated literal string")
			}
			out[key], s = body, strings.TrimPrefix(after, "\n")
		case strings.HasPrefix(rest, `"`):
			line, after, _ := strings.Cut(rest, "\n")
			var v string
			if err := json.Unmarshal([]byte(line), &v); err != nil {
				t.Fatalf("%s: %v", key, err)
			}
			out[key], s = v, after
		default:
			t.Fatalf("%s: unexpected value %q", key, rest)
		}
	}
	return out
}

// TestCodexAgentsAreValidTOML: each role renders the keys Codex requires (name, description,
// developer_instructions); the read-only roles say so in their instructions.
func TestCodexAgentsAreValidTOML(t *testing.T) {
	for name, r := range roles(t) {
		got := parseTOML(t, render(t, r, adapter.ToolCodex, adapter.RoleOptions{ReviewModel: "gpt-x"}))
		if got["name"] != name || got["description"] == "" || got["developer_instructions"] == "" {
			t.Errorf("%s: %v", name, got)
		}
		if r.ReadOnly() != strings.Contains(got["developer_instructions"], "You are read-only") {
			t.Errorf("%s: read-only instructions do not match the role", name)
		}
		if (name == "agentready-reviewer") != (got["model"] == "gpt-x") {
			t.Errorf("%s: model %q", name, got["model"])
		}
	}
}

func TestCodexHooksShape(t *testing.T) {
	var m struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct{ Type, Command string }
		} `json:"hooks"`
	}
	if err := json.Unmarshal(adapter.CodexHooksJSON(adapter.Input{Engine: "/opt/ar/agentready"}), &m); err != nil {
		t.Fatal(err)
	}
	for _, ev := range []string{"PreToolUse", "UserPromptSubmit", "SessionStart", "PostToolUse", "Stop", "PreCompact", "SessionEnd"} {
		g := m.Hooks[ev]
		if len(g) != 1 || len(g[0].Hooks) != 1 || g[0].Hooks[0].Type != "command" ||
			!strings.HasPrefix(g[0].Hooks[0].Command, `"/opt/ar/agentready" hook agent --tool codex --event `) {
			t.Errorf("%s: %+v", ev, g)
		}
	}
	if pre := m.Hooks["PreToolUse"][0]; pre.Matcher != "" || !strings.HasSuffix(pre.Hooks[0].Command, "|| exit 2") {
		t.Errorf("PreToolUse sees every tool and fails closed: %+v", pre)
	}
}

func TestCursorHooksShape(t *testing.T) {
	var m struct {
		Version int `json:"version"`
		Hooks   map[string][]struct {
			Command    string `json:"command"`
			Matcher    string `json:"matcher"`
			FailClosed bool   `json:"failClosed"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(adapter.CursorHooks(adapter.Input{Engine: "/opt/ar/agentready"}), &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != 1 {
		t.Errorf("version %d", m.Version)
	}
	for _, ev := range []string{"beforeShellExecution", "beforeMCPExecution", "beforeReadFile", "preToolUse"} {
		h := m.Hooks[ev]
		if len(h) != 1 || !h[0].FailClosed || !strings.Contains(h[0].Command, "--tool cursor --event pre-tool") {
			t.Errorf("%s must be a fail-closed pre-tool hook: %+v", ev, h)
		}
	}
	if m.Hooks["preToolUse"][0].Matcher != "Write|Delete" {
		t.Error("preToolUse covers the writes the other permission hooks miss")
	}
	for _, ev := range []string{"sessionStart", "beforeSubmitPrompt", "afterShellExecution", "stop", "preCompact", "sessionEnd"} {
		if h := m.Hooks[ev]; len(h) != 1 || h[0].FailClosed {
			t.Errorf("%s: %+v", ev, h)
		}
	}
}
