package agenthook

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/afterleads/agentready/internal/guard"
)

// gemini translates Gemini CLI's hooks (.gemini/settings.json), checked against its hooks reference in December
// 2026. The payload has Claude Code's shape (hook_event_name, session_id, cwd, tool_name, tool_input, prompt). A
// tool call can only be denied ({"decision":"deny","reason"}); an AfterAgent answer of "deny" makes the agent carry
// on with the reason, which is how the stop gates send their failures back.
type gemini struct{}

var geminiNative = map[string]string{PreTool: "BeforeTool", UserPrompt: "BeforeAgent", SessionStart: "SessionStart",
	PostTool: "AfterTool", Stop: "AfterAgent", PreCompact: "PreCompress", SessionEnd: "SessionEnd"}

func (gemini) Parse(event string, payload []byte) (*Event, error) {
	if geminiNative[event] == "" {
		return nil, fmt.Errorf("the %s event has no Gemini CLI hook", event)
	}
	// Gemini CLI does not say which agent makes a call.
	return parseHookPayload("gemini", event, payload, geminiNative, geminiCall, false)
}

// geminiCall maps one Gemini CLI tool to a normalised call. The shell is the platform's own, so its dialect is left
// to the engine.
func geminiCall(name string, in map[string]any) guard.Call {
	c := guard.Call{Name: name, Kind: guard.KindOther}
	path := func(keys ...string) {
		if p := firstStr(in, keys...); p != "" {
			c.Paths = []string{p}
		}
	}
	switch name {
	case "run_shell_command":
		c.Kind, c.Command, c.Cwd = guard.KindShell, shellCommand(in), shellDir(in)
	case "write_file":
		c.Kind = guard.KindWrite
		path("file_path", "absolute_path", "path")
	case "replace", "edit":
		c.Kind = guard.KindPatch
		path("file_path", "absolute_path", "path")
	case "read_file":
		c.Kind = guard.KindRead
		path("file_path", "absolute_path", "path")
	case "read_many_files":
		c.Kind, c.Paths = guard.KindRead, strList(in, "paths")
	case "list_directory", "glob", "search_file_content", "grep", "grep_search":
		c.Kind = guard.KindRead
		path("dir_path", "path")
	case "web_fetch", "google_web_search":
		c.Kind, c.Command = guard.KindFetch, firstStr(in, "url", "prompt", "query")
	}
	return c
}

func (gemini) Render(ev *Event, out Output) Reply {
	switch ev.Event {
	case PreTool:
		d := out.Decision
		if d == nil {
			return gemini{}.Fail(ev.Event, "no decision")
		}
		// Gemini CLI has no "ask" for a hook: a call that needs a person is denied with the reason.
		if d.Decision == guard.Deny || d.Decision == guard.Ask {
			return Reply{Stdout: mustJSON(map[string]any{"decision": guard.Deny, "reason": Text(d)})}
		}
	case UserPrompt, SessionStart:
		if ev.Event == UserPrompt && out.Answer != "" {
			return answerClaude(out, guard.Deny, geminiNative[UserPrompt])
		}
		if out.Context != "" {
			return Reply{Stdout: mustJSON(map[string]any{"hookSpecificOutput": claudeSpecific{
				HookEventName: geminiNative[ev.Event], AdditionalContext: out.Context}})}
		}
	case Stop:
		if out.Feedback != "" {
			return Reply{Stdout: mustJSON(map[string]any{"decision": guard.Deny, "reason": out.Feedback})}
		}
	}
	return Reply{}
}

// Fail blocks a pre-tool call with exit code 2 and the reason on standard error, as Gemini CLI documents.
func (gemini) Fail(event, reason string) Reply {
	if event != PreTool {
		return Reply{}
	}
	return Reply{Stderr: Text(failDecision(reason)), Exit: 2}
}

// copilot translates GitHub Copilot's hooks (.github/hooks/*.json, the coding agent and Copilot CLI), checked
// against its hooks reference in December 2026: {"cwd", "toolName", "toolArgs"} where toolArgs is the arguments as
// a JSON string, and {"permissionDecision": "deny"|"ask", "permissionDecisionReason"} as the answer.
type copilot struct{}

