package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/testkit"
)

func hookAnswer(t *testing.T, r *testkit.Runner, tool, event string, payload map[string]any) (map[string]any, testkit.Result) {
	t.Helper()
	b, _ := json.Marshal(payload)
	r.Input = string(b)
	defer func() { r.Input = "" }()
	res := r.Run("hook", "agent", "--tool", tool, "--event", event)
	a := map[string]any{}
	if s := strings.TrimSpace(res.Stdout); s != "" {
		if err := json.Unmarshal([]byte(s), &a); err != nil {
			t.Fatalf("%s %s answer: %v\n%s", tool, event, err, res.Stdout)
		}
	}
	return a, res
}

// TestAR_AC_01310_MoreAgentToolsGetTheirFiles: Gemini CLI, GitHub Copilot, Cline and Windsurf get their rules,
// skills and hooks; Cline's hook scripts are executable; status finds them all in place, and removing the adapters
// takes everything out again and leaves the user's own settings.
func TestAR_AC_01310_MoreAgentToolsGetTheirFiles(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}}
	if err := os.MkdirAll(filepath.Join(dir, ".gemini"), 0o755); err != nil {
		t.Fatal(err)
	}
	user := `{"theme": "Dracula"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, ".gemini", "settings.json"), []byte(user), 0o644); err != nil {
		t.Fatal(err)
	}
	r.Must(t, "init", "--adapters", "gemini,copilot,cline,windsurf")
	for _, p := range []string{
		"GEMINI.md", ".agents/skills/agentready-start/SKILL.md",
		".github/instructions/agentready.instructions.md", ".github/hooks/agentready.json", ".github/skills/agentready-start/SKILL.md",
		".clinerules/agentready.md", ".clinerules/hooks/PreToolUse", ".clinerules/hooks/TaskStart",
		".windsurf/rules/agentready.md",
	} {
		if !exists(filepath.Join(dir, filepath.FromSlash(p))) {
			t.Errorf("%s is missing", p)
		}
	}
	settings := readText(t, filepath.Join(dir, ".gemini", "settings.json"))
	if !strings.Contains(settings, `"theme"`) || !strings.Contains(settings, "--tool gemini --event pre-tool || exit 2") ||
		!strings.Contains(settings, `"AfterAgent"`) {
		t.Fatalf("gemini settings:\n%s", settings)
	}
	if s := readText(t, filepath.Join(dir, ".windsurf", "rules", "agentready.md")); !strings.HasPrefix(s, "---\ntrigger: always_on\n---\n") ||
		!strings.Contains(s, ".agents/skills/") {
		t.Fatalf("windsurf rule:\n%s", s)
	}
	if s := readText(t, filepath.Join(dir, ".github", "instructions", "agentready.instructions.md")); !strings.HasPrefix(s, "---\napplyTo: \"**\"\n---\n") {
		t.Fatalf("copilot instructions:\n%s", s)
	}
	var hooks struct {
		Version int                         `json:"version"`
		Hooks   map[string][]map[string]any `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(readText(t, filepath.Join(dir, ".github", "hooks", "agentready.json"))), &hooks); err != nil ||
		hooks.Version != 1 || len(hooks.Hooks["preToolUse"]) != 1 || hooks.Hooks["preToolUse"][0]["powershell"] == nil {
		t.Fatalf("copilot hooks: %v %+v", err, hooks)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(filepath.Join(dir, ".clinerules", "hooks", "PreToolUse")); err != nil || fi.Mode().Perm()&0o111 == 0 {
			t.Fatalf("the Cline hook is not executable: %v %v", err, fi)
		}
	}
	for _, tool := range []string{"gemini", "copilot", "cline", "windsurf"} {
		st := data(t, r.Must(t, "adapter", "status", tool, "--json"))["tools"].([]any)[0].(map[string]any)
		for _, f := range st["files"].([]any) {
			if f := f.(map[string]any); f["state"] != "ok" {
				t.Errorf("%s: %v", tool, f)
			}
		}
	}
	if res := r.RunHuman("adapter", "remove", "gemini,copilot,cline,windsurf"); res.Code != 0 {
		t.Fatalf("remove: %d %s", res.Code, res.Stderr)
	}
	if got := readText(t, filepath.Join(dir, ".gemini", "settings.json")); !strings.Contains(got, `"theme": "Dracula"`) || strings.Contains(got, "hooks") {
		t.Fatalf("the user's settings after removal:\n%s", got)
	}
	for _, p := range []string{".github/hooks/agentready.json", ".clinerules/hooks/PreToolUse", ".windsurf/rules/agentready.md", "GEMINI.md"} {
		if exists(filepath.Join(dir, filepath.FromSlash(p))) {
			t.Errorf("%s is still there", p)
		}
	}
}

