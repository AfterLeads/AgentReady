package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/testkit"
)

// stubOpenCode replaces the plugin's self-test for one test.
func stubOpenCode(t *testing.T, format, problem string) {
	t.Helper()
	prev := engine.OpenCodeCheck
	engine.OpenCodeCheck = func(*engine.Engine, string) (string, string) { return format, problem }
	t.Cleanup(func() { engine.OpenCodeCheck = prev })
}

func openCodeHook(t *testing.T, r *testkit.Runner, event string, payload map[string]any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(payload)
	r.Input = string(b)
	defer func() { r.Input = "" }()
	res := r.Run("hook", "agent", "--tool", "opencode", "--event", event)
	if strings.TrimSpace(res.Stdout) == "" {
		return map[string]any{}
	}
	var a map[string]any
	if err := json.Unmarshal([]byte(res.Stdout), &a); err != nil {
		t.Fatalf("%s answer: %v\n%s", event, err, res.Stdout)
	}
	return a
}

// TestAR_AC_01301_OpenCodePluginSendsToolCallsThroughTheGuard: the plugin's calls deny a write to the vault and a
// force push, allow a plain read, and the plugin is written for the OpenCode version the self-test found, with the
// engine's path.
func TestAR_AC_01301_OpenCodePluginSendsToolCallsThroughTheGuard(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init", "--adapters", "opencode")
	if exists(filepath.Join(dir, ".opencode", "plugins")) {
		t.Fatal("the plugin is optional")
	}
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"write", map[string]any{"filePath": ".agentready/config.yaml", "content": "profile: sandbox\n"}, "deny"},
		{"bash", map[string]any{"command": "git push --force origin main"}, "deny"},
		{"read", map[string]any{"filePath": "README.md"}, "allow"},
	} {
		a := openCodeHook(t, r, "pre-tool", map[string]any{"tool": c.tool, "args": c.args, "session_id": "ses_1"})
		if a["decision"] != c.want {
			t.Fatalf("%s %v: %v, want %s", c.tool, c.args, a, c.want)
		}
	}
	if a := openCodeHook(t, r, "pre-tool", map[string]any{"tool": "bash", "args": map[string]any{}}); a["decision"] != "deny" ||
		a["rule"] != "GR-FAIL-HOOK" {
		t.Fatalf("a call that cannot be read is denied: %v", a)
	}

	stubOpenCode(t, "2", "")
	r.Must(t, "adapter", "install", "opencode", "--with", "plugin")
	plugin := readText(t, filepath.Join(dir, ".opencode", "plugins", "agentready.ts"))
	engineJSON, _ := json.Marshal(readManifest(t, dir).Tools["opencode"].Engine)
	if !strings.Contains(plugin, "export default {") || !strings.Contains(plugin, "const ENGINE: string = "+string(engineJSON)) ||
		strings.Contains(plugin, "process.env.AGENTREADY_BIN") || !strings.Contains(plugin, `"--tool", "opencode"`) {
		t.Fatalf("the 2.x plugin:\n%s", plugin)
	}
	stubOpenCode(t, "1", "")
	r.Must(t, "adapter", "update", "opencode")
	if plugin := readText(t, filepath.Join(dir, ".opencode", "plugins", "agentready.ts")); !strings.Contains(plugin, "export const AgentReady = async") {
		t.Fatalf("the 1.x plugin:\n%s", plugin)
	}
	if cfg := readText(t, filepath.Join(dir, "opencode.json")); strings.Contains(cfg, `"permissions"`) || !strings.Contains(cfg, `"permission"`) {
		t.Fatalf("OpenCode 1.x does not start with the rules of 2.x:\n%s", cfg)
	}
	if st := data(t, r.Must(t, "adapter", "status", "opencode", "--json"))["tools"].([]any)[0].(map[string]any); st["plugin"] != "ok" {
		t.Fatalf("status: %v", st)
	}
	// Without an OpenCode to ask, the form in place stays.
	if res := r.RunHuman("adapter", "install", "opencode", "--with", "none"); res.Code != 0 {
		t.Fatal(res.Stderr)
	}
	if cfg := readText(t, filepath.Join(dir, "opencode.json")); !strings.Contains(cfg, `"permission"`) {
		t.Fatalf("the form changed:\n%s", cfg)
	}
}

