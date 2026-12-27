package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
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

// Every command a person can run is listed in the overview, so none is found only by reading the reference.
func TestHelpOverviewListsEveryVisibleCommand(t *testing.T) {
	_, out, _ := runCLI(t, nil, "help")
	for _, cmd := range Commands() {
		if cmd.Hidden {
			continue
		}
		if !strings.Contains(out, "\n  "+cmd.Path+" ") {
			t.Errorf("help overview does not list %q", cmd.Path)
		}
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

// A command group run without its subcommand lists its commands and says the subcommand is missing, rather than
// calling the group an unknown command.
func TestAGroupWithoutSubcommandNamesTheMissingCommand(t *testing.T) {
	code, out, errOut := runCLI(t, nil, "log")
	if code != 2 || !strings.Contains(out, "log verify") || !strings.Contains(errOut, "AR-E0002") ||
		!strings.Contains(errOut, "missing argument <command>") || strings.Contains(errOut, "unknown command") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	code, out, _ = runCLI(t, nil, "--json", "review", "finding")
	var env Envelope
	if err := json.Unmarshal([]byte(out), &env); err != nil || code != 2 || env.Error == nil || env.Error.Code != "AR-E0002" {
		t.Fatalf("json: %d %s", code, out)
	}
	// a word that is no subcommand of the group stays an unknown command
	if code, _, errOut := runCLI(t, nil, "log", "bogus"); code != 2 || !strings.Contains(errOut, "unknown command log bogus") {
		t.Fatalf("log bogus: %d %s", code, errOut)
	}
}

// A flag before any command names that flag instead of an empty command.
func TestAFlagWithoutACommandIsNamed(t *testing.T) {
	code, _, errOut := runCLI(t, nil, "--all")
	if code != 2 || !strings.Contains(errOut, "unknown command --all") {
		t.Fatalf("%d %s", code, errOut)
	}
}

// 'agentready --version' is another way to write 'agentready version', with the same global flags.
func TestVersionAsAFlag(t *testing.T) {
	for _, extra := range [][]string{nil, {"--json"}, {"--help"}, {"--quiet"}} {
		_, want, _ := runCLI(t, nil, append([]string{"version"}, extra...)...)
		for _, args := range [][]string{append([]string{"--version"}, extra...), append(append([]string{}, extra...), "--version")} {
			if code, out, errOut := runCLI(t, nil, args...); code != 0 || out != want || errOut != "" {
				t.Errorf("%v: %d\n%s%s\nwant:\n%s", args, code, out, errOut, want)
			}
		}
	}
	// Only alone: beside a command it is no flag, so nothing runs under its cover.
	for _, args := range [][]string{{"--version", "status"}, {"status", "--version"}, {"--version", "--version"}, {"--version=1"}, {"--", "--version"}} {
		if code, out, _ := runCLI(t, nil, args...); code != 2 || strings.Contains(out, "platform") {
			t.Errorf("%v: %d\n%s", args, code, out)
		}
	}
}

// help with a name that is no command or group is a usage error, not the overview.
func TestHelpRefusesAnUnknownCommand(t *testing.T) {
	for _, args := range [][]string{{"help", "nosuch"}, {"help", "task", "bogus"}} {
		code, out, errOut := runCLI(t, nil, args...)
		if code != 2 || !strings.Contains(errOut, "AR-E0001") || strings.Contains(out, "Usage:") {
			t.Fatalf("%v: %d\n%s\n%s", args, code, out, errOut)
		}
	}
	if code, out, _ := runCLI(t, nil, "help", "log"); code != 0 || !strings.Contains(out, "log show") {
		t.Fatalf("help log: %d %s", code, out)
	}
}

// Every visible command appears in the overview of 'help'.
func TestHelpOverviewListsEveryCommand(t *testing.T) {
	_, out, _ := runCLI(t, nil, "help")
	for _, c := range Commands() {
		if !c.Hidden && !strings.Contains(out, "\n  "+c.Path+" ") {
			t.Errorf("%s is missing from the overview", c.Path)
		}
	}
}

// explain covers every code a person can see: the warnings printed as "warning AR-W…" and the internal error.
func TestExplainKnowsWarningsAndTheInternalError(t *testing.T) {
	for _, code := range []string{"AR-W0610", "w0830", "AR-W0950", "AR-W0951", "AR-W0967", "AR-E9999", "9998"} {
		if c, out, errOut := runCLI(t, nil, "explain", code); c != 0 || !strings.Contains(out, "what: ") {
			t.Errorf("%s: %d %s %s", code, c, out, errOut)
		}
	}
	if _, out, _ := runCLI(t, nil, "explain", "AR-W0610"); !strings.HasPrefix(out, "AR-W0610 · ok (exit 0)") {
		t.Errorf("a warning gives exit 0: %s", out)
	}
	if _, out, _ := runCLI(t, map[string]string{LangEnv: "ar"}, "explain", "AR-W0830"); !strings.Contains(out, "ما حدث:") {
		t.Errorf("arabic: %s", out)
	}
}

// Every warning code the command line emits has a catalog entry.
func TestEveryWarningCodeIsInTheCatalog(t *testing.T) {
	cat := core.Catalog()
	files, _ := filepath.Glob("*.go")
	more, _ := filepath.Glob("../engine/*.go")
	re := regexp.MustCompile(`"(AR-W[0-9]{4})"`)
	for _, f := range append(files, more...) {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			if _, ok := cat[m[1]]; !ok {
				t.Errorf("%s: %s has no catalog entry, so 'agentready explain' cannot show it", f, m[1])
			}
		}
	}
}

// explain names the command behind the rules of memory lint, kit lint and secrets scan too.
func TestExplainKnowsMemoryKitAndSecretRules(t *testing.T) {
	for code, cmd := range map[string]string{"MEM-ID": "agentready memory lint", "kit-name": "agentready kit lint", "SEC-AWS-KEY": "agentready secrets scan", "PLC-08": "agentready plan check"} {
		c, out, errOut := runCLI(t, nil, "explain", code)
		if c != 0 || !strings.Contains(out, "reported by '"+cmd+"'") || strings.Contains(out, "do:   run '"+cmd+"' again to see the line with its file and line number; \n") {
			t.Errorf("%s: %d\n%s%s", code, c, out, errOut)
		}
	}
}

// -v, which the internal error asks for, adds the message's values and the build facts to a refusal.
func TestVerboseAddsDetailsAndBuildFacts(t *testing.T) {
	_, _, plain := runCLI(t, nil, "explain", "nope")
	_, _, verbose := runCLI(t, nil, "-v", "explain", "nope")
	if strings.Contains(plain, "platform") || !strings.Contains(verbose, "value: nope") || !strings.Contains(verbose, "agentready "+brand.Version) {
		t.Fatalf("plain:\n%s\nverbose:\n%s", plain, verbose)
	}
}