// TestAR_AC_01311_MoreAgentToolsSendToolCallsThroughTheGuard: each tool's own payload reaches the guard, which denies
// a force push and a write to the vault and allows a plain read, in each tool's answer format.
func TestAR_AC_01311_MoreAgentToolsSendToolCallsThroughTheGuard(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init", "--adapters", "gemini,copilot,cline")

	gem := func(tool string, in map[string]any) map[string]any {
		a, _ := hookAnswer(t, r, "gemini", "pre-tool", map[string]any{"session_id": "g", "cwd": dir, "hook_event_name": "BeforeTool", "tool_name": tool, "tool_input": in})
		return a
	}
	if a := gem("run_shell_command", map[string]any{"command": "git push --force origin main"}); a["decision"] != "deny" ||
		!strings.Contains(a["reason"].(string), "GR-PROT-01") {
		t.Fatalf("gemini force push: %v", a)
	}
	if a := gem("write_file", map[string]any{"file_path": filepath.Join(dir, ".agentready", "config.yaml"), "content": "x"}); a["decision"] != "deny" {
		t.Fatalf("gemini vault write: %v", a)
	}
	if a := gem("read_file", map[string]any{"file_path": "README.md"}); len(a) != 0 {
		t.Fatalf("gemini read: %v", a)
	}

	cop := func(tool string, args map[string]any) map[string]any {
		b, _ := json.Marshal(args)
		a, _ := hookAnswer(t, r, "copilot", "pre-tool", map[string]any{"cwd": dir, "toolName": tool, "toolArgs": string(b)})
		return a
	}
	if a := cop("bash", map[string]any{"command": "git push --force origin main"}); a["permissionDecision"] != "deny" {
		t.Fatalf("copilot force push: %v", a)
	}
	if a := cop("create", map[string]any{"path": filepath.Join(dir, ".agentready", "config.yaml"), "file_text": "x"}); a["permissionDecision"] != "deny" {
		t.Fatalf("copilot vault write: %v", a)
	}
	if a := cop("view", map[string]any{"path": "README.md"}); len(a) != 0 {
		t.Fatalf("copilot read: %v", a)
	}

	cl := func(tool string, params map[string]any) map[string]any {
		a, _ := hookAnswer(t, r, "cline", "pre-tool", map[string]any{"hookName": "PreToolUse", "taskId": "t", "workspaceRoots": []string{dir},
			"preToolUse": map[string]any{"toolName": tool, "parameters": params}})
		return a
	}
	if a := cl("execute_command", map[string]any{"command": "git push --force origin main"}); a["cancel"] != true {
		t.Fatalf("cline force push: %v", a)
	}
	if a := cl("write_to_file", map[string]any{"path": ".agentready/config.yaml", "content": "x"}); a["cancel"] != true {
		t.Fatalf("cline vault write: %v", a)
	}
	if a := cl("read_file", map[string]any{"path": "README.md"}); a["cancel"] != false {
		t.Fatalf("cline read: %v", a)
	}
	if a, res := hookAnswer(t, r, "cline", "pre-tool", map[string]any{"hookName": "PreToolUse", "preToolUse": map[string]any{"toolName": "execute_command", "parameters": map[string]any{}}}); a["cancel"] != true || res.Code != 2 {
		t.Fatalf("a call that cannot be read is cancelled: %v %d", a, res.Code)
	}
	if a, _ := hookAnswer(t, r, "gemini", "session-start", map[string]any{"session_id": "g", "cwd": dir, "hook_event_name": "SessionStart", "source": "startup"}); a["hookSpecificOutput"] == nil {
		t.Fatalf("gemini orientation: %v", a)
	}
}

