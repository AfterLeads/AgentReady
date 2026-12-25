package guard

import (
	"strings"
)

// Segment is one simple command after splitting, unwrapping and normalising.
type Segment struct {
	Text    string   `json:"text"`
	Dialect Dialect  `json:"dialect"`
	Program string   `json:"program"`        // lower case, no directory, no extension, PowerShell aliases resolved
	Args    []string `json:"args,omitempty"` // git: the subcommand first, global options stripped
	Values  []string `json:"values,omitempty"`
	Code    string   `json:"code,omitempty"` // inline code of python -c, node -e, perl -e …
	Env     []string `json:"env,omitempty"`  // names assigned, unset or cleared in front of the command
	Writes  []string `json:"writes,omitempty"`
	Reads   []string `json:"reads,omitempty"`
	FedBy   []string `json:"fed_by,omitempty"` // programs whose output this command reads or runs
	Wrapper bool     `json:"wrapper,omitempty"`
	Hidden  bool     `json:"hidden,omitempty"` // it runs another command that the guard cannot read
	raw     string   // the program as it is written
	argv    []string // the arguments as they are written
	body    string
	stdin   *string  // the text an earlier stage of the pipeline writes to this command, when the guard can read it
	prints  *string  // the text this command writes to the next stage, when it is a PowerShell string
	script  *string  // the output of a "<(…)" argument, when the guard can read it
	proc    bool     // an argument is a "<(…)"
	call    bool     // PowerShell's "&" stands in front of the program
	blocks  []string // the texts of the parentheses and blocks in its words (PowerShell)
	filled  bool     // the command as it reads with its variables filled in, after the one as it is written
	items   []string // the files an earlier command names for this one (find for xargs, Get-ChildItem for Get-Content)
	known   bool     // everything computed in it was filled in from the line itself (and is judged that way too)
	gitDirs []gitDir
	into    []string // where sources land when the target of a copy or move is a folder
	moved   []string // files or folders the command takes away from where they are
	fills   []string // folders the command fills with files the guard does not see (cp -r, tar x, unzip)
	box     *box     // where a container's command runs
	boxed   bool     // it runs in a container
	agent   string   // what the command does with an agent tool (agentUse)
	touched []string // files that inline code names together with a call that may change them
	deep    []deepRead
	pipe    bool // a pipeline stands in front of it
	piped   bool // it runs code that reaches it through a pipe and that the guard cannot read
	types   bool // it types into a window of an agent tool
}

// gitDir is a git global option that places the repository: -C, --git-dir or --work-tree with its value.
type gitDir struct{ opt, dir string }

// Positional returns the arguments that are not flags.
func (s Segment) Positional() []string {
	var out []string
	for _, a := range s.Args {
		if !isFlag(a, s.Dialect) {
			out = append(out, a)
		}
	}
	return out
}

func isFlag(a string, d Dialect) bool {
	if strings.HasPrefix(a, "-") && a != "-" {
		return true
	}
	return d == Cmd && strings.HasPrefix(a, "/") && len(a) <= 3
}

const (
	maxDepth = 8
	// maxSteps bounds how many commands one line may hold, those inside other commands and those with their
	// variables filled in included; from maxFilled on, variables are no longer filled in. No command line a person
	// would read comes near either.
	maxSteps  = 20000
	maxFilled = 2000
)

// analysis is what a command line has shown so far: the values of the variables and the aliases it sets, for the
// commands that follow or run inside it.
type analysis struct {
	vars    map[string][]string // every literal value the line gives a variable
	unknown map[string]bool     // variables the line also gives a value the guard cannot read; "*": any of them
	aliases map[string][]string
	root    string            // the project's folder, for $(git rev-parse --show-toplevel)
	engine  func(string) bool // whether a program path is the engine's own file; nil: not known
	guarded []string          // the protected branches
	outer   []string          // variables set for the command that the one being read runs in: "HOME=/x sh -c …"
	lasting []string          // variables the line sets for the commands after it: "export HOME=/x"
	steps   int
	fed     int // names passed on through pipelines
}

