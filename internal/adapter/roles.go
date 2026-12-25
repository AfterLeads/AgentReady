package adapter

import (
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/lazy"
)

// Tools an adapter renders agent roles for. "generic" is the canonical, tool-neutral file.
const (
	ToolGeneric  = "generic"
	ToolClaude   = "claude-code"
	ToolOpenCode = "opencode"
	ToolCursor   = "cursor"
	ToolCodex    = "codex"
)

// RoleTools lists the tools RenderRole supports, in order.
var RoleTools = []string{ToolGeneric, ToolClaude, ToolOpenCode, ToolCursor, ToolCodex}

// RoleOptions are the project settings that change a rendered role.
type RoleOptions struct {
	ReviewModel string   // review.model: the reviewer's model override; empty means the tool's default
	TestGlobs   []string // the test files the tester may write: tests.globs, or the built-in test patterns
	// OpenCodeMajor is the OpenCode version the agent files are for, as Input.OpenCodeMajor.
	OpenCodeMajor string
}

// ReadOnly reports whether a role may not change files (the reviewer and the explorer).
func (r *Role) ReadOnly() bool { return r.Name != "agentready-implementer" && !r.TestsOnly() }

// TestsOnly reports whether a role may write test files and nothing else (the tester).
func (r *Role) TestsOnly() bool { return r.Name == "agentready-tester" }

// Limited reports whether a role runs under an allowlist: the read-only roles and the tester.
func (r *Role) Limited() bool { return r.ReadOnly() || r.TestsOnly() }

func (o RoleOptions) testGlobs() []string {
	if len(o.TestGlobs) > 0 {
		return o.TestGlobs
	}
	return lazy.Rules{}.TestPatterns()
}

// readCommands are the shell commands every read-only role may run.
var readCommands = []string{"git log*", "git diff*", "git show*", "git status*", "git ls-files*", "git blame*",
	"agentready version*", "agentready status*", "agentready context*", "agentready help*", "agentready explain*"}

// reviewerCommands are the further commands the reviewer runs.
// A plan review runs the plan checks itself; they only read the plan (trace also refreshes its generated view).
var reviewerCommands = []string{"agentready session *", "agentready review *", "agentready verify*", "agentready run *",
	"agentready finding list*", "agentready lint*", "agentready trace*", "agentready plan check*", "agentready plan show*",
	"agentready plan diff*", "agentready spec check*", "agentready spec score*",
	// Lazy mode: the question hunt, sealed acceptance tests, and reading the verdict and the bar.
	"agentready interview status*", "agentready interview ask *", "agentready interview round*", "agentready tests seal *",
	"agentready feature status*", "agentready production bar*", "agentready lazy next*", "agentready mandate show*"}

// testerCommands are the further commands the tester runs: sealing its tests and running the hidden ones.
var testerCommands = []string{"agentready session *", "agentready tests seal *", "agentready tests run-sealed *",
	"agentready feature status*", "agentready plan show*", "agentready lazy next*", "agentready mandate show*"}

// oneCommand tells a read-only role how its allowlist matches: one command per call.
const oneCommand = "Run each command on its own: a command joined with a pipe, `&&`, `;` or a redirection is refused.\n"

// shellAllow returns the shell commands a read-only role may run, sorted.
func shellAllow(r *Role) []string {
	out := append([]string{}, readCommands...)
	switch r.Name {
	case "agentready-reviewer":
		out = append(out, reviewerCommands...)
	case "agentready-tester":
		out = append(out, testerCommands...)
	}
	sort.Strings(out)
	return out
}

// model returns the model a role is pinned to, or "" to inherit the tool's choice.
func (o RoleOptions) model(r *Role) string {
	if r.Name == "agentready-reviewer" {
		return strings.TrimSpace(o.ReviewModel)
	}
	return ""
}

// RolePath is where a tool reads a rendered role, relative to the project.
func RolePath(tool string, r *Role) string {
	switch tool {
	case ToolClaude:
		return ".claude/agents/" + r.Name + ".md"
	case ToolOpenCode:
		return ".opencode/agents/" + r.Name + ".md"
	case ToolCursor:
		return ".cursor/agents/" + r.Name + ".md"
	case ToolCodex:
		return ".codex/agents/" + r.Name + ".toml"
	}
	return ".agentready/kit/" + r.File
}