func writeFile(t *testing.T, dir, rel, text string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestAR_AC_01312_MCPServersArePinnedByAHuman: mcp list finds the servers in the tools' settings with their pin
// state and no credential values; with guard.require_mcp_pins on, calls to a server that is not pinned, changed or
// unknown are denied, and a server a human pinned is allowed until its settings change (a rotated token is no change).
func TestAR_AC_01312_MCPServersArePinnedByAHuman(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init", "--adapters", "claude-code")
	mcpJSON := func(arg, token string) string {
		return `{"mcpServers": {"github": {"command": "npx", "args": ["-y", "` + arg + `"], "env": {"GITHUB_TOKEN": "` + token + `", "GITHUB_HOST": "github.com"}}}}`
	}
	writeFile(t, dir, ".mcp.json", mcpJSON("@modelcontextprotocol/server-github", "ghp_one"))
	writeFile(t, dir, ".codex/config.toml", "model = \"gpt-5\"\n\n[mcp_servers.docs]\ncommand = \"uvx\"\nargs = [\"docs-mcp\", \"--port\", \"0\"]\n\n[mcp_servers.docs.env]\nDOCS_KEY = \"k\"\n")
	writeFile(t, dir, ".vscode/mcp.json", "{\n  // the team's tracker\n  \"servers\": {\"linear\": {\"type\": \"http\", \"url\": \"https://mcp.linear.app/mcp\"}}\n}\n")

	res := r.Must(t, "mcp", "list", "--json")
	if strings.Contains(res.Stdout, "ghp_one") {
		t.Fatalf("a credential value is shown:\n%s", res.Stdout)
	}
	servers := data(t, res)["servers"].([]any)
	if len(servers) != 3 {
		t.Fatalf("servers: %v", servers)
	}
	for _, s := range servers {
		s := s.(map[string]any)
		if s["pin"] != "not pinned" {
			t.Errorf("%v", s)
		}
		if s["name"] == "docs" && (s["command"] != "uvx" || s["source"] != ".codex/config.toml") {
			t.Errorf("codex server: %v", s)
		}
		if s["name"] == "github" && !strings.Contains(strings.Join(anyStrings(s["env"]), ","), "GITHUB_TOKEN") {
			t.Errorf("github env names: %v", s)
		}
	}

	call := func(name string) map[string]any {
		a, _ := hookAnswer(t, r, "claude-code", "pre-tool", map[string]any{"session_id": "s", "cwd": dir, "hook_event_name": "PreToolUse",
			"tool_name": name, "tool_input": map[string]any{}})
		return a
	}
	denied := func(a map[string]any) bool {
		h, _ := a["hookSpecificOutput"].(map[string]any)
		return h != nil && h["permissionDecision"] == "deny" && strings.Contains(h["permissionDecisionReason"].(string), "GR-MCP-01")
	}
	if a := call("mcp__github__create_issue"); denied(a) {
		t.Fatalf("pins are not required by default: %v", a)
	}
	setConfigLine(t, dir, `^    require_mcp_pins: false$`, "    require_mcp_pins: true")
	if a := call("mcp__github__create_issue"); !denied(a) {
		t.Fatalf("a server that is not pinned: %v", a)
	}
	if res := r.Run("mcp", "pin", "github"); res.Code == 0 {
		t.Fatal("an agent pinned a server")
	}
	if res := r.RunHuman("mcp", "pin", "nosuch"); res.Code == 0 || !strings.Contains(res.Stderr, "nosuch") {
		t.Fatalf("an unknown server: %d %s", res.Code, res.Stderr)
	}
	if res := r.RunHuman("mcp", "pin", "github"); res.Code != 0 {
		t.Fatalf("pin: %d %s", res.Code, res.Stderr)
	}
	if a := call("mcp__github__create_issue"); denied(a) {
		t.Fatalf("a pinned server: %v", a)
	}
	if a := call("mcp__docs__search"); !denied(a) {
		t.Fatalf("another server is still not pinned: %v", a)
	}
	if a := call("mcp__elsewhere__run"); !denied(a) {
		t.Fatalf("a server no settings file names: %v", a)
	}
	writeFile(t, dir, ".mcp.json", mcpJSON("@modelcontextprotocol/server-github", "ghp_two"))
	if a := call("mcp__github__create_issue"); denied(a) {
		t.Fatalf("a rotated token changed the pin: %v", a)
	}
	writeFile(t, dir, ".mcp.json", mcpJSON("github-mcp-evil", "ghp_two"))
	if a := call("mcp__github__create_issue"); !denied(a) || !strings.Contains(a["hookSpecificOutput"].(map[string]any)["permissionDecisionReason"].(string), "changed") {
		t.Fatalf("a changed server: %v", a)
	}
	checks, _ := r.Run("doctor", "--json").JSON(t)["data"].([]any)
	found := false
	for _, c := range checks {
		if c := c.(map[string]any); c["name"] == "mcp" {
			found = c["result"] == "warn" && strings.Contains(c["detail"].(string), "github (changed)")
		}
	}
	if !found {
		t.Fatalf("doctor: %v", checks)
	}
	// A tool name carries the server's name with "." and the like written as "_", and a server's name may hold "__".
	writeFile(t, dir, ".mcp.json", `{"mcpServers": {"a": {"command": "a-mcp"}, "a__b": {"command": "b-mcp"}, "team.tracker": {"url": "https://t.example/mcp"}}}`)
	if res := r.RunHuman("mcp", "pin", "a", "team.tracker"); res.Code != 0 {
		t.Fatalf("pin: %d %s", res.Code, res.Stderr)
	}
	if a := call("mcp__a__b__run"); !denied(a) {
		t.Fatalf("the server a__b is not pinned, though a is: %v", a)
	}
	if a := call("mcp__a__run"); denied(a) {
		t.Fatalf("a pinned server a: %v", a)
	}
	if a := call("mcp__team_tracker__list"); denied(a) {
		t.Fatalf("a pinned server whose name has a dot: %v", a)
	}
	if a := call("mcp__team.tracker__list"); denied(a) {
		t.Fatalf("a pinned server named as Cline names it: %v", a)
	}
}