func (copilot) Parse(event string, payload []byte) (*Event, error) {
	if err := checkEvent(event); err != nil {
		return nil, err
	}
	m, err := object(payload)
	if err != nil {
		return nil, err
	}
	ev := &Event{Tool: "copilot", Event: event, Session: firstStr(m, "sessionId", "session_id"), Cwd: str(m, "cwd"),
		Source: str(m, "source")}
	switch event {
	case UserPrompt:
		p := str(m, "prompt")
		ev.Prompt = &p
	case PreTool, PostTool:
		name := firstStr(m, "toolName", "tool_name")
		if name == "" {
			return nil, fmt.Errorf("the payload has no toolName")
		}
		c := copilotCall(name, argsOf(m["toolArgs"]))
		c.Tool, c.Cwd = "copilot", ev.Cwd
		if c.Kind == guard.KindShell && strings.TrimSpace(c.Command) == "" {
			return nil, fmt.Errorf("a %s call without a command", name)
		}
		ev.Call = &c
	}
	return ev, nil
}

// argsOf reads tool arguments given as an object or as a JSON string; a string that is not JSON is a command.
func argsOf(v any) map[string]any {
	switch a := v.(type) {
	case map[string]any:
		return a
	case string:
		var m map[string]any
		if err := json.Unmarshal([]byte(a), &m); err == nil && m != nil {
			return m
		}
		return map[string]any{"command": a}
	}
	return map[string]any{}
}

// copilotCall maps one Copilot tool to a normalised call. write_bash types into a shell that is already running, so
// its text is a command.
func copilotCall(name string, in map[string]any) guard.Call {
	c := guard.Call{Name: name, Kind: guard.KindOther}
	path := func() {
		if p := firstStr(in, "path", "file_path"); p != "" {
			c.Paths = []string{p}
		}
	}
	switch name {
	case "bash":
		c.Kind, c.Command, c.Dialect = guard.KindShell, shellCommand(in), guard.POSIX
	case "powershell":
		c.Kind, c.Command, c.Dialect = guard.KindShell, shellCommand(in), guard.PowerShell
	case "write_bash", "write_powershell":
		c.Kind, c.Command = guard.KindShell, firstStr(in, "input", "command")
		if name == "write_bash" {
			c.Dialect = guard.POSIX
		} else {
			c.Dialect = guard.PowerShell
		}
	case "view", "glob", "grep":
		c.Kind = guard.KindRead
		path()
	case "create":
		c.Kind = guard.KindWrite
		path()
	case "edit", "str_replace", "str_replace_editor":
		c.Kind = guard.KindPatch
		if str(in, "command") == "view" {
			c.Kind = guard.KindRead
		}
		path()
	case "web_fetch":
		c.Kind, c.Command = guard.KindFetch, firstStr(in, "url", "query")
	}
	return c
}

func (copilot) Render(ev *Event, out Output) Reply {
	switch ev.Event {
	case PreTool:
		d := out.Decision
		if d == nil {
			return copilot{}.Fail(ev.Event, "no decision")
		}
		// Allow is never sent, which keeps Copilot's own permission checks.
		if d.Decision == guard.Deny || d.Decision == guard.Ask {
			return Reply{Stdout: mustJSON(map[string]any{"permissionDecision": d.Decision, "permissionDecisionReason": Text(d)})}
		}
	case UserPrompt, SessionStart:
		text := out.Context
		if ev.Event == UserPrompt && out.Answer != "" && text == "" {
			// Copilot's prompt hook cannot end the message or speak to the person, so the agent passes the answer on.
			text = "AgentReady answered this command of the user itself. Show the user exactly the following text, and do nothing else:\n\n" + out.Answer
		}
		if text != "" {
			return Reply{Stdout: mustJSON(map[string]any{"additionalContext": text})}
		}
	}
	return Reply{}
}

// Fail denies a pre-tool call in Copilot's answer format, and with exit code 2 as every tool's hook does.
func (copilot) Fail(event, reason string) Reply {
	if event != PreTool {
		return Reply{}
	}
	d := failDecision(reason)
	return Reply{Stdout: mustJSON(map[string]any{"permissionDecision": guard.Deny, "permissionDecisionReason": Text(d)}), Stderr: Text(d), Exit: 2}
}

// cline translates Cline's hook scripts (.clinerules/hooks/<Event>), checked against its hooks documentation in
// December 2026: {"hookName", "taskId", "workspaceRoots", "preToolUse": {"toolName", "parameters"}, ...}, answered
// with {"cancel", "errorMessage", "contextModification"} for every event.
type cline struct{}

var clineNative = map[string][]string{PreTool: {"PreToolUse"}, PostTool: {"PostToolUse"}, UserPrompt: {"UserPromptSubmit"},
	SessionStart: {"TaskStart", "TaskResume"}}

