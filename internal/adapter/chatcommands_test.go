package adapter_test

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/afterleads/agentready/assets"
	"github.com/afterleads/agentready/internal/adapter"
	"github.com/afterleads/agentready/internal/chatcmd"
	"github.com/afterleads/agentready/internal/hooks"
)

func toolFiles(t *testing.T, tool string, in adapter.Input) map[string]string {
	t.Helper()
	spec, ok := adapter.LookupTool(tool)
	if !ok {
		t.Fatalf("no adapter %s", tool)
	}
	in.Kit, in.Rules, in.VaultDir = assets.Kit, defaultRules(t), ".agentready"
	if in.Engine == "" {
		in.Engine = "/opt/agentready"
	}
	files, err := spec.Files(in)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range files {
		if _, twice := out[f.Path]; twice {
			t.Errorf("%s writes %s twice", tool, f.Path)
		}
		out[f.Path] = string(f.Data)
	}
	return out
}

// TestChatCommandFilesDoNothingByThemselves: each tool with command files gets one per chat command, and none of them
// tells the agent to carry the command out: a model that opens such a file, or runs it as a command of its own, is told
// to run nothing. Claude Code's may not be started by the model at all, and Gemini's holds only the command as typed.
func TestChatCommandFilesDoNothingByThemselves(t *testing.T) {
	for tool, pattern := range map[string]string{"claude-code": ".claude/commands/%.md", "cursor": ".cursor/commands/%.md",
		"gemini": ".gemini/commands/%.toml", "opencode": ".opencode/commands/%.md"} {
		files := toolFiles(t, tool, adapter.Input{})
		for _, c := range chatcmd.Commands {
			p := strings.Replace(pattern, "%", c.Full(), 1)
			text, ok := files[p]
			if !ok {
				t.Errorf("%s has no %s", tool, p)
				continue
			}
			switch tool {
			case "gemini":
				if !strings.Contains(text, `prompt = "/`+c.Full()+` {{args}}"`) {
					t.Errorf("%s:\n%s", p, text)
				}
				continue
			case "claude-code":
				if !strings.Contains(text, "\ndisable-model-invocation: true\n") {
					t.Errorf("%s can be started by the model:\n%s", p, text)
				}
			}
			if c.Name != chatcmd.Status && !strings.Contains(text, "run nothing for it: only the user can") {
				t.Errorf("%s:\n%s", p, text)
			}
		}
	}
}

// TestOpenCodeCommandsComeFromThePluginOrFromFiles: with the plugin no command file is written, because OpenCode would
// run a file of that name instead of the plugin's command; the skills' own command files stay.
func TestOpenCodeCommandsComeFromThePluginOrFromFiles(t *testing.T) {
	files := toolFiles(t, "opencode", adapter.Input{Options: []string{adapter.OpenCodePlugin}, PluginFormat: "2", Home: `C:\Users\me\agentready`})
	for _, c := range chatcmd.Commands {
		if _, ok := files[".opencode/commands/"+c.Full()+".md"]; ok {
			t.Errorf("%s has a file beside the plugin", c.Full())
		}
	}
	if _, ok := files[".opencode/commands/agentready-plan.md"]; !ok {
		t.Error("the skill commands are gone")
	}
	plugin := files[adapter.OpenCodePluginPath]
	for _, want := range []string{`const ENGINE: string = "/opt/agentready";`, `const HOME: string = "C:\\Users\\me\\agentready";`,
		`{"name":"agentready-lazy","description":"Lazy mode: on, off, report, or how it stands [on | off | report | seen]"}`, "SPDX-License-Identifier: 0BSD"} {
		if !strings.Contains(plugin, want) {
			t.Errorf("the plugin misses %s", want)
		}
	}
	if strings.Contains(plugin, "AGENTREADY_BIN") || strings.Contains(plugin, "__AGENTREADY_") {
		t.Error("the environment picks the engine, or a placeholder is left")
	}
	for _, f := range []string{"1", "2"} {
		b, err := adapter.OpenCodePluginFile(assets.Kit, f, "/e", "/h")
		if err != nil || adapter.OpenCodePluginFormat(b) != f {
			t.Errorf("format of the %s.x plugin: %q %v", f, adapter.OpenCodePluginFormat(b), err)
		}
	}
	if f := adapter.OpenCodePluginFormat([]byte("export default {} // For OpenCode 2.x.\n")); f != "2" {
		t.Errorf("format: %q", f)
	}
}

