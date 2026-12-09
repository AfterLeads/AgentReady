package cli

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/core"
)

// Command is one command of the tree (04 §2). A command is described once: the dispatcher gives
// every command the same global flags, the same JSON envelope, the same help and the same
// three-part refusal.
type Command struct {
	Path          []string // the words that name it, such as session and start
	Purpose       string   // one line (AR-REQ-1205)
	Help          string   // a plain explanation of what it does and when to use it
	Examples      []Example
	StateChanging bool // it takes the vault lock, appends events and commits the vault
	HumanOnly     bool // column H of 04 §2: only through the human channel (05 §5)
	Flags         func(*FlagSet)
	Data          any                  // a zero value of what Run hands to Output: the schema of its JSON output is generated from it
	Run           func(*Context) error // the work; what it produced leaves through Context.Output
}

// Example is one line of a command's help: the words after the program name and what they do.
type Example struct {
	Args string `json:"args"`
	What string `json:"what"`
}

// FlagSet holds the flags of one command. Their values are read from the context after the
// command line is parsed (Context.Str and Context.Bool).
type FlagSet struct {
	values map[string]*string
	bools  map[string]bool
	usage  map[string]string
}

func newFlagSet() *FlagSet {
	return &FlagSet{values: map[string]*string{}, bools: map[string]bool{}, usage: map[string]string{}}
}

// String declares a flag that takes a value.
func (s *FlagSet) String(name, usage string) {
	empty := ""
	s.values[name] = &empty
	s.usage[name] = usage
}

// Bool declares a flag that is true when it is given; --name=false turns it off again.
func (s *FlagSet) Bool(name, usage string) {
	off := "false"
	s.values[name] = &off
	s.bools[name] = true
	s.usage[name] = usage
}

// flagHelp is one declared flag with what it takes and its explanation, for the help text.
type flagHelp struct {
	Name string `json:"name"`
	Take string `json:"takes"`
	Use  string `json:"use"`
}

