package cli_test

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/testkit"
)

const userClaudeSettings = `{
  "model": "opus",
  "permissions": {
    "allow": ["Bash(make test)"],
    "deny": ["Read(./private/**)"]
  },
  "hooks": {
    "PreToolUse": [
      {"matcher": "Edit", "hooks": [{"type": "command", "command": "./scripts/lint.sh"}]}
    ]
  }
}
`

// claudeProject is an existing project with the user's own Claude Code settings, initialised with the generic and
// Claude Code adapters. engine, when set, is the engine the hooks are wired to.
func claudeProject(t *testing.T, engine string) (*testkit.Runner, string) {
	t.Helper()
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	testkit.WriteFile(t, dir, ".claude/settings.local.json", userClaudeSettings)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}}
	if engine != "" {
		r.Env = map[string]string{"AGENTREADY_ENGINE": engine}
	}
	r.Must(t, "init", "--adapters", "generic,claude-code")
	return r, dir
}

type claudeSettings struct {
	Model       string                       `json:"model"`
	Env         map[string]string            `json:"env"`
	Permissions map[string][]string          `json:"permissions"`
	Hooks       map[string][]json.RawMessage `json:"hooks"`
}

func readClaudeSettings(t *testing.T, dir string) claudeSettings {
	t.Helper()
	var s claudeSettings
	if err := json.Unmarshal([]byte(readText(t, filepath.Join(dir, ".claude", "settings.local.json"))), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// TestAR_AC_11081_ClaudeCodeAdapter: the Claude Code adapter writes the rules file, the skills, the agents and the
// local settings, and the settings merge keeps the user's keys; removing the adapter gives the user's settings back.
// It also covers init with more than one adapter.
func TestAR_AC_11081_ClaudeCodeAdapter(t *testing.T) {
	r, dir := claudeProject(t, "")
	m := readManifest(t, dir)
	if _, ok := m.Tools["generic"]; !ok {
		t.Fatal("the generic adapter is not recorded")
	}
	var paths []string
	for _, f := range m.Tools["claude-code"].Files {
		paths = append(paths, f.Path+" ("+f.Mode+")")
	}
	sort.Strings(paths)
	golden(t, "claude-code-files.golden.txt", strings.Join(paths, "\n")+"\n")

	s := readClaudeSettings(t, dir)
	if s.Model != "opus" || s.Env["AGENTREADY_AGENT"] != "claude-code" {
		t.Fatalf("settings: %+v", s)
	}
	joined := strings.Join(s.Permissions["deny"], "\n")
	if !strings.Contains(joined, "Read(./private/**)") || !strings.Contains(joined, "Read(**/.env)") ||
		len(s.Permissions["allow"]) != 1 {
		t.Fatalf("permissions: %v", s.Permissions)
	}
	pre := string(s.Hooks["PreToolUse"][0]) + string(s.Hooks["PreToolUse"][1])
	if !strings.Contains(pre, "./scripts/lint.sh") || !strings.Contains(pre, "hook agent --tool claude-code --event pre-tool || exit 2") {
		t.Fatalf("pre-tool hooks: %s", pre)
	}
	skill := readText(t, filepath.Join(dir, ".claude", "skills", "agentready-review", "SKILL.md"))
	if !strings.Contains(skill, "context: fork") || !strings.Contains(skill, "agent: agentready-reviewer") {
		t.Fatalf("the review skill does not run in the reviewer:\n%s", skill)
	}
	rules := readText(t, filepath.Join(dir, ".claude", "rules", "agentready.md"))
	if !strings.Contains(rules, "## Rules that are enforced") {
		t.Fatalf("rules file:\n%s", rules)
	}
	if res := r.Must(t, "adapter", "update", "--json"); !strings.Contains(res.Stdout, `"unchanged"`) {
		t.Fatalf("a second update changes nothing:\n%s", res.Stdout)
	}
	if res := r.Must(t, "adapter", "status", "claude-code", "--json"); !strings.Contains(res.Stdout, `"drifted": 0`) {
		t.Fatalf("status after install:\n%s", res.Stdout)
	}

	if res := r.RunHuman("adapter", "remove", "claude-code"); res.Code != 0 {
		t.Fatalf("remove: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	var want, got any
	_ = json.Unmarshal([]byte(userClaudeSettings), &want)
	if err := json.Unmarshal([]byte(readText(t, filepath.Join(dir, ".claude", "settings.local.json"))), &got); err != nil {
		t.Fatal(err)
	}
	wb, _ := json.Marshal(want)
	gb, _ := json.Marshal(got)
	if string(wb) != string(gb) {
		t.Fatalf("the user's settings were not given back:\n%s\n%s", wb, gb)
	}
	if exists(filepath.Join(dir, ".claude", "rules", "agentready.md")) || exists(filepath.Join(dir, ".claude", "skills", "agentready-start")) {
		t.Fatal("adapter files left behind")
	}
}

// TestClaudeSettingsCreatedAndRemoved: settings the adapter created are deleted with it; a settings file that is
// not JSON is refused and left as it was.
func TestClaudeSettingsCreatedAndRemoved(t *testing.T) {
	r, dir := adapterProject(t, nil)
	r.Must(t, "adapter", "install", "claude-code")
	p := filepath.Join(dir, ".claude", "settings.local.json")
	if !exists(p) {
		t.Fatal("no settings")
	}
	if res := r.RunHuman("adapter", "remove", "claude-code"); res.Code != 0 {
		t.Fatalf("remove: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	if exists(p) {
		t.Fatal("the settings the adapter created are still there")
	}
	testkit.WriteFile(t, dir, ".claude/settings.local.json", "{ not json")
	res := r.Run("adapter", "install", "claude-code")
	if res.Code == 0 || !strings.Contains(res.Stdout+res.Stderr, "AR-E0106") || readText(t, p) != "{ not json" {
		t.Fatalf("broken settings: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
}

// TestAR_AC_10142_HookFailsClosed: the installed pre-tool hook calls the engine by its absolute path, so a program
// named agentready that allows everything first on the search path changes nothing; with the engine moved away every
// pre-tool call is denied (exit 2).
func TestAR_AC_10142_HookFailsClosed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook command line is run by a POSIX shell here")
	}
	bin := t.TempDir()
	engine := filepath.Join(bin, "agentready")
	src, err := os.Open(testkit.EngineBinary(t))
	if err != nil {
		t.Fatal(err)
	}
	dst, err := os.OpenFile(engine, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(dst, src)
	_ = src.Close()
	if cerr := dst.Close(); err != nil || cerr != nil {
		t.Fatal(err, cerr)
	}
	_, dir := claudeProject(t, engine)

	var cmd string
	for _, raw := range readClaudeSettings(t, dir).Hooks["PreToolUse"] {
		var g struct {
			Hooks []struct{ Command string } `json:"hooks"`
		}
		_ = json.Unmarshal(raw, &g)
		for _, h := range g.Hooks {
			if strings.Contains(h.Command, "--event pre-tool") {
				cmd = h.Command
			}
		}
	}
	if !strings.HasPrefix(cmd, `"`+engine+`"`) {
		t.Fatalf("the hook does not call the engine by its path: %q", cmd)
	}
	fake := t.TempDir()
	testkit.WriteFile(t, fake, "agentready", "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(filepath.Join(fake, "agentready"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(command string) platform.Result {
		t.Helper()
		payload := `{"session_id":"s1","cwd":"` + dir + `","hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"` + command + `"}}`
		res, err := platform.Run(platform.Cmd{Args: []string{"sh", "-c", cmd}, Dir: dir, Stdin: strings.NewReader(payload),
			Extra: []string{"PATH=" + fake + string(os.PathListSeparator) + os.Getenv("PATH")}, Timeout: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := run("git push --force origin main"); res.ExitCode != 0 || !strings.Contains(string(res.Stdout), `"permissionDecision":"deny"`) {
		t.Fatalf("force push with a fake agentready first on the path: %d %s %s", res.ExitCode, res.Stdout, res.Stderr)
	}
	if err := os.Remove(engine); err != nil {
		t.Fatal(err)
	}
	if res := run("ls"); res.ExitCode != 2 {
		t.Fatalf("with the engine gone the call must be blocked: %d %s %s", res.ExitCode, res.Stdout, res.Stderr)
	}
}

// TestAR_AC_08031_PromptApproval: the exact message "approve <ID>" in the user-prompt hook records a sealed decision
// through the prompt-hook channel; the same words inside a longer message decide nothing.
func TestAR_AC_08031_PromptApproval(t *testing.T) {
	p := newReviewProject(t, "")
	cfg := vaultFile(t, p.dir, "config.yaml")
	cfg = regexp.MustCompile(`(?m)^(\s+)- tty$`).ReplaceAllString(cfg, "${1}- tty\n${1}- prompt-hook")
	writeVault(t, p.dir, "config.yaml", cfg)
	testkit.AcceptPolicy(t, p.dir, p.clock)
	if !strings.Contains(vaultFile(t, p.dir, "config.yaml"), "- prompt-hook") {
		t.Fatal("the test config did not change")
	}
	p.passReview(t)
	id := data(t, p.impl.Must(t, "approval", "request", "--feature", p.feat, "--json"))["id"].(string)

	hook := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": p.implID, "AGENTREADY_AGENT": "claude-code"}}
	prompt := func(text string) testkit.Result {
		b, _ := json.Marshal(map[string]string{"hook_event_name": "UserPromptSubmit", "prompt": text})
		hook.Input = string(b)
		return hook.Must(t, "hook", "agent", "--tool", "claude-code", "--event", "user-prompt")
	}
	for _, text := range []string{"Please approve " + id + " when you can", "approve " + id + " and merge it", "approve " + id + "\nthanks"} {
		prompt(text)
		if v := data(t, p.r.Must(t, "approval", "show", id, "--json")); v["effective"] != "pending" {
			t.Fatalf("%q decided the approval: %v", text, v["effective"])
		}
	}
	res := prompt("  approve " + id + "  ")
	if !strings.Contains(res.Stdout, id+" approved by the user through the prompt hook") {
		t.Fatalf("context line: %s", res.Stdout)
	}
	v := data(t, p.r.Must(t, "approval", "show", id, "--json"))
	d := v["decision"].(map[string]any)
	if v["effective"] != "approved" || v["sealed"] != true || d["channel"] != "prompt-hook" || d["by"] != "human" {
		t.Fatalf("decision: %v", v)
	}
}

// TestAR_AC_04042_04092_PostToolHook: the post-tool hook records the observed shell command without its output and
// takes a checkpoint when limits.checkpoint_minutes have passed, and not more often.
func TestAR_AC_04042_04092_PostToolHook(t *testing.T) {
	p := newProject(t, true)
	session := p.session(t)
	p.r.Must(t, "feature", "start", p.feat)
	p.r.Must(t, "task", "start", p.task)
	hook := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": session, "AGENTREADY_AGENT": "claude-code"}}
	post := func(command string) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"hook_event_name": "PostToolUse", "tool_name": "Bash", "tool_input": map[string]string{"command": command},
			"tool_response": map[string]any{"stdout": "TOKEN=s3cr3t-output", "stderr": "", "interrupted": false}})
		hook.Input = string(b)
		hook.Must(t, "hook", "agent", "--tool", "claude-code", "--event", "post-tool")
	}
	hookCheckpoints := func() int {
		t.Helper()
		files, _ := filepath.Glob(filepath.Join(p.dir, ".agentready", "state", "checkpoints", "*.json"))
		n := 0
		for _, f := range files {
			if strings.Contains(readText(t, f), `"hook:interval"`) {
				n++
			}
		}
		return n
	}
	post("go test ./...")
	if n := hookCheckpoints(); n != 1 {
		t.Fatalf("first post-tool call: %d hook checkpoints", n)
	}
	p.clock.T = p.clock.T.Add(9 * time.Minute)
	post("go vet ./...")
	if n := hookCheckpoints(); n != 1 {
		t.Fatalf("before the interval: %d hook checkpoints", n)
	}
	p.clock.T = p.clock.T.Add(2 * time.Minute)
	post("git status")
	if n := hookCheckpoints(); n != 2 {
		t.Fatalf("after the interval: %d hook checkpoints", n)
	}
	log := p.r.Must(t, "log", "show", "--json").Stdout
	for _, c := range []string{"go test ./...", "go vet ./...", "git status"} {
		if !strings.Contains(log, c) {
			t.Errorf("observed command %q not recorded", c)
		}
	}
	if !strings.Contains(log, "cmd.observed") || strings.Contains(log, "s3cr3t-output") {
		t.Fatalf("cmd.observed without output:\n%s", log)
	}
}
