package cli_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/cli"
	"github.com/afterleads/agentready/internal/testkit"
)

// uiTerminal is the terminal of a test run of 'agentready ui': it finds the page's address in what the command
// prints and, when typeCode is set, types back each new confirmation code once (or types an empty line to refuse).
type uiTerminal struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	seen    int
	keys    *io.PipeWriter
	url     chan string
	sentURL bool
	answer  func(code string) string
}

var uiAddress = regexp.MustCompile(`AgentReady settings page: (http://127\.0\.0\.1:\d+/\?t=[0-9a-f]+)`)
var uiCode = regexp.MustCompile(`Type ([A-Z0-9]{4}) to confirm`)

func (u *uiTerminal) Write(p []byte) (int, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.buf.Write(p)
	s := u.buf.String()
	if !u.sentURL {
		if m := uiAddress.FindStringSubmatch(s); m != nil {
			u.sentURL = true
			u.url <- m[1]
		}
	}
	for _, m := range uiCode.FindAllStringSubmatchIndex(s[u.seen:], -1) {
		code := s[u.seen:][m[2]:m[3]]
		u.seen += m[1]
		reply := u.answer(code)
		go func() { _, _ = u.keys.Write([]byte(reply + "\n")) }()
	}
	return len(p), nil
}

func (u *uiTerminal) text() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.buf.String()
}

// uiRun is one run of 'agentready ui' in-process, with its page's address and token.
type uiRun struct {
	t       *testing.T
	base    string
	token   string
	term    *uiTerminal
	keys    *io.PipeWriter
	done    chan int
	out     *bytes.Buffer
	stopped bool
}

func startUI(t *testing.T, dir string, answer func(string) string) *uiRun {
	t.Helper()
	return startUIAt(t, &testkit.Runner{Dir: dir, TTY: true}, answer)
}

// startUIAt runs the page with the runner's environment and terminal.
func startUIAt(t *testing.T, r *testkit.Runner, answer func(string) string) *uiRun {
	t.Helper()
	dir := r.Dir
	pr, pw := io.Pipe()
	term := &uiTerminal{keys: pw, url: make(chan string, 1), answer: answer}
	run := &uiRun{t: t, term: term, keys: pw, done: make(chan int, 1), out: &bytes.Buffer{}}
	go func() {
		run.done <- cli.Main([]string{"ui", "--no-open"}, cli.IO{Stdin: pr, Stdout: run.out, Stderr: term,
			IsTTY: func() bool { return r.TTY }, Getenv: r.Getenv, Cwd: dir})
	}()
	select {
	case u := <-term.url:
		i := strings.Index(u, "/?t=")
		run.base, run.token = u[:i], u[i+4:]
	case code := <-run.done:
		t.Fatalf("ui ended at once with %d:\n%s\n%s", code, run.out.String(), term.text())
	case <-time.After(30 * time.Second):
		t.Fatalf("the page did not start:\n%s", term.text())
	}
	t.Cleanup(func() {
		if !run.stopped {
			go func() { _, _ = pw.Write([]byte("q\n")) }()
			select {
			case <-run.done:
			case <-time.After(30 * time.Second):
				t.Error("ui did not stop")
			}
		}
		_ = pw.Close()
	})
	return run
}

func (u *uiRun) call(method, path string, body any) (int, map[string]any) {
	u.t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			u.t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, u.base+path, rd)
	req.Header.Set("X-AgentReady-Token", u.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", u.base)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		u.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		u.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, b)
	}
	return res.StatusCode, m
}

func (u *uiRun) state() map[string]any {
	u.t.Helper()
	code, st := u.call("GET", "/api/state", nil)
	if code != 200 {
		u.t.Fatalf("state: %d %v", code, st)
	}
	return st
}

// waitPending polls a change that waits for its code until the terminal has answered it.
func (u *uiRun) waitPending(id string) map[string]any {
	u.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		_, p := u.call("GET", "/api/pending?id="+id, nil)
		if p["state"] != "waiting" {
			return p
		}
		time.Sleep(50 * time.Millisecond)
	}
	u.t.Fatalf("the change still waits:\n%s", u.term.text())
	return nil
}

