// Package cli is the command line: the command tree, global flags, human and JSON output, exit codes. It is the only
// package that writes to standard output and standard error.
package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/memory/secrets"
)

// Who says which role may run a command.
type Who string

// Roles of the command tree.
const (
	WhoAny         Who = "A"
	WhoImplementer Who = "I"
	WhoReviewer    Who = "R"
	WhoBoth        Who = "I,R"
	WhoHuman       Who = "H"
	WhoInternal    Who = "internal"
)

// Command is one node of the command tree.
type Command struct {
	Path     string   // "task done"
	Args     string   // "<task>"
	Summary  string   // one purpose line
	Help     string   // plain explanation
	Examples []string // at least two
	Who      Who
	Mutates  bool
	Hidden   bool
	Flags    func(fs *flag.FlagSet, c *Ctx)
	Run      func(c *Ctx) (any, error)
}

// Global holds the global flags.
type Global struct {
	JSON    bool
	Vault   string
	Session string
	Quiet   bool
	NoColor bool
	Verbose bool
	Help    bool
}

// Ctx is passed to a command's Run.
type Ctx struct {
	G        Global
	Cmd      *Command
	Args     []string
	Out      *bytes.Buffer // human output; discarded in JSON mode
	Warnings []core.Warning
	IO       IO
	app      *App
	vals     map[string]any
	flags    *flag.FlagSet // the command's flags as parsed, so a refusal can name the command as it was typed
	// ExitCode, when set by a successful command, is the process exit code (run passes its command's code through).
	ExitCode int

	vaultEnvOff bool // AGENTREADY_VAULT is not read (a git hook of a project that has its own vault)
}

// IO is the process's streams and environment, injectable for tests.
type IO struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// IsTTY reports whether standard input is an interactive terminal.
	IsTTY func() bool
	// Getenv reads the environment.
	Getenv func(string) string
	// Cwd is the working directory; empty means the process's.
	Cwd string
	// Clock is the time source; nil means the system clock.
	Clock core.Clock
}

// Printf writes human output.
func (c *Ctx) Printf(format string, a ...any) { fmt.Fprintf(c.Out, format, a...) }

// Println writes one line of human output.
func (c *Ctx) Println(a ...any) { fmt.Fprintln(c.Out, a...) }

// Warn adds a warning.
func (c *Ctx) Warn(code, msg string) {
	c.Warnings = append(c.Warnings, core.Warning{Code: code, Message: msg})
}

// Str registers a string flag and returns a pointer to its value.
func (c *Ctx) set(name string, v any) { c.vals[name] = v }

// String returns the value of a string flag defined with StrFlag.
func (c *Ctx) String(name string) string {
	if p, ok := c.vals[name].(*string); ok {
		return *p
	}
	return ""
}

// Bool returns the value of a bool flag defined with BoolFlag.
func (c *Ctx) Bool(name string) bool {
	if p, ok := c.vals[name].(*bool); ok {
		return *p
	}
	return false
}

// Int returns the value of an int flag.
func (c *Ctx) Int(name string) int {
	if p, ok := c.vals[name].(*int); ok {
		return *p
	}
	return 0
}

// List returns the values of a repeatable flag.
func (c *Ctx) List(name string) []string {
	if p, ok := c.vals[name].(*listFlag); ok {
		return *p
	}
	if p, ok := c.vals[name].(*multiFlag); ok {
		return *p
	}
	return nil
}

// StrFlag defines a string flag.
func (c *Ctx) StrFlag(fs *flag.FlagSet, name, def, usage string) {
	p := new(string)
	fs.StringVar(p, name, def, usage)
	c.set(name, p)
}

// BoolFlag defines a bool flag.
func (c *Ctx) BoolFlag(fs *flag.FlagSet, name string, usage string) {
	p := new(bool)
	fs.BoolVar(p, name, false, usage)
	c.set(name, p)
}