// nodeRunsTypeScript finds a Node.js that runs a TypeScript file as it is (22.18 and later).
func nodeRunsTypeScript(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no Node.js to run the plugin with")
	}
	p := filepath.Join(t.TempDir(), "probe.ts")
	if err := os.WriteFile(p, []byte("const x: number = 1; console.log(x);\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, p).Output(); err != nil || strings.TrimSpace(string(out)) != "1" {
		t.Skip("this Node.js does not run TypeScript")
	}
	return node
}

// standInLog names the file where this test program, started as the engine, writes down what it was asked.
const standInLog = "STAND_IN_ENGINE_LOG"

// TestMain lets the test program stand in for the engine that a plugin starts: a program of its own on every system,
// which a shell script is not on Windows.
func TestMain(m *testing.M) {
	if log := os.Getenv(standInLog); log != "" && len(os.Args) > 6 && os.Args[1] == "hook" {
		if err := standInEngine(log, os.Args[6]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

func standInEngine(log, event string) error {
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	line, err := json.Marshal(map[string]any{"event": event, "agent": os.Getenv("AGENTREADY_AGENT"), "vault": os.Getenv("AGENTREADY_VAULT"),
		"home": os.Getenv("AGENTREADY_PIN_HOME"), "gitdir": os.Getenv("GIT_DIR"), "in": json.RawMessage(in)})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	switch {
	case event == "pre-tool":
		fmt.Println(`{"decision":"allow"}`)
	case event == "user-prompt" && strings.Contains(string(in), `"/agentready-approve AR-APR-0001"`):
		fmt.Println(`{"decision":"answered","reason":"AR-APR-0001 approved","context":"the user approved it; go on"}`)
	case event == "user-prompt" && strings.Contains(string(in), "agentready-"):
		fmt.Println(`{"decision":"answered","reason":"ANSWER"}`)
	}
	return f.Close()
}

// TestOpenCodePluginsRunTheCommands runs both plugins in Node.js against a stand-in OpenCode and a stand-in engine that
// writes down what it is asked and with which environment.
func TestOpenCodePluginsRunTheCommands(t *testing.T) {
	node := nodeRunsTypeScript(t)
	dir := t.TempDir()
	log := filepath.Join(dir, "asked.jsonl")
	engine, err := os.Executable() // this test program, which answers as the engine: see TestMain
	if err != nil {
		t.Fatal(err)
	}
	run := func(name, format, driver string, env ...string) (string, []map[string]any) {
		t.Helper()
		_ = os.Remove(log)
		plugin, err := adapter.OpenCodePluginFile(assets.Kit, format, engine, dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "plugin.ts"), plugin, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "driver.mjs"), []byte(driver), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(node, filepath.Join(dir, "driver.mjs"))
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "NODE_NO_WARNINGS=1", standInLog + "=" + log}
		if runtime.GOOS == "windows" { // programs do not start there without these
			cmd.Env = append(cmd.Env, "SystemRoot="+os.Getenv("SystemRoot"), "TEMP="+dir, "TMP="+dir)
		}
		cmd.Env = append(cmd.Env, env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		var asked []map[string]any
		b, _ := os.ReadFile(log)
		for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if l == "" {
				continue
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Fatalf("%s: %v in %s", name, err, l)
			}
			asked = append(asked, m)
		}
		return string(out), asked
	}
	v2 := `import p from "./plugin.ts";
const said = [], hooks = {}, commands = {};
const ctx = { location: { directory: process.cwd() },
  session: { get: async ({ sessionID }) => ({ parentID: sessionID === "child" ? "main" : undefined }), hook: async (n, f) => { hooks["session." + n] = f; }, synthetic: async (m) => { said.push(m); } },
  tool: { hook: async (n, f) => { hooks["tool." + n] = f; } }, shell: { hook: async () => {} },
  command: { transform: async (f) => f({ add: (c) => { commands[c.name] = c; } }) }, event: { subscribe: async function* () {} } };
await p.setup(ctx);
const run = (name, sessionID, text) => commands[name].execute({ sessionID, prompt: { text } });
`
	out, asked := run("2.x", "2", v2+`
await run("agentready-lazy", "main", "on");
await run("agentready-lazy", "main", "/agentready-lazy off");
await run("agentready-approve", "main", "AR-APR-0001");
await run("agentready-lazy", "child", "on");
await hooks["tool.execute.before"]({ tool: "bash", id: "c1", sessionID: "main", input: { command: "sleep 9" } });
await run("agentready-lazy", "main", "on");
await hooks["tool.execute.after"]({ tool: "bash", id: "c1", sessionID: "main" });
await run("agentready-status", "main", "");
const e = { sessionID: "main", prompt: { text: "agentready-lazy on" } };
await hooks["session.prompt"](e);
console.log(JSON.stringify({ said, names: Object.keys(commands), prompt: e.prompt.text }));
`, "AGENTREADY_BIN=/bin/false", "AGENTREADY_VAULT=/elsewhere", "GIT_DIR=/elsewhere/.git")
	var got struct {
		Said []struct {
			SessionID, Text, Description string
			Resume                       bool
		}
		Names  []string
		Prompt string
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(got.Names) != len(chatcmd.Commands) || len(got.Said) != 6 {
		t.Fatalf("%d commands, %d answers:\n%s", len(got.Names), len(got.Said), out)
	}
	if s := got.Said[0]; s.Description != "ANSWER" || s.Resume || !strings.Contains(s.Text, "This asks nothing of you.") {
		t.Errorf("an answer for the person alone: %+v", s)
	}
	if s := got.Said[2]; s.Description != "AR-APR-0001 approved" || !s.Resume || s.Text != "the user approved it; go on" {
		t.Errorf("a decision the agent carries on from: %+v", s)
	}
	if got.Prompt != "agentready-lazy on\n\n(AgentReady: ANSWER)" {
		t.Errorf("a command sent as text: %q", got.Prompt)
	}
	var prompts []string
	for _, a := range asked {
		in := a["in"].(map[string]any)
		if a["event"] == "user-prompt" {
			why, _ := in["not_person"].(string)
			prompts = append(prompts, in["prompt"].(string)+"|"+regexp.MustCompile(`^(\S+ \S+ \S+).*`).ReplaceAllString(why, "$1")+"|"+map[bool]string{true: "command", false: "text"}[in["command"] == true])
		}
		if a["agent"] != "opencode" || a["vault"] != "" || a["gitdir"] != "" || a["home"] != dir {
			t.Errorf("the engine got the environment of OpenCode: %v", a)
		}
	}
	want := []string{"/agentready-lazy on||command", "/agentready-lazy off||command", "/agentready-approve AR-APR-0001||command",
		"/agentready-lazy on|this is a|command", "/agentready-lazy on|a command of|command", "/agentready-status||command", "agentready-lazy on||text"}
	if strings.Join(prompts, "\n") != strings.Join(want, "\n") {
		t.Errorf("asked:\n%s\nwant:\n%s", strings.Join(prompts, "\n"), strings.Join(want, "\n"))
	}
	// Any tool that can start a program or talk to a session holds the person's commands back while it runs, a call of a
	// subagent that was cut off only until the session is idle; reading a file does not. A session OpenCode knows nothing
	// about is nobody's.
	_, asked = run("2.x while tools run", "2", v2+`
ctx.session.get = async ({ sessionID }) => { if (sessionID === "lost") throw new Error("no"); return { parentID: sessionID === "child" ? "main" : undefined }; };
const start = (tool, id, sessionID) => hooks["tool.execute.before"]({ tool, id, sessionID, input: {} });
await start("read", "r1", "main"); await run("agentready-lazy", "main", "on");
await start("browser_click", "m1", "child"); await run("agentready-lazy", "main", "on");
await hooks["session.experimental.idle"]({ sessionID: "main" }); await run("agentready-lazy", "main", "on");
await start("Bash", "b1", "main"); await run("agentready-lazy", "main", "on"); await hooks["tool.execute.after"]({ id: "b1" });
await run("agentready-lazy", "lost", "on"); await run("agentready-lazy", "lost", "on");
ctx.session.synthetic = async () => { throw new Error("gone"); };
await run("agentready-lazy", "main", "on").then(() => process.exit(3), (e) => { if (!String(e.message).includes("ANSWER")) process.exit(4); });
`)
	var whys []string
	for _, a := range asked {
		if a["event"] == "user-prompt" {
			why, _ := a["in"].(map[string]any)["not_person"].(string)
			whys = append(whys, regexp.MustCompile(`^(\S+ \S+ \S+).*`).ReplaceAllString(why, "$1"))
		}
	}
	if got, want := strings.Join(whys, "|"), "|a command of||a command of|OpenCode did not|OpenCode did not|"; got != want {
		t.Errorf("while tools run: %s, want %s", got, want)
	}

	// OpenCode started from an agent's shell carries the agent's mark: nobody may be at it.
	_, asked = run("2.x started by an agent", "2", v2+`await run("agentready-lazy", "main", "on");`, "AGENTREADY_AGENT=claude-code")
	if why, _ := asked[len(asked)-1]["in"].(map[string]any)["not_person"].(string); !strings.HasPrefix(why, "an agent started this OpenCode") {
		t.Errorf("started by an agent: %q", why)
	}

	v1 := `import { AgentReady } from "./plugin.ts";
const client = { session: { get: async ({ path }) => ({ data: { parentID: path.id === "child" ? "main" : undefined } }) } };
const h = await AgentReady({ client, directory: process.cwd() });
const config = { command: { mine: { template: "x" } } }; await h.config(config);
const run = async (command, sessionID, args) => { const o = { parts: [{ type: "text", text: "TEMPLATE" }] }; await h["command.execute.before"]({ command, sessionID, arguments: args }, o); await h["chat.message"]({ sessionID }, o); return o.parts.map((p) => p.text).join("|"); };
`
	out, asked = run("1.x", "1", v1+`
const a = await run("agentready-lazy", "main", "on"), b = await run("agentready-approve", "main", "AR-APR-0001"), c = await run("mine", "main", "x"), d = await run("agentready-lazy", "child", "on");
console.log(JSON.stringify({ a, b, c, d, names: Object.keys(config.command) }));
`)
	var one map[string]any
	if err := json.Unmarshal([]byte(out), &one); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.HasPrefix(one["a"].(string), "ANSWER\n\n(AgentReady answered this command of the user itself") || one["b"] != "AR-APR-0001 approved\n\n(the user approved it; go on)" ||
		one["c"] != "TEMPLATE" || len(one["names"].([]any)) != len(chatcmd.Commands)+1 {
		t.Errorf("1.x: %s", out)
	}
	n := 0
	for _, a := range asked {
		if in := a["in"].(map[string]any); a["event"] == "user-prompt" && in["command"] == true {
			n++
			if why, _ := in["not_person"].(string); (why != "") != (in["session_id"] == "main" && n == 3) {
				t.Errorf("1.x command %d: %v", n, in)
			}
		}
	}
	if n != 3 {
		t.Errorf("1.x sent %d commands", n)
	}
}

// TestWrittenFilesNameTheirLicence: what AgentReady writes into a project is 0BSD, as the README and LICENSE-0BSD say,
// and the files that can hold a comment or a licence field say so themselves.
func TestWrittenFilesNameTheirLicence(t *testing.T) {
	const spdx = "SPDX-License-Identifier: 0BSD"
	b, err := os.ReadFile("../../LICENSE-0BSD")
	if err != nil || !strings.Contains(string(b), "Permission to use, copy, modify, and/or distribute this software for any\npurpose with or without fee is hereby granted.") {
		t.Fatalf("LICENSE-0BSD: %v\n%s", err, b)
	}
	kit, problems := adapter.Load(assets.Kit)
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	for _, s := range kit.Skills {
		if s.License != "0BSD" {
			t.Errorf("skill %s has licence %q", s.Name, s.License)
		}
	}
	for _, f := range []string{"plugins/opencode-v1.ts", "plugins/opencode-v2.ts"} {
		if b, err := fs.ReadFile(assets.Kit, f); err != nil || !strings.Contains(string(b), spdx) {
			t.Errorf("%s does not name its licence (%v)", f, err)
		}
	}
	if b := hooks.Shim("/usr/bin/agentready", "pre-commit", hooks.Pins{}); !strings.Contains(b, "# "+spdx+"\n") {
		t.Errorf("the hook shim does not name its licence:\n%s", b)
	}
}
