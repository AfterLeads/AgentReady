package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/AfterLeads/AgentReady/assets/messages"
	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/core"
)

// Options is what the entry command provides: where the engine writes, its version and optional
// build-time facts (commit, build time), and whether the standard streams are terminals.
type Options struct {
	Stdout    io.Writer
	Stderr    io.Writer
	Version   string
	Commit    string
	BuildTime string
	Terminal  Terminal
}

// Terminal says which standard streams are terminals: the human channel asks it (05 §5), and
// colour is written only to a terminal.
type Terminal struct{ In, Out, Err bool }

// The codes of the catalog the command line names itself.
const (
	codeUnknownCommand  = "AR-E2001"
	codeUnknownFlag     = "AR-E2002"
	codeMissingInput    = "AR-E2003"
	codeInvalidArgument = "AR-E2004"
	codeHumanOnly       = "AR-E5001"
)

// Execute runs one command line (04 §1) and returns the exit code (04 §4). It is the one way into
// the engine: the entry command hands it the arguments and the writers, and nothing else writes to
// standard output or standard error.
func Execute(args []string, opt Options) int {
	return dispatch(tree, args, opt)
}

// dispatch is Execute over one tree; the tests register commands of their own.
func dispatch(commands []*Command, args []string, opt Options) int {
	if opt.Stdout == nil {
		opt.Stdout = io.Discard
	}
	if opt.Stderr == nil {
		opt.Stderr = io.Discard
	}
	// A catalog that does not read is a defect the development tool's lint reports before a
	// build. A build that carries one anyway still answers, with the failure as it is.
	catalog, _ := readCatalog([]byte(messages.Catalog))
	c := &call{opt: opt, program: brand.Binary(), catalog: catalog}
	globals, rest, failure := splitGlobals(commands, args)
	c.json = globals["json"] == "true"
	noColour := globals["no-color"] == "true"
	help := globals["help"] == "true" || globals["h"] == "true"
	if failure != nil {
		c.noColour = noColour
		return c.fail(typed(args), failure)
	}
	words, tail := leadingWords(rest)
	if len(words) == 0 {
		if help {
			return c.topHelp(commands)
		}
		return c.fail("", core.Fail(core.ExitUsage, codeMissingInput, "read the command line", "no command was given",
			map[string]any{"help": c.program + " --help"}))
	}
	cmd, extra := resolve(commands, words)
	if cmd == nil {
		return c.fail(words[0], core.Fail(core.ExitUsage, codeUnknownCommand, "run a command", "there is no command "+words[0],
			map[string]any{"command": words[0], "help": c.program + " --help"}))
	}
	c.noColour = noColour
	if help {
		return c.help(commands, cmd)
	}
	if cmd.Run == nil {
		if len(extra) > 0 {
			name := cmd.Name() + "." + extra[0]
			return c.fail(name, core.Fail(core.ExitUsage, codeUnknownCommand, "run a command", "there is no command "+name,
				map[string]any{"command": name, "help": cmd.Usage() + " --help"}))
		}
		return c.fail(cmd.Name(), core.Fail(core.ExitUsage, codeMissingInput, "run a command",
			cmd.Usage()+" takes one of its subcommands", map[string]any{"command": cmd.Usage(), "help": cmd.Usage() + " --help"}))
	}
	if cmd.HumanOnly && (!opt.Terminal.In || !opt.Terminal.Out) {
		return c.fail(cmd.Name(), core.Fail(core.ExitHuman, codeHumanOnly, "run "+cmd.Name(),
			"the standard input and the standard output are not both a terminal",
			map[string]any{"command": cmd.Usage()}))
	}
	flags, positional, failure := parseFlags(cmd, append(extra, tail...))
	if failure != nil {
		return c.fail(cmd.Name(), failure)
	}
	sessionID := globals["session"]
	sessionFlag := sessionID != ""
	if !sessionFlag {
		sessionID = os.Getenv(brand.EnvPrefix() + "SESSION")
	}
	ctx := &Context{
		Args: positional, JSON: c.json, Quiet: globals["quiet"] == "true", NoColor: noColour,
		Vault: globals["vault"], Session: sessionID, sessionFlag: sessionFlag, flags: flags, call: c,
	}
	if ctx.Session != "" {
		if kind, _, err := core.Parse(ctx.Session); err != nil || kind != "SES" {
			return c.fail(cmd.Name(), core.Fail(core.ExitUsage, codeInvalidArgument, "read the command line",
				fmt.Sprintf("--session names a session as AR-SES-<number>, not %q", ctx.Session),
				map[string]any{"help": c.program + " --help"}))
		}
	}
	c.command, c.usage = cmd.Name(), cmd.Usage()
	if err := cmd.Run(ctx); err != nil {
		return c.fail(cmd.Name(), err)
	}
	// A command that changed the vault and handed over nothing gets its commit all the same.
	if err := c.commit(); err != nil {
		return c.fail(cmd.Name(), err)
	}
	// A command that handed over nothing produced nothing: an empty envelope, no text.
	if !c.answered {
		_ = c.succeed(cmd.Name(), nil)
	}
	return 0
}