func (cline) Parse(event string, payload []byte) (*Event, error) {
	if err := checkEvent(event); err != nil {
		return nil, err
	}
	m, err := object(payload)
	if err != nil {
		return nil, err
	}
	ev := &Event{Tool: "cline", Event: event, Native: str(m, "hookName"), Session: str(m, "taskId")}
	if ev.Native != "" && !contains(clineNative[event], ev.Native) {
		return nil, fmt.Errorf("the payload is a %s event, not %s", ev.Native, event)
	}
	if roots := strList(m, "workspaceRoots"); len(roots) > 0 {
		ev.Cwd = roots[0]
	}
	switch event {
	case SessionStart:
		if ev.Native == "TaskResume" {
			ev.Source = "resume"
		} else {
			ev.Source = "startup"
		}
	case UserPrompt:
		p := firstStr(sub(m, "userPromptSubmit"), "prompt")
		ev.Prompt = &p
	case PreTool, PostTool:
		key := "preToolUse"
		if event == PostTool {
			key = "postToolUse"
		}
		t := sub(m, key)
		name := firstStr(t, "toolName", "tool")
		if name == "" {
			return nil, fmt.Errorf("the payload has no toolName")
		}
		c := clineCall(name, argsOf(t["parameters"]))
		c.Tool, c.Cwd = "cline", ev.Cwd
		if c.Kind == guard.KindShell && strings.TrimSpace(c.Command) == "" {
			return nil, fmt.Errorf("a %s call without a command", name)
		}
		ev.Call = &c
	}
	return ev, nil
}

// clineCall maps one Cline tool to a normalised call; an MCP tool is named mcp__server__tool, as the guard reads
// MCP calls.
func clineCall(name string, in map[string]any) guard.Call {
	c := guard.Call{Name: name, Kind: guard.KindOther}
	path := func() {
		if p := firstStr(in, "path"); p != "" {
			c.Paths = []string{p}
		}
	}
	switch name {
	case "execute_command":
		c.Kind, c.Command = guard.KindShell, str(in, "command")
	case "write_to_file", "new_rule":
		c.Kind = guard.KindWrite
		path()
	case "replace_in_file":
		c.Kind = guard.KindPatch
		path()
	case "read_file", "list_files", "search_files", "list_code_definition_names":
		c.Kind = guard.KindRead
		path()
	case "web_fetch", "browser_action":
		c.Kind, c.Command = guard.KindFetch, firstStr(in, "url")
	case "use_mcp_tool", "access_mcp_resource":
		c.Name = "mcp__" + str(in, "server_name") + "__" + firstStr(in, "tool_name", "uri")
	}
	return c
}

type clineAnswer struct {
	Cancel              bool   `json:"cancel"`
	ErrorMessage        string `json:"errorMessage,omitempty"`
	ContextModification string `json:"contextModification,omitempty"`
}

func (cline) Render(ev *Event, out Output) Reply {
	a := clineAnswer{}
	switch ev.Event {
	case PreTool:
		d := out.Decision
		if d == nil {
			return cline{}.Fail(ev.Event, "no decision")
		}
		// Cline has no "ask" for a hook: a call that needs a person is cancelled with the reason.
		if d.Decision == guard.Deny || d.Decision == guard.Ask {
			a.Cancel, a.ErrorMessage = true, Text(d)
		} else if len(d.Warnings) > 0 {
			a.ContextModification = "AgentReady: " + strings.Join(d.Warnings, "; ")
		}
	case UserPrompt, SessionStart:
		a.ContextModification = out.Context
		if ev.Event == UserPrompt && out.Answer != "" && out.Context == "" {
			a.Cancel, a.ErrorMessage = true, out.Answer
		}
	}
	return Reply{Stdout: mustJSON(a)}
}

// Fail cancels a pre-tool call (exit code 2) and lets every other event go on; Cline expects an answer from each
// hook.
func (cline) Fail(event, reason string) Reply {
	if event != PreTool {
		return Reply{Stdout: mustJSON(clineAnswer{})}
	}
	d := failDecision(reason)
	return Reply{Stdout: mustJSON(clineAnswer{Cancel: true, ErrorMessage: Text(d)}), Stderr: Text(d), Exit: 2}
}

// strList reads a list of strings; anything else in it is skipped.
func strList(m map[string]any, key string) []string {
	xs, _ := m[key].([]any)
	var out []string
	for _, x := range xs {
		if s, ok := x.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}