// help lists the flags of the set, by name.
func (s *FlagSet) help() []flagHelp {
	out := []flagHelp{} // an array, never null, in the envelope
	for name, use := range s.usage {
		take := "<value>"
		if s.bools[name] {
			take = "true | false"
		}
		out = append(out, flagHelp{Name: name, Take: take, Use: use})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Context is what a command sees of the command line it was called with (04 §1): the global
// flags, its own flags and its positional arguments. It holds no standard input — an agent-facing
// command never reads from the terminal (AR-REQ-1206).
type Context struct {
	Args    []string // the positional arguments
	JSON    bool     // --json
	Quiet   bool     // --quiet
	NoColor bool     // --no-color
	Vault   string   // --vault, empty when not given
	Session string   // --session or AGENTREADY_SESSION, empty when neither is set

	sessionFlag bool // true when --session was given explicitly on the command line
	flags       map[string]*string
	call        *call
}

// Str returns the value of a flag of the command and whether it was given.
func (c *Context) Str(name string) (string, bool) {
	p, ok := c.flags[name]
	if !ok || p == nil {
		return "", false
	}
	return *p, *p != ""
}

// Bool returns whether a flag of the command was given as true.
func (c *Context) Bool(name string) bool {
	value, _ := c.Str(name)
	return value == "true"
}

// Usage is how a command is called: the program and the words that name it.
func (c *Command) Usage() string {
	return brand.Binary() + " " + strings.Join(c.Path, " ")
}

// Name is the command as the JSON envelope names it: its words joined by dots.
func (c *Command) Name() string { return strings.Join(c.Path, ".") }

// line is the first line of a command's help: its usage and its purpose.
func (c *Command) line() string {
	return c.Usage() + " — " + c.Purpose
}

// tree is every command of the engine (04 §2), in the order of the document. A command without
// Run is a group: it has subcommands and its help lists them.
var tree = append([]*Command{versionCommand, initCommand, statusCommand}, sessionCommands...)

// Commands returns every command that runs, in the order of the tree. The table tests of the
// command line walk it.
func Commands() []*Command {
	var out []*Command
	for _, c := range tree {
		if c.Run != nil {
			out = append(out, c)
		}
	}
	return out
}

// resolve finds the command a command line names: the longest path that matches its leading words.
// It returns the command and the words that follow that path; no command is nil.
func resolve(commands []*Command, words []string) (*Command, []string) {
	for k := len(words); k >= 1; k-- {
		for _, c := range commands {
			if slices.Equal(words[:k], c.Path) {
				return c, append([]string{}, words[k:]...)
			}
		}
	}
	return nil, nil
}

// subcommands returns the commands that continue a group's path.
func subcommands(commands []*Command, group []string) []*Command {
	var out []*Command
	for _, c := range commands {
		if len(c.Path) == len(group)+1 && slices.Equal(c.Path[:len(group)], group) {
			out = append(out, c)
		}
	}
	return out
}

// The global flags of 04 §1, and whether each takes no value.
var globalFlags = map[string]bool{
	"json": true, "quiet": true, "no-color": true, "help": true, "h": true,
	"vault": false, "session": false,
}

// globalFlagHelp is what the help says of each global flag.
var globalFlagHelp = []flagHelp{
	{"json", "true | false", "Machine output: one JSON envelope instead of text."},
	{"vault", "<path>", "The vault to work on; otherwise the one of this project."},
	{"session", "<id>", "The session that acts; otherwise the live session of this worktree."},
	{"quiet", "true | false", "Only what a script reads: no explanation, no progress."},
	{"no-color", "true | false", "No colour in the output."},
	{"help", "true | false", "What the command does and how to call it."},
}

// splitFlag reads one argument as a flag: one or two leading dashes, its name without those
// dashes, a value given with "=", and whether one was given. Arguments with three or more leading
// dashes keep the extra dashes in name so they are never accepted as a valid flag.
func splitFlag(arg string) (name, value string, hasValue, ok bool) {
	if len(arg) < 2 || arg[0] != '-' {
		return "", "", false, false
	}
	rest := arg[1:]
	if rest[0] == '-' {
		rest = rest[1:]
	}
	if rest == "" {
		return "", "", false, false
	}
	name, value, hasValue = strings.Cut(rest, "=")
	return name, value, hasValue, name != ""
}

// localValueFlags returns the names of flags on cmd that take a value argument.
func localValueFlags(cmd *Command) map[string]bool {
	out := map[string]bool{}
	if cmd == nil || cmd.Flags == nil {
		return out
	}
	set := newFlagSet()
	cmd.Flags(set)
	for name := range set.values {
		if !set.bools[name] {
			out[name] = true
		}
	}
	return out
}

// splitGlobals takes the global flags out of a command line, wherever they stand (04 §1), and
// returns them with the rest: the command and everything that follows it. Values following a
// command's own value-taking flag (such as `session end --note --quiet`) are left intact rather
// than hijacked as global flags. A global flag that is wrong fails the line, and the flags read
// before it are returned all the same: --json given before it still decides how the refusal is
// written.
func splitGlobals(commands []*Command, args []string) (map[string]string, []string, *core.Error) {
	globals := map[string]string{}
	var rest []string
	var words []string
	collectingWords := true
	var valFlags map[string]bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		name, value, hasValue, isFlag := splitFlag(arg)
		if !isFlag {
			rest = append(rest, arg)
			if collectingWords {
				words = append(words, arg)
				if cmd, extra := resolve(commands, words); cmd != nil && len(extra) == 0 {
					valFlags = localValueFlags(cmd)
				}
			}
			continue
		}
		takesNone, known := globalFlags[name]
		if !known {
			collectingWords = false
			rest = append(rest, arg)
			if !hasValue && valFlags[name] && i+1 < len(args) {
				i++
				rest = append(rest, args[i])
			}
			continue
		}
		if takesNone {
			if hasValue && value != "true" && value != "false" {
				return globals, nil, flagFailure("read the command line", fmt.Sprintf("takes true or false, or nothing, not %q", value), name, brand.Binary()+" --help")
			}
			globals[name] = strconv.FormatBool(!hasValue || value == "true")
			continue
		}
		if !hasValue {
			i++
			if i >= len(args) {
				return globals, nil, flagFailure("read the command line", "needs a value", name, brand.Binary()+" --help")
			}
			value = args[i]
		}
		globals[name] = value
	}
	return globals, rest, nil
}

// flagFailure is the usage error of one flag: what is wrong with it, the flag named, and the
// command whose help lists the flags.
func flagFailure(op, what, name, help string) *core.Error {
	return core.Fail(core.ExitUsage, codeUnknownFlag, op, "flag -"+name+" "+what,
		map[string]any{"flag": "-" + name, "help": help})
}

// leadingWords returns the words of a command line up to its first flag, and the rest.
func leadingWords(rest []string) ([]string, []string) {
	var words []string
	for i, arg := range rest {
		if _, _, _, isFlag := splitFlag(arg); isFlag || arg == "--" {
			return words, rest[i:]
		}
		words = append(words, arg)
	}
	return words, nil
}

// parseFlags parses the arguments of one command: its flags and its positional arguments, in any
// order, until -- ends the flags (AR-REQ-1206: nothing here asks for a missing input — a missing
// value is a usage error that names the flag).
func parseFlags(cmd *Command, args []string) (map[string]*string, []string, *core.Error) {
	set := newFlagSet()
	if cmd.Flags != nil {
		cmd.Flags(set)
	}
	values := map[string]*string{}
	for name, value := range set.values {
		copied := *value
		values[name] = &copied
	}
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		name, value, hasValue, isFlag := splitFlag(arg)
		if !isFlag {
			positional = append(positional, arg)
			continue
		}
		target, declared := values[name]
		op := "read the flags of " + cmd.Name()
		if !declared {
			return nil, nil, flagFailure(op, "is not one this command takes", name, cmd.Usage()+" --help")
		}
		if !hasValue && set.bools[name] {
			value = "true"
		} else if !hasValue {
			i++
			if i >= len(args) {
				return nil, nil, flagFailure(op, "needs a value", name, cmd.Usage()+" --help")
			}
			value = args[i]
		}
		if set.bools[name] && value != "true" && value != "false" {
			return nil, nil, flagFailure(op, fmt.Sprintf("takes true or false, not %q", value), name, cmd.Usage()+" --help")
		}
		*target = value
	}
	return values, positional, nil
}

// NoArguments is for a command that takes no positional argument: one that is given is a usage
// error that names the command.
func (c *Context) NoArguments() error {
	if len(c.Args) == 0 {
		return nil
	}
	return core.Fail(core.ExitUsage, codeInvalidArgument, "read the arguments of "+c.call.command,
		c.call.usage+" takes no argument, and "+strconv.Itoa(len(c.Args))+" were given",
		map[string]any{"help": c.call.usage + " --help"})
}

// OneArgument is for a command that takes one positional argument: its value, or a usage error
// that names what is missing or what is too much.
func (c *Context) OneArgument(name string) (string, error) {
	switch len(c.Args) {
	case 1:
		return c.Args[0], nil
	case 0:
		return "", core.Fail(core.ExitUsage, codeMissingInput, "read the arguments of "+c.call.command,
			c.call.usage+" needs <"+name+">", map[string]any{"help": c.call.usage + " --help"})
	}
	return "", core.Fail(core.ExitUsage, codeInvalidArgument, "read the arguments of "+c.call.command,
		c.call.usage+" takes one <"+name+">, and "+strconv.Itoa(len(c.Args))+" were given",
		map[string]any{"help": c.call.usage + " --help"})
}