// close presses Close settings and returns what the command printed on standard output.
func (u *uiRun) close() string {
	u.t.Helper()
	if code, _ := u.call("POST", "/api/close", map[string]any{}); code != 200 {
		u.t.Fatalf("close: %d", code)
	}
	select {
	case code := <-u.done:
		u.stopped = true
		if code != 0 {
			u.t.Fatalf("ui exit %d:\n%s\n%s", code, u.out.String(), u.term.text())
		}
	case <-time.After(30 * time.Second):
		u.t.Fatal("ui did not stop after Close settings")
	}
	return u.out.String()
}

func configText(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, ".agentready", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func saveAction(st map[string]any, edit func(cfg map[string]any)) map[string]any {
	cfg := st["config"].(map[string]any)
	edit(cfg)
	return map[string]any{"kind": "save", "config": cfg, "base_sha": st["sha"]}
}

func guard(cfg map[string]any) map[string]any { return cfg["guard"].(map[string]any) }

func TestUISavesSettingsAndAsksForACodeBeforeLooseningThem(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	(&testkit.Runner{Dir: dir}).Must(t, "init", "--json")
	run := startUI(t, dir, func(code string) string { return code })

	// The page itself, with its token.
	res, err := http.Get(run.base + "/?t=" + run.token)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(page), "AgentReady") || res.Header.Get("Content-Security-Policy") == "" {
		t.Fatalf("page: %d %s", res.StatusCode, res.Header)
	}

	st := run.state()
	if st["exists"] != true || st["can_confirm"] != true || !strings.HasSuffix(filepath.ToSlash(st["config_path"].(string)), ".agentready/config.yaml") {
		t.Fatalf("state: exists %v can_confirm %v path %v", st["exists"], st["can_confirm"], st["config_path"])
	}
	if st["lazy"] != nil {
		t.Fatalf("the Lazy mode cockpit outside profile lazy: %v", st["lazy"])
	}
	if len(st["adapters"].([]any)) == 0 || len(st["presets"].(map[string]any)) == 0 {
		t.Fatal("the state lacks the agent tools or the profile presets")
	}

	// A stricter setting is saved at once.
	code, out := run.call("POST", "/api/apply", saveAction(st, func(c map[string]any) { guard(c)["unknown_command"] = "ask" }))
	if code != 200 || out["done"] != true {
		t.Fatalf("stricter save: %d %v\n%s", code, out, run.term.text())
	}
	if !strings.Contains(configText(t, dir), "unknown_command: ask") {
		t.Fatalf("config.yaml:\n%s", configText(t, dir))
	}

	// A page that loaded the file before that save cannot overwrite it.
	code, out = run.call("POST", "/api/apply", saveAction(st, func(c map[string]any) { guard(c)["unknown_command"] = "deny" }))
	if code != 409 || !strings.Contains(mustJSON(t, out), "AR-E1202") {
		t.Fatalf("stale save: %d %v", code, out)
	}

	// A looser setting waits for the code typed in the terminal.
	st = run.state()
	code, out = run.call("POST", "/api/check", saveAction(st, func(c map[string]any) { guard(c)["network"] = "allow" }))
	if code != 200 || len(out["weakens"].([]any)) == 0 {
		t.Fatalf("check: %d %v", code, out)
	}
	st = run.state()
	code, out = run.call("POST", "/api/apply", saveAction(st, func(c map[string]any) { guard(c)["network"] = "allow" }))
	if code != 202 || out["state"] != "waiting" {
		t.Fatalf("looser save: %d %v", code, out)
	}
	p := run.waitPending(out["id"].(string))
	if p["state"] != "done" {
		t.Fatalf("looser save after the code: %v\n%s", p, run.term.text())
	}
	if !strings.Contains(configText(t, dir), "network: allow") {
		t.Fatalf("config.yaml:\n%s", configText(t, dir))
	}
	if !strings.Contains(run.term.text(), "This loosens protection") {
		t.Fatalf("the terminal did not say what loosens:\n%s", run.term.text())
	}

	// The saves can be undone; putting back the stricter setting needs no code.
	st = run.state()
	saves := st["saves"].([]any)
	if len(saves) < 2 {
		t.Fatalf("saves: %v", saves)
	}
	last := saves[0].(map[string]any)
	code, out = run.call("POST", "/api/apply", map[string]any{"kind": "undo", "seq": last["seq"]})
	if code != 200 || out["done"] != true {
		t.Fatalf("undo: %d %v\n%s", code, out, run.term.text())
	}
	if text := configText(t, dir); strings.Contains(text, "network: allow") || !strings.Contains(text, "unknown_command: ask") {
		t.Fatalf("config.yaml after undo:\n%s", text)
	}

	if out := run.close(); !strings.Contains(out, "closed from the page") {
		t.Fatalf("result: %s", out)
	}
	for _, line := range []string{"Saved ", "Put back the settings"} {
		if !strings.Contains(run.term.text(), line) {
			t.Errorf("the terminal does not say %q:\n%s", line, run.term.text())
		}
	}
	if v := (&testkit.Runner{Dir: dir}).Run("config", "validate", "--json"); v.Code != 0 {
		t.Fatalf("config validate after the page: %s", v.Stdout)
	}
}

