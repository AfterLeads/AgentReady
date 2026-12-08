package cli

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/assets/messages"
	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

// pingData is what the commands of the test tree report.
type pingData struct {
	Answer string `json:"answer"`
}

// say renders one line of text for a command of the test tree.
func say(text string) func(io.Writer) error {
	return func(w io.Writer) error {
		_, err := fmt.Fprintln(w, text)
		return err
	}
}

// testTree is a tree of the test's own: a command anyone may run, one only the human owner may
// run, one that fails as a defect of the engine, and one that fails with an exit code and no code
// of the catalog — the way a package below the command line fails when it names no code.
var testTree = []*Command{
	{
		Path: []string{"ping"}, Purpose: "Answer for a test.", Help: "It answers.", Data: pingData{},
		Examples: []Example{{Args: "ping", What: "an answer"}},
		Run:      func(ctx *Context) error { return ctx.Output(pingData{Answer: "pong"}, say("pong")) },
	},
	{
		Path: []string{"unlock"}, Purpose: "Open what only the owner may open.", Help: "It opens.", Data: pingData{},
		HumanOnly: true, Examples: []Example{{Args: "unlock", What: "it opens"}},
		Run: func(ctx *Context) error { return ctx.Output(pingData{Answer: "open"}, say("open")) },
	},
	{
		Path: []string{"broken"}, Purpose: "Fail as a defect does.", Help: "It fails.", Data: pingData{},
		Examples: []Example{{Args: "broken", What: "a defect"}},
		Run:      func(*Context) error { return errors.New("a condition that was expected to hold did not hold") },
	},
	{
		Path: []string{"unnamed"}, Purpose: "Fail as a package below fails.", Help: "It fails.", Data: pingData{},
		Flags:    func(s *FlagSet) { s.String("code", "the exit code of the failure") },
		Examples: []Example{{Args: "unnamed --code 3", What: "a failure that names an exit code and no code of the catalog"}},
		Run: func(ctx *Context) error {
			code, _ := ctx.Str("code")

			exit, _ := strconv.Atoi(code)
			return &core.Error{Code: exit, Op: "read the vault", Msg: "a file is not in the form it expects"}
		},
	},
	{
		// It fails the way a tool reports — over several lines, with a blank one and an
		// old line ending — which must not make a refusal of more than three lines.
		Path: []string{"noisy"}, Purpose: "Fail as a tool reports.", Help: "It fails.", Data: pingData{},
		Examples: []Example{{Args: "noisy", What: "a failure over several lines"}},
		Run:      func(*Context) error { return errors.New("fatal: the first line\n\nhint: the second line\r\n ") },
	},
}