func newAnalysis() *analysis {
	return &analysis{vars: map[string][]string{"IFS": {" "}, "PWD": {"."}, "pwd": {"."}}, unknown: map[string]bool{}, aliases: map[string][]string{}}
}

// Analyze splits a command into segments. An error means the command could not be read with confidence.
func Analyze(text string, d Dialect) ([]Segment, error) {
	return newAnalysis().analyze(text, d, feed{}, 0)
}

func (a *analysis) analyze(text string, d Dialect, in feed, depth int) ([]Segment, error) {
	if depth > maxDepth {
		return nil, errUnparsable
	}
	toks, err := lex(text, d)
	if err != nil {
		return nil, err
	}
	return a.commands(toks, d, in, depth)
}

// commands judges the commands in the tokens of a text.
func (a *analysis) commands(toks []tok, d Dialect, in feed, depth int) ([]Segment, error) {
	if depth > maxDepth {
		return nil, errUnparsable
	}
	var out []Segment
	var cur []tok
	var places []int
	var redirs []tok
	g := groups{open: []*group{{in: in}}, in: in}
	flush := func(sep string) error {
		if d == POSIX {
			g.start(cur, places)
		} else if len(cur) > 0 {
			g.closed = nil
		}
		if g.closed != nil && g.to > g.from {
			if input, ok := a.groupInput(redirs, d, depth); ok { // "{ sh; } <<E": the group's commands read the text
				segs, err := a.commands(toks[g.from:g.to], d, input, depth+1)
				if err != nil {
					return err
				}
				out = append(out, segs...)
			}
		}
		if a.fed += len(g.in.progs); a.fed > maxFeed {
			return errUnparsable
		}
		segs, err := a.expand(cur, redirs, d, g.in, depth)
		if err != nil {
			return err
		}
		out = append(out, segs...)
		g.end(outputOf(segs), sep == "|" || sep == "|&")
		cur, places, redirs = nil, nil, nil
		return nil
	}
	parens, inCase := 0, false
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch t.kind {
		case tSep:
			if t.val == "(" {
				if n := len(cur); d == POSIX && n > 0 && arrayHead.MatchString(cur[n-1].val) {
					// "x=(a b)": the words are the array's values, and only their substitutions run.
					values := []tok{{kind: tWord, val: ":"}}
					for i++; i < len(toks) && (toks[i].kind != tSep || toks[i].val != ")"); i++ {
						if toks[i].kind == tWord {
							values = append(values, toks[i])
						}
					}
					segs, err := a.expand(values, nil, d, feed{}, depth)
					if err != nil {
						return nil, err
					}
					out = append(out, segs...)
					a.unknown[strings.TrimRight(cur[n-1].val, "+=")] = true
					continue
				}
				if !onlyNeutral(cur) || len(redirs) > 0 {
					if err := flush("("); err != nil {
						return nil, err
					}
				}
				cur, places = nil, nil
				g.push(true, i)
				parens++
				continue
			}
			if t.val == ")" {
				if d == POSIX && parens == 0 && inCase {
					cur, places, redirs = nil, nil, nil // a pattern of a case, not a command
					continue
				}
				inCase = inCase || startsCase(cur)
				if err := flush(")"); err != nil {
					return nil, err
				}
				if parens > 0 {
					g.pop(true, i)
					parens--
				}
				continue
			}
			inCase = inCase || startsCase(cur)
			if err := flush(t.val); err != nil {
				return nil, err
			}
		case tRedir:
			if i+1 >= len(toks) {
				return nil, errUnparsable
			}
			redirs = append(redirs, t, toks[i+1])
			i++
		default:
			cur, places = append(cur, t), append(places, i)
		}
	}
	if err := flush(""); err != nil {
		return nil, err
	}
	return out, nil
}

