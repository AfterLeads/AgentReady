package guard_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/guard"
)

// TestAgentCommandFoldersAsk: the folders where agent tools keep commands, prompts, agents and tools hold text that is
// sent, or code that runs, under the person's hand.
func TestAgentCommandFoldersAsk(t *testing.T) {
	g := newGuard(t)
	for _, p := range []string{".opencode/commands/x.md", ".opencode/command/x.md", ".opencode/agents/x.md", ".opencode/agent/x.md",
		".opencode/tool/x.ts", ".opencode/tools/x.ts", ".claude/commands/x.md", ".claude/agents/my-own.md", ".cursor/commands/x.md",
		".cursor/agents/x.md", ".gemini/commands/x.toml", ".github/prompts/x.md", ".clinerules/workflows/x.md", ".windsurf/workflows/x.md",
		".codex/agents/x.toml"} {
		d := g.Decide(baseContext(), write(p))
		expect(t, p, d, guard.Ask)
		if d.Rule != "GR-AGENT-03" {
			t.Errorf("%s: rule %s", p, d.Rule)
		}
	}
	for _, p := range []string{".github/workflows/ci.yml", ".claude/notes.md", "docs/commands/x.md"} {
		expect(t, p, g.Decide(baseContext(), write(p)), guard.Allow)
	}
}

// TestThePlansRecordsAreTheEngines: the revisions of a plan and the records of its change requests are written by the
// engine; the rest of a plan's folder is the agent's to write.
func TestThePlansRecordsAreTheEngines(t *testing.T) {
	g := newGuard(t)
	const plan = ".agentready/plans/AR-PLAN-0001-shop/"
	for _, p := range []string{plan + "revisions/r0001.json", plan + "changes/AR-PCR-0001.md"} {
		d := g.Decide(baseContext(), write(p))
		expect(t, p, d, guard.Deny)
		if d.Rule != "GR-PATH-ENGINE" {
			t.Errorf("%s: rule %s", p, d.Rule)
		}
	}
	expect(t, "a plan's item", g.Decide(baseContext(), write(plan+"features/AR-FEAT-0001.md")), guard.Allow)
}

// TestAgentToolSecrets: the agent tools' sign-ins, OpenCode's sessions and its service's password are secrets for the
// file tools and the shell, with a Windows home folder too; the rest of those folders is not.
func TestAgentToolSecrets(t *testing.T) {
	g := newGuard(t)
	for _, p := range []string{".local/state/opencode/service.json", ".local/share/opencode/auth.json", ".local/share/opencode/opencode.db",
		".local/share/opencode/opencode.db-wal", ".codex/auth.json", ".claude/.credentials.json", ".gemini/oauth_creds.json",
		".config/github-copilot/hosts.json"} {
		for _, home := range []string{"/home/me/", "C:/Users/me/"} {
			d := g.Decide(baseContext(), guard.Call{Kind: guard.KindRead, Paths: []string{home + p}})
			expect(t, home+p, d, guard.Deny)
			if d.Rule != "GR-SEC-02" {
				t.Errorf("%s: rule %s", p, d.Rule)
			}
		}
		win := `C:\Users\me\` + strings.ReplaceAll(p, "/", `\`)
		expect(t, win, g.Decide(baseContext(), shell("type "+win, guard.Cmd)), guard.Deny)
		expect(t, win, g.Decide(baseContext(), shell("Get-Content "+win, guard.PowerShell)), guard.Deny)
	}
	for _, p := range []string{".claude/CLAUDE.md", ".codex/config.toml", ".local/share/opencode/log/x.log", ".claude", ".codex"} {
		expect(t, p, g.Decide(baseContext(), guard.Call{Kind: guard.KindRead, Paths: []string{"/home/me/" + p}}), guard.Allow)
	}
}
