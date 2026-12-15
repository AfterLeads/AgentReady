package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/testkit"
)

// adapterProject is an existing project initialised with the generic adapter; before runs ahead of init.
func adapterProject(t *testing.T, before func(dir string)) (*testkit.Runner, string) {
	t.Helper()
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	if before != nil {
		before(dir)
	}
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init", "--adapters", "generic")
	return r, dir
}

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type manifest struct {
	Tools map[string]struct {
		Engine  string   `json:"engine"`
		Options []string `json:"options"`
		Files   []struct {
			Path string `json:"path"`
			Mode string `json:"mode"`
		} `json:"files"`
	} `json:"tools"`
}

func readManifest(t *testing.T, dir string) manifest {
	t.Helper()
	var m manifest
	if err := json.Unmarshal([]byte(readText(t, filepath.Join(dir, ".agentready", "kit", "adapters.json"))), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// TestAR_AC_01043_InitAdapters: init sets up the named adapters and records them; an unknown tool is refused.
func TestAR_AC_01043_InitAdapters(t *testing.T) {
	_, dir := adapterProject(t, nil)
	m := readManifest(t, dir)
	g, ok := m.Tools["generic"]
	if !ok || len(g.Files) < 5 || g.Engine == "" {
		t.Fatalf("manifest: %+v", m)
	}
	if !exists(filepath.Join(dir, ".agents", "skills", "agentready-start", "SKILL.md")) || !exists(filepath.Join(dir, "AGENTS.md")) {
		t.Fatal("the generic adapter's skills or pointer are missing")
	}

	testkit.Isolate(t)
	other := testkit.ExistingProject(t)
	res := (&testkit.Runner{Dir: other}).Run("init", "--adapters", "generic,no-such-tool")
	if res.Code == 0 || !strings.Contains(res.Stdout+res.Stderr, "no-such-tool") {
		t.Fatalf("unknown tool: exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
}

// TestAR_AC_11071_GenericAdapter: AGENTS.md gets only the pointer block, the user's text stays, a second install
// changes nothing, and a tracked AGENTS.md is left alone under privacy.agents_md auto.
func TestAR_AC_11071_GenericAdapter(t *testing.T) {
	const mine = "# Our agents\n\nUse tabs.\n"
	r, dir := adapterProject(t, func(dir string) { testkit.WriteFile(t, dir, "AGENTS.md", mine) })
	text := readText(t, filepath.Join(dir, "AGENTS.md"))
	if !strings.HasPrefix(text, mine) || !strings.Contains(text, "<!-- agentready:begin v1 -->") ||
		!strings.Contains(text, ".agentready/AGENTREADY.md") || strings.Count(text, "agentready:begin") != 1 {
		t.Fatalf("AGENTS.md:\n%s", text)
	}
	d := data(t, r.Must(t, "adapter", "install", "generic", "--json"))
	ch := d["adapters"].([]any)[0].(map[string]any)
	if ch["action"] != "unchanged" || readText(t, filepath.Join(dir, "AGENTS.md")) != text {
		t.Fatalf("second install: %v", ch)
	}

	testkit.Isolate(t)
	tracked := testkit.ExistingProject(t)
	testkit.WriteFile(t, tracked, "AGENTS.md", mine)
	testkit.Git(t, tracked, "add", "AGENTS.md")
	testkit.Git(t, tracked, "commit", "-q", "-m", "agents")
	rt := &testkit.Runner{Dir: tracked}
	rt.Must(t, "init", "--adapters", "generic")
	if got := readText(t, filepath.Join(tracked, "AGENTS.md")); got != mine {
		t.Fatalf("tracked AGENTS.md changed:\n%s", got)
	}
	if !exists(filepath.Join(tracked, ".agents", "skills", "agentready-plan", "SKILL.md")) {
		t.Fatal("skills missing")
	}
}

// TestAR_AC_11121_AdapterLifecycle: install, status, update and remove work from the manifest; remove deletes only
// managed content and restores what an adapter replaced; the exclude entries go with it.
func TestAR_AC_11121_AdapterLifecycle(t *testing.T) {
	const own = "---\nname: agentready-start\n---\nmy own skill\n"
	r, dir := adapterProject(t, func(dir string) {
		testkit.WriteFile(t, dir, ".agents/skills/agentready-start/SKILL.md", own)
		testkit.WriteFile(t, dir, ".agents/skills/mine/SKILL.md", "mine\n")
	})
	skill := filepath.Join(dir, ".agents", "skills", "agentready-start", "SKILL.md")
	if readText(t, skill) == own {
		t.Fatal("the adapter's skill was not written")
	}
	st := data(t, r.Must(t, "adapter", "status", "--json"))
	tool := st["tools"].([]any)[0].(map[string]any)
	if tool["tool"] != "generic" || tool["probe"] != "ok" || tool["drifted"].(float64) != 0 || len(tool["matrix"].([]any)) != 10 {
		t.Fatalf("status: %v", tool)
	}
	if err := os.WriteFile(skill, []byte("edited by hand\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := data(t, r.Must(t, "adapter", "update", "--json"))
	ch := d["adapters"].([]any)[0].(map[string]any)
	if ch["action"] != "updated" || len(ch["backed_up"].([]any)) != 1 {
		t.Fatalf("update: %v", ch)
	}
	if res := r.Run("adapter", "remove", "generic"); res.Code == 0 {
		t.Fatal("an agent removed an adapter")
	}
	r.Env = map[string]string{}
	if res := r.RunHuman("adapter", "remove", "generic"); res.Code != 0 {
		t.Fatalf("remove: %d\n%s\n%s", res.Code, res.Stdout, res.Stderr)
	}
	if readText(t, skill) != own {
		t.Errorf("the user's replaced skill was not restored: %q", readText(t, skill))
	}
	if readText(t, filepath.Join(dir, ".agents", "skills", "mine", "SKILL.md")) != "mine\n" {
		t.Error("an unmanaged skill changed")
	}
	if exists(filepath.Join(dir, ".agents", "skills", "agentready-plan")) || exists(filepath.Join(dir, "AGENTS.md")) {
		t.Error("managed content left behind")
	}
	if ex := readText(t, filepath.Join(dir, ".git", "info", "exclude")); strings.Contains(ex, "AgentReady adapter generic") {
		t.Errorf("exclude entries left:\n%s", ex)
	}
	if m := readManifest(t, dir); len(m.Tools) != 0 {
		t.Errorf("manifest still lists %v", m.Tools)
	}
}

// TestAR_AC_00172_ForeignContentUntouched: bytes outside the markers survive install and remove exactly, CRLF and
// a missing final newline included.
func TestAR_AC_00172_ForeignContentUntouched(t *testing.T) {
	const mine = "# Rules\r\n\r\nNo tabs.\r\nLast line without newline"
	r, dir := adapterProject(t, func(dir string) { testkit.WriteFile(t, dir, "AGENTS.md", mine) })
	path := filepath.Join(dir, "AGENTS.md")
	if got := readText(t, path); !strings.HasPrefix(got, mine) || strings.Count(got, "\n") != strings.Count(got, "\r\n") {
		t.Fatalf("after install: %q", got)
	}
	r.Must(t, "adapter", "update")
	if res := r.RunHuman("adapter", "remove", "generic"); res.Code != 0 {
		t.Fatalf("remove: %s", res.Stderr)
	}
	if got := readText(t, path); got != mine {
		t.Fatalf("after remove: %q, want %q", got, mine)
	}
}

// TestAR_AC_00192_AdapterFilesUntracked: everything an adapter writes is excluded, so git sees no change.
func TestAR_AC_00192_AdapterFilesUntracked(t *testing.T) {
	_, dir := adapterProject(t, nil)
	if s := testkit.Git(t, dir, "status", "--porcelain", "--untracked-files=all"); s != "" {
		t.Fatalf("git sees changes:\n%s", s)
	}
	for _, f := range readManifest(t, dir).Tools["generic"].Files {
		if out := testkit.Git(t, dir, "check-ignore", "--no-index", f.Path); out != f.Path {
			t.Errorf("%s is not excluded (%q)", f.Path, out)
		}
	}
}

// TestAR_AC_01113_DoctorAdapters: doctor reports a hand edit as drift and a hook that no longer answers as a failure.
func TestAR_AC_01113_DoctorAdapters(t *testing.T) {
	r, dir := adapterProject(t, nil)
	if res := r.Run("doctor"); !strings.Contains(res.Stdout, "adapter generic") {
		t.Fatalf("doctor:\n%s", res.Stdout)
	}
	if err := os.WriteFile(filepath.Join(dir, ".agents", "skills", "agentready-plan", "SKILL.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := r.Run("doctor")
	if !strings.Contains(res.Stdout, "drift") || !strings.Contains(res.Stdout, "agentready adapter update generic") {
		t.Fatalf("drift not reported:\n%s", res.Stdout)
	}
	r.Must(t, "adapter", "update")
	r.Env = map[string]string{"AGENTREADY_ENGINE": filepath.Join(dir, "no-such-engine")}
	r.Must(t, "adapter", "update")
	r.Env = nil
	res = r.Run("doctor")
	if res.Code == 0 || !strings.Contains(res.Stdout, "dry-run hook call failed") {
		t.Fatalf("a dead hook passed:\n%d %s", res.Code, res.Stdout)
	}
}

// TestAR_AC_11161_AdapterStatusGolden: the status names the files, the engine, the hook and the degradation matrix.
func TestAR_AC_11161_AdapterStatusGolden(t *testing.T) {
	r, _ := adapterProject(t, nil)
	out := r.Must(t, "adapter", "status").Stdout
	out = regexp.MustCompile(`(?m)^Engine   : .* \(ok\)$`).ReplaceAllString(out, "Engine   : <engine> (ok)")
	golden(t, "adapter-status.golden.txt", out)
}

// TestAR_AC_11141_Orientation: the session-start hook answers with the orientation: state, active work, pending
// human items and the first command, within the line budget.
func TestAR_AC_11141_Orientation(t *testing.T) {
	r, _ := adapterProject(t, nil)
	r.Input = `{"session_id":"s1","cwd":"/x","hook_event_name":"SessionStart","source":"startup"}`
	res := r.Must(t, "hook", "agent", "--tool", "claude-code", "--event", "session-start")
	var out struct {
		H struct {
			Event   string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &out); err != nil {
		t.Fatalf("%v\n%s", err, res.Stdout)
	}
	lines := strings.Split(out.H.Context, "\n")
	if out.H.Event != "SessionStart" || len(lines) > 40 || !strings.HasPrefix(lines[len(lines)-2], "Next") ||
		!strings.Contains(lines[len(lines)-1], "AGENTREADY.md") {
		t.Fatalf("orientation (%d lines):\n%s", len(lines), out.H.Context)
	}
}

// TestHookAgentEndToEnd: the hook entry point denies a forbidden call, stays silent on an allowed one, records the
// denial, and denies when the payload is garbage or the tool is unknown.
func TestHookAgentEndToEnd(t *testing.T) {
	r, dir := adapterProject(t, nil)
	hook := func(tool, event, payload string) testkit.Result {
		r.Input = payload
		return r.Run("hook", "agent", "--tool", tool, "--event", event)
	}
	res := hook("claude-code", "pre-tool", `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"git push --force origin main"}}`)
	if res.Code != 0 || !strings.Contains(res.Stdout, `"permissionDecision":"deny"`) {
		t.Fatalf("force push: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if res = hook("claude-code", "pre-tool", `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"ls -la"}}`); res.Code != 0 || res.Stdout != "" {
		t.Fatalf("ls: %d %q", res.Code, res.Stdout)
	}
	if res = hook("cursor", "pre-tool", `{"hook_event_name":"beforeShellExecution","command":"rm -rf .git","workspace_roots":["`+filepath.ToSlash(dir)+`"]}`); !strings.Contains(res.Stdout, `"permission":"deny"`) {
		t.Fatalf("cursor rm: %s", res.Stdout)
	}
	if res = hook("claude-code", "pre-tool", `garbage`); res.Code != 2 || !strings.Contains(res.Stderr, "GR-FAIL-HOOK") {
		t.Fatalf("garbage: %d %s", res.Code, res.Stderr)
	}
	if res = hook("no-such-tool", "pre-tool", `{}`); res.Code != 2 {
		t.Fatalf("unknown tool: %d", res.Code)
	}
	log := r.Must(t, "log", "show", "--json").Stdout
	if !strings.Contains(log, "guard.decision") {
		t.Fatalf("no guard.decision recorded:\n%s", log)
	}
	if res = hook("json", "pre-tool", `{"call":{"kind":"shell","command":"rm -rf src","agent":{}},"prompt":null}`); !strings.Contains(res.Stdout, `"decision":"deny"`) {
		t.Fatalf("json: %s", res.Stdout)
	}
}
