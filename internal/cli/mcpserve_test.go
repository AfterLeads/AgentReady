package cli_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// TestAR_AC_01356_MCPServerAnswersOverStandardIO: mcp serve answers initialize, lists its tools, runs a read-only
// tool and files a request through the same commands, refuses an unknown tool, a flag smuggled in an argument and an
// unknown method, and ignores notifications.
func TestAR_AC_01356_MCPServerAnswersOverStandardIO(t *testing.T) {
	r, dir := verifyProject(t)
	lines := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"explain","arguments":{"code":"--help"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"shell","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"request","arguments":{"kind":"delete-file","targets":["old.txt"],"reason":"replaced"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"resources/list"}`,
		`not json`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"explain","arguments":{"code":"0950"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"ping"}`,
	}
	testkit.WriteFile(t, dir, "old.txt", "old\n")
	r.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer")
	srv := &testkit.Runner{Dir: dir, Input: strings.Join(lines, "\n") + "\n", Clock: r.Clock}
	res := srv.Run("mcp", "serve")
	if res.Code != 0 {
		t.Fatalf("serve: %d %s", res.Code, res.Stderr)
	}
	got := map[string]map[string]any{}
	for _, l := range strings.Split(strings.TrimSpace(res.Stdout), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %s", l)
		}
		b, _ := json.Marshal(m["id"])
		got[string(b)] = m
	}
	if len(got) != 10 { // nine answers and the parse error; the notification gets none
		t.Fatalf("%d answers:\n%s", len(got), res.Stdout)
	}
	result := func(id string) map[string]any {
		r, _ := got[id]["result"].(map[string]any)
		if r == nil {
			t.Fatalf("no result for %s: %v", id, got[id])
		}
		return r
	}
	text := func(id string) (string, bool) {
		r := result(id)
		return r["content"].([]any)[0].(map[string]any)["text"].(string), r["isError"].(bool)
	}
	if init := result("1"); init["protocolVersion"] != "2025-06-18" || init["serverInfo"].(map[string]any)["name"] != "agentready" {
		t.Fatalf("initialize: %v", init)
	}
	names := ""
	for _, tool := range result("2")["tools"].([]any) {
		names += tool.(map[string]any)["name"].(string) + " "
	}
	if !strings.Contains(names, "status next feature_status merge_preview overlap undo_list explain request_list request ") {
		t.Fatalf("tools: %s", names)
	}
	if s, isErr := text("3"); isErr || !strings.Contains(s, `"command": "status"`) {
		t.Fatalf("status: %v %s", isErr, s)
	}
	if s, isErr := text("4"); !isErr || !strings.Contains(s, "may not start with -") {
		t.Fatalf("a smuggled flag: %v %s", isErr, s)
	}
	if e, _ := got["5"]["error"].(map[string]any); e == nil || e["code"] != float64(-32602) {
		t.Fatalf("an unknown tool: %v", got["5"])
	}
	if s, isErr := text("6"); isErr || !strings.Contains(s, "AR-RQ-") {
		t.Fatalf("request: %v %s", isErr, s)
	}
	if e, _ := got["7"]["error"].(map[string]any); e == nil || e["code"] != float64(-32601) {
		t.Fatalf("an unknown method: %v", got["7"])
	}
	if e, _ := got["null"]["error"].(map[string]any); e == nil || e["code"] != float64(-32700) {
		t.Fatalf("a parse error: %v", got["null"])
	}
	if s, isErr := text("8"); isErr || !strings.Contains(s, "AR-E0950") {
		t.Fatalf("explain: %v %s", isErr, s)
	}
	if res := r.Run("request", "list"); !strings.Contains(res.Stdout, "delete-file") {
		t.Fatalf("the request was not filed: %s", res.Stdout)
	}
	if res := srv.Run("mcp", "serve", "extra"); res.Code != 2 {
		t.Fatalf("an extra argument: %d", res.Code)
	}
}

// TestMCPServerKeepsItsVault: 'mcp serve --vault <path>', started outside the project, runs every tool on that vault.
func TestMCPServerKeepsItsVault(t *testing.T) {
	r, dir := verifyProject(t)
	elsewhere := t.TempDir()
	srv := &testkit.Runner{Dir: elsewhere, Input: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"status","arguments":{}}}` + "\n", Clock: r.Clock}
	res := srv.Run("--vault", filepath.Join(dir, ".agentready"), "mcp", "serve")
	if res.Code != 0 || !strings.Contains(res.Stdout, `\"ok\": true`) {
		t.Fatalf("serve --vault: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
}