// TestUISwitchesLazyModeOnAndOff: the page gets the settings of both states from the engine, so saving them does what
// 'lazy on' and 'lazy off' do; it says when Lazy mode is only half on, where the chat commands work, and when work is
// stopped.
func TestUISwitchesLazyModeOnAndOff(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init", "--adapters", "claude-code,codex")
	r.Must(t, "new", "adr", "--title", "x")
	before := configText(t, dir)
	ui := startUI(t, dir, func(code string) string { return code })
	save := func(st map[string]any, key string) map[string]any {
		t.Helper()
		code, p := ui.call("POST", "/api/apply", map[string]any{"kind": "save", "config": st[key], "base_sha": st["sha"]})
		if code != 202 { // both ways loosen something, so both wait for the code
			t.Fatalf("save %s: %d %v", key, code, p)
		}
		if p = ui.waitPending(p["id"].(string)); p["state"] != "done" {
			t.Fatalf("%s: %v", key, p)
		}
		return ui.state()
	}
	st := ui.state()
	if st["lazy"] != nil || len(st["lazy_gaps"].([]any)) != 0 || st["stop"] != nil {
		t.Fatalf("a guarded project: %v %v %v", st["lazy"], st["lazy_gaps"], st["stop"])
	}
	chat := map[string]string{}
	for _, a := range st["adapters"].([]any) {
		m := a.(map[string]any)
		chat[m["name"].(string)] = map[bool]string{true: "works", false: m["chat_needs"].(string)}[m["chat"] == true]
	}
	if chat["claude-code"] != "works" || chat["codex"] != "hooks" || chat["opencode"] != "" {
		t.Fatalf("where the chat commands work: %v", chat)
	}
	// Somebody edits the file while the person types the code: nothing is written over it.
	edited := strings.Replace(before, "task_attempts: 3", "task_attempts: 2", 1)
	ui.term.mu.Lock()
	ui.term.answer = func(code string) string { writeVault(t, dir, "config.yaml", edited); return code }
	ui.term.mu.Unlock()
	code, p := ui.call("POST", "/api/apply", map[string]any{"kind": "save", "config": st["lazy_on"], "base_sha": st["sha"]})
	if code != 202 {
		t.Fatalf("save: %d %v", code, p)
	}
	if p = ui.waitPending(p["id"].(string)); p["state"] != "failed" || configText(t, dir) != edited {
		t.Fatalf("a save over an edit made meanwhile: %v\n%s", p, diffLines(edited, configText(t, dir)))
	}
	writeVault(t, dir, "config.yaml", before)
	ui.term.mu.Lock()
	ui.term.answer = func(code string) string { return code }
	ui.term.mu.Unlock()
	st = ui.state()
	st = save(st, "lazy_on")
	if got := lazyState(t, dir); got["on"] != true || st["lazy"] == nil {
		t.Fatalf("on: %v\n%s", got, configText(t, dir))
	}
	save(st, "lazy_off")
	if got := configText(t, dir); got != before {
		t.Fatalf("off did not put the settings back:\n%s", diffLines(before, got))
	}
	if n := strings.Count(r.Must(t, "log", "show", "--type", "lazy.switched").Stdout, "lazy.switched"); n != 2 {
		t.Fatalf("%d switches recorded", n)
	}
	setConfig(t, dir, "profile: guarded", "profile: lazy")
	if st = ui.state(); len(st["lazy_gaps"].([]any)) == 0 {
		t.Fatal("the page does not say that Lazy mode is only half on")
	}
	writeVault(t, dir, "config.yaml", before)
	r.Must(t, "stop", "--reason", "look first")
	if st = ui.state(); st["stop"] == nil || st["stop"].(map[string]any)["reason"] != "look first" {
		t.Fatalf("stop: %v", st["stop"])
	}
	if res := r.RunHuman("stop", "--clear"); res.Code != 0 {
		t.Fatal(res.Stderr)
	}
}