// groupInput is what the redirections behind a group give its commands to read: a here-document, a here-string or a
// "< <(…)". A file is not read.
func (a *analysis) groupInput(redirs []tok, d Dialect, depth int) (feed, bool) {
	for i := 0; i+1 < len(redirs); i += 2 {
		op, word := redirs[i], redirs[i+1]
		switch {
		case strings.HasSuffix(op.val, "<<<"):
			return feed{progs: []string{unknownStage}, pipe: true, text: &word.val}, true
		case strings.Contains(op.val, "<<"):
			return feed{progs: []string{unknownStage}, pipe: true, text: &op.body}, true
		case word.proc && strings.Contains(op.val, "<") && len(word.subs) > 0:
			f := feed{progs: []string{unknownStage}, pipe: true}
			if text, ok := a.output(word.subs[0], d, depth); ok {
				f.text = &text
			}
			return f, true
		}
	}
	return feed{}, false
}

// onlyNeutral reports whether nothing stands in front of a "(" but words such as "!" and "time", so that the group
// reads what the pipeline passes on.
func onlyNeutral(words []tok) bool {
	for _, w := range words {
		if w.lit || !neutral[w.val] {
			return false
		}
	}
	return true
}

// arrayHead matches the start of a bash array assignment, "x=" or "x+=", in front of its "(".
var arrayHead = newPattern(`^[A-Za-z_][A-Za-z0-9_]*\+?=$`)

// startsCase reports whether the words begin a case statement.
func startsCase(words []tok) bool {
	for _, w := range words {
		if w.quoted || !keywords[w.val] {
			return w.val == "case" && !w.quoted
		}
	}
	return false
}

var keywords = map[string]bool{"{": true, "}": true, "!": true, "then": true, "do": true, "else": true, "if": true,
	"while": true, "until": true, "elif": true, "fi": true, "done": true, "esac": true, "coproc": true,
	"and": true, "or": true, "not": true, "begin": true, "end": true}
var compound = map[string]bool{"for": true, "case": true, "select": true, "function": true, "foreach": true}

// printed is what echo or printf writes for its arguments.
func printed(prog string, args []string) string {
	escapes := prog == "printf"
	if prog == "echo" {
		for len(args) > 0 && len(args[0]) > 1 && args[0][0] == '-' && strings.Trim(args[0][1:], "neE") == "" {
			escapes = escapes || strings.Contains(args[0], "e")
			args = args[1:]
		}
	}
	if prog == "printf" && len(args) > 1 && strings.Contains(args[0], "%") {
		// The format is used again for the arguments left over: "%s\n" writes each on a line of its own.
		format, rest := args[0], args[1:]
		var b strings.Builder
		for n := 0; len(rest) > 0 && n < 64; n++ {
			before := len(rest)
			for i := 0; i < len(format); i++ {
				if format[i] != '%' || i+1 >= len(format) {
					b.WriteByte(format[i])
					continue
				}
				i++
				if strings.IndexByte("sbqdi", format[i]) >= 0 {
					if len(rest) > 0 {
						b.WriteString(rest[0])
						rest = rest[1:]
					}
				} else {
					b.WriteByte(format[i])
				}
			}
			if len(rest) == before {
				break
			}
		}
		args = []string{b.String()}
	}
	t := strings.Join(args, " ")
	if escapes {
		t = ansiC([]rune(t))
	}
	return t
}