// AR-AC-12012: the global flags work on every command — a table test over the command tree (04
// §1). Every command takes each global flag, before its name, after it and with a value, and each
// flag does what it says. A command without a line that does its work fails the table first.
func TestAR_AC_12012_TheGlobalFlagsWorkOnEveryCommand(t *testing.T) {
	commands := Commands()
	if len(commands) == 0 {
		t.Fatal("the tree has commands")
	}
	for _, cmd := range commands {
		t.Run(cmd.Name(), func(t *testing.T) {
			s, listed := successLines[cmd.Name()]
			line := []string(nil)
			if listed {
				line = s.args
			}
			if !listed || len(line) == 0 {
				t.Fatalf("the test has no command line that does the work of %s; add one to successLines", cmd.Name())
			}
			// in changes nothing for the command: the same folder, prepared the same way.
			in := func(args ...string) (int, string, string) {
				t.Helper()
				code, out, err, _ := inPrepared(t, s.prepare, args...)
				return code, out, err
			}
			base, baseOut, baseErr := in(line...)
			if base != 0 {
				t.Fatalf("%q must do its work, got %d: %s", strings.Join(line, " "), base, baseErr)
			}
			if strings.Contains(baseOut+baseErr, "\x1b") {
				t.Fatalf("with no terminal a command writes no colour:\n%s%s", baseOut, baseErr)
			}

			// --json: before the command, after it, with one dash or with a value — one envelope
			// of a command that did its work, and nothing on the error stream.
			for name, variant := range map[string][]string{
				"before":       append([]string{"--json"}, line...),
				"after":        append(append([]string{}, line...), "--json"),
				"one dash":     append(append([]string{}, line...), "-json"),
				"with a value": append(append([]string{}, line...), "--json=true"),
			} {
				code, out, err := in(variant...)
				if code != base || err != "" {
					t.Fatalf("--json, %s: exit %d and nothing on the error stream, got %d %q", name, base, code, err)
				}
				envelope := decodeJSON(t, out)
				if envelope["ok"] != true || envelope["command"] != cmd.Name() || envelope["error"] != nil {
					t.Fatalf("--json, %s: the envelope of a command that did its work, got %s", name, out)
				}
			}
			// --json=false is no machine output: text of the same shape, and no envelope.
			if code, out, _ := in(append(append([]string{}, line...), "--json=false")...); code != 0 ||
				strings.HasPrefix(out, "{") || strings.Count(out, "\n") != strings.Count(baseOut, "\n") {
				t.Fatalf("--json=false is no machine output, got %d %q", code, out)
			}

			// --quiet: accepted wherever it stands, and it never prints more.
			for _, variant := range [][]string{
				append([]string{"--quiet"}, line...), append(append([]string{}, line...), "--quiet"),
			} {
				if code, out, err := in(variant...); code != 0 || err != "" || len(out) > len(baseOut) {
					t.Fatalf("%q: quiet prints no more than %q, got %d %q %q", strings.Join(variant, " "), strings.Join(line, " "), code, out, err)
				}
			}

			// --no-color: on a terminal a refusal is coloured, and the flag keeps the colour off.
			cmdWords := append([]string{}, cmd.Path...)
			h := newHarness()
			h.opt.Terminal = Terminal{In: true, Out: true, Err: true}
			if code, _, err := h.run(append(append([]string{}, cmdWords...), "--no-flag-of-this-command")...); code != core.ExitUsage || !strings.Contains(err, "\x1b[31m") {
				t.Fatalf("on a terminal a refusal is coloured, got %d %q", code, err)
			}
			h = newHarness()
			h.opt.Terminal = Terminal{In: true, Out: true, Err: true}
			if code, out, err := h.run(append(append([]string{"--no-color"}, cmdWords...), "--no-flag-of-this-command")...); code != core.ExitUsage || strings.Contains(out+err, "\x1b") {
				t.Fatalf("--no-color keeps the colour off a refusal, got %d %q %q", code, out, err)
			}

			// --vault: a vault is read, as a word and with a value, and the command does its work on
			// it as on its own — a project's vault named from another folder changes nothing (for
			// init, which requires --vault to match the current folder's vault, name that real path);
			// any folder is accepted as the value: what the command makes of it is its own answer,
			// never an unknown flag; a missing value names the flag.
			asWord := func(v string) []string { return append(append([]string{"--vault", v}, line...), "--json") }
			asValue := func(v string) []string { return append(append([]string{}, line...), "--json", "--vault="+v) }
			for _, form := range []func(string) []string{asWord, asValue} {
				named := s.prepared(t, t.TempDir())
				if named.vault != "" {
					if code, _, err := in(form(named.vault)...); code != 0 || err != "" {
						t.Fatalf("%q: the project's vault changes nothing, got %d %q", strings.Join(form(named.vault), " "), code, err)
					}
				} else {
					dir := t.TempDir()
					s.prepared(t, dir)
					t.Chdir(dir)
					target := filepath.Join(dir, vault.VaultDirName)
					if code, _, err := newHarness().run(form(target)...); code != 0 || err != "" {
						t.Fatalf("%q: the project's vault changes nothing, got %d %q", strings.Join(form(target), " "), code, err)
					}
				}
			}
			// The live session of a project the line ran in.
			_, _, _, p := inPrepared(t, s.prepare, line...)
			for _, variant := range [][]string{
				append(append([]string{"--vault", t.TempDir()}, line...), "--json"),
				append(append([]string{}, line...), "--vault="+t.TempDir()),
			} {
				code, _, err := in(variant...)
				if strings.Contains(err, "flag -vault") {
					t.Fatalf("%q: a vault path is read and never refused as a flag, got %d %q", strings.Join(variant, " "), code, err)
				}
			}
			if _, _, err := in("--vault"); !strings.Contains(err, "flag -vault needs a value") {
				t.Fatalf("a global flag that lacks its value names itself, got %q", err)
			}

			// --session: the live session of the project changes nothing; any identifier is read and
			// never refused as a flag — the command does its work with it or refuses for its own
			// reason; a malformed one is a usage error that shows the form.
			if p.session != "" {
				if code, _, err := in(append([]string{"--session", p.session}, line...)...); code != 0 || err != "" {
					t.Fatalf("--session with the live session changes nothing, got %d %q", code, err)
				}
			}
			if code, _, err := in(append([]string{"--session", "AR-SES-0001"}, line...)...); strings.Contains(err, "flag -session") || p.session == "AR-SES-0001" && code != 0 {
				t.Fatalf("--session with a session is read, never refused as a flag, got %d %q", code, err)
			}
			if code, _, err := in(append([]string{"--session", "nope"}, cmdWords...)...); code != core.ExitUsage || !strings.Contains(err, "AR-SES-<number>") {
				t.Fatalf("a malformed session is a usage error, got %d %q", code, err)
			}

			// -h and --help: what the command does and at least two examples (AR-REQ-1205).
			for _, where := range [][]string{
				append([]string{"-h"}, cmdWords...),
				append(append([]string{}, cmdWords...), "-h"),
				append([]string{"--help"}, cmdWords...),
				append(append([]string{}, cmdWords...), "--help"),
			} {
				code, out, err := in(where...)
				if code != 0 || err != "" {
					t.Fatalf("help, %q: exit 0 and nothing on the error stream, got %d %q", strings.Join(where, " "), code, err)
				}
				assertHelp(t, cmd, out)
			}
		})
	}
}

