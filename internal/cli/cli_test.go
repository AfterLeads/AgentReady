package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"strings"
	"testing"
)

// runCLI runs the command line in-process and returns exit code, stdout and stderr.
func runCLI(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Main(args, IO{
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb,
		IsTTY:  func() bool { return false },
		Getenv: func(k string) string { return env[k] },
	})
	return code, out.String(), errb.String()
}

func TestCommandTreeIsComplete(t *testing.T) {
	for _, c := range Commands() {
		if c.Summary == "" || strings.HasSuffix(c.Summary, ".") {
			t.Errorf("%s: needs a one-line purpose without a final full stop", c.Path)
		}
		if !c.Hidden && len(c.Examples) < 2 {
			t.Errorf("%s: needs at least two examples", c.Path)
		}
		for _, e := range c.Examples {
			if !strings.HasPrefix(e, "agentready ") {
				t.Errorf("%s: example %q must start with the command name", c.Path, e)
			}
		}
		if c.Run == nil {
			t.Errorf("%s: no Run", c.Path)
		}
		if c.Who == "" {
			t.Errorf("%s: Who is not set", c.Path)
		}
	}
}

func TestVersionHumanAndJSON(t *testing.T) {
	code, out, _ := runCLI(t, nil, "version")
	if code != 0 || !strings.HasPrefix(out, "agentready ") {
		t.Fatalf("%d %q", code, out)
	}
	code, out, _ = runCLI(t, nil, "--json", "version")
	var env Envelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err, out)
	}
	if code != 0 || !env.OK || env.Command != "version" || env.API != 1 || env.Error != nil || env.Warnings == nil {
		t.Fatalf("envelope: %+v", env)
	}
}

func TestUnknownCommandIsUsageError(t *testing.T) {
	code, _, errOut := runCLI(t, nil, "frobnicate", "now")
	if code != 2 {
		t.Fatalf("exit %d", code)
	}
	for _, part := range []string{"What:", "Why:", "Do:", "AR-E0001"} {
		if !strings.Contains(errOut, part) {
			t.Errorf("refusal lacks %q: %s", part, errOut)
		}
	}
	code, out, _ := runCLI(t, nil, "frobnicate", "--json")
	var env Envelope
	_ = json.Unmarshal([]byte(out), &env)
	if code != 2 || env.OK || env.Error == nil || env.Error.Code != "AR-E0001" || env.Error.Do == "" {
		t.Fatalf("json refusal: %d %s", code, out)
	}
}

func TestHelpOverviewAndCommandHelp(t *testing.T) {
	code, out, _ := runCLI(t, nil)
	if code != 0 || !strings.Contains(out, "Usage:") || !strings.Contains(out, "version") {
		t.Fatalf("overview: %d %s", code, out)
	}
	code, out, _ = runCLI(t, nil, "help", "version")
	if code != 0 || !strings.Contains(out, "Examples:") {
		t.Fatalf("help version: %s", out)
	}
	code, out, _ = runCLI(t, nil, "version", "--help")
	if code != 0 || !strings.Contains(out, "Global flags") {
		t.Fatalf("--help: %s", out)
	}
}

func TestGlobalFlagsAnywhereAndInterspersedFlags(t *testing.T) {
	var got *Ctx
	Register(&Command{
		Path: "zz test", Summary: "Test command", Who: WhoAny, Hidden: true,
		Flags: func(fs *flag.FlagSet, c *Ctx) {
			c.StrFlag(fs, "name", "", "a name")
			c.BoolFlag(fs, "on", "a switch")
			c.IntFlag(fs, "n", 1, "a number")
			c.ListFlag(fs, "item", "items")
		},
		Run: func(c *Ctx) (any, error) { got = c; return nil, nil },
	})
	defer delete(registry, "zz test")
	code, _, errOut := runCLI(t, nil, "zz", "first", "--name", "x", "--quiet", "test-not-a-word", "--on",
		"--item", "a,b", "--item=c", "--n=4", "--vault", "/v", "--", "--literal")
	if code != 2 {
		// "zz first" is not a command: the lookup takes the leading words only.
		t.Logf("lookup with an argument in between: exit %d %s", code, errOut)
	}
	code, _, errOut = runCLI(t, nil, "zz", "test", "pos1", "--name", "x", "--quiet", "pos2", "--on",
		"--item", "a,b", "--item=c", "--n=4", "--vault", "/v", "--", "--literal")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if got.String("name") != "x" || !got.Bool("on") || got.Int("n") != 4 || strings.Join(got.List("item"), "") != "abc" {
		t.Fatalf("flags: %+v", got.vals)
	}
	if strings.Join(got.Args, " ") != "pos1 pos2 --literal" || !got.G.Quiet || got.G.Vault != "/v" {
		t.Fatalf("args %v global %+v", got.Args, got.G)
	}
	if _, err := got.Arg(5, "<x>"); err == nil {
		t.Fatal("missing argument must fail")
	}
	if code, _, _ := runCLI(t, nil, "zz", "test", "--bogus"); code != 2 {
		t.Fatal("unknown flag must be a usage error")
	}
	if code, _, _ := runCLI(t, nil, "zz", "test", "--vault"); code != 2 {
		t.Fatal("a global flag without value must be a usage error")
	}
}

func TestPanicBecomesInternalError(t *testing.T) {
	Register(&Command{Path: "zz panic", Summary: "Panics", Who: WhoAny, Hidden: true,
		Run: func(c *Ctx) (any, error) { panic("boom") }})
	defer delete(registry, "zz panic")
	code, _, errOut := runCLI(t, nil, "zz", "panic")
	if code != 10 || !strings.Contains(errOut, "boom") {
		t.Fatalf("%d %s", code, errOut)
	}
}
