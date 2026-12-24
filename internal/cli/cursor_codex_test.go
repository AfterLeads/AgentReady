package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/testkit"
)

const userCursorHooks = `{
  "version": 1,
  "hooks": {
    "stop": [{ "command": "./hooks/audit.sh" }]
  }
}
`

func manifestPaths(t *testing.T, dir, tool string) string {
	t.Helper()
	var paths []string
	for _, f := range readManifest(t, dir).Tools[tool].Files {
		paths = append(paths, f.Path+" ("+f.Mode+")")
	}
	sort.Strings(paths)
	return strings.Join(paths, "\n") + "\n"
}

func sameJSON(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	xb, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)
	return string(xb) == string(yb)
}

// TestAR_AC_11101_CursorAdapter: the Cursor adapter writes the always-applied rule, skills, agents, commands and its
// hooks in .cursor/hooks.json next to the user's; the hooks send tool calls through the guard; removal gives the
// user's hooks file back.
func TestAR_AC_11101_CursorAdapter(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	testkit.WriteFile(t, dir, ".cursor/hooks.json", userCursorHooks)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init", "--adapters", "cursor")
	golden(t, "cursor-files.golden.txt", manifestPaths(t, dir, "cursor"))

	var hooks struct {
		Version int                          `json:"version"`
		Hooks   map[string][]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(readText(t, filepath.Join(dir, ".cursor", "hooks.json"))), &hooks); err != nil {
		t.Fatal(err)
	}
	if hooks.Version != 1 || len(hooks.Hooks["stop"]) != 2 || !strings.Contains(string(hooks.Hooks["stop"][0]), "audit.sh") ||
		len(hooks.Hooks["beforeShellExecution"]) != 1 || !strings.Contains(string(hooks.Hooks["preToolUse"][0]), `"failClosed": true`) {
		t.Fatalf("hooks.json: %+v", hooks)
	}
	rule := readText(t, filepath.Join(dir, ".cursor", "rules", "agentready.mdc"))
	if !strings.HasPrefix(rule, "---\ndescription: ") || !strings.Contains(rule, "alwaysApply: true\n---\n") ||
		!strings.Contains(rule, ".agentready/AGENTREADY.md") || !strings.Contains(rule, "## Rules that are enforced") {
		t.Fatalf("rule:\n%s", rule)
	}
	if cmd := readText(t, filepath.Join(dir, ".cursor", "commands", "agentready-start.md")); !strings.Contains(cmd, "Load the skill `agentready-start`") {
		t.Fatalf("command:\n%s", cmd)
	}
	if rev := readText(t, filepath.Join(dir, ".cursor", "agents", "agentready-reviewer.md")); !strings.Contains(rev, "readonly: true") {
		t.Fatalf("reviewer:\n%s", rev)
	}
	if !exists(filepath.Join(dir, ".cursor", "skills", "agentready-review", "SKILL.md")) {
		t.Fatal("skills missing")
	}

	// The hook answers in Cursor's format: a write into the vault is denied, an ordinary command is allowed.
	root := filepath.ToSlash(dir)
	r.Input = `{"hook_event_name":"preToolUse","tool_name":"Write","tool_input":{"file_path":"` + root + `/.agentready/config.yaml"},"cwd":"` + root + `"}`
	if res := r.Run("hook", "agent", "--tool", "cursor", "--event", "pre-tool"); !strings.Contains(res.Stdout, `"permission":"deny"`) {
		t.Fatalf("vault write: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	r.Input = `{"hook_event_name":"beforeShellExecution","command":"go test ./...","cwd":"` + root + `"}`
	if res := r.Run("hook", "agent", "--tool", "cursor", "--event", "pre-tool"); !strings.Contains(res.Stdout, `"permission":"allow"`) {
		t.Fatalf("go test: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	r.Input = ""

	if res := r.Must(t, "adapter", "status", "cursor", "--json"); !strings.Contains(res.Stdout, `"drifted": 0`) ||
		!strings.Contains(res.Stdout, `"hook, best effort"`) {
		t.Fatalf("status:\n%s", res.Stdout)
	}
	if res := r.RunHuman("adapter", "remove", "cursor"); res.Code != 0 {
		t.Fatalf("remove: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	if got := readText(t, filepath.Join(dir, ".cursor", "hooks.json")); !sameJSON(t, userCursorHooks, got) {
		t.Fatalf("the user's hooks were not given back:\n%s", got)
	}
	if exists(filepath.Join(dir, ".cursor", "rules")) || exists(filepath.Join(dir, ".cursor", "skills")) || exists(filepath.Join(dir, ".cursor", "agents")) {
		t.Fatal("adapter files left behind")
	}
}

// TestAR_AC_11111_CodexAdapter: the Codex adapter writes the AGENTS.md block and the skills; custom agents and hooks
// only when turned on, which later installs and updates remember; the hooks answer in Codex's format.
func TestAR_AC_11111_CodexAdapter(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init", "--adapters", "codex")
	golden(t, "codex-files.golden.txt", manifestPaths(t, dir, "codex"))
	if !strings.Contains(readText(t, filepath.Join(dir, "AGENTS.md")), ".agentready/AGENTREADY.md") || exists(filepath.Join(dir, ".codex")) {
		t.Fatal("by default: the AGENTS.md block and skills, nothing in .codex/")
	}

	if res := r.Run("adapter", "install", "codex", "--with", "plugin"); res.Code == 0 || !strings.Contains(res.Stderr+res.Stdout, "AR-E0005") {
		t.Fatalf("an unknown optional part: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	r.Must(t, "adapter", "install", "codex", "--with", "agents,hooks")
	golden(t, "codex-files-with.golden.txt", manifestPaths(t, dir, "codex"))
	if o := readManifest(t, dir).Tools["codex"].Options; strings.Join(o, ",") != "agents,hooks" {
		t.Fatalf("options recorded: %v", o)
	}
	agent := readText(t, filepath.Join(dir, ".codex", "agents", "agentready-reviewer.toml"))
	if !strings.HasPrefix(agent, "name = \"agentready-reviewer\"\n") || !strings.Contains(agent, "developer_instructions = '''") {
		t.Fatalf("agent:\n%s", agent)
	}
	r.Must(t, "adapter", "update", "codex")
	if !exists(filepath.Join(dir, ".codex", "hooks.json")) {
		t.Fatal("an update keeps the parts turned on")
	}

	hook := func(payload string) testkit.Result {
		r.Input = payload
		defer func() { r.Input = "" }()
		return r.Run("hook", "agent", "--tool", "codex", "--event", "pre-tool")
	}
	root := filepath.ToSlash(dir)
	patch := `*** Begin Patch\n*** Update File: .agentready/config.yaml\n@@\n-a\n+b\n*** End Patch\n`
	if res := hook(`{"hook_event_name":"PreToolUse","cwd":"` + root + `","tool_name":"apply_patch","tool_input":{"command":"` + patch + `"}}`); !strings.Contains(res.Stdout, `"permissionDecision":"deny"`) {
		t.Fatalf("vault patch: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if res := hook(`{"hook_event_name":"PreToolUse","cwd":"` + root + `","tool_name":"Bash","tool_input":{"command":"git push --force origin main"}}`); !strings.Contains(res.Stdout, `"permissionDecision":"deny"`) {
		t.Fatalf("force push: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if res := hook(`{"hook_event_name":"PreToolUse","cwd":"` + root + `","tool_name":"Bash","tool_input":{"command":"go test ./..."}}`); res.Code != 0 || res.Stdout != "" {
		t.Fatalf("go test: %d %q", res.Code, res.Stdout)
	}

	// Turning the hooks off takes the guard away from Codex: an agent or a script cannot, a human at the terminal can.
	if res := r.Run("adapter", "install", "codex", "--with", "none"); res.Code != 5 || !strings.Contains(res.Stderr, "AR-E0401") ||
		!strings.Contains(res.Stderr, "agentready adapter install codex --with none") || !exists(filepath.Join(dir, ".codex", "hooks.json")) {
		t.Fatalf("--with none without a human: %d %s", res.Code, res.Stderr)
	}
	if res := r.RunHuman("adapter", "install", "codex", "--with", "none"); res.Code != 0 {
		t.Fatalf("--with none by a human: %d %s", res.Code, res.Stderr)
	}
	if exists(filepath.Join(dir, ".codex")) || !exists(filepath.Join(dir, "AGENTS.md")) {
		t.Fatal("--with none takes the optional parts out and keeps the rest")
	}
}

// TestCodexAndGenericShareFiles: codex and generic write the same AGENTS.md block and skills; removing one leaves
// what the other still uses, and removing both takes everything out.
func TestCodexAndGenericShareFiles(t *testing.T) {
	r, dir := adapterProject(t, func(dir string) { testkit.WriteFile(t, dir, "AGENTS.md", "# Mine\n") })
	r.Must(t, "adapter", "install", "codex")
	res := r.Must(t, "adapter", "status", "--json")
	if strings.Count(res.Stdout, `"drifted": 0`) != 2 || strings.Count(res.Stdout, `"missing": 0`) != 2 {
		t.Fatalf("status:\n%s", res.Stdout)
	}
	if res := r.RunHuman("adapter", "remove", "generic"); res.Code != 0 || !strings.Contains(res.Stdout, "the codex adapter still uses it") {
		t.Fatalf("remove generic: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	if !strings.Contains(readText(t, filepath.Join(dir, "AGENTS.md")), "agentready:begin") || !exists(filepath.Join(dir, ".agents", "skills", "agentready-start")) {
		t.Fatal("codex still needs the block and the skills")
	}
	if res := r.Must(t, "adapter", "status", "codex", "--json"); !strings.Contains(res.Stdout, `"missing": 0`) {
		t.Fatalf("status:\n%s", res.Stdout)
	}
	if res := r.RunHuman("adapter", "remove", "codex"); res.Code != 0 {
		t.Fatalf("remove codex: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	if got := readText(t, filepath.Join(dir, "AGENTS.md")); got != "# Mine\n" || exists(filepath.Join(dir, ".agents", "skills")) {
		t.Fatalf("AGENTS.md:\n%q", got)
	}
}