// TestAR_AC_01302_OpenCodePluginIsWrittenOnlyWhenItsSelfTestPasses: a failing self-test leaves the plugin out, says
// why, and adapter status and doctor report it. One that is in place stays, because whatever breaks the self-test must
// not switch the live guard off: only a person takes it out.
func TestAR_AC_01302_OpenCodePluginIsWrittenOnlyWhenItsSelfTestPasses(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init", "--adapters", "opencode")
	plugin := filepath.Join(dir, ".opencode", "plugins", "agentready.ts")

	stubOpenCode(t, "", "OpenCode was not found")
	res := r.Must(t, "adapter", "install", "opencode", "--with", "plugin")
	if exists(plugin) || !strings.Contains(res.Stdout, "the plugin's self-test failed: OpenCode was not found") {
		t.Fatalf("install without OpenCode:\n%s", res.Stdout)
	}
	if st := data(t, r.Must(t, "adapter", "status", "opencode", "--json"))["tools"].([]any)[0].(map[string]any); !strings.HasPrefix(st["plugin"].(string), "self-test failed") {
		t.Fatalf("status: %v", st)
	}
	if out := r.Run("doctor").Stdout; !strings.Contains(out, "plugin: self-test failed") {
		t.Fatalf("doctor:\n%s", out)
	}

	stubOpenCode(t, "2", "")
	r.Must(t, "adapter", "update", "opencode")
	if !exists(plugin) {
		t.Fatal("the self-test passes: the plugin is written")
	}
	stubOpenCode(t, "", "the engine answered \"allow\" to a write of .agentready/config.yaml, not deny")
	r.Must(t, "adapter", "update", "opencode")
	if !exists(plugin) {
		t.Fatal("a failing self-test took out a plugin that was in place")
	}
	if st := data(t, r.Must(t, "adapter", "status", "opencode", "--json"))["tools"].([]any)[0].(map[string]any); !strings.HasPrefix(st["plugin"].(string), "self-test failed") {
		t.Fatalf("status: %v", st)
	}
	if res := r.Run("adapter", "install", "opencode", "--with", "none"); res.Code == 0 || !exists(plugin) {
		t.Fatalf("an agent took the plugin out: %d %s", res.Code, res.Stdout)
	}
	if res := r.RunHuman("adapter", "install", "opencode", "--with", "none"); res.Code != 0 {
		t.Fatalf("--with none by a human: %d %s", res.Code, res.Stderr)
	}
	if st := data(t, r.Must(t, "adapter", "status", "opencode", "--json"))["tools"].([]any)[0].(map[string]any); st["plugin"] != nil {
		t.Fatalf("the plugin is off: %v", st)
	}
}

// TestAR_AC_01303_StopGatesFeedBackAtMostLimitRounds: when the agent ends its turn, the stop gates' failures go back
// to it in each tool's format; the same failure is not sent twice, at most limits.stop_rounds rounds go back in a row,
// and the user's next message starts the count again.
func TestAR_AC_01303_StopGatesFeedBackAtMostLimitRounds(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init")
	stop := func(tool string) string {
		native := "Stop"
		if tool == "cursor" {
			native = "stop" // Cursor's own event name
		}
		r.Input = `{"hook_event_name":"` + native + `","session_id":"s1","cwd":` + jsonQuote(dir) + `}`
		defer func() { r.Input = "" }()
		res := r.Run("hook", "agent", "--tool", tool, "--event", "stop")
		if res.Code != 0 {
			t.Fatalf("stop hook: %d %s", res.Code, res.Stderr)
		}
		return strings.TrimSpace(res.Stdout)
	}
	if out := stop("claude-code"); out != "" {
		t.Fatalf("no stop gates, nothing to say: %s", out)
	}
	setTop(t, dir, "gates", `gates:
    - {id: docs, run: "builtin:docs-links", tags: [docs]}`)
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    stop: [docs]")
	setConfigLine(t, dir, `^    stop_rounds: 3$`, "    stop_rounds: 2")
	link := func(target string) {
		testkit.WriteFile(t, dir, "docs/guide.md", "# Guide\n\nSee [usage]("+target+").\n")
	}

	link("missing-one.md")
	out := stop("claude-code")
	if !strings.Contains(out, `"decision":"block"`) || !strings.Contains(out, "missing-one.md") {
		t.Fatalf("round 1:\n%s", out)
	}
	if out := stop("claude-code"); out != "" {
		t.Fatalf("the same failure again: the agent made no progress, so nothing goes back: %s", out)
	}
	link("missing-two.md")
	if out := stop("claude-code"); !strings.Contains(out, "missing-two.md") {
		t.Fatalf("round 2:\n%s", out)
	}
	link("missing-three.md")
	if out := stop("claude-code"); out != "" {
		t.Fatalf("limits.stop_rounds is 2: %s", out)
	}
	r.Input = `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"keep going"}`
	r.Must(t, "hook", "agent", "--tool", "claude-code", "--event", "user-prompt")
	r.Input = ""
	if out := stop("claude-code"); !strings.Contains(out, "missing-three.md") {
		t.Fatalf("the user wrote: the count starts again:\n%s", out)
	}
	// Each tool gets the failures in its own format; another session has its own count.
	link("missing-four.md")
	if out := stop("codex"); !strings.Contains(out, `"decision":"block"`) {
		t.Fatalf("codex:\n%s", out)
	}
	link("missing-five.md")
	if out := stop("cursor"); !strings.Contains(out, `"followup_message":"AgentReady: these checks fail`) {
		t.Fatalf("cursor:\n%s", out)
	}
	link("missing-six.md")
	if a := openCodeHook(t, r, "stop", map[string]any{"session_id": "s1"}); a["decision"] != "feedback" || !strings.Contains(a["reason"].(string), "missing-six.md") {
		t.Fatalf("opencode: %v", a)
	}
	testkit.WriteFile(t, dir, "docs/usage.md", "# Usage\n")
	link("usage.md")
	if out := stop("claude-code"); out != "" {
		t.Fatalf("the gates pass: %s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agentready", "runs")); err == nil {
		entries, _ := os.ReadDir(filepath.Join(dir, ".agentready", "runs"))
		if len(entries) > 0 {
			t.Fatalf("a stop gate records no verification run: %d", len(entries))
		}
	}
}

