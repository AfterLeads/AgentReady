package cli

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/assets"
	"github.com/afterleads/agentready/internal/guard"
)

// sandbox moves the test into an empty folder with its own home, so that no command touches the repository.
func sandbox(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[user]\n\tname = Test User\n\temail = test@example.com\n[init]\n\tdefaultBranch = main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(dir, "work")
	t.Chdir(t.TempDir())
	return work
}

func TestAR_AC_12012_TheGlobalFlagsWorkOnEveryCommand(t *testing.T) {
	sandbox(t)
	for _, c := range Commands() {
		args := append(strings.Fields(c.Path), "--no-color", "--quiet", "-v", "--vault", "/no/such/vault",
			"--session", "AR-SES-0001", "-h")
		code, out, errOut := runCLI(t, nil, args...)
		if code != 0 || !strings.Contains(out, "agentready "+c.Path) {
			t.Errorf("%s: exit %d\n%s%s", c.Path, code, out, errOut)
		}
	}
}

func TestAR_AC_12021_EveryCommandsJSONOutputIsAnEnvelope(t *testing.T) {
	sandbox(t)
	for _, c := range Commands() {
		if strings.HasPrefix(c.Path, "hook ") {
			continue // a hook's exit code answers git or the agent tool (2 means deny), not the envelope
		}
		args := append(strings.Fields(c.Path), "--json", "--vault", "/no/such/vault")
		code, out, errOut := runCLI(t, nil, args...)
		var env map[string]any
		if err := json.Unmarshal([]byte(out), &env); err != nil {
			t.Errorf("%s: exit %d, stdout is not one JSON document: %v\n%s%s", c.Path, code, err, out, errOut)
			continue
		}
		ok, isBool := env["ok"].(bool)
		if !isBool || env["api"] != float64(1) || env["command"] != strings.ReplaceAll(c.Path, " ", ".") {
			t.Errorf("%s: envelope fields: %v", c.Path, env)
			continue
		}
		if ok != (code == 0) {
			t.Errorf("%s: ok=%v with exit %d", c.Path, ok, code)
		}
		if !ok {
			e, _ := env["error"].(map[string]any)
			if e == nil || e["code"] == "" || e["what"] == "" || e["why"] == "" || e["do"] == "" {
				t.Errorf("%s: a failure needs an error with code, what, why and do: %v", c.Path, env)
			}
		}
	}
}

// TestTheGuardKeepsEveryHumanCommandFromAgents: a command that is only a person's is never allowed in an agent's shell,
// whichever role the agent has; its help is.
func TestTheGuardKeepsEveryHumanCommandFromAgents(t *testing.T) {
	b, err := assets.Kit.ReadFile("rules/guard.yaml")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := guard.LoadRules(b)
	if err != nil {
		t.Fatal(err)
	}
	g := guard.New(rules)
	n := 0
	for _, c := range Commands() {
		if c.Who != WhoHuman {
			continue
		}
		n++
		for _, role := range []string{guard.Implementer, guard.Reviewer, guard.Explorer} {
			ctx := &guard.Context{Role: role, Root: "/work/app", VaultDir: ".agentready", UnknownCommand: "allow", Network: "ask"}
			call := func(line string) guard.Decision {
				return g.Decide(ctx, guard.Call{Kind: guard.KindShell, Command: line, Dialect: guard.POSIX, Cwd: "/work/app"})
			}
			if d := call("agentready " + c.Path); d.Decision != guard.Deny {
				t.Errorf("%s: agentready %s is %s (%s)", role, c.Path, d.Decision, d.Rule)
			}
			if d := call("agentready " + c.Path + " --help"); d.Decision != guard.Allow {
				t.Errorf("%s: agentready %s --help is %s (%s)", role, c.Path, d.Decision, d.Rule)
			}
		}
	}
	if n < 10 {
		t.Fatalf("only %d human commands", n)
	}
}

// readSpy fails the read of standard input and remembers that it happened.
type readSpy struct{ read bool }

func (r *readSpy) Read([]byte) (int, error) { r.read = true; return 0, io.EOF }

func TestAR_AC_12061_AgentCommandsNeverReadTheTerminalAndHumanCommandsNeedOne(t *testing.T) {
	work := sandbox(t)
	// Standard input is the hook payload, the input of the command an agent runs, or the MCP client's messages to
	// the server; nothing else reads it.
	passes := map[string]bool{"hook agent": true, "run": true, "mcp serve": true}
	for _, c := range Commands() {
		if c.Who == WhoHuman || strings.HasPrefix(c.Path, "hook ") && !passes[c.Path] {
			continue
		}
		spy := &readSpy{}
		var out, errb strings.Builder
		Main(append(strings.Fields(c.Path), "--vault", "/no/such/vault"), IO{
			Stdin: spy, Stdout: &out, Stderr: &errb,
			IsTTY:  func() bool { return true },
			Getenv: func(string) string { return "" },
		})
		if spy.read && !passes[c.Path] {
			t.Errorf("%s read standard input", c.Path)
		}
	}
	// A human command at no terminal exits 5, and so does one run by an agent at a terminal.
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)
	for _, args := range [][]string{{"init"}, {"stop", "--reason", "testing"}} {
		if code, _, errOut := runCLI(t, nil, args...); code != 0 {
			t.Fatalf("%v: exit %d %s", args, code, errOut)
		}
	}
	if code, _, errOut := runCLI(t, nil, "stop", "--clear"); code != 5 || !strings.Contains(errOut, "AR-E0401") {
		t.Fatalf("stop --clear without a terminal: exit %d %s", code, errOut)
	}
	var errb strings.Builder
	code := Main([]string{"stop", "--clear"}, IO{Stdin: strings.NewReader("x\n"), Stdout: io.Discard, Stderr: &errb,
		IsTTY: func() bool { return true }, Getenv: func(k string) string {
			if k == "AGENTREADY_AGENT" {
				return "1"
			}
			return ""
		}})
	if code != 5 {
		t.Fatalf("stop --clear from an agent at a terminal: exit %d %s", code, errb.String())
	}
}