// expand turns the words of one simple command into segments: substitutions are analysed, wrappers unwrapped. When
// the line itself shows what a variable, a substitution or a brace expansion stands for, the command is also judged
// with those words filled in.
func (a *analysis) expand(words, redirs []tok, d Dialect, in feed, depth int) ([]Segment, error) {
	if a.steps++; a.steps > maxSteps {
		return nil, errUnparsable
	}
	if d == PowerShell && len(in.progs) > 0 {
		// "gci .env | % { gc $_ }": what the pipeline names is the value of $_ in the blocks after it.
		a.vars["_"], a.unknown["_"] = in.items[:min(len(in.items), maxValues)], true
	}
	var out []Segment
	var subProgs []string
	analyseSubs := func(ts []tok) error {
		for _, t := range ts {
			for _, sub := range t.subs {
				segs, err := a.analyze(sub, d, feed{}, depth+1)
				if err != nil {
					return err
				}
				for _, s := range segs {
					subProgs = append(subProgs, s.Program)
					subProgs = append(subProgs, s.FedBy...)
				}
				out = append(out, segs...)
			}
		}
		return nil
	}
	if err := analyseSubs(words); err != nil {
		return nil, err
	}
	if err := analyseSubs(redirs); err != nil {
		return nil, err
	}
	seg := Segment{Dialect: d, FedBy: append(in.progs[:len(in.progs):len(in.progs)], subProgs...), stdin: in.text, items: in.items, pipe: in.pipe}
	for _, w := range words {
		if d == PowerShell {
			seg.blocks = append(seg.blocks, w.subs...)
		}
		if w.proc && w.whole {
			seg.proc = true
			if text, ok := a.output(w.subs[0], d, depth); ok {
				seg.script = &text
			}
		}
	}
	filled, known := a.fill(words, redirs, d, depth)
	seg.known = known
	segs, err := a.command(seg, words, redirs, depth)
	if err != nil {
		return nil, err
	}
	out = append(out, segs...)
	for _, v := range filled {
		if a.steps++; a.steps > maxSteps {
			return nil, errUnparsable
		}
		seg.filled = true
		segs, err := a.command(seg, v[0], v[1], depth)
		if err != nil {
			return nil, err
		}
		out = append(out, segs...)
	}
	a.remember(words, d, depth)
	return out, nil
}

// command turns the words and redirections of one simple command, whose substitutions are judged already, into
// segments.
func (a *analysis) command(seg Segment, words, redirs []tok, depth int) ([]Segment, error) {
	d := seg.Dialect
	seg.FedBy = seg.FedBy[:len(seg.FedBy):len(seg.FedBy)] // shared by many commands: appending copies it
	for i := 0; i+1 < len(redirs); i += 2 {
		op, target := redirs[i], redirs[i+1].val
		switch {
		case strings.Contains(op.val, "<<"):
			seg.body = op.body
			if strings.HasSuffix(op.val, "<<<") {
				seg.body = target // a here-string: the word is what the command reads
			}
		case strings.Contains(op.val, "&") && (strings.HasSuffix(op.val, ">&") || strings.HasSuffix(op.val, "<&")) &&
			(isDigits(target) || target == "-"):
		case strings.Contains(op.val, ">"):
			if !nullDevice(target) {
				seg.Writes = append(seg.Writes, target)
			}
		case strings.Contains(op.val, "<"):
			if redirs[i+1].proc && a != nil && len(redirs[i+1].subs) > 0 {
				seg.pipe = true
				if text, ok := a.output(redirs[i+1].subs[0], d, depth); ok {
					seg.stdin = &text
				}
			}
			if target != "" {
				seg.Reads = append(seg.Reads, target)
			}
		}
	}
	var out []Segment
	if d == PowerShell {
		if in, found := a.methodInner(words, depth); found {
			m := Segment{Dialect: d, Wrapper: true, FedBy: seg.FedBy, Text: strings.ReplaceAll(words[0].val, listSep, ",")}
			segs, err := a.run(&m, in, depth)
			if err != nil {
				return nil, err
			}
			for _, s := range segs {
				if s.Program == "invoke-webrequest" { // iex (New-Object Net.WebClient).DownloadString("…")
					seg.FedBy = append(append([]string{}, seg.FedBy...), s.Program)
				}
			}
			out = append(out, append(segs, m)...)
		}
		if len(words) == 1 && words[0].quoted && !words[0].call {
			seg.prints = &words[0].val
		}
		if n, env, ok := psAssignment(words); ok {
			// "$a = <value>": a value is judged as the command it runs, if it is one; a string, a number, a variable
			// or a (…) expression runs nothing beyond its substitutions and method calls, which are judged above.
			if env != "" {
				seg.Env = append(seg.Env, env)
			}
			words = words[n:]
			if len(words) > 0 && psExpression(words[0]) && !words[0].call {
				words = nil
			}
		}
		if len(words) > 0 {
			// "& { … }" runs a block, whose commands are judged above.
			seg.call = words[0].call && (len(words[0].refs) == 0 || words[0].refs[0].open != '{')
		}
	}
	vals := make([]string, 0, len(words))
	for _, w := range words {
		vals = append(vals, w.val)
	}
	switch d {
	case Cmd:
		vals = cmdWords(startTitle(vals, words))
	case PowerShell:
		vals = psLists(vals)
	}
	first := 0
	for d == POSIX && first < len(words) && !words[first].lit && (keywords[words[first].val] || isAssign(words[first].val)) {
		first++
	}
	if d == POSIX && first < len(words) && words[first].glob && words[first].val != "[" && words[first].val != "[[" {
		// "/bin/r?" is a program too: the shell fills in the pattern.
		seg.Hidden = true
	}
	segs, err := a.unwrap(seg, vals, depth)
	return append(out, segs...), err
}