// RenderRole renders one canonical role for a tool: the reviewer and the explorer get read and
// search tools and read-only shell commands only, the reviewer preloads its review skill and takes review.model
// when it is set, and the implementer keeps every tool under the guard.
func RenderRole(r *Role, tool string, o RoleOptions) ([]byte, bool) {
	var b strings.Builder
	line := func(s ...string) { b.WriteString(strings.Join(s, "") + "\n") }
	desc := yamlString(r.Description)
	model := o.model(r)
	if tool == ToolCodex {
		return codexRole(r, model, o), true
	}
	switch tool {
	case ToolGeneric:
		line("---")
		line("name: ", r.Name)
		line("description: ", desc)
		line("tools: ", r.Tools)
		line("skill: ", r.Skill)
		if model != "" {
			line("model: ", yamlString(model))
		} else {
			line("model: ", yamlString(r.Model))
		}
		line("---")
	case ToolClaude:
		line("---")
		line("name: ", r.Name)
		line("description: ", desc)
		switch {
		case r.ReadOnly():
			line("tools: Read, Grep, Glob, Bash")
			line("disallowedTools: Edit, Write, NotebookEdit")
		case r.TestsOnly(): // the guard's hooks refuse a write to any file that is not a test
			line("tools: Read, Grep, Glob, Bash, Write, Edit")
			line("disallowedTools: NotebookEdit")
		}
		if r.Skill != "none" && r.Skill != "" {
			line("skills:")
			line("  - ", r.Skill)
		}
		if model != "" {
			line("model: ", yamlString(model))
		}
		line("---")
	case ToolOpenCode:
		line("---")
		line("description: ", desc)
		if r.Limited() {
			line("mode: subagent")
		} else {
			line("mode: all")
		}
		if model != "" {
			line("model: ", yamlString(model))
		}
		if r.Limited() {
			// the last matching rule wins: everything denied first, then what the role may do
			edit, shell := [][2]string{{"*", "deny"}}, [][2]string{{"*", "deny"}}
			if r.TestsOnly() {
				for _, g := range o.testGlobs() {
					edit = append(edit, [2]string{g, "allow"})
					if s := strings.TrimPrefix(g, "**/"); s != g {
						edit = append(edit, [2]string{s, "allow"})
					}
				}
			}
			for _, c := range shellAllow(r) {
				shell = append(shell, [2]string{c, "allow"})
			}
			if o.OpenCodeMajor == "1" {
				line("permission:")
				for _, p := range []struct {
					name  string
					rules [][2]string
				}{{"edit", edit}, {"bash", shell}} {
					line("  ", p.name, ":")
					for _, x := range p.rules {
						line("    ", yamlString(x[0]), ": ", x[1])
					}
				}
			} else {
				line("permissions:")
				rule := func(action string, rules [][2]string) {
					for _, x := range rules {
						line("  - action: ", action)
						line("    resource: ", yamlString(x[0]))
						line("    effect: ", x[1])
					}
				}
				rule("edit", edit)
				rule("shell", shell)
			}
		}
		line("---")
		if r.Skill != "none" && r.Skill != "" {
			line("Before anything else, load the skill `", r.Skill, "` and follow it.")
			line("")
		}
	case ToolCursor:
		line("---")
		line("name: ", r.Name)
		line("description: ", desc)
		if model != "" {
			line("model: ", yamlString(model))
		} else {
			line("model: inherit")
		}
		if r.ReadOnly() {
			line("readonly: true")
		}
		line("---")
		if r.Skill != "none" && r.Skill != "" {
			line("Before anything else, read the skill `", r.Skill, "` and follow it.")
			line("")
		}
	default:
		return nil, false
	}
	b.WriteString(strings.TrimLeft(r.Body, "\n"))
	if r.TestsOnly() && tool != ToolGeneric {
		b.WriteString("\nYou may create and edit test files only: " + strings.Join(quoteAll(o.testGlobs()), ", ") + ".\n")
	}
	if r.Limited() && tool != ToolGeneric {
		b.WriteString("\nShell commands you may run: " + strings.Join(quoteAll(shellAllow(r)), ", ") + ".\n")
		b.WriteString(oneCommand)
	}
	return []byte(b.String()), true
}

// codexRole renders a Codex custom agent (TOML: name, description, developer_instructions, model). Codex gives a
// custom agent the parent session's sandbox, so a read-only role is read-only by its instructions, and the guard's
// hooks still check every call it makes.
func codexRole(r *Role, model string, o RoleOptions) []byte {
	var in strings.Builder
	if r.Skill != "none" && r.Skill != "" {
		in.WriteString("Before anything else, read the skill `" + r.Skill + "` and follow it.\n\n")
	}
	in.WriteString(strings.TrimLeft(r.Body, "\n"))
	if r.TestsOnly() {
		in.WriteString("\nYou may create and edit test files only: " + strings.Join(quoteAll(o.testGlobs()), ", ") + "; never any other file.\n")
	}
	if r.ReadOnly() {
		in.WriteString("\nYou are read-only: never create, edit or delete a file.\n")
	}
	if r.Limited() {
		in.WriteString("Shell commands you may run: " + strings.Join(quoteAll(shellAllow(r)), ", ") + ".\n")
		in.WriteString(oneCommand)
	}
	var b strings.Builder
	b.WriteString("name = " + tomlString(r.Name) + "\n")
	b.WriteString("description = " + tomlString(r.Description) + "\n")
	if model != "" {
		b.WriteString("model = " + tomlString(model) + "\n")
	}
	b.WriteString("developer_instructions = " + tomlText(in.String()) + "\n")
	return []byte(b.String())
}

// tomlString is a TOML basic string.
func tomlString(s string) string {
	r := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n", "\r", "\\r", "\t", "\\t")
	return "\"" + r.Replace(s) + "\""
}

// tomlText is a TOML multi-line literal string when the text allows one, and a basic string otherwise.
func tomlText(s string) string {
	plain := !strings.Contains(s, "'''") && strings.IndexFunc(s, func(c rune) bool { return c < 0x20 && c != '\n' && c != '\t' || c == 0x7f }) < 0
	if plain {
		return "'''\n" + s + "'''"
	}
	return tomlString(s)
}

func quoteAll(xs []string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = "`" + strings.TrimSuffix(strings.TrimSuffix(x, "*"), " ") + "`"
	}
	return out
}

// yamlString quotes a scalar when plain YAML would misread it.
func yamlString(s string) string {
	if s == "" || strings.ContainsAny(s, ":#{}[],&*!|>'\"%@`") || strings.TrimSpace(s) != s {
		return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(s) + "\""
	}
	return s
}