// assertHelp holds a help text to its contract: the purpose line first and at least two examples.
func assertHelp(t *testing.T, cmd *Command, out string) {
	t.Helper()
	lines := strings.Split(out, "\n")
	if lines[0] != cmd.line() {
		t.Fatalf("the first line of the help is the purpose line %q, got %q", cmd.line(), lines[0])
	}
	start := -1
	for i, line := range lines {
		if line == "Examples:" {
			start = i
		}
	}
	if start < 0 {
		t.Fatalf("the help of %s has an examples section:\n%s", cmd.Name(), out)
	}
	examples := 0
	for _, line := range lines[start+1:] {
		if strings.HasPrefix(line, "  "+brand.Binary()+" ") {
			examples++
		}
	}
	if examples < 2 {
		t.Fatalf("the help of %s shows at least two examples, got %d:\n%s", cmd.Name(), examples, out)
	}
}

// AR-AC-12021: every command's --json output validates against the envelope schema, and its data
// against the schema of the command (04 §5) — the schemas as they are published under
// docs/reference/schemas, which `tools/dev gen` writes from the Go types.
func TestAR_AC_12021_EveryCommandsJSONOutputValidatesAgainstTheEnvelopeSchema(t *testing.T) {
	envelopeSchema := readSchema(t, "envelope")
	commands := Commands()
	if len(commands) == 0 {
		t.Fatal("the tree has commands")
	}
	for _, cmd := range commands {
		t.Run(cmd.Name(), func(t *testing.T) {
			cases, listed := jsonCases[cmd.Name()]
			if !listed || len(cases) == 0 {
				t.Fatalf("the test has no command lines of %s; add them to jsonCases", cmd.Name())
			}
			dataSchema := readSchema(t, cmd.Name())
			saw := map[bool]bool{}
			for _, tc := range cases {
				code, out, err, _ := inPrepared(t, tc.prepare, append([]string{"--json"}, tc.args...)...)
				if err != "" {
					t.Fatalf("%q: the machine output writes nothing to the error stream, got %q", strings.Join(tc.args, " "), err)
				}
				envelope := decodeJSON(t, out)
				if problems := schemaProblems(envelopeSchema, envelope, "envelope"); len(problems) > 0 {
					t.Fatalf("%q: the envelope does not validate against its schema: %s\n%s", strings.Join(tc.args, " "), strings.Join(problems, "; "), out)
				}
				if (code == 0) != tc.ok || envelope["ok"] != tc.ok {
					t.Fatalf("%q: exit %d with ok %v, wanted ok %v\n%s", strings.Join(tc.args, " "), code, envelope["ok"], tc.ok, out)
				}
				saw[tc.ok] = true
				if tc.ok {
					if problems := schemaProblems(dataSchema, envelope["data"], "data"); len(problems) > 0 {
						t.Fatalf("%q: the data does not validate against the schema of the command: %s\n%s",
							strings.Join(tc.args, " "), strings.Join(problems, "; "), out)
					}
				} else if failure, _ := envelope["error"].(map[string]any); failure == nil {
					t.Fatalf("%q: a refusal carries its failure, got %s", strings.Join(tc.args, " "), out)
				}
			}
			if !saw[true] || !saw[false] {
				t.Fatalf("%s needs a command line that does its work and one that is refused", cmd.Name())
			}
		})
	}
	// The failure of the envelope is of the envelope's shape, with every field filled.
	code, out, _, _ := inProject(t, "--json", "no-such-command")
	envelope := decodeJSON(t, out)
	failure, _ := envelope["error"].(map[string]any)
	if code != core.ExitUsage || failure == nil {
		t.Fatalf("an unknown command exits 2 with its failure in the envelope, got %d %s", code, out)
	}
	for _, field := range []string{"code", "category", "what", "why", "do"} {
		if text, _ := failure[field].(string); text == "" {
			t.Fatalf("the failure of the envelope fills %s:\n%s", field, out)
		}
	}
	// The help is machine output as well: of one command, and of none.
	helpSchema := readSchema(t, "help")
	for _, args := range [][]string{{"version", "--help", "--json"}, {"--help", "--json"}} {
		_, out, err, _ := inProject(t, args...)
		envelope := decodeJSON(t, out)
		if err != "" || envelope["command"] != "help" {
			t.Fatalf("%q: the help in the envelope names itself, got %q %q", strings.Join(args, " "), out, err)
		}
		if problems := schemaProblems(envelopeSchema, envelope, "envelope"); len(problems) > 0 {
			t.Fatalf("%q: the envelope of the help does not validate: %s", strings.Join(args, " "), strings.Join(problems, "; "))
		}
		if problems := schemaProblems(helpSchema, envelope["data"], "data"); len(problems) > 0 {
			t.Fatalf("%q: the help does not validate against its schema: %s", strings.Join(args, " "), strings.Join(problems, "; "))
		}
	}
}