func nullDevice(p string) bool {
	switch strings.ToLower(p) {
	case "/dev/null", "/dev/stdout", "/dev/stderr", "nul", "$null", "nul:":
		return true
	}
	return false
}

// agentMarkers are the variables whose presence tells AgentReady that an agent runs a command (cli.AgentMarkers):
// clearing the whole environment clears them too.
var agentMarkers = []string{"AGENTREADY_AGENT", "AGENTREADY_SESSION", "CLAUDECODE", "GEMINI_CLI", "CURSOR_AGENT", "CODEX_SANDBOX",
	"CODEX_THREAD_ID", "CLINE_ACTIVE", "OPENCODE"}

// psAssignOps are PowerShell's assignment operators.
var psAssignOps = map[string]bool{"=": true, "+=": true, "-=": true, "*=": true, "/=": true, "%=": true, "??=": true}

// psAssignment reports whether a PowerShell command starts with an assignment: how many words the target and the
// operator take, and the environment variable it sets, if it is one ($env:NAME).
func psAssignment(words []tok) (n int, env string, ok bool) {
	if len(words) == 0 || words[0].quoted {
		return 0, "", false
	}
	target := words[0].val
	switch {
	case strings.HasSuffix(target, "=") && psAssignHead.MatchString(strings.TrimSuffix(target, "=")):
		n, target = 1, strings.TrimSuffix(target, "=")
	case len(words) > 1 && psAssignOps[words[1].val] && psAssignHead.MatchString(target):
		n = 2
	default:
		return 0, "", false
	}
	target = strings.TrimRight(target, "+-*/%?")
	if strings.HasPrefix(strings.ToLower(target), "$env:") {
		env = strings.ToUpper(target[len("$env:"):])
	}
	return n, env, true
}

// psExpression reports whether a word in command position starts a PowerShell expression rather than a command: a
// quoted string, a number, a variable, an array or a (…) expression.
func psExpression(t tok) bool {
	v := t.val
	return t.quoted || t.whole || v == "" || t.lit && strings.Contains(v, listSep) || strings.ContainsRune("$@0123456789", rune(v[0])) ||
		len(v) > 1 && v[0] == '-' && v[1] >= '0' && v[1] <= '9'
}

// programVars are environment variables whose value is a command that a program runs (git's editor, pager, ssh and
// diff programs): an assignment of one is judged as that command too.
var programVars = map[string]bool{"GIT_EDITOR": true, "GIT_SEQUENCE_EDITOR": true, "GIT_PAGER": true, "PAGER": true,
	"EDITOR": true, "VISUAL": true, "GIT_SSH_COMMAND": true, "GIT_SSH": true, "GIT_EXTERNAL_DIFF": true, "GIT_ASKPASS": true,
	"SSH_ASKPASS": true, "GIT_PROXY_COMMAND": true, "MANPAGER": true, "LESSOPEN": true, "LESSCLOSE": true, "LESS": true,
	"PROMPT_COMMAND": true, "SUDO_ASKPASS": true, "SYSTEMD_PAGER": true, "PSQL_PAGER": true, "PSQL_EDITOR": true, "FCEDIT": true,
	"TAR_OPTIONS": true, "RSYNC_RSH": true, "CVS_RSH": true}