func TestUIRefusesALooseningChangeWhenNoCodeIsTyped(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	(&testkit.Runner{Dir: dir}).Must(t, "init", "--json")
	run := startUI(t, dir, func(string) string { return "" })
	before := configText(t, dir)
	st := run.state()
	code, out := run.call("POST", "/api/apply", saveAction(st, func(c map[string]any) { guard(c)["network"] = "allow" }))
	if code != 202 {
		t.Fatalf("looser save: %d %v", code, out)
	}
	p := run.waitPending(out["id"].(string))
	if p["state"] != "failed" || !strings.Contains(mustJSON(t, p), "AR-E1204") {
		t.Fatalf("refused: %v", p)
	}
	if configText(t, dir) != before {
		t.Fatal("config.yaml changed without the code")
	}
	run.close()
}

func TestUISetsAgentReadyUpInAProjectWithoutIt(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	run := startUI(t, dir, func(code string) string { return code })
	st := run.state()
	if st["exists"] != false || !strings.HasSuffix(filepath.ToSlash(st["config_path"].(string)), ".agentready/config.yaml") {
		t.Fatalf("state: %v %v", st["exists"], st["config_path"])
	}
	if len(st["detected"].([]any)) == 0 {
		t.Fatal("the Go project's checks were not found")
	}
	code, out := run.call("POST", "/api/apply", map[string]any{"kind": "init"})
	if code != 200 || out["done"] != true {
		t.Fatalf("init: %d %v", code, out)
	}
	if st := run.state(); st["exists"] != true {
		t.Fatal("the page does not see the new setup")
	}
	if configText(t, dir) == "" {
		t.Fatal("config.yaml is empty")
	}
	run.close()
}

func TestUIRefusesToStartForAnAgent(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	for _, marker := range []string{"CLAUDECODE", "AGENTREADY_AGENT", "AGENTREADY_SESSION"} {
		r := &testkit.Runner{Dir: dir, TTY: true, Env: map[string]string{marker: "1"}}
		res := r.Run("ui", "--no-open", "--json")
		if res.Code == 0 || !strings.Contains(res.Stdout, "AR-E0401") || strings.Contains(res.Stderr, "127.0.0.1") {
			t.Fatalf("%s: exit %d\n%s\n%s", marker, res.Code, res.Stdout, res.Stderr)
		}
	}
	res := (&testkit.Runner{Dir: dir, TTY: true}).Run("ui", "--lang", "fr", "--json")
	if res.Code == 0 || !strings.Contains(res.Stdout, "AR-E0005") {
		t.Fatalf("--lang fr: %d %s", res.Code, res.Stdout)
	}
}

func TestUIConfirmsChecksAndAddsOne(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	(&testkit.Runner{Dir: dir}).Must(t, "init", "--json")
	if !regexp.MustCompile(`(?m)^\s+confirm: true`).MatchString(configText(t, dir)) {
		t.Skip("init confirmed every check of this project")
	}
	run := startUI(t, dir, func(code string) string { return code })
	st := run.state()
	code, out := run.call("POST", "/api/apply", saveAction(st, func(c map[string]any) {
		gates := c["gates"].([]any)
		for _, g := range gates {
			delete(g.(map[string]any), "confirm")
		}
		c["gates"] = append(gates, map[string]any{"id": "vet", "run": "go vet ./...", "tags": []any{}, "timeout_seconds": 300, "parser": "",
			"report": "", "env": map[string]any{}, "isolated": false, "environment": "", "coverage": map[string]any{}})
		profiles := c["gate_profiles"].(map[string]any)
		profiles["task"] = append(profiles["task"].([]any), "vet")
	}))
	if code != 200 && code != 202 {
		t.Fatalf("save: %d %v", code, out)
	}
	if code == 202 {
		if p := run.waitPending(out["id"].(string)); p["state"] != "done" {
			t.Fatalf("after the code: %v", p)
		}
	}
	text := configText(t, dir)
	if regexp.MustCompile(`(?m)^\s+confirm: true`).MatchString(text) || !strings.Contains(text, "go vet ./...") {
		t.Fatalf("config.yaml:\n%s", text)
	}
	run.close()
	if v := (&testkit.Runner{Dir: dir}).Run("config", "validate", "--json"); v.Code != 0 {
		t.Fatalf("config validate: %s", v.Stdout)
	}
}

