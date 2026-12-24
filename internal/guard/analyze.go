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
	body    string
	stdin   *string // the text an earlier stage of the pipeline writes to this command, when the guard can read it
	gitDirs []gitDir
	into    []string // where sources land when the target of a copy or move is a folder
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

const maxDepth = 8

// Analyze splits a command into segments. An error means the command could not be read with confidence.
func Analyze(text string, d Dialect) ([]Segment, error) {
	return analyze(text, d, nil, 0)
}

func analyze(text string, d Dialect, fedBy []string, depth int) ([]Segment, error) {
	if depth > maxDepth {
		return nil, errUnparsable
	}
	toks, err := lex(text, d)
	if err != nil {
		return nil, err
	}
	var out []Segment
	var cur []tok
	var redirs []tok
	feed := fedBy
	var piped *string
	flush := func(sep string) error {
		segs, err := expand(cur, redirs, d, feed, piped, depth)
		if err != nil {
			return err
		}
		out = append(out, segs...)
		piped = nil
		if sep == "|" || sep == "|&" {
			next := append([]string{}, feed...)
			for _, s := range segs {
				next = append(next, s.Program)
				next = append(next, s.FedBy...)
			}
			feed = next
			if len(segs) > 0 {
				piped = pipeText(segs[len(segs)-1])
			}
		} else {
			feed = fedBy
		}
		cur, redirs = nil, nil
		return nil
	}
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch t.kind {
		case tSep:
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
			cur = append(cur, t)
		}
	}
	if err := flush(""); err != nil {
		return nil, err
	}
	return out, nil
}

var keywords = map[string]bool{"{": true, "}": true, "!": true, "then": true, "do": true, "else": true, "if": true,
	"while": true, "until": true, "elif": true, "fi": true, "done": true, "esac": true, "time": true, "coproc": true}
var compound = map[string]bool{"for": true, "case": true, "select": true, "function": true, "foreach": true}

// pipeText is the text a command writes to the next stage of a pipeline when the guard can read it from the command
// itself: the words of echo or printf, or the here-document cat prints.
func pipeText(s Segment) *string {
	if s.Dialect != POSIX || len(s.Writes) > 0 {
		return nil
	}
	switch s.Program {
	case "echo", "printf":
		args := s.Args
		for len(args) > 0 && s.Program == "echo" && len(args[0]) > 1 && args[0][0] == '-' {
			args = args[1:]
		}
		t := strings.Join(args, " ")
		if s.Program == "printf" || contains(s.Args, "-e") {
			t = strings.NewReplacer(`\n`, "\n", `\t`, " ").Replace(t)
		}
		return &t
	case "cat":
		if s.body != "" && len(s.Positional()) == 0 {
			t := s.body
			return &t
		}
	}
	return nil
}

