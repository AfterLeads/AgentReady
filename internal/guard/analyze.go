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
	Env     []string `json:"env,omitempty"`  // names assigned in front of the command
	Writes  []string `json:"writes,omitempty"`
	Reads   []string `json:"reads,omitempty"`
	FedBy   []string `json:"fed_by,omitempty"` // programs whose output this command reads or runs
	Wrapper bool     `json:"wrapper,omitempty"`
	body    string
}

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
	flush := func(sep string) error {
		segs, err := expand(cur, redirs, d, feed, depth)
		if err != nil {
			return err
		}
		out = append(out, segs...)
		if sep == "|" || sep == "|&" {
			next := append([]string{}, feed...)
			for _, s := range segs {
				next = append(next, s.Program)
				next = append(next, s.FedBy...)
			}
			feed = next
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

// expand turns the words of one simple command into segments: substitutions are analysed, wrappers unwrapped.
func expand(words, redirs []tok, d Dialect, fedBy []string, depth int) ([]Segment, error) {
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
	seg := Segment{Dialect: d, FedBy: append(append([]string{}, fedBy...), subProgs...)}
	for i := 0; i+1 < len(redirs); i += 2 {
		op, target := redirs[i], redirs[i+1].val
		switch {
		case strings.Contains(op.val, "<<"):
			if !strings.HasSuffix(op.val, "<<<") {
				seg.body = op.body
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
			seg.Env = append(seg.Env, strings.SplitN(w[0], "=", 2)[0])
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
		if seg.Dialect == POSIX && compound[prog] || prog == "foreach-object" && len(w) == 1 {
			return out, nil
		}
		if seg.Dialect == PowerShell && strings.HasPrefix(prog, "$env:") {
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
				if c := valueOf(args, "-c", "--command"); c != "" {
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
				case a == "-u" || a == "--unset" || a == "-C" || a == "--chdir":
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
					seg.Env = append(seg.Env, strings.SplitN(a, "=", 2)[0])
					n++
				default:
					goto envDone
				}
			}
		envDone:
			w, off = args[min(n, len(args)):], off+1+n
			continue
		case "nohup", "command", "exec", "nice", "ionice", "setsid", "stdbuf", "caffeinate", "chronic", "unbuffer":
			if prog == "command" && len(args) > 0 && (args[0] == "-v" || args[0] == "-V") {
				break
			}
			n := skipOpts(args, map[string]bool{"-n": true, "-a": true, "-c": true, "-i": true, "-o": true, "-e": true})
			w, off = args[n:], off+1+n
			continue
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
			for i, a := range args {
				if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "c") && i+1 < len(args) {
					inner, err := analyze(args[i+1], POSIX, seg.FedBy, depth+1)
					if err != nil {
						return nil, err
					}
					return append(out, inner...), nil
				}
				if !strings.HasPrefix(a, "-") {
					break
				}
			}
			if seg.body != "" {
				inner, err := analyze(seg.body, POSIX, seg.FedBy, depth+1)
				if err != nil {
					return nil, err
				}
				out = append(out, inner...)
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
		case "node", "bun":
			seg.Code = valueOf(args, "-e", "--eval", "-p", "--print")
		case "deno":
			if len(args) > 1 && args[0] == "eval" {
				seg.Code = args[len(args)-1]
			}
		case "perl", "ruby":
			seg.Code = valueOf(args, "-e", "-E")
		case "invoke-expression":
			if len(args) > 0 {
				inner, err := analyze(strings.Join(args, " "), PowerShell, seg.FedBy, depth+1)
				if err != nil {
					return nil, err
				}
				out = append(out, inner...)
			}
		case "set", "export", "setx":
			for _, a := range args {
				if isAssign(a) {
					seg.Env = append(seg.Env, strings.ToUpper(strings.SplitN(a, "=", 2)[0]))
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
		} else {
			stripValues(&seg)
		}
		seg.Writes = append(seg.Writes, writesOf(seg)...)
		seg.Reads = append(seg.Reads, readsOf(seg)...)
		return append(out, seg), nil
	}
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
