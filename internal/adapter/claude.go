package adapter

import (
	"encoding/json"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/chatcmd"
	"github.com/afterleads/agentready/internal/guard"
)

// claudeHookEvents are the Claude Code hook events the adapter wires, with their normalised event and matcher.
// PostToolUse fires for shell calls only: the engine observes shell commands and nothing else. Stop may run the stop
// gates, so it gets a longer timeout (seconds). ConfigChange fires for the project's own settings files, the ones an
// adapter writes.
var claudeHookEvents = []struct {
	native, event, matcher string
	timeout                int
}{
	{"PreToolUse", "pre-tool", "*", 0},
	{"UserPromptSubmit", "user-prompt", "", 0},
	{"SessionStart", "session-start", "", 0},
	{"PostToolUse", "post-tool", "Bash|PowerShell", 0},
	{"Stop", "stop", "", 600},
	{"PreCompact", "pre-compact", "", 0},
	{"SessionEnd", "session-end", "", 0},
	{"ConfigChange", "config-change", "project_settings|local_settings", 0},
	{"InstructionsLoaded", "instructions-loaded", "", 0},
}

// HookCommand is the command a tool's hook runs: the engine by its absolute path, never through the search path.
// failClosed turns a failure to start the engine into a block (exit code 2).
func HookCommand(engine, tool, event string, failClosed bool) string {
	c := `"` + path.Clean(strings.ReplaceAll(engine, `\`, "/")) + `" hook agent --tool ` + tool + ` --event ` + event
	if failClosed {
		c += " || exit 2"
	}
	return c
}

// flagWord is an option or refspec a declarative rule can name: letters, digits and - : + = . _, with at most a
// final wildcard.
var flagWord = regexp.MustCompile(`^[-:+=._A-Za-z0-9]+\*?$`)

func allFlags(xs []string) bool {
	for _, x := range xs {
		if !flagWord.MatchString(x) {
			return false
		}
	}
	return true
}

// simpleWord is a program or subcommand word a Claude Code permission rule can name literally.
var simpleWord = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*( [a-z0-9][a-z0-9._-]*)*$`)

// policyRule is one deny rule a tool can enforce without the hook, in a tool-neutral form: kind "shell" with a
// command prefix that may hold a wildcard ("git push", "git push * --force"), "read" with a secret file name (".env"), or "edit" with a vault path ("state/**").
type policyRule struct{ kind, pattern string }

// policyRules picks from the guard policy what tools can enforce declaratively: deny rules that name
// programs, subcommands and plain options, secret files that have no allowed variant, and the engine's own vault paths.
func policyRules(rules *guard.Rules) []policyRule {
	seen := map[policyRule]bool{}
	var out []policyRule
	add := func(kind, pattern string) {
		r := policyRule{kind, pattern}
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	if rules != nil {
		for _, r := range rules.List {
			m := r.Match
			// A rule with "none" exceptions is taken without them: the declarative rule is stricter than the guard
			// (a dry run is denied too), never looser.
			// A rule of an opt-in pack applies only where the project turned the pack on, and the agent-bypass rules
			// name many programs times many options; the hook enforces both, without hundreds of settings rules.
			if r.Decision != "deny" || r.Pack != "" || r.Category == "agent-bypass" || len(m.Program) == 0 || len(m.All)+len(m.Env)+len(m.FedBy)+len(m.Code)+len(m.Dialect) > 0 ||
				m.When != "" || m.MinPos > 0 || m.MaxPos > 0 || (len(m.None) > 0 && len(m.Any) == 0) || !allFlags(m.Any) {
				continue
			}
			subs := m.Sub
			if len(subs) == 0 {
				subs = []string{""}
			}
			for _, p := range m.Program {
				for _, s := range subs {
					cmd := strings.TrimSpace(p + " " + s)
					if !simpleWord.MatchString(cmd) {
						continue
					}
					if len(m.Any) == 0 {
						add("shell", cmd)
					}
					for _, f := range m.Any { // the flag first, or anywhere after other arguments
						add("shell", cmd+" "+f)
						add("shell", cmd+" * "+f)
					}
				}
			}
		}
	}
	names, exceptions := guard.SecretNames()
	for _, n := range names {
		if strings.HasSuffix(n, "*") || anyGlob(n, exceptions) {
			continue // a broader pattern would also deny an allowed file such as .env.example or a .pub key
		}
		add("read", n)
	}
	for _, p := range guard.EngineOwned() {
		switch p {
		case ".git/**":
			continue // the vault's history: file tools do not reach it, and the guard denies it
		case "kit/**":
			for _, k := range []string{"kit/skills/**", "kit/agents/**", "kit/adapters.json"} {
				add("edit", k) // kit/overrides/ stays editable
			}
			continue
		}
		add("edit", p)
	}
	return out
}

// ClaudePermissions renders the Claude Code deny rules from the guard policy: Bash(<program> <sub> *),
// Read(**/<name>) and Edit(./<vault>/<path>). The hook stays the primary guard: these rules hold even when the hook
// is not called.
func ClaudePermissions(rules *guard.Rules, vaultDir string) []string {
	var out []string
	for _, r := range policyRules(rules) {
		switch r.kind {
		case "shell":
			out = append(out, "Bash("+r.pattern+" *)")
		case "read":
			out = append(out, "Read(**/"+r.pattern+")")
		case "edit":
			out = append(out, "Edit(./"+vaultDir+"/"+r.pattern+")")
		}
	}
	return out
}

func anyGlob(pattern string, names []string) bool {
	for _, n := range names {
		if ok, _ := path.Match(pattern, n); ok {
			return true
		}
	}
	return false
}

// ClaudeSettings is the fragment of .claude/settings.local.json the adapter owns, with its keys in a readable
// order: the hooks in the order of a session.
func ClaudeSettings(in Input) []byte {
	hooks := &node{kind: 'o'}
	for _, h := range claudeHookEvents {
		group := &node{kind: 'o'}
		if h.matcher != "" {
			group.set("matcher", jsonString(h.matcher))
		}
		cmd := &node{kind: 'o'}
		cmd.set("type", jsonString("command"))
		cmd.set("command", jsonString(HookCommand(in.Engine, ToolClaude, h.event, h.event == "pre-tool")))
		if h.timeout > 0 {
			cmd.set("timeout", &node{kind: 's', raw: []byte(strconv.Itoa(h.timeout))})
		}
		group.set("hooks", &node{kind: 'a', arr: []*node{cmd}})
		hooks.set(h.native, &node{kind: 'a', arr: []*node{group}})
	}
	deny := &node{kind: 'a', arr: []*node{}}
	for _, r := range ClaudePermissions(in.Rules, in.VaultDir) {
		deny.arr = append(deny.arr, jsonString(r))
	}
	env, perms, root := &node{kind: 'o'}, &node{kind: 'o'}, &node{kind: 'o'}
	env.set("AGENTREADY_AGENT", jsonString(ToolClaude))
	perms.set("deny", deny)
	root.set("env", env)
	root.set("permissions", perms)
	root.set("hooks", hooks)
	return root.bytes()
}

func jsonString(s string) *node {
	b, _ := json.Marshal(s)
	return &node{kind: 's', raw: b}
}

// claudeSkill adapts a canonical skill file to Claude Code: the review skill runs forked in the reviewer subagent.
func claudeSkill(p string, data []byte) []byte {
	if !strings.HasSuffix(p, "/agentready-review/SKILL.md") {
		return data
	}
	s := string(data)
	nl := strings.Index(s[4:], "\n---") // end of the frontmatter, after the opening "---\n"
	if !strings.HasPrefix(s, "---\n") || nl < 0 {
		return data
	}
	end := nl + 4
	return []byte(s[:end] + "\ncontext: fork\nagent: agentready-reviewer" + s[end:])
}

// ClaudeRules is .claude/rules/agentready.md: the pointer and the constitution.
func ClaudeRules(in Input) []byte {
	var b strings.Builder
	b.WriteString("# AgentReady\n<!-- written by AgentReady; 'agentready adapter update' rewrites it -->\n\n")
	b.WriteString(PointerLines(in.VaultDir))
	if len(in.Constitution) > 0 {
		b.WriteString("\n## Rules that are enforced\n\n")
		for _, l := range in.Constitution {
			b.WriteString(l + "\n")
		}
	}
	return []byte(b.String())
}

func init() {
	Register(&Tool{Name: ToolClaude, Summary: "Claude Code (rules file, skills, subagents, hooks and deny rules in .claude/)",
		Matrix: []string{"active", "active", "rules file", "native", "subagent", "hook", "yes", "yes", "yes", "hook", "hooks"},
		Files: func(in Input) ([]File, error) {
			files, err := SkillFiles(in, ".claude/skills")
			if err != nil {
				return nil, err
			}
			for i := range files {
				files[i].Data = claudeSkill(files[i].Path, files[i].Data)
			}
			for _, c := range chatcmd.Commands {
				files = append(files, File{Path: ".claude/commands/" + c.Full() + ".md", Data: claudeChatCommand(c), Mode: ModeWhole})
			}
			k, _ := Load(in.Kit)
			roles := append([]*Role{}, k.Roles...)
			sort.Slice(roles, func(i, j int) bool { return roles[i].Name < roles[j].Name })
			for _, r := range roles {
				if b, ok := RenderRole(r, ToolClaude, in.Roles); ok {
					files = append(files, File{Path: RolePath(ToolClaude, r), Data: b, Mode: ModeWhole})
				}
			}
			files = append(files,
				File{Path: ".claude/rules/agentready.md", Data: ClaudeRules(in), Mode: ModeWhole},
				File{Path: ".claude/settings.local.json", Data: ClaudeSettings(in), Mode: ModeJSON})
			return files, nil
		}})
}