// expand turns the words of one simple command into segments: substitutions are analysed, wrappers unwrapped.
func expand(words, redirs []tok, d Dialect, fedBy []string, piped *string, depth int) ([]Segment, error) {
	var out []Segment
	var subProgs []string
	analyseSubs := func(ts []tok) error {
		for _, t := range ts {
			for _, sub := range t.subs {
				segs, err := analyze(sub, d, nil, depth+1)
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
	seg := Segment{Dialect: d, FedBy: append(append([]string{}, fedBy...), subProgs...), stdin: piped}
	for i := 0; i+1 < len(redirs); i += 2 {
		op, target := redirs[i], redirs[i+1].val
		switch {
		case strings.Contains(op.val, "<<"):
			seg.body = op.body
			if strings.HasSuffix(op.val, "<<<") {
				seg.body = target // a here-string: the word is what the command reads
			}
		case strings.Contains(op.val, "&") && (strings.HasSuffix(op.val, ">&") || strings.HasSuffix(op.val, "<&")):
		case strings.Contains(op.val, ">"):
			if !nullDevice(target) {
				seg.Writes = append(seg.Writes, target)
			}
		case strings.Contains(op.val, "<"):
			seg.Reads = append(seg.Reads, target)
		}
	}
	if d == PowerShell {
		if n, env, ok := psAssignment(words); ok {
			// "$a = <value>": a value is judged as the command it runs, if it is one; a string, a number, a variable
			// or a (…) expression runs nothing beyond its substitutions, which are judged above.
			if env != "" {
				seg.Env = append(seg.Env, env)
			}
			words = words[n:]
			if len(words) > 0 && psExpression(words[0]) {
				words = nil
			}
		}
	}
	var vals []string
	whole := map[int]bool{}
	for i, w := range words {
		vals = append(vals, w.val)
		if w.whole {
			whole[i] = true
		}
	}
	segs, err := unwrap(seg, vals, whole, depth)
	if err != nil {
		return nil, err
	}
	return append(out, segs...), nil
}

func nullDevice(p string) bool {
	switch strings.ToLower(p) {
	case "/dev/null", "/dev/stdout", "/dev/stderr", "nul", "$null", "nul:":
		return true
	}
	return false
}

// unwrap peels wrappers (sudo, env, sh -c, cmd /c, powershell -Command, xargs, find -exec, npx …) off the words and
// returns the resulting segments.
func unwrap(seg Segment, w []string, whole map[int]bool, depth int) ([]Segment, error) {
	if depth > maxDepth {
		return nil, errUnparsable
	}
	var out []Segment
	off := 0 // index of w[0] in the original words, for whole-substitution lookups
	for {
		// Leading environment assignments.
		for len(w) > 0 && seg.Dialect != Cmd && isAssign(w[0]) {
			inner, err := assignment(&seg, w[0], depth)
			if err != nil {
				return nil, err
			}
			out = append(out, inner...)
			w, off = w[1:], off+1
		}
		if len(w) == 0 {
			if len(seg.Env) > 0 || len(seg.Writes) > 0 {
				seg.Text = strings.Join(seg.Env, " ")
				out = append(out, seg)
			}
			return out, nil
		}
		prog := normProgram(w[0], seg.Dialect)
		if whole[off] {
			prog = "$()"
		}
		if seg.Dialect == POSIX && keywords[prog] {
			w, off = w[1:], off+1
			continue
		}
		if seg.Dialect == POSIX && prog == "function" && len(w) > 1 {
			// "function f { …; }": the body's first command follows the name (and an optional "()").
			w, off = w[2:], off+2
			if len(w) > 0 && w[0] == "()" {
				w, off = w[1:], off+1
			}
			continue
		}
		if seg.Dialect == POSIX && compound[prog] || prog == "foreach-object" && len(w) == 1 {
			return out, nil
		}
		if seg.Dialect == PowerShell && prog == "." && len(w) > 1 {
			w, off = w[1:], off+1 // ". <command>" runs the command in the current scope
			continue
		}
		if seg.Dialect == Cmd {
			if n := cmdPrefix(w); n > 0 {
				w, off = w[n:], off+n // "if exist x del x", "do del %f", "else …", "call …": the command after them
				continue
			}
		}
		if seg.Dialect == PowerShell && strings.HasPrefix(prog, "$env:") && strings.Contains(prog, "=") {
			seg.Env = append(seg.Env, strings.ToUpper(strings.TrimPrefix(prog, "$env:")))
			seg.Program, seg.Text = "$env", strings.Join(w, " ")
			return append(out, seg), nil
		}
		args := w[1:]
		seg.Text = strings.Join(w, " ")
		switch prog {
		case "sudo", "doas", "pkexec", "gsudo", "runas", "su":
			wrapper := seg
			wrapper.Program, wrapper.Args, wrapper.Wrapper = prog, args, true
			wrapper.Writes, wrapper.Reads = nil, nil
			out = append(out, wrapper)
			if prog == "su" {
				c := valueOf(args, "-c", "--command")
				for i, a := range args {
					if c == "" && len(a) > 2 && a[0] == '-' && a[1] != '-' && strings.HasSuffix(a, "c") && i+1 < len(args) {
						c = args[i+1] // -qc 'command'
					}
				}
				if c != "" {
					inner, err := analyze(c, POSIX, seg.FedBy, depth+1)
					if err != nil {
						return nil, err
					}
					return append(out, inner...), nil
				}
				return out, nil
			}
			n := skipOpts(args, map[string]bool{"-u": true, "-g": true, "-p": true, "-C": true, "-D": true, "-h": true,
				"-r": true, "-t": true, "-U": true, "-T": true, "--user": true, "/user": true})
			if prog == "runas" && n < len(args) {
				return out, nil
			}
			w, off = args[n:], off+1+n
			continue
		case "env":
			n := 0
			for n < len(args) {
				a := args[n]
				switch {
				case a == "-u" || a == "--unset":
					if n+1 < len(args) {
						seg.Env = append(seg.Env, args[n+1])
					}
					n += 2
				case strings.HasPrefix(a, "--unset="):
					seg.Env = append(seg.Env, strings.TrimPrefix(a, "--unset="))
					n++
				case a == "-i" || a == "--ignore-environment" || a == "-":
					// Clearing the environment takes away the agent markers with everything else.
					seg.Env = append(seg.Env, agentMarkers...)
					n++
				case a == "-C" || a == "--chdir":
					n += 2
				case a == "-S" || a == "--split-string":
					if n+1 < len(args) {
						inner, err := analyze(strings.Join(args[n+1:], " "), POSIX, seg.FedBy, depth+1)
						if err != nil {
							return nil, err
						}
						for i := range inner {
							inner[i].Env = append(inner[i].Env, seg.Env...)
						}
						return append(out, inner...), nil
					}
					n++
				case strings.HasPrefix(a, "-"):
					n++
				case isAssign(a):
					inner, err := assignment(&seg, a, depth)
					if err != nil {
						return nil, err
					}
					out = append(out, inner...)
					n++
				default:
					goto envDone
				}
			}
		envDone:
			w, off = args[min(n, len(args)):], off+1+n
			continue
		case "start-process":
			// Start-Process <file> -ArgumentList a,b runs the file with those arguments.
			if seg.Dialect == PowerShell {
				file := valueOfFold(args, "-filepath", "-path")
				rest := args
				if file == "" {
					for i := 0; i < len(args); i++ {
						a := args[i]
						if !strings.HasPrefix(a, "-") {
							file, rest = a, args[i+1:]
							break
						}
						if valueFlagStartProcess[strings.ToLower(a)] {
							i++ // the flag's value is not the file
						}
					}
				}
				if file != "" {
					argv := []string{file}
					if list := valueOfFold(rest, "-argumentlist", "-args"); list != "" {
						for _, x := range strings.Split(list, ",") {
							if x = strings.TrimSpace(x); x != "" {
								argv = append(argv, strings.Fields(x)...)
							}
						}
					}
					inner, err := unwrap(Segment{Dialect: PowerShell, FedBy: seg.FedBy}, argv, nil, depth+1)
					if err != nil {
						return nil, err
					}
					out = append(out, inner...)
				}
			}
		case "start":
			// cmd's start [/b] [/wait] ["title"] <command>
			if seg.Dialect == Cmd {
				n := 0
				for n < len(args) && (strings.HasPrefix(args[n], "/") || args[n] == "") {
					n++
				}
				if n < len(args) {
					wrapper := seg
					wrapper.Program, wrapper.Args, wrapper.Wrapper = prog, args, true
					wrapper.Writes, wrapper.Reads = nil, nil
					out = append(out, wrapper)
					w, off = args[n:], off+1+n
					continue
				}
			}
		case "nohup", "command", "exec", "nice", "ionice", "setsid", "stdbuf", "caffeinate", "chronic", "unbuffer":
			if prog == "command" && len(args) > 0 && (args[0] == "-v" || args[0] == "-V") {
				break
			}
			n := skipOpts(args, map[string]bool{"-n": true, "-a": true, "-c": true, "-i": true, "-o": true, "-e": true})
			w, off = args[n:], off+1+n
			continue
		case "agentready":
			// "agentready run [--task T] [--] <command…>" runs the command itself, without a shell: it is judged as
			// that command (the run's record is the engine's own).
			global := map[string]bool{"--vault": true, "--session": true, "--task": true}
			if n := skipOpts(args, global); n < len(args) && args[n] == "run" {
				m := n + 1 + skipOpts(args[n+1:], global)
				if m < len(args) {
					wrapper := seg // "agentready run" itself is judged too: not every role may record a run
					wrapper.Program, wrapper.Args, wrapper.Wrapper = prog, args[:m], true
					wrapper.Text = strings.Join(w[:1+m], " ")
					wrapper.Writes, wrapper.Reads = nil, nil
					out = append(out, wrapper)
					w, off = args[m:], off+1+m
					continue
				}
			}
		case "timeout":
			n := skipOpts(args, map[string]bool{"-s": true, "--signal": true, "-k": true, "--kill-after": true})
			if n < len(args) {
				n++ // the duration
			}
			w, off = args[n:], off+1+n
			continue
		case "watch":
			n := skipOpts(args, map[string]bool{"-n": true, "--interval": true, "-d": true, "-q": true})
			inner, err := analyze(strings.Join(args[n:], " "), POSIX, seg.FedBy, depth+1)
			if err != nil {
				return nil, err
			}
			return append(out, inner...), nil
		case "xargs":
			n := skipOpts(args, map[string]bool{"-I": true, "-n": true, "-P": true, "-L": true, "-l": true, "-d": true,
				"-E": true, "-e": true, "-s": true, "-a": true, "--max-args": true, "--max-procs": true, "--delimiter": true,
				"--arg-file": true, "--replace": true})
			if n >= len(args) {
				break
			}
			w, off = args[n:], off+1+n
			continue
		case "find":
			for i, a := range args {
				if a == "-exec" || a == "-execdir" || a == "-ok" || a == "-okdir" {
					end := i + 1
					for end < len(args) && args[end] != ";" && args[end] != "+" && args[end] != `\;` {
						end++
					}
					inner, err := unwrap(Segment{Dialect: seg.Dialect, FedBy: seg.FedBy}, args[i+1:end], nil, depth+1)
					if err != nil {
						return nil, err
					}
					out = append(out, inner...)
					args = append(append([]string{}, args[:i]...), args[min(end+1, len(args)):]...)
					break
				}
			}
		case "sh", "bash", "zsh", "dash", "ksh", "fish", "busybox":
			if prog == "busybox" && len(args) > 0 {
				w, off = args, off+1
				continue
			}
			script, fromStdin := false, false
			for i := 0; i < len(args); i++ {
				a := args[i]
				if a == "-o" || a == "+o" || a == "-O" || a == "+O" || a == "--rcfile" || a == "--init-file" {
					i++ // an option and its value
					continue
				}
				if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "c") {
					j := i + 1
					if j < len(args) && args[j] == "--" {
						j++
					}
					if j >= len(args) {
						break
					}
					inner, err := analyze(args[j], POSIX, seg.FedBy, depth+1)
					if err != nil {
						return nil, err
					}
					return append(out, inner...), nil
				}
				if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "s") {
					fromStdin = true
				}
				if a == "--" || !strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "+") {
					script = a != "--" || i+1 < len(args)
					break
				}
			}
			text := seg.body
			if text == "" && seg.stdin != nil && (!script || fromStdin) {
				// echo … | sh: the shell runs what the earlier stage prints.
				inner, err := analyze(*seg.stdin, POSIX, seg.FedBy, depth+1)
				if err != nil {
					return nil, err
				}
				return append(out, inner...), nil
			}
			if text != "" {
				inner, err := analyze(text, POSIX, seg.FedBy, depth+1)
				if err != nil {
					return nil, err
				}
				out = append(out, inner...)
			}
		case "script":
			// script(1) runs a command under a new terminal: -c/--command names it.
			c := valueOf(args, "-c", "--command")
			for i, a := range args {
				if c == "" && len(a) > 2 && a[0] == '-' && a[1] != '-' && strings.HasSuffix(a, "c") && i+1 < len(args) {
					c = args[i+1] // -qc 'command'
				}
			}
			if c != "" {
				inner, err := analyze(c, POSIX, seg.FedBy, depth+1)
				if err != nil {
					return nil, err
				}
				return append(out, inner...), nil
			}
		case "cmd":
			for i, a := range args {
				if la := strings.ToLower(a); la == "/c" || la == "/k" || la == "/r" {
					inner, err := analyze(strings.Join(args[i+1:], " "), Cmd, seg.FedBy, depth+1)
					if err != nil {
						return nil, err
					}
					return append(out, inner...), nil
				}
			}
		case "powershell", "pwsh":
			for i := 0; i < len(args); i++ {
				la := strings.ToLower(args[i])
				if la == "-e" || la == "-ec" || (len(la) >= 3 && strings.HasPrefix("-encodedcommand", la)) {
					break // an encoded command: rule GR-RX-02 judges the segment itself
				}
				if len(la) >= 2 && strings.HasPrefix("-command", la) && i+1 < len(args) {
					text := strings.Join(args[i+1:], " ")
					if text == "-" {
						break
					}
					inner, err := analyze(text, PowerShell, seg.FedBy, depth+1)
					if err != nil {
						return nil, err
					}
					return append(out, inner...), nil
				}
				if strings.HasPrefix(la, "-") {
					if valueFlagPS[strings.TrimLeft(la, "-")] || (len(la) >= 2 && strings.HasPrefix("-file", la)) {
						if strings.HasPrefix("-file", la) && len(la) >= 2 {
							break // a script file: nothing to read
						}
						i++
					}
					continue
				}
				// The first non-option word is the command text (pwsh accepts it without -Command).
				inner, err := analyze(strings.Join(args[i:], " "), PowerShell, seg.FedBy, depth+1)
				if err != nil {
					return nil, err
				}
				return append(out, inner...), nil
			}
		case "wsl":
			n := skipOpts(args, map[string]bool{"-d": true, "--distribution": true, "-u": true, "--user": true,
				"--cd": true, "--shell-type": true})
			if n < len(args) && (args[n] == "-e" || args[n] == "--exec" || args[n] == "--") {
				n++
			}
			seg.Dialect = POSIX
			w, off = args[min(n, len(args)):], off+1+n
			continue
		case "eval":
			inner, err := analyze(strings.Join(args, " "), POSIX, seg.FedBy, depth+1)
			if err != nil {
				return nil, err
			}
			return append(out, inner...), nil
		case "npx", "bunx":
			n := skipOpts(args, map[string]bool{"-p": true, "--package": true, "-c": true, "--call": true})
			if n >= len(args) {
				break
			}
			w, off = args[n:], off+1+n
			continue
		case "pnpm", "yarn", "npm":
			if len(args) > 0 && (args[0] == "dlx" || args[0] == "exec" || (prog == "npm" && args[0] == "x")) {
				n := 1 + skipOpts(args[1:], map[string]bool{"-p": true, "--package": true, "-c": true, "--call": true})
				if n < len(args) {
					w, off = args[n:], off+1+n
					continue
				}
			}
		case "python", "python3", "py", "pypy3":
			if len(args) > 1 && args[0] == "-m" {
				w, off = args[1:], off+2
				continue
			}
			seg.Code = valueOf(args, "-c")
			stdinCode(&seg, args)
		case "node", "bun":
			seg.Code = valueOf(args, "-e", "--eval", "-p", "--print")
			stdinCode(&seg, args)
		case "deno":
			if len(args) > 1 && args[0] == "eval" {
				seg.Code = args[len(args)-1]
			}
		case "perl", "ruby":
			seg.Code = valueOf(args, "-e", "-E")
			stdinCode(&seg, args)
		case "invoke-expression":
			if len(args) > 0 {
				inner, err := analyze(strings.Join(args, " "), PowerShell, seg.FedBy, depth+1)
				if err != nil {
					return nil, err
				}
				out = append(out, inner...)
			}
		case "unset":
			for _, a := range args {
				if !strings.HasPrefix(a, "-") {
					seg.Env = append(seg.Env, a)
				}
			}
		case "set", "export", "setx", "declare", "typeset", "readonly", "local":
			for _, a := range args {
				if isAssign(a) {
					inner, err := assignment(&seg, a, depth)
					if err != nil {
						return nil, err
					}
					out = append(out, inner...)
					seg.Env[len(seg.Env)-1] = strings.ToUpper(seg.Env[len(seg.Env)-1])
				}
			}
			if prog == "setx" && len(args) > 0 {
				seg.Env = append(seg.Env, strings.ToUpper(args[0]))
			}
		}
		seg.Program = prog
		seg.Args = args
		if prog == "git" {
			normaliseGit(&seg)
			// An editor or pager given for one command is a command of its own: "-c core.editor=true" and
			// "-c core.pager=cat" pass, and a command there is judged like any other.
			for _, a := range seg.Args {
				kv, ok := strings.CutPrefix(a, "-c=")
				k, v, _ := strings.Cut(kv, "=")
				k = strings.ToLower(k)
				if ok && (k == "core.editor" || k == "sequence.editor" || k == "core.pager" || strings.HasPrefix(k, "pager.")) && strings.TrimSpace(v) != "" {
					inner, err := analyze(v, POSIX, seg.FedBy, depth+1)
					if err != nil {
						return nil, err
					}
					out = append(out, inner...)
				}
			}
		} else {
			stripValues(&seg)
		}
		seg.Writes = append(seg.Writes, writesOf(seg)...)
		seg.into = intoOf(seg)
		seg.Reads = append(seg.Reads, readsOf(seg)...)
		return append(out, seg), nil
	}
}