// AR-AC-12031: each exit code is produced by its documented condition (04 §4).
//
// Three codes have no condition in the engine yet, and the test says so rather than invent one: 1
// (blocked by a gate, a guard or a rule), 6 (network) and 8 (cancelled). The first gate, the first
// remote operation and the first command a person can cancel each arrive with their own feature,
// and each adds its condition to the table below — the test fails until it does.
func TestAR_AC_12031_EachExitCodeIsProducedByItsDocumentedCondition(t *testing.T) {
	conditions := []struct {
		exit    int
		because string
		tree    []*Command                             // nil: the engine's
		prepare func(t *testing.T, dir string) project // nil: no vault is needed, and none may be found
		args    []string
	}{
		{core.ExitOK, "a command that did its work", nil, nil, []string{"version"}},
		{core.ExitUsage, "an unknown command", nil, nil, []string{"no-such-command"}},
		{core.ExitUsage, "an unknown flag", nil, nil, []string{"version", "--bogus"}},
		{core.ExitUsage, "a command with no command named", nil, nil, nil},
		{core.ExitUsage, "an argument the command does not take", nil, nil, []string{"version", "extra"}},
		{core.ExitUsage, "a session named in a form the engine does not read", nil, nil, []string{"--session", "nope", "version"}},
		{core.ExitConfigInvalid, "a folder that belongs to no project", nil, prepareNoProject, []string{"session", "list"}},
		{core.ExitConfigInvalid, "a folder named as the vault that is no vault", nil, nil, []string{"--vault", ".", "session", "list"}},
		{core.ExitEnvironment, "a vault whose repository cannot be committed", nil, prepareBrokenVault, []string{"session", "end"}},
		{core.ExitEnvironment, "a folder in which no repository can be made", nil, prepareBlockedRepository, []string{"init"}},
		{core.ExitEnvironment, "a folder in which the vault cannot be made", nil, prepareBlockedVault, []string{"init"}},
		{core.ExitHuman, "a human-only command without a terminal", testTree, nil, []string{"unlock"}},
		{core.ExitHuman, "a folder with files that no commit holds", nil, prepareFiles, []string{"init"}},
		{core.ExitConflict, "a second session in a worktree that has a live one", nil, prepareWithSession, startLine},
		{core.ExitConflict, "a vault lock another process holds past the wait", nil, prepareHeldLock, []string{"session", "end"}},
		{core.ExitNotFound, "a vault that is not there", nil, nil, []string{"--vault", filepath.Join("nowhere", vault.VaultDirName), "session", "list"}},
		{core.ExitNotFound, "a session that is not in the log", nil, prepareProject, []string{"session", "show", "AR-SES-0042"}},
		{core.ExitNotFound, "a worktree with no live session to end", nil, prepareProject, []string{"session", "end"}},
		{core.ExitInternal, "a command that failed as a defect of the engine", testTree, nil, []string{"broken"}},
	}
	produced := map[int]bool{}
	for _, c := range conditions {
		code, _, err, _ := inTree(t, c.prepare, c.tree, c.args...)
		if code != c.exit {
			t.Errorf("%s must exit %d, got %d: %q", c.because, c.exit, code, err)
		}
		if c.exit != core.ExitOK && core.Category(c.exit) == "" {
			t.Errorf("%d is no exit code of the table (04 §4): %s", c.exit, c.because)
		}
		produced[c.exit] = true
	}
	// A failure of a package below that names only an exit code keeps it when its category has a
	// code of the catalog — the vault and its configuration — and is a defect otherwise: the
	// engine cannot describe a failure it cannot name, and it does not pretend to.
	for exit, want := range map[int]int{core.ExitConfigInvalid: core.ExitConfigInvalid, core.ExitConflict: core.ExitInternal} {
		if code, _, _ := newHarness().runTree(testTree, "unnamed", "--code", fmt.Sprint(exit)); code != want {
			t.Errorf("a failure that names exit %d and no code of the catalog leaves with %d, got %d", exit, want, code)
		}
	}
	for _, exit := range []int{core.ExitBlocked, core.ExitNetwork, core.ExitCancelled} {
		if core.Category(exit) == "" {
			t.Errorf("exit %d is a row of the table (04 §4)", exit)
		}
		if produced[exit] {
			t.Errorf("exit %d has a condition in the engine now: state it in the table of this test", exit)
		}
	}
}

