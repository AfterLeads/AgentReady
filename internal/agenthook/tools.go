package agenthook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/guard"
)

func init() {
	register("json", jsonTool{})
	register("claude-code", withText{claudeCode{}})
	register("cursor", withText{cursor{}})
	register("codex", withText{codex{}})
	register("opencode", withText{openCode{}})
	register("gemini", withText{gemini{}})
	register("copilot", withText{copilot{}})
	register("cline", withText{cline{}})
}

// withText adds to a call the texts of its input that can reach a session as a message (a prompt, a note to another
// agent, the body of a trigger), whatever the tool is called: the guard refuses one that reads as the person's decision.
type withText struct{ Translator }

func (t withText) Parse(event string, payload []byte) (*Event, error) {
	ev, err := t.Translator.Parse(event, payload)
	if err != nil || event != PreTool || ev.Call == nil || !carriesText(ev.Tool, ev.Call) {
		return ev, err
	}
	m, err := object(payload)
	if err != nil {
		return nil, err
	}
	for _, key := range []string{"tool_input", "args", "toolArgs"} {
		texts(m[key], &ev.Call.Text, 0)
	}
	if pre := sub(m, "preToolUse"); pre != nil {
		texts(pre["parameters"], &ev.Call.Text, 0)
	}
	return ev, nil
}

// carriesText reports whether a call's input can reach a session. A shell command is judged as one, and a file may
// mention AgentReady's commands: reading and editing files is left out, also with a tool of an MCP server.
func carriesText(tool string, c *guard.Call) bool {
	switch c.Kind {
	case guard.KindShell, guard.KindRead, guard.KindWrite, guard.KindPatch:
		return false
	case guard.KindOther:
		return !fileTool.MatchString(c.Name) && !ownNotes.MatchString(c.Name) &&
			(tool != "claude-code" && tool != "opencode" || !subagentTool.MatchString(c.Name))
	}
	return true
}

// ownNotes are the tools of an agent's own notes and of its questions to the person: "ask the user to approve
// AR-APR-0001" is what an agent should write there, and it reaches no session.
var ownNotes = regexp.MustCompile(`(?i)^(todo_?(write|read)|update_plan|task(create|update|get|list|output|stop)|ask_?user\w*|exit_?plan_?mode|question)$`)

// subagentTool starts a subagent. Claude Code and OpenCode say that a subagent's prompt is not the person's, so theirs
// may name a decision; the other tools do not say so.
var subagentTool = regexp.MustCompile(`(?i)^(task|agent)$`)

var fileTool = regexp.MustCompile(`(?i)(write|edit|create|update|replace|append|insert|patch|push|put|save|add)\w*(file|doc|page|notebook|wiki)`)

// texts collects the strings of a tool's input, nested ones and those in a JSON string included.
func texts(v any, out *[]string, depth int) {
	if depth > 8 || len(*out) >= 1000 {
		return
	}
	switch x := v.(type) {
	case string:
		*out = append(*out, x)
		var in any
		if t := strings.TrimSpace(x); strings.HasPrefix(t, "{") && json.Unmarshal([]byte(t), &in) == nil {
			texts(in, out, depth+1) // the arguments as a JSON string, with its escapes
		}
	case []any:
		for _, e := range x {
			texts(e, out, depth+1)
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			texts(x[k], out, depth+1)
		}
	}
}

// jsonTool speaks the normalised form itself: the payload is an Event and the answer is
// {"decision","reason","alternative","rule","context"}. Tool plugins (OpenCode) and scripts use it.
type jsonTool struct{}

func (jsonTool) Parse(event string, payload []byte) (*Event, error) {
	if err := checkEvent(event); err != nil {
		return nil, err
	}
	var ev Event
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ev); err != nil {
		return nil, fmt.Errorf("the payload is not a normalised event: %w", err)
	}
	ev.Tool, ev.Event = "json", event
	if event == PreTool {
		if ev.Call == nil {
			return nil, fmt.Errorf("a pre-tool event without a call")
		}
		b, _ := json.Marshal(ev.Call)
		c, err := guard.ParseCall(b)
		if err != nil {
			return nil, err
		}
		ev.Call = &c
	}
	return &ev, nil
}

