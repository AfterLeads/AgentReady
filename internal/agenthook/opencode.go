package agenthook

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/afterleads/agentready/internal/guard"
)

// openCode translates the calls of the AgentReady plugin for OpenCode (.opencode/plugins/agentready.ts). OpenCode
// has no command hooks: the plugin runs inside OpenCode and sends each event as one JSON object,
//
//	{"tool": "bash", "args": {...}, "cwd": "...", "session_id": "...", "agent_name": "build", "prompt": "...", "source": "startup"}
//
// with OpenCode's own tool name and arguments (checked against OpenCode 1.x and 2.6 in December 2026: 2.x names a
// file "path" where 1.x says "filePath", and gives a shell call a "workdir"). The
// answer is {"decision","reason","alternative","rule","context"}; a stop answer whose gates failed is
// {"decision":"feedback","reason":...}, which the plugin gives the agent as its next message.
type openCode struct{}

func (openCode) Parse(event string, payload []byte) (*Event, error) {
	if err := checkEvent(event); err != nil {
		return nil, err
	}
	m, err := object(payload)
	if err != nil {
		return nil, err
	}
	ev := &Event{Tool: "opencode", Event: event, Session: str(m, "session_id"), Cwd: str(m, "cwd"), Source: str(m, "source"),
		Agent: guard.Agent{Type: firstStr(m, "agent_name", "agent")}}
	if ev.Agent.Type == "opencode" {
		ev.Agent.Type = "" // the plugin's own name, not an agent's
	}
	switch event {
	case UserPrompt:
		p := str(m, "prompt")
		ev.Prompt = &p
	case PreTool, PostTool:
		name := str(m, "tool")
		if name == "" {
			return nil, fmt.Errorf("the payload has no tool")
		}
		c := openCodeCall(name, sub(m, "args"))
		// OpenCode names the agent of every call it hands a plugin; a call without one is the session's.
		c.Tool, c.Cwd, c.Agent, c.Attested = "opencode", ev.Cwd, ev.Agent, ev.Agent.Type != ""
		if wd := str(sub(m, "args"), "workdir"); wd != "" && c.Kind == guard.KindShell {
			// OpenCode 2.x runs a shell call in its workdir: relative paths in the command are relative to it.
			if !filepath.IsAbs(wd) && ev.Cwd != "" {
				wd = filepath.Join(ev.Cwd, wd)
			}
			c.Cwd = wd
		}
		if c.Kind == guard.KindShell && strings.TrimSpace(c.Command) == "" {
			return nil, fmt.Errorf("a %s call without a command", name)
		}
		if c.Kind == guard.KindPatch && len(c.Paths)+len(c.Deletes) == 0 {
			return nil, fmt.Errorf("a %s call that names no file", name)
		}
		ev.Call = &c
		ev.Exit = intOf(m, "exit_code")
	}
	return ev, nil
}

// openCodeCall maps one OpenCode tool to a normalised call. The shell's dialect is left to the engine (the
// platform's own shell), because OpenCode runs bash on one machine and PowerShell on another.
func openCodeCall(name string, in map[string]any) guard.Call {
	c := guard.Call{Name: name, Kind: guard.KindOther}
	path := func(keys ...string) {
		if p := firstStr(in, keys...); p != "" {
			c.Paths = []string{p}
		}
	}
	switch strings.ToLower(name) {
	case "bash", "shell":
		c.Kind, c.Command = guard.KindShell, shellCommand(in)
	case "read":
		c.Kind = guard.KindRead
		path("filePath", "file_path", "path")
	case "glob", "grep", "list", "ls":
		c.Kind = guard.KindRead
		path("path")
	case "write":
		c.Kind = guard.KindWrite
		path("filePath", "file_path", "path")
	case "edit", "multiedit":
		c.Kind = guard.KindPatch
		path("filePath", "file_path", "path")
	case "patch", "apply_patch":
		c.Kind = guard.KindPatch
		c.Paths, c.Deletes = patchFiles(firstStr(in, "patchText", "patch", "input"))
	case "webfetch", "websearch", "codesearch":
		c.Kind, c.Command = guard.KindFetch, firstStr(in, "url", "query")
	}
	return c
}

func (openCode) Render(ev *Event, out Output) Reply {
	a := jsonAnswer{Context: out.Context}
	switch ev.Event {
	case PreTool:
		d := out.Decision
		if d == nil {
			return openCode{}.Fail(ev.Event, "no decision")
		}
		// The plugin reads an empty answer as allow; it is written out so the plugin never has to guess.
		a.Decision, a.Rule, a.Reason, a.Alternative = d.Decision, d.Rule, d.Reason, d.Alternative
		if d.Decision == guard.Allow && len(d.Warnings) > 0 {
			a.Context = strings.TrimSpace("AgentReady: " + strings.Join(d.Warnings, "; ") + "\n" + a.Context)
		}
	case Stop:
		if out.Feedback != "" {
			a.Decision, a.Reason = Feedback, out.Feedback
		}
	}
	if a == (jsonAnswer{}) {
		return Reply{}
	}
	return Reply{Stdout: mustJSON(a)}
}

// Fail denies a pre-tool call (the plugin blocks on it, and on exit code 2 too) and answers nothing otherwise.
func (openCode) Fail(event, reason string) Reply {
	return jsonTool{}.Fail(event, reason)
}
