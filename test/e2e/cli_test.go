package e2e

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/AfterLeads/AgentReady/internal/cli"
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
			success, listed := successLines[cmd.Name()]
			if !listed || len(success) == 0 {
				t.Fatalf("the suite has no command line that does the work of %s; add one to successLines", cmd.Name())
			}
			dir := t.TempDir()
			prepareProject(t, dir)
			base, baseOut, baseErr := run(t, dir, success...)
			if base != 0 {
				t.Fatalf("%q must do its work, got %d: %s", line(success), base, baseErr)
			}
			for name, variant := range map[string][]string{
				"before":       append([]string{"--json"}, success...),
				"after":        append(append([]string{}, success...), "--json"),
				"one dash":     append(append([]string{}, success...), "-json"),
				"with a value": append(append([]string{}, success...), "--json=true"),
			} {
				code, out, err := run(t, dir, variant...)
				envelope := jsonLine(t, out)
				if code != base || err != "" || envelope["ok"] != true || envelope["command"] != cmd.Name() {
					t.Fatalf("--json, %s: exit %d and one envelope of the command, got %d %s %q", name, base, code, out, err)
				}
			}
			if code, out, err := run(t, dir, append(append([]string{}, success...), "--json=false")...); code != 0 || out != baseOut {
				t.Fatalf("--json=false is no machine output, got %d %q %q", code, out, err)
			}
			for _, variant := range [][]string{
				append([]string{"--quiet"}, success...), append(append([]string{}, success...), "--no-color"),
			} {
				code, out, err := run(t, dir, variant...)
				if code != 0 || err != "" || len(out) > len(baseOut) {
					t.Fatalf("%q: the command still does its work and prints no more, got %d %q %q", line(variant), code, out, err)
				}
			}
			if code, _, err := run(t, dir, append(append([]string{}, success...), "--session=nope")...); code != 2 {
				t.Fatalf("a malformed session exits 2, got %d %q", code, err)
			}
			for _, where := range [][]string{{"-h", cmd.Name()}, {cmd.Name(), "--help"}} {
				code, out, err := run(t, dir, where...)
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
	dir := t.TempDir()
	prepareProject(t, dir)
	lines := [][]string{{"--help"}, {"no-such-command"}, {"version", "--help"}}
	for _, cmd := range cli.Commands() {
		success, listed := successLines[cmd.Name()]
		if !listed || len(success) == 0 {
			t.Fatalf("the suite has no command line that does the work of %s; add one to successLines", cmd.Name())
		}
		lines = append(lines, success, append(append([]string{}, success...), "--help"))
	}
	for _, args := range lines {
		cmd := command(dir, args...)
		cmd.Stdin = reader // a pipe nobody writes to and nobody closes
		done := make(chan error, 1)
		if err := cmd.Start(); err != nil {
			t.Fatalf("cannot start %q: %v", line(args), err)
		}
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			exitOf(t, err)
		case <-time.After(30 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatalf("%q did not end: it reads its standard input, which a command that serves an agent never does", line(args))
		}
	}
}