// call is one command line on its way through the engine.
type call struct {
	opt       Options
	program   string
	catalog   catalog
	json      bool
	noColour  bool
	command   string // the command as the envelope names it
	usage     string // how the command is called: the program and its words
	answered  bool   // the command handed over what it produced
	vault     string // the vault the command opened, for its commit
	committed bool   // the change of the command is recorded in the vault
	change    string // what a state-changing command did, for the message of its commit
}

// Output is how a command hands over what it produced: the data of the JSON envelope, or its
// rendering for a person. A command calls it once; one that calls it not at all produced nothing.
// A change the command made is recorded in the vault before anything leaves it: the answer to a
// command is one document, and a commit that failed is that answer.
func (c *Context) Output(data any, render func(io.Writer) error) error {
	c.call.answered = true
	if err := c.call.commit(); err != nil {
		return err
	}
	if c.JSON {
		return c.call.succeed(c.call.command, data)
	}
	if render == nil {
		return nil
	}
	return render(c.call.opt.Stdout)
}

// typed is a command line as it was typed.
func typed(args []string) string { return strings.Join(args, " ") }

// succeed writes the envelope of a command that did its work.
func (c *call) succeed(command string, data any) error {
	return c.write(Envelope{OK: true, Command: command, Data: data})
}

// fail brings whatever a command returned into one form (02 §9), writes the refusal and returns
// the exit code: with --json the envelope, for a person the three labelled lines.
func (c *call) fail(command string, err error) int {
	e := failureOf(err, command)
	c.catalog.describe(e)
	if e.What == "" {
		// The catalog is not at hand: the failure is told as it is, never swallowed.
		e.What, e.Why = e.Error(), "The engine could not read its message catalog, so it cannot say more."
		e.Todo = "Run `" + c.program + " version` and report its output with this message to the project that builds the engine."
	}
	// A tool reports over several lines at times; a refusal is three, whatever it said.
	e.What, e.Why, e.Todo = oneLine(e.What), oneLine(e.Why), oneLine(e.Todo)
	failure := e.Failure()
	if c.json {
		_ = c.write(Envelope{Command: command, Error: &failure})
	} else {
		paint := func(text, colour string) string {
			if colour == "" || c.noColour || !c.opt.Terminal.Err {
				return text
			}
			return "\x1b[" + colour + "m" + text + "\x1b[0m"
		}
		fmt.Fprintf(c.opt.Stderr, "%s%s\n%s%s\n%s%s\n", paint("What: ", "31"), e.What, "Why: ", e.Why, paint("Do: ", "32"), e.Todo)
	}
	return e.Code
}

// oneLine makes a text one line: a line break becomes a space, and nothing pads the ends.
func oneLine(text string) string {
	return strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(strings.TrimSpace(text))
}

// failureOf brings every error into the engine's form: its own as it is; one that only names an
// exit code with that code — the catalog gives it the code of its category —; anything else is a
// defect of the engine.
func failureOf(err error, command string) *core.Error {
	var e *core.Error
	if errors.As(err, &e) {
		return e
	}
	var coder interface{ ExitCode() int }
	if errors.As(err, &coder) && coder.ExitCode() != core.ExitOK {
		return core.Fail(coder.ExitCode(), "", "run "+command, err.Error(), nil)
	}
	return core.Fail(core.ExitInternal, codeInternal, "run "+command, err.Error(), nil)
}
