package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AfterLeads/AgentReady/internal/cli"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

// AR-AC-12012: the global flags work on every command — the table over the command tree (04 §1),
// through the built binary. The table of internal/cli reads what each flag does in detail; this
// one proves that the binary gives every command the same flags.
func TestAR_AC_12012_TheGlobalFlagsWorkOnEveryCommandOfTheBinary(t *testing.T) {
	commands := cli.Commands()
	if len(commands) == 0 {
		t.Fatal("the engine has commands")
	}
	for _, cmd := range commands {
		t.Run(cmd.Name(), func(t *testing.T) {
			s, listed := successLines[cmd.Name()]
			if !listed || len(s.args) == 0 {
				t.Fatalf("the suite has no command line that does the work of %s; add one to successLines", cmd.Name())
			}
			// in runs a line in a folder prepared for it: a command that changes the vault
			// finds the folder in the same state every time.
			in := func(args ...string) (int, string, string) {
				t.Helper()
				return run(t, projectFor(t, s), args...)
			}
			base, baseOut, baseErr := in(s.args...)
			if base != 0 {
				t.Fatalf("%q must do its work, got %d: %s", line(s.args), base, baseErr)
			}
			for name, variant := range map[string][]string{
				"before":       append([]string{"--json"}, s.args...),
				"after":        append(append([]string{}, s.args...), "--json"),
				"one dash":     append(append([]string{}, s.args...), "-json"),
				"with a value": append(append([]string{}, s.args...), "--json=true"),
			} {
				code, out, err := in(variant...)
				envelope := jsonLine(t, out)
				if code != base || err != "" || envelope["ok"] != true || envelope["command"] != cmd.Name() {
					t.Fatalf("--json, %s: exit %d and one envelope of the command, got %d %s %q", name, base, code, out, err)
				}
			}
			// --json=false is text of the same shape, and no envelope.
			if code, out, err := in(append(append([]string{}, s.args...), "--json=false")...); code != 0 ||
				strings.HasPrefix(out, "{") || strings.Count(out, "\n") != strings.Count(baseOut, "\n") {
				t.Fatalf("--json=false is no machine output, got %d %q %q", code, out, err)
			}
			for _, variant := range [][]string{
				append([]string{"--quiet"}, s.args...), append(append([]string{}, s.args...), "--no-color"),
			} {
				code, out, err := in(variant...)
				if code != 0 || err != "" || len(out) > len(baseOut) {
					t.Fatalf("%q: the command still does its work and prints no more, got %d %q %q", line(variant), code, out, err)
				}
			}
			// --vault: accepted before or after the command with a real vault path; missing value exits 2.
			for _, form := range []func(string) []string{
				func(v string) []string { return append(append([]string{"--vault", v}, s.args...), "--json") },
				func(v string) []string { return append(append([]string{}, s.args...), "--json", "--vault="+v) },
			} {
				dir := projectFor(t, s)
				target := filepath.Join(dir, vault.VaultDirName)
				if code, out, err := run(t, dir, form(target)...); code != 0 || err != "" || jsonLine(t, out)["ok"] != true {
					t.Fatalf("%q: --vault works on the binary, got %d %s %q", line(form(target)), code, out, err)
				}
			}
			if code, _, _ := in("--vault"); code != 2 {
				t.Fatalf("--vault without a value exits 2, got %d", code)
			}
			if code, _, err := in(append(append([]string{}, s.args...), "--session=nope")...); code != 2 {
				t.Fatalf("a malformed session exits 2, got %d %q", code, err)
			}
			cmdWords := append([]string{}, cmd.Path...)
			for _, where := range [][]string{
				append([]string{"-h"}, cmdWords...),
				append(append([]string{}, cmdWords...), "--help"),
			} {
				code, out, err := in(where...)
				if code != 0 || err != "" || strings.Split(out, "\n")[0] != cmd.Usage()+" — "+cmd.Purpose {
					t.Fatalf("help, %q: exit 0 with the purpose line first, got %d %q %q", line(where), code, out, err)
				}
				if n := examples(out); n < 2 {
					t.Fatalf("the help of %s shows at least two examples, got %d:\n%s", cmd.Name(), n, out)
				}
			}
		})
	}
}

// AR-AC-12061: agent-facing commands never read from the terminal; human commands without a
// terminal exit 5. Here the built engine runs with a standard input that is never written and
// never closed: a command that read it would wait for ever, and the test says so. The second
// half is proven in internal/cli on a human-only command of a test tree — the engine's own tree
// has none until its human channel arrives.
func TestAR_AC_12061_TheBinaryNeverReadsItsStandardInput(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	defer func() { _ = writer.Close() }()
	lines := []success{{args: []string{"--help"}}, {args: []string{"no-such-command"}}, {args: []string{"version", "--help"}}}
	for _, cmd := range cli.Commands() {
		s, listed := successLines[cmd.Name()]
		if !listed || len(s.args) == 0 {
			t.Fatalf("the suite has no command line that does the work of %s; add one to successLines", cmd.Name())
		}
		lines = append(lines, s, success{args: append(append([]string{}, s.args...), "--help"), prepare: s.prepare})
	}
	for _, sc := range lines {
		cmd := command(projectFor(t, sc), sc.args...)
		cmd.Stdin = reader // a pipe nobody writes to and nobody closes
		done := make(chan error, 1)
		if err := cmd.Start(); err != nil {
			t.Fatalf("cannot start %q: %v", line(sc.args), err)
		}
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			exitOf(t, err)
		case <-time.After(30 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatalf("%q did not end: it reads its standard input, which a command that serves an agent never does", line(sc.args))
		}
	}
}