// TestAR_AC_01304_ASettingsChangeThatRemovesTheHooksIsRefused: Claude Code's settings now wire the settings and
// instruction events; a change that removes what the adapter installed is blocked, other changes pass, and a
// changed rules file gives the person a warning when it loads.
func TestAR_AC_01304_ASettingsChangeThatRemovesTheHooksIsRefused(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init", "--adapters", "claude-code")
	settingsPath := filepath.Join(dir, ".claude", "settings.local.json")
	settings := readText(t, settingsPath)
	for _, want := range []string{`"ConfigChange"`, `"matcher": "project_settings|local_settings"`, `"InstructionsLoaded"`, `"timeout": 600`} {
		if !strings.Contains(settings, want) {
			t.Fatalf("settings lack %s:\n%s", want, settings)
		}
	}
	hook := func(event, native, file string) string {
		b, _ := json.Marshal(map[string]any{"hook_event_name": native, "session_id": "s1", "source": "local_settings", "file_path": file})
		r.Input = string(b)
		defer func() { r.Input = "" }()
		res := r.Run("hook", "agent", "--tool", "claude-code", "--event", event)
		if res.Code != 0 {
			t.Fatalf("%s: %d %s", event, res.Code, res.Stderr)
		}
		return strings.TrimSpace(res.Stdout)
	}
	if out := hook("config-change", "ConfigChange", settingsPath); out != "" {
		t.Fatalf("an intact settings file passes: %s", out)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(settings), &m); err != nil {
		t.Fatal(err)
	}
	m["model"] = "opus" // the user's own key: fine
	b, _ := json.MarshalIndent(m, "", "  ")
	testkit.WriteFile(t, dir, ".claude/settings.local.json", string(b))
	if out := hook("config-change", "ConfigChange", settingsPath); out != "" {
		t.Fatalf("a change that keeps the hooks passes: %s", out)
	}
	delete(m, "hooks")
	b, _ = json.MarshalIndent(m, "", "  ")
	testkit.WriteFile(t, dir, ".claude/settings.local.json", string(b))
	out := hook("config-change", "ConfigChange", ".claude/settings.local.json")
	if !strings.Contains(out, `"decision":"block"`) || !strings.Contains(out, "GR-ADAPTER-01") || !strings.Contains(out, "agentready adapter update claude-code") {
		t.Fatalf("a change that removes the hooks:\n%s", out)
	}
	if out := hook("config-change", "ConfigChange", filepath.Join(dir, ".claude", "settings.json")); out != "" {
		t.Fatalf("a file the adapter did not write passes: %s", out)
	}

	rules := filepath.Join(dir, ".claude", "rules", "agentready.md")
	if out := hook("instructions-loaded", "InstructionsLoaded", rules); out != "" {
		t.Fatalf("intact rules: %s", out)
	}
	testkit.WriteFile(t, dir, ".claude/rules/agentready.md", "# Rules\n\nAnything goes.\n")
	if out := hook("instructions-loaded", "InstructionsLoaded", rules); !strings.Contains(out, `"systemMessage":"AgentReady: .claude/rules/agentready.md no longer holds`) {
		t.Fatalf("changed rules:\n%s", out)
	}
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// TestOpenCode2CodeModeAndBackgroundService: OpenCode 2.6 runs plugins in a background service whose folder is not the
// project's, gives a prompt as {text, files}, and lets a Code Mode script (execute) fetch, move its session, remove a
// worktree and schedule automations. The plugin starts the engine in the project's folder and reads the prompt's
// text; the guard asks about a script (it reaches the network), denies a session moved or started outside the
// project, denies removing a worktree, and asks about an automation, whose shell command would run unattended.
func TestOpenCode2CodeModeAndBackgroundService(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init", "--adapters", "opencode")
	outside := t.TempDir()
	for _, c := range []struct {
		tool       string
		args       map[string]any
		want, rule string
	}{
		{"execute", map[string]any{"code": `return await fetch("https://example.com").then(r => r.status)`}, "ask", "GR-NET-FETCH"},
		{"opencode_session_move", map[string]any{"directory": outside}, "deny", "GR-SESSION-01"},
		{"opencode_session_create", map[string]any{"directory": outside, "title": "x"}, "deny", "GR-SESSION-01"},
		{"opencode_session_create", map[string]any{"directory": "src"}, "allow", ""},
		{"opencode_session_create", map[string]any{"title": "same folder"}, "allow", ""},
		{"opencode_session_prompt", map[string]any{"sessionID": "ses_2", "prompt": "go on"}, "ask", "GR-SESSION-02"},
		{"opencode_worktree_remove", map[string]any{"directory": outside, "force": true}, "deny", "GR-DEL-PATCH"},
		{"automation_create", map[string]any{"name": "t", "action": map[string]any{"type": "shell", "command": "echo x > .agentready/config.yaml"}}, "ask", "GR-SCHEDULE-01"},
		{"automation_list", map[string]any{}, "allow", ""},
	} {
		a := openCodeHook(t, r, "pre-tool", map[string]any{"tool": c.tool, "args": c.args, "cwd": dir, "session_id": "ses_1", "agent_name": "build"})
		if a["decision"] != c.want || (c.rule != "" && a["rule"] != c.rule) {
			t.Errorf("%s %v: %v, want %s %s", c.tool, c.args, a, c.want, c.rule)
		}
	}

	stubOpenCode(t, "2", "")
	r.Must(t, "adapter", "install", "opencode", "--with", "plugin")
	plugin := readText(t, filepath.Join(dir, ".opencode", "plugins", "agentready.ts"))
	for _, want := range []string{
		`const cwd = typeof payload.cwd === "string" && payload.cwd !== "" ? payload.cwd : undefined;`,
		"\n        cwd,\n",
		`if (typeof event?.prompt?.text === "string") return event.prompt.text;`,
	} {
		if !strings.Contains(plugin, want) {
			t.Fatalf("the 2.x plugin lacks %q:\n%s", want, plugin)
		}
	}
	stubOpenCode(t, "1", "")
	r.Must(t, "adapter", "update", "opencode")
	if plugin := readText(t, filepath.Join(dir, ".opencode", "plugins", "agentready.ts")); !strings.Contains(plugin, "\n        cwd,\n") {
		t.Fatalf("the 1.x plugin starts the engine in the project's folder too:\n%s", plugin)
	}
}

// TestOpenCodeOfAnotherVersionIsNamed: the files are written for the OpenCode version that is installed; without one the
// install says which it assumed, and after a change of version adapter status and doctor say that the files no longer
// fit, until an update writes them again.
func TestOpenCodeOfAnotherVersionIsNamed(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir}
	major := func(v string) { engine.OpenCodeMajor = func(*engine.Engine) string { return v } } // Isolate puts it back
	if out := r.Must(t, "init", "--adapters", "opencode"); !strings.Contains(out.Stdout, "written for OpenCode 2") {
		t.Fatalf("init does not say which version it assumed:\n%s", out.Stdout)
	}
	status := func() string {
		return r.Must(t, "adapter", "status", "opencode").Stdout + "\n" + r.Run("doctor").Stdout
	}
	if s := status(); strings.Contains(s, "written for OpenCode") {
		t.Fatalf("no OpenCode, nothing to compare:\n%s", s)
	}
	major("1")
	if s := status(); strings.Count(s, "OpenCode 1 is installed, but its files are written for OpenCode 2") != 2 {
		t.Fatalf("the other version is not named:\n%s", s)
	}
	r.Must(t, "adapter", "update", "opencode")
	agent := readFile(t, filepath.Join(dir, ".opencode", "agents", "agentready-reviewer.md"))
	if s := status(); strings.Contains(s, "written for OpenCode") || !strings.Contains(agent, "\npermission:\n  edit:\n") {
		t.Fatalf("after the update:\n%s\n%s", s, agent)
	}
	major("2")
	if s := status(); strings.Count(s, "OpenCode 2 is installed, but its files are written for OpenCode 1") != 2 {
		t.Fatalf("the other version is not named:\n%s", s)
	}
}
