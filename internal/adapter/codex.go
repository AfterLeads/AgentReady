package adapter

import "sort"

// Codex CLI's optional parts: custom agents and hooks load only in a project Codex trusts, and each hook
// has to be reviewed in Codex before it runs, so they are written when the user asks for them.
const (
	CodexAgents = "agents"
	CodexHooks  = "hooks"
)

// codexHookEvents are the Codex hooks the adapter wires: Claude Code's event names and shape. PreToolUse has no
// matcher, so it sees every tool; PostToolUse sees shell calls only, the ones the engine observes. Stop may run the
// stop gates, so it gets a longer timeout.
var codexHookEvents = []struct{ native, event, matcher string }{
	{"PreToolUse", "pre-tool", ""},
	{"UserPromptSubmit", "user-prompt", ""},
	{"SessionStart", "session-start", ""},
	{"PostToolUse", "post-tool", "Bash"},
	{"Stop", "stop", ""},
	{"PreCompact", "pre-compact", ""},
	{"SessionEnd", "session-end", ""},
}

// CodexHooksJSON is the part of .codex/hooks.json the adapter owns.
func CodexHooksJSON(in Input) []byte {
	hooks := &node{kind: 'o'}
	for _, h := range codexHookEvents {
		group := &node{kind: 'o'}
		if h.matcher != "" {
			group.set("matcher", jsonString(h.matcher))
		}
		cmd := &node{kind: 'o'}
		cmd.set("type", jsonString("command"))
		cmd.set("command", jsonString(HookCommand(in.Engine, ToolCodex, h.event, h.event == "pre-tool")))
		if h.event == "stop" {
			cmd.set("timeout", &node{kind: 's', raw: []byte("600")}) // the stop gates may run builds and tests
		}
		group.set("hooks", &node{kind: 'a', arr: []*node{cmd}})
		hooks.set(h.native, &node{kind: 'a', arr: []*node{group}})
	}
	root := &node{kind: 'o'}
	root.set("hooks", hooks)
	return root.bytes()
}

// genericFiles are the files every AGENTS.md reader gets: the skills under .agents/skills/ and the pointer block.
func genericFiles(in Input) ([]File, error) {
	files, err := SkillFiles(in, ".agents/skills")
	if err != nil {
		return nil, err
	}
	if in.AgentsMD {
		files = append(files, File{Path: "AGENTS.md", Data: []byte(PointerLines(in.VaultDir)), Mode: ModeBlock})
	}
	return files, nil
}

func init() {
	Register(&Tool{Name: ToolCodex, Summary: "Codex CLI (AGENTS.md block and skills; custom agents and hooks in .codex/ with --with agents,hooks)",
		Matrix:     []string{"active", "active", "`AGENTS.md`", "native", "custom agent (with agents)", "hook (with hooks)", "—", "hook (with hooks)", "typed without the slash (with hooks)", "hook (with hooks), else first command", "hooks (with hooks)"},
		ChatOption: CodexHooks,
		Options: map[string]string{
			CodexAgents: "custom agents in .codex/agents/ (Codex loads them in a trusted project)",
			CodexHooks:  "hooks in .codex/hooks.json that send tool calls through the guard (trust each one in Codex with /hooks)",
		},
		Files: func(in Input) ([]File, error) {
			files, err := genericFiles(in)
			if err != nil {
				return nil, err
			}
			if in.With(CodexAgents) {
				k, _ := Load(in.Kit)
				roles := append([]*Role{}, k.Roles...)
				sort.Slice(roles, func(i, j int) bool { return roles[i].Name < roles[j].Name })
				for _, r := range roles {
					if b, ok := RenderRole(r, ToolCodex, in.Roles); ok {
						files = append(files, File{Path: RolePath(ToolCodex, r), Data: b, Mode: ModeWhole})
					}
				}
			}
			if in.With(CodexHooks) {
				files = append(files, File{Path: ".codex/hooks.json", Data: CodexHooksJSON(in), Mode: ModeJSON})
			}
			return files, nil
		}})
}