// agentMarkers are the variables whose presence tells AgentReady that an agent runs a command (cli.AgentMarkers):
// clearing the whole environment clears them too.
var agentMarkers = []string{"AGENTREADY_AGENT", "AGENTREADY_SESSION", "CLAUDECODE"}

// stdinCode takes an interpreter's code from what it reads on standard input (a here-document, or the text an earlier
// stage of the pipeline prints) when no inline code and no script file is given.
func stdinCode(seg *Segment, args []string) {
	if seg.Code != "" {
		return
	}
	for _, a := range args {
		if !strings.HasPrefix(a, "-") || a == "-" {
			if a != "-" {
				return // a script file reads its own code
			}
			break
		}
	}
	switch {
	case seg.body != "":
		seg.Code = seg.body
	case seg.stdin != nil:
		seg.Code = *seg.stdin
	}
}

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
	return t.quoted || t.whole || v == "" || strings.ContainsRune("$@0123456789", rune(v[0])) ||
		len(v) > 1 && v[0] == '-' && v[1] >= '0' && v[1] <= '9'
}

// programVars are environment variables whose value is a command that a program runs (git's editor, pager, ssh and
// diff programs): an assignment of one is judged as that command too.
var programVars = map[string]bool{"GIT_EDITOR": true, "GIT_SEQUENCE_EDITOR": true, "GIT_PAGER": true, "PAGER": true,
	"EDITOR": true, "VISUAL": true, "GIT_SSH_COMMAND": true, "GIT_SSH": true, "GIT_EXTERNAL_DIFF": true, "GIT_ASKPASS": true,
	"SSH_ASKPASS": true, "GIT_PROXY_COMMAND": true}