func TestUIInstallsAToolAndRemovesItOnlyWithTheCode(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	(&testkit.Runner{Dir: dir}).Must(t, "init", "--json")
	run := startUI(t, dir, func(code string) string { return code })
	st := run.state()
	tool := st["adapters"].([]any)[0].(map[string]any)["name"].(string)
	code, out := run.call("POST", "/api/apply", map[string]any{"kind": "install", "tool": tool})
	if code != 200 || out["done"] != true {
		t.Fatalf("install %s: %d %v\n%s", tool, code, out, run.term.text())
	}
	installed := func() bool {
		for _, a := range run.state()["adapters"].([]any) {
			if m := a.(map[string]any); m["name"] == tool {
				return m["installed"] == true
			}
		}
		return false
	}
	if !installed() {
		t.Fatalf("%s is not installed", tool)
	}
	code, out = run.call("POST", "/api/apply", map[string]any{"kind": "remove", "tool": tool})
	if code != 202 {
		t.Fatalf("remove: %d %v", code, out)
	}
	if p := run.waitPending(out["id"].(string)); p["state"] != "done" {
		t.Fatalf("remove after the code: %v\n%s", p, run.term.text())
	}
	if installed() {
		t.Fatalf("%s is still installed", tool)
	}
	code, out = run.call("POST", "/api/apply", map[string]any{"kind": "install", "tool": "no-such-tool"})
	if code != 400 || !strings.Contains(mustJSON(t, out), "AR-E1205") {
		t.Fatalf("unknown tool: %d %v", code, out)
	}
	run.close()
}

// TestUITurningOffAnAdaptersGuardPartNeedsTheCode: unticking Codex's hooks and pressing Update takes the guard away
// from Codex, as removing the adapter does, so it waits for the code typed in the terminal.
func TestUITurningOffAnAdaptersGuardPartNeedsTheCode(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init", "--json")
	r.Must(t, "adapter", "install", "codex", "--with", "hooks")
	hooksFile := filepath.Join(dir, ".codex", "hooks.json")

	refuse := startUI(t, dir, func(string) string { return "" })
	code, out := refuse.call("POST", "/api/apply", map[string]any{"kind": "install", "tool": "codex", "with": []string{}})
	if code != 202 || !strings.Contains(mustJSON(t, out), "codex:hooks") {
		t.Fatalf("turning the hooks off went ahead without the code: %d %v", code, out)
	}
	if p := refuse.waitPending(out["id"].(string)); p["state"] != "failed" || !exists(hooksFile) {
		t.Fatalf("refused in the terminal: %v", p)
	}
	refuse.close()

	run := startUI(t, dir, func(code string) string { return code })
	code, out = run.call("POST", "/api/apply", map[string]any{"kind": "install", "tool": "codex", "with": []string{"hooks"}})
	if code != 200 || out["done"] != true {
		t.Fatalf("an update that keeps the hooks needs no code: %d %v", code, out)
	}
	code, out = run.call("POST", "/api/apply", map[string]any{"kind": "install", "tool": "codex", "with": []string{}})
	if code != 202 {
		t.Fatalf("turning the hooks off: %d %v", code, out)
	}
	if p := run.waitPending(out["id"].(string)); p["state"] != "done" || exists(hooksFile) {
		t.Fatalf("after the code: %v\n%s", p, run.term.text())
	}
	run.close()
}

