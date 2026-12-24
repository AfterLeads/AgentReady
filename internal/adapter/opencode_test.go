package adapter_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/assets"
	"github.com/afterleads/agentready/internal/adapter"
)

// TestAR_AC_10111_OpenCodePermissions: the OpenCode permission rules generated from the shipped policy match the
// golden file; every rule is a deny in OpenCode V2's action, resource, effect form.
func TestAR_AC_10111_OpenCodePermissions(t *testing.T) {
	rules := adapter.OpenCodePermissions(adapter.Input{Rules: defaultRules(t), VaultDir: ".agentready"})
	if len(rules) < 50 {
		t.Fatalf("only %d rules", len(rules))
	}
	var b strings.Builder
	for _, r := range rules {
		if r.Effect != "deny" || (r.Action != "shell" && r.Action != "read" && r.Action != "edit") || r.Resource == "" {
			t.Errorf("rule: %+v", r)
		}
		b.WriteString(r.Action + " " + r.Resource + " " + r.Effect + "\n")
	}
	golden(t, "opencode/permissions.txt", []byte(b.String()))
	s := b.String()
	for _, want := range []string{"shell git push * --force * deny", "read */.env deny", "edit .agentready/state/* deny", "edit */.agentready/config.yaml deny"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q", want)
		}
	}
}

// TestOpenCodeConfigShape: the config fragment holds the instruction entry and the permissions list only.
func TestOpenCodeConfigShape(t *testing.T) {
	s := string(adapter.OpenCodeConfig(adapter.Input{Rules: defaultRules(t), VaultDir: ".agentready"}))
	if !strings.HasPrefix(s, "{\n  \"instructions\": [\n    \".agentready/AGENTREADY.md\"\n  ],\n  \"permissions\": [\n") {
		t.Fatalf("fragment:\n%.300s", s)
	}
}

// TestOpenCodePluginsTakeNoDecisionFromASubagentPrompt: an agent writes the prompt of the subagent it starts, so in
// both plugins a child session's message never reaches the engine as the person's message (where "approve <ID>"
// would decide an approval through prompt-hook).
func TestOpenCodePluginsTakeNoDecisionFromASubagentPrompt(t *testing.T) {
	for _, v := range []string{"1", "2"} {
		b, err := adapter.OpenCodePluginFile(assets.Kit, v, "/bin/agentready")
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		i := strings.Index(s, `ask("user-prompt"`)
		if i < 0 {
			t.Fatalf("v%s: no user-prompt call", v)
		}
		before := s[max(0, i-400):i]
		if !strings.Contains(before, "const session = await rootOf(") || !strings.Contains(before, "if (session !== ") {
			t.Errorf("v%s: the prompt handler sends a subagent's prompt as the person's:\n%s", v, before)
		}
	}
}
