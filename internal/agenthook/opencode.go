package agenthook

import (
	"fmt"
	"os"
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
// {"decision":"feedback","reason":...}, which the plugin gives the agent as its next message. A chat command that the
// person ran comes with "command": true and is answered {"decision":"answered","reason":...}, which the plugin shows.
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
		ev.Command, _ = m["command"].(bool)
		switch why := str(m, "not_person"); {
		case why != "":
			ev.NotPerson = why
		case !ev.Command:
			// Any program with the password of OpenCode's service can send a session text, and a command file can expand to
			// it, so text alone is not a person's decision; the plugin's own command is.
			ev.NotPerson = "OpenCode counts a decision only when you run it as a command, such as /agentready-approve AR-APR-0001"
		}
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
			c.Cwd = joinDir(ev.Cwd, wd)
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
	// OpenCode 2.x Code Mode names the tools a script calls by namespace and tool, such as opencode_session_move.
	switch strings.ReplaceAll(strings.ToLower(name), ".", "_") {
	case "execute":
		// A Code Mode script: its fetch reaches the network, and each tool it calls comes through the plugin on its own.
		c.Kind, c.Command = guard.KindFetch, clip(firstStr(in, "code"), 300)
	case "opencode_session_move", "opencode_session_create":
		// A session in another folder loads that folder's plugins, not this project's.
		c.Kind = guard.KindSession
		if d := firstStr(in, "directory"); d != "" {
			c.Paths = []string{homePath(d)}
		} else if !strings.HasSuffix(strings.ToLower(name), "move") {
			c.Kind = guard.KindOther // a new session in the same folder
		}
	case "opencode_session_prompt":
		c.Kind = guard.KindSession
	case "opencode_worktree_remove":
		c.Kind = guard.KindPatch
		if d := firstStr(in, "directory"); d != "" {
			c.Deletes = []string{homePath(d)}
		}
	case "automation_create", "automation_update", "automation_resume":
		// An automation runs later on its own: a shell command or script there does not pass the plugin.
		c.Kind = guard.KindSchedule
		act := sub(in, "action")
		c.Command = clip(strings.TrimSpace(str(act, "type")+" "+firstStr(act, "command", "code", "prompt")), 300)
	case "bash", "shell":
		c.Kind, c.Command = guard.KindShell, shellCommand(in)
	case "read":
		c.Kind = guard.KindRead
		path("filePath", "file_path", "path")
	case "glob", "grep", "list", "ls":
		c.Kind = guard.KindRead
		path("path")
		if g := str(in, "include"); g != "" && strings.EqualFold(name, "grep") {
			c.Paths = append(c.Paths, g) // grep reads the files its include pattern names, such as .env
		}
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
	case UserPrompt:
		if out.Answer != "" {
			a.Decision, a.Reason = Answered, out.Answer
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

// homePath expands a leading "~" as OpenCode does for a session's folder.
func homePath(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, `~\`) {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	return filepath.Join(home, p[1:])
}

// clip keeps a long argument short enough for a guard message.
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