// IntFlag defines an int flag.
func (c *Ctx) IntFlag(fs *flag.FlagSet, name string, def int, usage string) {
	p := new(int)
	fs.IntVar(p, name, def, usage)
	c.set(name, p)
}

// ListFlag defines a repeatable flag; values may also be comma-separated.
func (c *Ctx) ListFlag(fs *flag.FlagSet, name, usage string) {
	p := new(listFlag)
	fs.Var(p, name, usage)
	c.set(name, p)
}

// MultiFlag defines a repeatable flag whose values are taken whole (they may contain commas).
func (c *Ctx) MultiFlag(fs *flag.FlagSet, name, usage string) {
	p := new(multiFlag)
	fs.Var(p, name, usage)
	c.set(name, p)
}

type multiFlag []string

func (l *multiFlag) String() string { return strings.Join(*l, "; ") }
func (l *multiFlag) Set(v string) error {
	if v = strings.TrimSpace(v); v != "" {
		*l = append(*l, v)
	}
	return nil
}

type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error {
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			*l = append(*l, s)
		}
	}
	return nil
}

// Arg returns positional argument i or fails with a usage error naming it.
func (c *Ctx) Arg(i int, name string) (string, error) {
	if i < len(c.Args) {
		return c.Args[i], nil
	}
	return "", core.M("AR-E0002", "{arg}", name, "{cmd}", c.Cmd.Path)
}

// Need returns a required string flag or a usage error.
func (c *Ctx) Need(name string) (string, error) {
	v := c.String(name)
	if strings.TrimSpace(v) == "" {
		return "", core.M("AR-E0002", "{arg}", "--"+name, "{cmd}", c.Cmd.Path)
	}
	return v, nil
}

// Envelope is the JSON output of every command.
type Envelope struct {
	OK       bool           `json:"ok"`
	Command  string         `json:"command"`
	Version  string         `json:"version"`
	API      int            `json:"api"`
	Data     any            `json:"data"`
	Warnings []core.Warning `json:"warnings"`
	Error    *core.Error    `json:"error"`
}

var registry = map[string]*Command{}

// Register adds commands to the tree. Each command file calls it from init.
func Register(cmds ...*Command) {
	for _, c := range cmds {
		if _, dup := registry[c.Path]; dup {
			panic("duplicate command " + c.Path) // invariant: proven by the command-tree test
		}
		registry[c.Path] = c
	}
}

// Commands returns the command tree sorted by path.
func Commands() []*Command {
	out := make([]*Command, 0, len(registry))
	for _, c := range registry {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// Main runs the command line and returns the exit code.
func Main(args []string, io IO) int {
	g, rest, err := splitGlobal(args)
	if err != nil {
		return emit(io, g, "", nil, nil, core.As(err))
	}
	if len(rest) == 0 {
		rest = []string{"help"}
	}
	if len(rest) == 1 && (rest[0] == "--version" || rest[0] == "-version") {
		rest = []string{"version"} // what people type first at a new program; only alone, so it never hides another command
	}
	cmd, pos := lookup(rest)
	if cmd == nil {
		words := strings.Join(firstWords(rest), " ")
		// a command group such as "review": list its commands, so --help finds them as it does for a command
		group, subs := groupOf(rest)
		if len(subs) > 0 && !g.JSON {
			writeGroupHelp(io.Stdout, group, subs)
			if g.Help {
				return 0
			}
		}
		if len(subs) > 0 && group == words {
			// the group exists; only its subcommand is missing
			return emit(io, g, "", nil, nil, core.M("AR-E0002", "{arg}", "<command>", "{cmd}", group))
		}
		if words == "" {
			words = rest[0] // a flag before any command, such as --all
		}
		return emit(io, g, "", nil, nil, core.M("AR-E0001", "{cmd}", words))
	}
	ctx := &Ctx{G: g, Cmd: cmd, Out: &bytes.Buffer{}, IO: io, vals: map[string]any{}}
	fs := flag.NewFlagSet(cmd.Path, flag.ContinueOnError)
	fs.SetOutput(io.Stderr)
	fs.Usage = func() {}
	if cmd.Flags != nil {
		cmd.Flags(fs, ctx)
	}
	if g.Help {
		writeHelp(io.Stdout, cmd, fs)
		return 0
	}
	ctx.flags = fs
	ctx.Args, err = parseInterspersed(fs, pos)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeHelp(io.Stdout, cmd, fs)
			return 0
		}
		return emit(io, g, cmd.Path, nil, nil, core.M("AR-E0003", "{flag}", flagName(err), "{reason}", err.Error(), "{cmd}", cmd.Path))
	}
	data, rerr := safeRun(ctx)
	if ctx.app != nil {
		ctx.app.Close()
	}
	if rerr == nil && !g.JSON && !g.Quiet {
		_, _ = io.Stdout.Write(ctx.Out.Bytes())
	}
	if rerr != nil && !g.JSON && ctx.Out.Len() > 0 && !g.Quiet {
		_, _ = io.Stdout.Write(ctx.Out.Bytes())
	}
	code := emit(io, g, cmd.Path, data, ctx.Warnings, core.As(rerr))
	if code == 0 && ctx.ExitCode != 0 {
		return ctx.ExitCode
	}
	return code
}

