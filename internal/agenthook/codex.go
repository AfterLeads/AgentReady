package agenthook

import (
	"strings"

	"github.com/afterleads/agentready/internal/guard"
)

// codex translates Codex CLI's hooks (.codex/hooks.json), which take Claude Code's payload and answer shapes:
// PreToolUse, UserPromptSubmit, SessionStart, PostToolUse, Stop, PreCompact and SessionEnd, checked against its hooks
// reference in December 2026. Two differences matter: a PreToolUse hook can only deny (there is no "ask"), and a Stop
// hook that exits 0 must print JSON.
type codex struct{}

func (codex) Parse(event string, payload []byte) (*Event, error) {
	// Codex does not say which agent makes a call.
	return parseClaudeLike("codex", event, payload, codexCall, false)
}

// codexCall maps one Codex tool to a normalised call: the shell (Bash, also exec_command), apply_patch whose input is
// the patch text, and everything else (MCP tools as mcp__server__tool) as other.
func codexCall(name string, in map[string]any) guard.Call {
	c := guard.Call{Name: name, Kind: guard.KindOther}
	switch name {
	case "Bash", "shell", "exec_command", "local_shell":
		c.Kind, c.Command, c.Dialect = guard.KindShell, shellCommand(in), guard.POSIX
	case "apply_patch":
		c.Kind = guard.KindPatch
		c.Paths, c.Deletes = patchFiles(firstStr(in, "command", "input", "patch"))
	case "web_search", "WebSearch", "WebFetch":
		c.Kind, c.Command = guard.KindFetch, firstStr(in, "url", "query")
	}
	return c
}

// shellCommand reads a shell call's command, given as a string or as an argument list.
func shellCommand(in map[string]any) string {
	if s := str(in, "command"); s != "" {
		return s
	}
	if xs, ok := in["command"].([]any); ok {
		parts := make([]string, 0, len(xs))
		for _, x := range xs {
			if s, ok := x.(string); ok {
				parts = append(parts, s)
			}
		}
		// ["bash", "-lc", "<script>"] runs the script: the script is the command.
		if len(parts) == 3 && (parts[1] == "-lc" || parts[1] == "-c") {
			return parts[2]
		}
		return strings.Join(parts, " ")
	}
	return ""
}

// patchFiles lists the files an apply_patch envelope changes and the ones it deletes.
func patchFiles(patch string) (changed, deleted []string) {
	for _, line := range strings.Split(patch, "\n") {
		line = strings.TrimRight(line, "\r")
		for _, p := range []string{"*** Add File: ", "*** Update File: ", "*** Move to: "} {
			if f, ok := strings.CutPrefix(line, p); ok && strings.TrimSpace(f) != "" {
				changed = append(changed, strings.TrimSpace(f))
			}
		}
		if f, ok := strings.CutPrefix(line, "*** Delete File: "); ok && strings.TrimSpace(f) != "" {
			deleted = append(deleted, strings.TrimSpace(f))
		}
	}
	return changed, deleted
}

func (codex) Render(ev *Event, out Output) Reply {
	s := claudeSpecific{HookEventName: claudeNative[ev.Event]}
	switch ev.Event {
	case PreTool:
		d := out.Decision
		if d == nil {
			return codex{}.Fail(ev.Event, "no decision")
		}
		// Codex has no "ask" for a tool call, so a call that needs a person is denied with the reason; allow is
		// never sent, which keeps Codex's own approval policy in force.
		if d.Decision == guard.Deny || d.Decision == guard.Ask {
			s.PermissionDecision, s.PermissionDecisionReason = guard.Deny, Text(d)
			return Reply{Stdout: mustJSON(map[string]any{"hookSpecificOutput": s})}
		}
		return Reply{}
	case UserPrompt, SessionStart:
		if out.Context == "" {
			return Reply{}
		}
		s.AdditionalContext = out.Context
		return Reply{Stdout: mustJSON(map[string]any{"hookSpecificOutput": s})}
	case Stop:
		if out.Feedback != "" {
			return Reply{Stdout: mustJSON(map[string]any{"decision": "block", "reason": out.Feedback})}
		}
		return Reply{Stdout: []byte("{}\n")}
	}
	return Reply{}
}

// Fail blocks a pre-tool call with exit code 2 and the reason on standard error, as Codex documents; a Stop answer
// stays valid JSON.
func (codex) Fail(event, reason string) Reply {
	switch event {
	case PreTool:
		return Reply{Stderr: Text(failDecision(reason)), Exit: 2}
	case Stop:
		return Reply{Stdout: []byte("{}\n")}
	}
	return Reply{}
}
