package adapter

import (
	"encoding/json"
	"strings"
)

// SandboxInput is what the sandbox guidance depends on.
type SandboxInput struct {
	Profile  string // profile: guarded, phase-gated or sandbox
	Network  string // guard.network: allow or ask
	VaultDir string // the vault directory relative to the project
	KeyDir   string // AgentReady's user directory, which holds the approval key ("~/" for the home folder)
}

// sandboxTools are the tools with sandbox guidance, in the order shown.
var sandboxTools = []string{ToolClaude, ToolCodex, ToolOpenCode, ToolCursor, ToolGeneric}

// SandboxTools lists the tools that have sandbox guidance.
func SandboxTools() []string { return append([]string{}, sandboxTools...) }

// SandboxGuidance renders the recommended sandbox and permission settings of one tool as Markdown. AgentReady writes
// none of these settings: they belong to the user's own configuration, and the guidance says where they go.
func SandboxGuidance(tool string, in SandboxInput) (string, bool) {
	if in.VaultDir == "" {
		in.VaultDir = ".agentready"
	}
	if in.KeyDir == "" {
		in.KeyDir = "~/.local/share/agentready" // the user directory on Linux and WSL2, where the sandbox runs
	}
	open := in.Network == "allow"
	auto := in.Profile == "sandbox"
	var b strings.Builder
	w := func(lines ...string) {
		for _, l := range lines {
			b.WriteString(l)
			b.WriteByte('\n')
		}
	}
	netLine := "Network: `guard.network` is `ask`, so keep the network closed and open single hosts when a task needs them."
	if open {
		netLine = "Network: `guard.network` is `allow`, so commands may use the network; list only the hosts your build needs."
	}
	switch tool {
	case ToolClaude:
		w("# Sandbox guidance: Claude Code", "",
			"Claude Code can run its Bash commands in an operating-system sandbox (macOS, Linux and WSL2) that limits what they",
			"write and which hosts they reach. AgentReady's hooks still check every tool call; the sandbox also holds when a",
			"command slips past a rule. Put this in `.claude/settings.local.json` (your own file, not tracked; AgentReady does",
			"not write it), or turn it on with `/sandbox`:", "",
			"```json", "{", `  "sandbox": {`, `    "enabled": true,`)
		if auto {
			w(`    "autoAllowBashIfSandboxed": true,`)
		} else {
			w(`    "autoAllowBashIfSandboxed": false,`)
		}
		w(`    "allowUnsandboxedCommands": false,`, `    "filesystem": { "denyRead": ["~/.ssh", "~/.aws/credentials", `+jsonQuote(in.KeyDir)+`] },`)
		if open {
			w(`    "network": { "allowedDomains": ["github.com", "*.githubusercontent.com", "proxy.golang.org", "registry.npmjs.org", "pypi.org", "files.pythonhosted.org"] }`)
		} else {
			w(`    "network": { "allowedDomains": [] }`)
		}
		w("  }", "}", "```", "",
			"- "+netLine,
			"- `allowUnsandboxedCommands: false` stops a refused command from being retried outside the sandbox.")
		if auto {
			w("- Profile `sandbox`: sandboxed commands run without a prompt; deny rules and AgentReady's guard still apply.")
		} else {
			w("- Profile `" + orDefault(in.Profile, "guarded") + "`: sandboxed commands still ask through the normal permission flow.")
		}
	case ToolCodex:
		w("# Sandbox guidance: Codex CLI", "",
			"Codex runs commands in its own sandbox. Keep it at `workspace-write` with approvals on request, in",
			"`~/.codex/config.toml` or for one run with `codex --sandbox workspace-write --ask-for-approval on-request`:", "",
			"```toml", `approval_policy = "on-request"`, `sandbox_mode = "workspace-write"`, "", "[sandbox_workspace_write]")
		if open {
			w("network_access = true")
		} else {
			w("network_access = false")
		}
		w("```", "",
			"- "+netLine,
			"- Never use `danger-full-access` or `--yolo` outside a throwaway machine: they remove the sandbox and the prompts.",
			"- Codex keeps `.git` read-only inside the workspace; AgentReady's commits and merges go through `agentready`.")
	case ToolOpenCode:
		w("# Sandbox guidance: OpenCode", "",
			"OpenCode has no operating-system sandbox. AgentReady writes its deny rules into `opencode.json`; add these rules",
			"in your own configuration after them, and run OpenCode in a container or dev container when you need isolation:", "",
			"```jsonc", `"permissions": [`, `  { "action": "external_directory", "resource": "*", "effect": "ask" },`)
		if open {
			w(`  { "action": "webfetch", "resource": "*", "effect": "allow" }`)
		} else {
			w(`  { "action": "webfetch", "resource": "*", "effect": "ask" }`)
		}
		w("]", "```", "",
			"- "+netLine,
			"- OpenCode 2 reads and edits outside the project without asking unless `external_directory` asks; the rule above",
			"  brings the prompt back.")
	case ToolCursor:
		w("# Sandbox guidance: Cursor", "",
			"Cursor's hooks are best effort, so lean on its own controls as well:", "",
			"- Keep the agent's auto-run off, or limited to an allowlist or to Cursor's sandboxed mode where your version offers it.",
			"- Do not allow \"run everything\" for the project.",
			"- "+netLine,
			"- Open the project in a dev container when you need isolation that Cursor cannot give.")
	case ToolGeneric:
		w("# Sandbox guidance: other tools", "",
			"A tool without hooks gets AgentReady's instructions and git hooks only. Run it in a container, a dev container or",
			"a virtual machine with only the project mounted, and give it no credentials it does not need.", "",
			"- "+netLine,
			"- Mount `"+in.VaultDir+"/` with the project: the engine keeps its state there.")
	default:
		return "", false
	}
	w("", "## Parallel work", "",
		"Features worked on in parallel each get their own git worktree under `"+in.VaultDir+"/worktrees/`",
		"(`agentready worktree add <feature>`), so two agents never write in the same directory.", "",
		"## What AgentReady cannot enforce", "",
		"AgentReady tags network commands and asks or allows by `guard.network`, but it cannot see what a program does once",
		"it runs: a build script, a test or an allowed tool may still open connections. Only the tool's sandbox or a",
		"container limits that.")
	return b.String(), true
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func jsonQuote(s string) string {
	q, _ := json.Marshal(s)
	return string(q)
}