// AR-AC-12041: every refusal message has the What, Why and What-to-do parts (04 §1) — for a
// person in three labelled lines, with a command to copy, and the same three in the envelope. The
// part is a property of the catalog: every entry is reached by one refusal here, so an entry whose
// text leaves a placeholder unfilled is seen, not assumed away.
func TestAR_AC_12041_EveryRefusalHasWhatWhyAndDo(t *testing.T) {
	if problems, err := LintCatalog(); err != nil || len(problems) > 0 {
		t.Fatalf("every entry of the catalog has its three parts, got %v %q", err, problems)
	}
	refusals := []struct {
		args    []string
		tree    []*Command                             // nil: the engine's
		prepare func(t *testing.T, dir string) project // nil: a folder that belongs to no project
		// changed says the refusal leaves the folder changed — its change stands although the
		// commit failed — so the second run needs a folder of its own.
		changed bool
	}{
		{args: nil},
		{args: []string{"no-such-command"}},
		{args: []string{"version", "--bogus"}},
		{args: []string{"--json=nope"}},
		{args: []string{"--vault"}},
		{args: []string{"version", "extra"}},
		{args: []string{"--session", "nope", "version"}},
		{args: []string{"unlock"}, tree: testTree},
		{args: []string{"broken"}, tree: testTree},
		{args: []string{"unnamed", "--code", "3"}, tree: testTree},
		{args: []string{"noisy"}, tree: testTree},
		{args: []string{"session", "start", "--tool", "opencode"}},
		{args: []string{"session", "start", "--tool", "opencode", "--model", "m", "--role", "worker"}},
		{args: []string{"--session", "AR-SES-0001", "session", "start", "--tool", "opencode", "--model", "m", "--role", "implementer"}},
		{args: []string{"session", "list"}},
		{args: []string{"--vault", ".", "session", "list"}},
		{args: []string{"--vault", filepath.Join("nowhere", vault.VaultDirName), "session", "list"}},
		{args: []string{"session", "end"}, prepare: prepareProject},
		{args: []string{"session", "show", "AR-SES-0042"}, prepare: prepareProject},
		{args: []string{"--session", "AR-SES-0042", "session", "list"}, prepare: prepareProject},
		{args: []string{"session", "end"}, prepare: prepareBrokenVault, changed: true},
		{args: startLine, prepare: prepareWithSession},
		{args: []string{"session", "end"}, prepare: prepareHeldLock},
		// init: a mode that is no mode and one that is not the one found; a repository whose default
		// branch cannot be named; a folder in which no repository can be made; files that no commit
		// holds.
		{args: []string{"init", "--mode", "old"}},
		{args: []string{"init", "--mode", "existing"}},
		{args: []string{"init"}, prepare: prepareDetached},
		{args: []string{"init"}, prepare: prepareBlockedRepository},
		{args: []string{"init"}, prepare: prepareFiles},
		{args: []string{"init"}, prepare: prepareBlockedVault},
	}
	seen := map[string]bool{}
	for _, r := range refusals {
		// Each refusal is produced twice, for a person and with --json: in the folder of the
		// first run — a refusal changes nothing, so the second says the same —; in a folder of
		// its own when the first left a change behind.
		refuse := func(args ...string) (int, string, string) {
			t.Helper()
			code, out, err, _ := inTree(t, r.prepare, r.tree, args...)
			return code, out, err
		}
		line := strings.Join(r.args, " ")
		exit, _, err := refuse(r.args...)
		what, why, do := threeLines(t, err)
		if exit == 0 {
			t.Fatalf("%q is a refusal, got exit 0", line)
		}
		for _, part := range []struct{ name, text string }{{"what", what}, {"why", why}, {"do", do}} {
			if strings.TrimSpace(part.text) == "" || strings.Contains(part.text, "{") {
				t.Errorf("%q: the %s of the refusal is written in full, got %q", line, part.name, part.text)
			}
		}
		if !strings.Contains(do, "`"+brand.Binary()+" ") {
			t.Errorf("%q: what to do names a command to copy, got %q", line, do)
		}
		// The same three in the envelope, under the category of the exit code — and the same exit.
		machine := append([]string{"--json"}, r.args...)
		var code int
		var out, errJSON string
		if r.changed {
			code, out, errJSON, _ = inTree(t, r.prepare, r.tree, machine...)
		} else {
			code, out, errJSON = newHarness().runTree(r.tree, machine...)
		}
		envelope := decodeJSON(t, out)
		failure, _ := envelope["error"].(map[string]any)
		if failure == nil || envelope["ok"] != false || errJSON != "" {
			t.Fatalf("%q: the envelope carries the refusal and nothing else is written, got %s %q", line, out, errJSON)
		}
		if exit != code {
			t.Errorf("%q: the exit is the same with --json, got %d and %d", line, exit, code)
		}
		if failure["category"] != core.Category(code) {
			t.Errorf("%q: the category is the one of exit %d, got %v", line, code, failure["category"])
		}
		for field, text := range map[string]string{"what": what, "why": why, "do": do} {
			if failure[field] != text {
				t.Errorf("%q: the %s of the envelope is the one of the text, got %v against %q", line, field, failure[field], text)
			}
		}
		if id, _ := failure["code"].(string); id != "" {
			seen[id] = true
		}
	}
	// Every entry of the catalog is reached by a refusal of this engine.
	entries, problems := readCatalog([]byte(messages.Catalog))
	if len(problems) > 0 {
		t.Fatalf("the catalog reads, got %q", problems)
	}
	for code := range entries {
		if !seen[code] {
			t.Errorf("no refusal of this table reaches %s: add the condition that produces it", code)
		}
	}
}