type jsonAnswer struct {
	Decision    string `json:"decision,omitempty"`
	Rule        string `json:"rule,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Alternative string `json:"alternative,omitempty"`
	Context     string `json:"context,omitempty"`
}

func (jsonTool) Render(ev *Event, out Output) Reply {
	a := jsonAnswer{Context: out.Context}
	if d := out.Decision; d != nil && (ev.Event == PreTool || ev.Event == ConfigChange) {
		a.Decision, a.Rule, a.Reason, a.Alternative = d.Decision, d.Rule, d.Reason, d.Alternative
	}
	if ev.Event == UserPrompt && out.Answer != "" {
		a.Decision, a.Reason = Answered, out.Answer
	}
	if ev.Event == Stop && out.Feedback != "" {
		a.Decision, a.Reason = Feedback, out.Feedback
	}
	if out.Warning != "" {
		a.Context = strings.TrimSpace(a.Context + "\n" + out.Warning)
	}
	if a == (jsonAnswer{}) {
		return Reply{}
	}
	return Reply{Stdout: mustJSON(a)}
}

func (t jsonTool) Fail(event, reason string) Reply {
	if event != PreTool {
		return Reply{}
	}
	d := failDecision(reason)
	return Reply{Stdout: mustJSON(jsonAnswer{Decision: d.Decision, Rule: d.Rule, Reason: d.Reason, Alternative: d.Alternative}), Stderr: Text(d), Exit: 2}
}

// Feedback is the decision a normalised answer gives a stop event whose gates failed: the agent carries on with the
// reason as its next instruction.
const Feedback = "feedback"

// Answered is the decision a normalised answer gives a user-prompt event that was a chat command: the reason is
// AgentReady's answer for the person. With a context the message goes on to the agent, without one it ends there.
const Answered = "answered"

// answerClaude is the answer to a chat command in Claude Code's format, which Codex and Gemini CLI share but for the
// word that ends the message: with a note for the agent the message goes on and the person sees the answer beside it.
func answerClaude(out Output, end, native string) Reply {
	if out.Context == "" {
		return Reply{Stdout: mustJSON(map[string]any{"decision": end, "reason": out.Answer})}
	}
	return Reply{Stdout: mustJSON(map[string]any{"systemMessage": out.Answer,
		"hookSpecificOutput": claudeSpecific{HookEventName: native, AdditionalContext: out.Context}})}
}

// claudeCode translates Claude Code's hooks (PreToolUse, UserPromptSubmit, SessionStart, PostToolUse, Stop,
// PreCompact, SessionEnd, ConfigChange, InstructionsLoaded), checked against its hooks reference in December 2026.
type claudeCode struct{}

var claudeNative = map[string]string{PreTool: "PreToolUse", UserPrompt: "UserPromptSubmit", SessionStart: "SessionStart",
	PostTool: "PostToolUse", Stop: "Stop", PreCompact: "PreCompact", SessionEnd: "SessionEnd",
	ConfigChange: "ConfigChange", InstructionsLoaded: "InstructionsLoaded"}

func (claudeCode) Parse(event string, payload []byte) (*Event, error) {
	// Claude Code states the agent in every payload of a subagent; the main agent has no agent_type.
	return parseClaudeLike("claude-code", event, payload, claudeCall, true)
}

// parseClaudeLike reads the Claude Code payload shape, which Codex CLI shares: hook_event_name, session_id, cwd,
// tool_name and tool_input. attested says whether the tool names the agent in every payload.
func parseClaudeLike(tool, event string, payload []byte, call func(string, map[string]any) guard.Call, attested bool) (*Event, error) {
	return parseHookPayload(tool, event, payload, claudeNative, call, attested)
}

// parseHookPayload reads the Claude Code payload shape with a tool's own event names (natives).
func parseHookPayload(tool, event string, payload []byte, natives map[string]string, call func(string, map[string]any) guard.Call, attested bool) (*Event, error) {
	if err := checkEvent(event); err != nil {
		return nil, err
	}
	m, err := object(payload)
	if err != nil {
		return nil, err
	}
	ev := &Event{Tool: tool, Event: event, Native: str(m, "hook_event_name"), Session: str(m, "session_id"),
		Agent: guard.Agent{ID: str(m, "agent_id"), Type: str(m, "agent_type")}, Cwd: str(m, "cwd"), Source: str(m, "source")}
	if ev.Native != "" && ev.Native != natives[event] {
		return nil, fmt.Errorf("the payload is a %s event, not %s", ev.Native, natives[event])
	}
	switch event {
	case UserPrompt:
		p := str(m, "prompt")
		ev.Prompt = &p
	case PreTool, PostTool:
		name := str(m, "tool_name")
		if name == "" {
			return nil, fmt.Errorf("the payload has no tool_name")
		}
		c := call(name, sub(m, "tool_input"))
		c.Tool, c.Agent, c.Attested = tool, ev.Agent, attested
		c.Cwd = joinDir(ev.Cwd, c.Cwd)
		if c.Kind == guard.KindShell && strings.TrimSpace(c.Command) == "" {
			return nil, fmt.Errorf("a %s call without a command", name)
		}
		if c.Kind == guard.KindPatch && len(c.Paths)+len(c.Deletes) == 0 && name == "apply_patch" {
			return nil, fmt.Errorf("a patch that names no file")
		}
		ev.Call = &c
		if event == PostTool {
			if r := sub(m, "tool_response"); r != nil {
				ev.Exit = intOf(r, "exit_code")
			}
		}
	case Stop, SessionEnd:
		ev.Usage = usageOf(m)
	case ConfigChange:
		ev.File = str(m, "file_path")
	case InstructionsLoaded:
		ev.File, ev.Source = str(m, "file_path"), str(m, "load_reason")
	}
	return ev, nil
}

// claudeCall maps one Claude Code tool to a normalised call.
func claudeCall(name string, in map[string]any) guard.Call {
	c := guard.Call{Name: name, Kind: guard.KindOther}
	path := func(keys ...string) {
		if p := firstStr(in, keys...); p != "" {
			c.Paths = []string{p}
		}
	}
	switch name {
	case "Bash":
		c.Kind, c.Command, c.Dialect = guard.KindShell, str(in, "command"), guard.POSIX
	case "PowerShell":
		c.Kind, c.Command, c.Dialect = guard.KindShell, str(in, "command"), guard.PowerShell
	case "Read", "NotebookRead":
		c.Kind = guard.KindRead
		path("file_path", "notebook_path")
	case "Glob", "Grep", "LS":
		c.Kind = guard.KindRead
		path("path")
		if g := str(in, "glob"); g != "" && name == "Grep" {
			c.Paths = append(c.Paths, g) // Grep reads the files its glob names, such as .env
		}
	case "Write":
		c.Kind = guard.KindWrite
		path("file_path")
	case "Edit", "MultiEdit", "NotebookEdit":
		c.Kind = guard.KindPatch
		path("file_path", "notebook_path")
	case "WebFetch", "WebSearch":
		c.Kind, c.Command = guard.KindFetch, firstStr(in, "url", "query")
	case "CronCreate", "ScheduleWakeup":
		// The prompt starts a turn later, when nobody may be there.
		c.Kind, c.Command = guard.KindSchedule, clip(firstStr(in, "prompt", "reason"), 300)
	case "RemoteTrigger":
		// A trigger runs a session elsewhere; looking at the triggers there are changes nothing.
		if a := str(in, "action"); a != "list" && a != "get" {
			c.Kind, c.Command = guard.KindSchedule, clip(strings.TrimSpace(name+" "+a), 300)
		}
	case "SendMessage":
		c.Kind = guard.KindSession
	}
	return c
}

type claudeSpecific struct {
	HookEventName            string `json:"hookEventName"`
	PermissionDecision       string `json:"permissionDecision,omitempty"`
	PermissionDecisionReason string `json:"permissionDecisionReason,omitempty"`
	AdditionalContext        string `json:"additionalContext,omitempty"`
}

func (claudeCode) Render(ev *Event, out Output) Reply {
	s := claudeSpecific{HookEventName: claudeNative[ev.Event]}
	switch ev.Event {
	case PreTool:
		d := out.Decision
		if d == nil {
			return claudeCode{}.Fail(ev.Event, "no decision")
		}
		switch d.Decision {
		case guard.Deny, guard.Ask:
			// Allow is never sent: it would skip the tool's own permission prompts. Silence keeps them.
			s.PermissionDecision, s.PermissionDecisionReason = d.Decision, Text(d)
		}
		if len(d.Warnings) > 0 {
			s.AdditionalContext = "AgentReady: " + strings.Join(d.Warnings, "; ")
		}
		if out.Context != "" {
			s.AdditionalContext = strings.TrimSpace(s.AdditionalContext + "\n" + out.Context)
		}
	case UserPrompt, SessionStart:
		if ev.Event == UserPrompt && out.Answer != "" {
			return answerClaude(out, "block", claudeNative[UserPrompt])
		}
		s.AdditionalContext = out.Context
	case Stop:
		// "block" keeps the agent working, with the reason as what to do next.
		if out.Feedback == "" {
			return Reply{}
		}
		return Reply{Stdout: mustJSON(map[string]any{"decision": "block", "reason": out.Feedback})}
	case ConfigChange:
		if d := out.Decision; d != nil && d.Decision == guard.Deny {
			return Reply{Stdout: mustJSON(map[string]any{"decision": "block", "reason": Text(d), "systemMessage": Text(d)})}
		}
		return Reply{}
	case InstructionsLoaded:
		if out.Warning == "" {
			return Reply{}
		}
		return Reply{Stdout: mustJSON(map[string]any{"systemMessage": out.Warning})}
	default:
		// PostToolUse, Stop, PreCompact and SessionEnd take no context here; the orientation comes back with the
		// SessionStart that follows a compaction (source "compact").
		return Reply{}
	}
	if s.PermissionDecision == "" && s.AdditionalContext == "" {
		return Reply{}
	}
	return Reply{Stdout: mustJSON(map[string]any{"hookSpecificOutput": s})}
}

// Fail blocks a pre-tool call with exit code 2 and the reason on standard error: Claude Code blocks on that code
// whatever the output says.
func (claudeCode) Fail(event, reason string) Reply {
	if event != PreTool {
		return Reply{}
	}
	return Reply{Stderr: Text(failDecision(reason)), Exit: 2}
}

// cursor translates Cursor's hooks.json events (beforeShellExecution, beforeReadFile, preToolUse,
// beforeSubmitPrompt, sessionStart, afterShellExecution, afterFileEdit, stop, preCompact, sessionEnd), checked
// against its hooks documentation in December 2026. Cursor's hooks are best effort (IMP-12).
type cursor struct{}

var cursorEvents = map[string][]string{
	PreTool:      {"beforeShellExecution", "beforeReadFile", "beforeMCPExecution", "preToolUse"},
	UserPrompt:   {"beforeSubmitPrompt"},
	SessionStart: {"sessionStart"},
	PostTool:     {"afterShellExecution", "afterFileEdit", "afterMCPExecution", "postToolUse"},
	Stop:         {"stop"},
	PreCompact:   {"preCompact"},
	SessionEnd:   {"sessionEnd"},
}

func (cursor) Parse(event string, payload []byte) (*Event, error) {
	if err := checkEvent(event); err != nil {
		return nil, err
	}
	m, err := object(payload)
	if err != nil {
		return nil, err
	}
	ev := &Event{Tool: "cursor", Event: event, Native: str(m, "hook_event_name"), Session: firstStr(m, "conversation_id", "session_id"), Cwd: str(m, "cwd")}
	if ev.Cwd == "" {
		if roots, ok := m["workspace_roots"].([]any); ok && len(roots) > 0 {
			ev.Cwd, _ = roots[0].(string)
		}
	}
	if len(cursorEvents[event]) == 0 {
		return nil, fmt.Errorf("the %s event has no Cursor hook", event)
	}
	native := ev.Native
	if native == "" {
		native = cursorEvents[event][0]
	}
	if !contains(cursorEvents[event], native) {
		return nil, fmt.Errorf("the payload is a %s event, not %s", native, event)
	}
	ev.Native = native
	switch native {
	case "beforeSubmitPrompt":
		p := str(m, "prompt")
		ev.Prompt = &p
	case "beforeShellExecution", "afterShellExecution":
		ev.Call = &guard.Call{Kind: guard.KindShell, Name: "Shell", Command: str(m, "command")}
		ev.Exit = intOf(m, "exit_code")
	case "beforeReadFile":
		ev.Call = &guard.Call{Kind: guard.KindRead, Name: "Read", Paths: nonEmpty(str(m, "file_path"))}
	case "afterFileEdit":
		ev.Call = &guard.Call{Kind: guard.KindPatch, Name: "Edit", Paths: nonEmpty(str(m, "file_path"))}
	case "beforeMCPExecution", "afterMCPExecution":
		// Cursor names the server by how it starts: its URL or its command.
		ev.Call = &guard.Call{Kind: guard.KindOther, Name: "MCP:" + str(m, "tool_name"), Command: firstStr(m, "url", "command")}
	case "preToolUse", "postToolUse":
		c := cursorTool(str(m, "tool_name"), sub(m, "tool_input"))
		ev.Call = &c
	}
	if c := ev.Call; c != nil {
		c.Tool, c.Cwd = "cursor", ev.Cwd
		if event == PreTool && c.Kind == guard.KindShell && strings.TrimSpace(c.Command) == "" {
			return nil, fmt.Errorf("a shell call without a command")
		}
	}
	return ev, nil
}

func cursorTool(name string, in map[string]any) guard.Call {
	c := guard.Call{Name: name, Kind: guard.KindOther}
	p := nonEmpty(firstStr(in, "file_path", "path", "target_file"))
	switch name {
	case "Shell":
		c.Kind, c.Command = guard.KindShell, str(in, "command")
	case "Read", "Grep":
		c.Kind, c.Paths = guard.KindRead, p
	case "Write", "Edit":
		c.Kind, c.Paths = guard.KindPatch, p
	case "Delete":
		c.Kind, c.Deletes = guard.KindPatch, p
	}
	return c
}

// joinDir is the folder a call runs in: the session's folder, or the folder the call names, relative to it.
func joinDir(cwd, dir string) string {
	switch {
	case dir == "":
		return cwd
	case filepath.IsAbs(dir) || strings.HasPrefix(dir, "/") || strings.HasPrefix(dir, `\`) || len(dir) > 1 && dir[1] == ':' || cwd == "":
		return dir
	}
	return filepath.Join(cwd, dir)
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

func contains(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

type cursorPermission struct {
	Permission   string `json:"permission"`
	UserMessage  string `json:"user_message,omitempty"`
	AgentMessage string `json:"agent_message,omitempty"`
}

func (cursor) Render(ev *Event, out Output) Reply {
	switch ev.Event {
	case PreTool:
		d := out.Decision
		if d == nil {
			return cursor{}.Fail(ev.Event, "no decision")
		}
		p := cursorPermission{Permission: d.Decision}
		// Only shell and MCP calls honour "ask"; elsewhere Cursor accepts it without enforcing it, so it denies.
		if d.Decision == guard.Ask && ev.Native != "beforeShellExecution" && ev.Native != "beforeMCPExecution" {
			p.Permission = guard.Deny
		}
		if p.Permission != guard.Allow {
			p.UserMessage, p.AgentMessage = Text(d), Text(d)
		} else if len(d.Warnings) > 0 {
			p.AgentMessage = "AgentReady: " + strings.Join(d.Warnings, "; ")
		}
		// A permission hook must always answer: empty output blocks the call.
		return Reply{Stdout: mustJSON(p)}
	case UserPrompt:
		if out.Answer == "" {
			return Reply{Stdout: mustJSON(map[string]any{"continue": true})}
		}
		text := out.Answer
		if out.Context != "" { // Cursor's hook cannot hand the agent a note with the message
			text += "\nTell the agent to go on."
		}
		return Reply{Stdout: mustJSON(map[string]any{"continue": false, "user_message": text})}
	case SessionStart:
		if out.Context == "" {
			return Reply{Stdout: []byte("{}\n")}
		}
		return Reply{Stdout: mustJSON(map[string]any{"additional_context": out.Context})}
	case Stop:
		// A follow-up message starts the agent's next turn.
		if out.Feedback != "" {
			return Reply{Stdout: mustJSON(map[string]any{"followup_message": out.Feedback})}
		}
	}
	return Reply{Stdout: []byte("{}\n")}
}

func (cursor) Fail(event, reason string) Reply {
	switch event {
	case PreTool:
		t := Text(failDecision(reason))
		return Reply{Stdout: mustJSON(cursorPermission{Permission: guard.Deny, UserMessage: t, AgentMessage: t}), Stderr: t, Exit: 2}
	case UserPrompt:
		return Reply{Stdout: mustJSON(map[string]any{"continue": true})}
	}
	return Reply{Stdout: []byte("{}\n")}
}