func safeRun(ctx *Ctx) (data any, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = core.Internal(fmt.Errorf("panic: %v", r))
		}
	}()
	return ctx.Cmd.Run(ctx)
}

func firstWords(args []string) []string {
	var out []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			break
		}
		out = append(out, a)
		if len(out) == 2 {
			break
		}
	}
	return out
}

func flagName(err error) string {
	s := err.Error()
	if i := strings.Index(s, "-"); i >= 0 {
		f := s[i:]
		if j := strings.IndexAny(f, " :"); j > 0 {
			return f[:j]
		}
		return f
	}
	return s
}

// lookup finds the longest command path that prefixes the non-flag words of args.
// groupOf returns the longest run of leading words that starts the path of a command (a group such as "review" or
// "review finding") and the commands under it.
func groupOf(args []string) (string, []*Command) {
	words := 0
	for words < len(args) && !strings.HasPrefix(args[words], "-") {
		words++
	}
	for n := min(words, 2); n >= 1; n-- {
		prefix := strings.Join(args[:n], " ") + " "
		var subs []*Command
		for _, c := range Commands() {
			if strings.HasPrefix(c.Path, prefix) && !c.Hidden {
				subs = append(subs, c)
			}
		}
		if len(subs) > 0 {
			return strings.TrimSpace(prefix), subs
		}
	}
	return "", nil
}

func lookup(args []string) (*Command, []string) {
	words := 0
	for words < len(args) && !strings.HasPrefix(args[words], "-") {
		words++
	}
	for n := min(words, 3); n >= 1; n-- {
		if c, ok := registry[strings.Join(args[:n], " ")]; ok {
			return c, args[n:]
		}
	}
	return nil, nil
}

func splitGlobal(args []string) (Global, []string, error) {
	var g Global
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		name, val, hasVal := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") {
			rest = append(rest, a)
			continue
		}
		takeVal := func() (string, error) {
			if hasVal {
				return val, nil
			}
			if i+1 >= len(args) {
				return "", core.M("AR-E0003", "{flag}", a, "{reason}", "the flag needs a value", "{cmd}", "")
			}
			i++
			return args[i], nil
		}
		var err error
		switch name {
		case "json":
			g.JSON = true
		case "quiet", "q":
			g.Quiet = true
		case "no-color":
			g.NoColor = true
		case "v", "verbose":
			g.Verbose = true
		case "h", "help":
			g.Help = true
		case "vault":
			g.Vault, err = takeVal()
		case "session":
			g.Session, err = takeVal()
		default:
			rest = append(rest, a)
		}
		if err != nil {
			return g, nil, err
		}
	}
	return g, rest, nil
}

