package adapter_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/assets"
	"github.com/afterleads/agentready/internal/adapter"
	"github.com/afterleads/agentready/internal/guard"
)

// permissionRule is Claude Code's Tool(specifier) form for the tools the adapter writes rules for.
var permissionRule = regexp.MustCompile(`^(Bash|Read|Edit)\(.+\)$`)

func defaultRules(t *testing.T) *guard.Rules {
	t.Helper()
	b, err := assets.Kit.ReadFile("rules/guard.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r, err := guard.LoadRules(b)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestAR_AC_10112_ClaudeDenyRules: the Claude Code deny rules generated from the shipped policy match the golden
// file, and every rule is in Claude Code's Tool(specifier) form.
func TestAR_AC_10112_ClaudeDenyRules(t *testing.T) {
	rules := adapter.ClaudePermissions(defaultRules(t), ".agentready")
	if len(rules) < 50 {
		t.Fatalf("only %d rules", len(rules))
	}
	for _, r := range rules {
		if !permissionRule.MatchString(r) {
			t.Errorf("not a permission rule: %q", r)
		}
	}
	golden(t, "claude/deny-rules.txt", []byte(strings.Join(rules, "\n")+"\n"))
}

// TestClaudeSettingsShape: the settings fragment wires every hook to the engine by its absolute path, fails closed
// only before a tool call, and names the adapter in the environment.
func TestClaudeSettingsShape(t *testing.T) {
	in := adapter.Input{Engine: "/opt/agentready/bin/agentready", VaultDir: ".agentready", Rules: defaultRules(t)}
	s := string(adapter.ClaudeSettings(in))
	for _, want := range []string{
		`"AGENTREADY_AGENT": "claude-code"`,
		`"command": "\"/opt/agentready/bin/agentready\" hook agent --tool claude-code --event pre-tool || exit 2"`,
		`"command": "\"/opt/agentready/bin/agentready\" hook agent --tool claude-code --event user-prompt"`,
		`"matcher": "Bash|PowerShell"`,
		`"Edit(./.agentready/state/**)"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Count(s, "|| exit 2") != 1 {
		t.Error("only the pre-tool hook fails closed")
	}
	if !strings.Contains(adapter.HookCommand(`C:\tools\agentready.exe`, "claude-code", "stop", false), `"C:/tools/agentready.exe"`) {
		t.Error("windows path")
	}
}