func TestUIRepairsABrokenConfigFile(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	(&testkit.Runner{Dir: dir}).Must(t, "init", "--json")
	good := configText(t, dir)
	testkit.WriteFile(t, dir, ".agentready/config.yaml", good+"\nthis is: [not yaml\n")
	if res := (&testkit.Runner{Dir: dir}).Run("config", "validate", "--json"); res.Code == 0 {
		t.Fatal("the broken file validates")
	}
	run := startUI(t, dir, func(code string) string { return code })
	st := run.state()
	if st["problem"] == nil {
		t.Fatal("the page does not show the broken file")
	}
	var defaults map[string]any
	_ = json.Unmarshal([]byte(mustJSON(t, st["defaults"])), &defaults)
	code, out := run.call("POST", "/api/check", map[string]any{"kind": "save", "config": defaults, "base_sha": st["sha"]})
	if code != 200 {
		t.Fatalf("check: %d %v", code, out)
	}
	code, out = run.call("POST", "/api/apply", map[string]any{"kind": "save", "config": defaults, "base_sha": st["sha"]})
	if code == 202 {
		if p := run.waitPending(out["id"].(string)); p["state"] != "done" {
			t.Fatalf("after the code: %v", p)
		}
	} else if code != 200 {
		t.Fatalf("save: %d %v", code, out)
	}
	if st := run.state(); st["problem"] != nil {
		t.Fatalf("still broken: %v", st["problem"])
	}
	run.close()
	if res := (&testkit.Runner{Dir: dir}).Run("config", "validate", "--json"); res.Code != 0 {
		t.Fatalf("config validate: %s", res.Stdout)
	}
}

func TestUIInGitBashMinTTYShowsWhyItCannotConfirm(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	(&testkit.Runner{Dir: dir}).Must(t, "init", "--json")
	r := &testkit.Runner{Dir: dir, TTY: false, Env: map[string]string{"MSYSTEM": "MINGW64", "TERM_PROGRAM": "mintty"}}
	run := startUIAt(t, r, func(code string) string { return code })
	st := run.state()
	if st["can_confirm"] != false || !strings.Contains(mustJSON(t, st["confirm_note"]), "AR-E0404") {
		t.Fatalf("state: %v %v", st["can_confirm"], st["confirm_note"])
	}
	if !strings.Contains(run.term.text(), "Note: changes that loosen protection") {
		t.Fatalf("the terminal gives no note:\n%s", run.term.text())
	}
	before := configText(t, dir)
	code, out := run.call("POST", "/api/apply", saveAction(st, func(c map[string]any) { guard(c)["network"] = "allow" }))
	if code != 202 {
		t.Fatalf("looser save: %d %v", code, out)
	}
	if p := run.waitPending(out["id"].(string)); p["state"] != "failed" || !strings.Contains(mustJSON(t, p), "AR-E0404") {
		t.Fatalf("pending: %v", p)
	}
	if configText(t, dir) != before {
		t.Fatal("config.yaml changed")
	}
	run.close()
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestTheSettingsPage runs the page's own script in Node against the running command: what a person sees and gets when
// they switch Lazy mode, go through the profiles, or meet a file that somebody else changed.
func TestTheSettingsPage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	for name, prepare := range map[string]func(r *testkit.Runner, dir string){
		"lazy": func(*testkit.Runner, string) {},
		"half": func(r *testkit.Runner, dir string) {
			setConfig(t, dir, "profile: guarded", "profile: lazy")
			r.Must(t, "stop", "--reason", "look <first>")
		},
		"conflict": func(*testkit.Runner, string) {},
		"sandbox": func(_ *testkit.Runner, dir string) {
			setConfig(t, dir, "profile: guarded", "profile: sandbox", "push: auto", "push: never", "network: ask", "network: allow", "phase_gate: human", "phase_gate: auto")
		},
	} {
		t.Run(name, func(t *testing.T) {
			testkit.Isolate(t)
			dir := testkit.ExistingProject(t)
			r := &testkit.Runner{Dir: dir}
			r.Must(t, "init", "--adapters", "claude-code,codex,opencode")
			if name != "sandbox" { // that one is chosen before anything makes config.yaml the approved policy
				r.Must(t, "adapter", "install", "codex", "--with", "hooks")
			}
			prepare(r, dir)
			stubOpenCode(t, "", "OpenCode was not found") // whatever this machine has
			ui := startUI(t, dir, func(code string) string { return code })
			cmd := exec.Command(node, filepath.Join("testdata", "page.mjs"), ui.base+"/?t="+ui.token, name)
			var errs bytes.Buffer
			cmd.Stderr = &errs
			in, _ := cmd.StdinPipe()
			out, _ := cmd.StdoutPipe()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if name == "conflict" {
				if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
					t.Error(err)
				}
				setConfig(t, dir, "task_attempts: 3", "task_attempts: 7")
				_, _ = in.Write([]byte("go\n"))
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("%v\n%s\n%s", err, errs.String(), ui.term.text())
			}
		})
	}
}