// parseInterspersed parses flags that may appear between positional arguments; everything after "--" is
// positional.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	// The flag package consumes "--" itself, so split it off first: nothing after it is ever a flag.
	var tail []string
	for i, a := range args {
		if a == "--" {
			args, tail = args[:i], args[i+1:]
			break
		}
	}
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return append(pos, tail...), nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func emit(io IO, g Global, path string, data any, warns []core.Warning, err *core.Error) int {
	warns, err = redactMessages(warns, err)
	if g.JSON {
		env := Envelope{OK: err == nil, Command: strings.ReplaceAll(path, " ", "."), Version: brand.Version, API: 1,
			Data: data, Warnings: warns, Error: err}
		if env.Warnings == nil {
			env.Warnings = []core.Warning{}
		}
		b, mErr := json.MarshalIndent(env, "", "  ")
		if mErr != nil {
			fmt.Fprintln(io.Stderr, "internal error: cannot encode output:", mErr)
			return 10
		}
		_, _ = io.Stdout.Write(append(b, '\n'))
	} else {
		for _, w := range warns {
			fmt.Fprintf(io.Stderr, "warning %s: %s\n", w.Code, w.Message)
		}
		if err != nil {
			lang := ""
			if io.Getenv != nil {
				lang = messageLang(io.Getenv(LangEnv))
			}
			writeRefusal(io.Stderr, err.In(lang), lang)
			if g.Verbose {
				writeVerbose(io.Stderr, err)
			}
		}
	}
	if err != nil {
		return err.Category.ExitCode()
	}
	return 0
}

// LangEnv names the language of messages shown to people: ar for Arabic. Output with --json stays in English, so
// that scripts and agents read the same text everywhere.
const LangEnv = "AGENTREADY_LANG"

// messageLang is the language a value of LangEnv asks for, or "" for English.
func messageLang(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if strings.HasPrefix(v, "ar") {
		return "ar"
	}
	return ""
}

func writeRefusal(w io.Writer, e *core.Error, lang string) {
	what, why, do := "What: ", "Why:  ", "Do:   "
	if lang == "ar" {
		what, why, do = "ما حدث: ", "السبب: ", "الحل: "
	}
	fmt.Fprintf(w, "%s%s\n", what, e.What)
	if e.Why != "" {
		fmt.Fprintf(w, "%s%s\n", why, e.Why)
	}
	if e.Do != "" {
		fmt.Fprintf(w, "%s%s\n", do, e.Do)
	}
	fmt.Fprintf(w, "      (%s)\n", e.Code)
}

// writeVerbose adds, under -v, what a bug report needs beyond the refusal: the values the message was built from and
// the build facts.
func writeVerbose(w io.Writer, e *core.Error) {
	keys := make([]string, 0, len(e.Details))
	for k := range e.Details {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(w, "      %s: %v\n", k, e.Details[k])
	}
	info := versionInfo()
	fmt.Fprintf(w, "      %s %s, commit %s, %s, %s\n", brand.Binary, info["version"], info["commit"], info["go"], info["platform"])
}

// redactMessages removes secret values from refusals and warnings: they often quote what the caller passed, and
// they end up in terminals, CI logs and agent transcripts (NFR-0010).
func redactMessages(warns []core.Warning, err *core.Error) ([]core.Warning, *core.Error) {
	if err != nil {
		c := *err
		c.What, c.Why, c.Do = secrets.Redact(c.What), secrets.Redact(c.Why), secrets.Redact(c.Do)
		if len(c.Details) > 0 {
			if b, mErr := json.Marshal(c.Details); mErr == nil {
				var d map[string]any
				if json.Unmarshal(b, &d) == nil {
					if r, changed := secrets.RedactValue(d); changed {
						c.Details = r.(map[string]any)
					}
				}
			}
		}
		err = &c
	}
	if len(warns) > 0 {
		out := make([]core.Warning, len(warns))
		for i, w := range warns {
			w.Message = secrets.Redact(w.Message)
			out[i] = w
		}
		warns = out
	}
	return warns, err
}