// assignment records the variable an assignment sets and, for a variable that holds a command, returns that command's
// segments.
func assignment(seg *Segment, a string, depth int) ([]Segment, error) {
	name, value, _ := strings.Cut(a, "=")
	seg.Env = append(seg.Env, name)
	if !programVars[strings.ToUpper(name)] || strings.TrimSpace(value) == "" {
		return nil, nil
	}
	return analyze(value, POSIX, seg.FedBy, depth+1)
}

var valueFlagStartProcess = map[string]bool{"-workingdirectory": true, "-verb": true, "-windowstyle": true,
	"-redirectstandardoutput": true, "-redirectstandardinput": true, "-redirectstandarderror": true, "-credential": true}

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

var valueFlagPS = map[string]bool{"executionpolicy": true, "ep": true, "ex": true, "workingdirectory": true, "wd": true,
	"configurationname": true, "custompipename": true, "inputformat": true, "outputformat": true, "windowstyle": true}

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
		if takesValue[a] || takesValue[strings.ToLower(a)] {
			n++
		}
	}
	return min(n, len(args))
}

// valueOf returns the value of the first of the flags present, given as the next word or after "=".
func valueOf(args []string, flags ...string) string {
	for i, a := range args {
		for _, f := range flags {
			if a == f && i+1 < len(args) {
				return args[i+1]
			}
			if strings.HasPrefix(f, "--") && strings.HasPrefix(a, f+"=") {
				return a[len(f)+1:]
			}
			if len(f) == 2 && f[0] == '-' && strings.HasPrefix(a, f) && len(a) > 2 && a[1] != '-' && f != "-p" {
				return a[2:] // -cprint(1)
			}
		}
	}
	return ""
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
	if strings.HasPrefix(p, "python3.") || strings.HasPrefix(p, "python2") {
		p = "python3"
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
