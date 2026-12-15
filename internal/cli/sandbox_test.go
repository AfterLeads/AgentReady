package cli_test

import (
	"strings"
	"testing"
)

func TestAdapterSandboxFollowsTheProjectPolicy(t *testing.T) {
	p := newRequestProject(t)
	r := p.r
	out := r.Must(t, "adapter", "sandbox", "codex").Stdout
	if !strings.Contains(out, "network_access = false") || !strings.Contains(out, "What AgentReady cannot enforce") {
		t.Fatalf("guarded project, network ask:\n%s", out)
	}
	setTop(t, p.dir, "guard", "guard:\n    unknown_command: allow\n    network: allow\n    protected_paths: []")
	if out := r.Must(t, "adapter", "sandbox", "codex").Stdout; !strings.Contains(out, "network_access = true") {
		t.Fatalf("network allow:\n%s", out)
	}
	if d := data(t, r.Must(t, "adapter", "sandbox", "--json")); len(d["tools"].([]any)) != 5 {
		t.Fatalf("every tool by default: %v", d)
	}
	if res := r.Run("adapter", "sandbox", "vim"); res.Code != 2 {
		t.Fatalf("an unknown tool: %d %s", res.Code, res.Stderr)
	}
}
