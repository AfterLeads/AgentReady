package adapter_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/adapter"
)

// TestAR_AC_10121_SandboxGuidanceMatchesTheGoldenFiles renders the guidance of every tool for the default guarded
// profile and for the sandbox profile and compares each with its golden file.
func TestAR_AC_10121_SandboxGuidanceMatchesTheGoldenFiles(t *testing.T) {
	for _, c := range []struct {
		name string
		in   adapter.SandboxInput
	}{
		{"guarded", adapter.SandboxInput{Profile: "guarded", Network: "ask"}},
		{"sandbox", adapter.SandboxInput{Profile: "sandbox", Network: "allow"}},
	} {
		for _, tool := range adapter.SandboxTools() {
			g, ok := adapter.SandboxGuidance(tool, c.in)
			if !ok || !strings.Contains(g, "What AgentReady cannot enforce") || !strings.Contains(g, ".agentready/worktrees/") {
				t.Fatalf("%s/%s:\n%s", c.name, tool, g)
			}
			golden(t, "sandbox/"+c.name+"/"+tool+".md", []byte(g))
		}
	}
	if _, ok := adapter.SandboxGuidance("vim", adapter.SandboxInput{}); ok {
		t.Fatal("an unknown tool has no guidance")
	}
	ask, _ := adapter.SandboxGuidance(adapter.ToolCodex, adapter.SandboxInput{Network: "ask"})
	allow, _ := adapter.SandboxGuidance(adapter.ToolCodex, adapter.SandboxInput{Network: "allow"})
	if !strings.Contains(ask, "network_access = false") || !strings.Contains(allow, "network_access = true") {
		t.Fatal("guard.network decides the tool's network setting")
	}
}

// TestSandboxGuidanceDeniesTheRealKeyFolder: the Claude Code sandbox guidance keeps reads out of the folder that holds
// the approval key, the one this machine uses, not a folder AgentReady never writes.
func TestSandboxGuidanceDeniesTheRealKeyFolder(t *testing.T) {
	g, _ := adapter.SandboxGuidance(adapter.ToolClaude, adapter.SandboxInput{KeyDir: "~/Library/Application Support/agentready"})
	if !strings.Contains(g, `"~/Library/Application Support/agentready"`) || strings.Contains(g, ".config/agentready/keys") {
		t.Fatalf("guidance:\n%s", g)
	}
	g, _ = adapter.SandboxGuidance(adapter.ToolClaude, adapter.SandboxInput{})
	if !strings.Contains(g, `"~/.local/share/agentready"`) {
		t.Fatalf("default guidance:\n%s", g)
	}
}