// assignment records the variable an assignment sets and, for a variable that holds a command, returns that command's
// segments.
func (a *analysis) assignment(seg *Segment, w string, depth int) ([]Segment, error) {
	name, value, _ := strings.Cut(w, "=")
	seg.Env = append(seg.Env, name)
	name = strings.ToUpper(name)
	if !programVars[name] || strings.TrimSpace(value) == "" {
		return nil, nil
	}
	switch name {
	case "LESSOPEN", "LESSCLOSE":
		value = strings.TrimLeft(value, "|-")
	case "LESS", "MORE":
		return a.run(seg, pagerInner(strings.Fields(value)), depth)
	case "TAR_OPTIONS":
		return a.run(seg, tarInner(a, seg, strings.Fields(value)), depth)
	}
	return a.inside(seg, value, POSIX, depth)
}

// cmdPrefix returns how many words in front of a cmd.exe command are syntax rather than the command: "do" and "else"
// of a for or an if, "call", and an "if" with its condition ("if [/i] [not] exist x", "if errorlevel 1",
// "if a==b", "if a equ b").
func cmdPrefix(w []string) int {
	switch strings.ToLower(w[0]) {
	case "do", "else", "call":
		return 1
	case "if":
	default:
		return 0
	}
	n := 1
	for n < len(w) && (strings.EqualFold(w[n], "/i") || strings.EqualFold(w[n], "not")) {
		n++
	}
	if n >= len(w) {
		return n
	}
	switch strings.ToLower(w[n]) {
	case "exist", "errorlevel", "defined", "cmdextversion":
		return min(n+2, len(w))
	}
	if strings.Contains(w[n], "==") {
		return n + 1
	}
	if n+1 < len(w) {
		switch strings.ToLower(w[n+1]) {
		case "==", "equ", "neq", "lss", "leq", "gtr", "geq":
			return min(n+3, len(w))
		}
	}
	return n
}

func isAssign(s string) bool {
	eq := strings.IndexByte(s, '=')
	if eq <= 0 {
		return false
	}
	for i, r := range s[:eq] {
		if !nameRune(r, i > 0) {
			return false
		}
	}
	return true
}

func nameRune(r rune, digitOK bool) bool {
	return r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || digitOK && r >= '0' && r <= '9'
}

// windowsOption reports whether a word looks like a short Windows option ("/user", "/c").
func windowsOption(a string) bool {
	return strings.HasPrefix(a, "/") && len(a) <= 6 && !strings.Contains(a[1:], "/")
}

// skipOpts returns the index of the first word that is not an option; options in takesValue consume the next word.
func skipOpts(args []string, takesValue map[string]bool) int {
	return skipCluster(args, takesValue, "")
}

// skipCluster is skipOpts for a program with short options whose value, if any, is attached to them (joined): they
// end a cluster of short options.
func skipCluster(args []string, takesValue map[string]bool, joined string) int {
	n := 0
	for n < len(args) {
		a := args[n]
		if a == "--" {
			return n + 1
		}
		if !strings.HasPrefix(a, "-") && !windowsOption(a) {
			return n
		}
		if strings.HasPrefix(a, "/") && !takesValue[strings.ToLower(a)] {
			return n // a path, not a Windows option
		}
		n++
		if takesNext(a, takesValue, joined) {
			n++
		}
	}
	return min(n, len(args))
}

// wholeFlags are long options without a value whose name starts the name of one with a value.
var wholeFlags = set("--tag", "--semaphore")

// takesNext reports whether an option takes the next word as its value, read as getopt reads it: by its name, by the
// start of a long name, or as the last letter of a cluster ("-itv").
func takesNext(a string, takesValue map[string]bool, joined string) bool {
	switch {
	case takesValue[a] || a[0] == '/' && takesValue[strings.ToLower(a)]:
		return true
	case strings.HasPrefix(a, "--"):
		if len(a) < 4 || strings.Contains(a, "=") || wholeFlags[a] {
			return false
		}
		for o := range takesValue {
			if strings.HasPrefix(o, a) {
				return true
			}
		}
		return false
	case a[0] != '-':
		return false
	}
	for k := 1; k < len(a); k++ {
		if strings.IndexByte(joined, a[k]) >= 0 || !nameRune(rune(a[k]), true) {
			return false
		}
		if takesValue["-"+a[k:k+1]] {
			return k == len(a)-1
		}
	}
	return false
}