// AR-AC-12061: agent-facing commands never read from the terminal; human commands without a
// terminal exit 5 (04 §1, 05 §5). The gate of a human-only command is proven on a tree of the
// test's own — the engine's tree gets its first human-only command with the human channel — and the
// built binary is held to the first half in test/e2e: its commands end with a standard input that
// is never written and never closed. A context holds no input at all.
func TestAR_AC_12061_HumanCommandsWithoutATerminalExit5(t *testing.T) {
	for _, terminal := range []Terminal{{}, {In: true}, {Out: true}, {Err: true}} {
		h := newHarness()
		h.opt.Terminal = terminal
		code, out, err := h.runTree(testTree, "unlock")
		what, _, do := threeLines(t, err)
		if code != core.ExitHuman || out != "" {
			t.Fatalf("a human-only command without a terminal exits 5 and prints nothing to the output, got %d %q", code, out)
		}
		if !strings.Contains(what, "for the human owner alone") || !strings.Contains(do, "run `"+brand.Binary()+" unlock` in their own terminal") {
			t.Fatalf("the refusal is the sentence an agent relays to the human, got %q / %q", what, do)
		}
	}
	h := newHarness()
	h.opt.Terminal = Terminal{In: true, Out: true}
	if code, out, err := h.runTree(testTree, "unlock"); code != 0 || !strings.Contains(out, "open") || err != "" {
		t.Fatalf("with both streams terminals the command of the human owner runs, got %d %q %q", code, out, err)
	}
	// A command anyone may run asks nothing about terminals.
	for _, terminal := range []Terminal{{}, {In: true, Out: true}} {
		h := newHarness()
		h.opt.Terminal = terminal
		if code, _, err := h.runTree(testTree, "ping"); code != 0 || err != "" {
			t.Fatalf("a command anyone may run asks nothing about terminals, got %d %q", code, err)
		}
	}
	// The engine's own tree holds no human-only command yet: its first arrives with the human
	// channel, which proves the gate on it — the same way as above — in place of this count.
	humanOnly := 0
	for _, cmd := range Commands() {
		if cmd.HumanOnly {
			humanOnly++
		}
	}
	if humanOnly != 0 {
		t.Errorf("%d command(s) of the engine are human-only: prove their gate here, on them", humanOnly)
	}
}
