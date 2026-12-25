package adapter

import (
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/chatcmd"
)

// cursorHookEvents are the Cursor hooks the adapter wires, with their normalised event, the tool matcher
// for preToolUse and whether a failure blocks (failClosed). Shell, MCP and file reads have their own permission
// hooks; preToolUse adds file writes and deletes, which have none. Cursor's hooks are best effort (IMP-12).
var cursorHookEvents = []struct {
	native, event, matcher string
	failClosed             bool
}{
	{"sessionStart", "session-start", "", false},
	{"beforeSubmitPrompt", "user-prompt", "", false},
	{"beforeShellExecution", "pre-tool", "", true},
	{"beforeMCPExecution", "pre-tool", "", true},
	{"beforeReadFile", "pre-tool", "", true},
	{"preToolUse", "pre-tool", "Write|Delete", true},
	{"afterShellExecution", "post-tool", "", false},
	{"stop", "stop", "", false},
	{"preCompact", "pre-compact", "", false},
	{"sessionEnd", "session-end", "", false},
}

// CursorHooks is the part of .cursor/hooks.json the adapter owns. Project hooks run from the project root.
func CursorHooks(in Input) []byte {
	hooks := &node{kind: 'o'}
	for _, h := range cursorHookEvents {
		cmd := &node{kind: 'o'}
		cmd.set("command", jsonString(HookCommand(in.Engine, ToolCursor, h.event, h.failClosed)))
		if h.matcher != "" {
			cmd.set("matcher", jsonString(h.matcher))
		}
		if h.failClosed {
			cmd.set("failClosed", &node{kind: 's', raw: []byte("true")})
		}
		hooks.set(h.native, &node{kind: 'a', arr: []*node{cmd}})
	}
	root := &node{kind: 'o'}
	root.set("version", &node{kind: 's', raw: []byte("1")})
	root.set("hooks", hooks)
	return root.bytes()
}

// CursorRules is the always-applied project rule: the pointer and the enforced rules.
func CursorRules(in Input) []byte {
	var b strings.Builder
	b.WriteString("---\ndescription: AgentReady workflow and the rules it enforces\nalwaysApply: true\n---\n")
	b.Write(ClaudeRules(in))
	return []byte(b.String())
}

// cursorCommand is a slash command whose text is the prompt: it loads the matching skill.
func cursorCommand(s *Skill) []byte {
	return []byte("# " + s.Name + "\n\n" + firstSentence(s.Description) + "\n\nLoad the skill `" + s.Name + "` and follow it.\n")
}

func init() {
	Register(&Tool{Name: ToolCursor, Summary: "Cursor (rule, skills, subagents, commands and hooks in .cursor/)",
		Matrix: []string{"active", "active", "rules file", "native + commands", "subagent", "hook, best effort", "—", "best effort", "best effort", "hook, best effort", "best effort"},
		Files: func(in Input) ([]File, error) {
			files, err := SkillFiles(in, ".cursor/skills")
			if err != nil {
				return nil, err
			}
			k, _ := Load(in.Kit)
			for _, name := range SkillNames {
				if s := k.Skill(name); s != nil {
					files = append(files, File{Path: ".cursor/commands/" + name + ".md", Data: cursorCommand(s), Mode: ModeWhole})
				}
			}
			for _, c := range chatcmd.Commands {
				files = append(files, File{Path: ".cursor/commands/" + c.Full() + ".md", Data: cursorChatCommand(c), Mode: ModeWhole})
			}
			roles := append([]*Role{}, k.Roles...)
			sort.Slice(roles, func(i, j int) bool { return roles[i].Name < roles[j].Name })
			for _, r := range roles {
				if b, ok := RenderRole(r, ToolCursor, in.Roles); ok {
					files = append(files, File{Path: RolePath(ToolCursor, r), Data: b, Mode: ModeWhole})
				}
			}
			files = append(files,
				File{Path: ".cursor/rules/agentready.mdc", Data: CursorRules(in), Mode: ModeWhole},
				File{Path: ".cursor/hooks.json", Data: CursorHooks(in), Mode: ModeJSON})
			return files, nil
		}})
}