var psAliases = map[string]string{
	"ri": "remove-item", "rm": "remove-item", "rmdir": "remove-item", "del": "remove-item", "erase": "remove-item",
	"rd": "remove-item", "iwr": "invoke-webrequest", "curl": "invoke-webrequest", "wget": "invoke-webrequest",
	"irm": "invoke-restmethod", "iex": "invoke-expression", "gc": "get-content", "cat": "get-content",
	"type": "get-content", "sc": "set-content", "ac": "add-content", "mi": "move-item", "mv": "move-item",
	"move": "move-item", "cp": "copy-item", "copy": "copy-item", "cpi": "copy-item", "ni": "new-item",
	"start": "start-process", "saps": "start-process", "ls": "get-childitem", "dir": "get-childitem",
	"gci": "get-childitem", "echo": "write-output", "write": "write-output", "sl": "set-location",
	"cd": "set-location", "chdir": "set-location", "pwd": "get-location", "gl": "get-location", "sls": "select-string",
	"foreach": "foreach-object", "%": "foreach-object", "?": "where-object", "where": "where-object",
	"select": "select-object", "ft": "format-table", "fl": "format-list", "gi": "get-item", "md": "new-item",
	"mkdir": "new-item", "icm": "invoke-command", "saps.exe": "start-process", "tee": "tee-object",
}

// versioned matches an interpreter or a package manager with its version in its name.
var versioned = newPattern(`^(python[23]|pip[23]|pypy[23]?|perl|ruby|lua|php|node|ipython|bash|irb)[0-9.-]+$`)

// otherNames are other names of programs the rules know: Homebrew's GNU tools, Debian's node, hub.
var otherNames = map[string]string{"python2": "python3", "pypy": "pypy3", "pip2": "pip", "nodejs": "node", "hub": "git", "grm": "rm", "grmdir": "rmdir",
	"gunlink": "unlink", "gshred": "shred", "gmv": "mv", "gcp": "cp", "gln": "ln", "ginstall": "install", "gdd": "dd", "gchmod": "chmod",
	"gchown": "chown", "gtee": "tee", "gtouch": "touch", "gtruncate": "truncate", "gfind": "find", "gcat": "cat", "ghead": "head", "gtail": "tail",
	"gsort": "sort", "gsplit": "split", "genv": "env", "gnohup": "nohup", "gnice": "nice", "gstdbuf": "stdbuf", "gecho": "echo",
	"gprintf": "printf", "gbase64": "base64", "gmkdir": "mkdir", "gcut": "cut"}

// normProgram lower-cases a program, drops its directory and extension and resolves PowerShell aliases.
func normProgram(w string, d Dialect) string {
	p := strings.ToLower(w)
	if strings.HasPrefix(p, "[") { // a PowerShell type call such as [System.IO.File]::Delete(…)
		return p
	}
	if i := strings.LastIndexAny(p, `/\`); i >= 0 && i < len(p)-1 {
		p = p[i+1:]
	}
	for _, ext := range []string{".exe", ".cmd", ".bat", ".com"} {
		p = strings.TrimSuffix(p, ext)
	}
	if d == POSIX && len(p) > 1 && (p[0] == '=' || p[0] == '^') { // zsh's =rm and nushell's ^rm name the program rm
		p = p[1:]
	}
	if m := versioned.FindStringSubmatch(p); m != nil {
		p = m[1] // python3.12, pip3.11, perl5.38, lua5.4
	}
	if n := otherNames[p]; n != "" {
		p = n
	}
	if d == PowerShell {
		if a, ok := psAliases[p]; ok {
			return a
		}
	}
	if d == Cmd {
		switch p {
		case "rmdir":
			return "rd"
		case "erase":
			return "del"
		}
	}
	return p
}
