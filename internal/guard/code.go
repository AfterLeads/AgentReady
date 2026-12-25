package guard

import "strings"

// codeSpec says where an interpreter takes code from its command line.
type codeSpec struct {
	letters  string // short options followed by code
	valued   string // other short options that take a value, attached or as the next word
	attached string // short options whose value, if any, is always attached: they end a cluster
	longs    string // long options followed by code
}

// interpreters run code given on the command line, or on standard input when no script file is given.
var interpreters = map[string]codeSpec{
	"python": {letters: "c", valued: "WXm"}, "python3": {letters: "c", valued: "WXm"}, "py": {letters: "c", valued: "WXm"},
	"pypy3": {letters: "c", valued: "WXm"}, "ipython": {letters: "c", valued: "m"},
	"node": {letters: "ep", valued: "rC", longs: "--eval --print"}, "bun": {letters: "ep", valued: "rc", longs: "--eval --print"},
	"tsx": {letters: "ep", valued: "r", longs: "--eval --print"}, "ts-node": {letters: "ep", valued: "rPO", longs: "--eval --print"},
	"perl": {letters: "eE", valued: "I", attached: "MmxiFCDV0l"}, "ruby": {letters: "e", valued: "rICE", attached: "iFxWK0T"},
	"php": {letters: "rBRE", valued: "cdfzSt", longs: "--run"}, "lua": {letters: "e", valued: "l"}, "luajit": {letters: "e", valued: "lj"},
	"r": {letters: "e", valued: "fg"}, "rscript": {letters: "e"}, "julia": {letters: "eE", valued: "LpJtCOH", longs: "--eval --print"},
	"osascript": {letters: "e", valued: "ls"}, "raku": {letters: "e", valued: "IM"}, "elixir": {letters: "eE", valued: "rpS", longs: "--eval --rpc-eval"},
	"erl": {longs: "-eval"}, "groovy": {letters: "e", valued: "ci"}, "scala": {letters: "e", valued: "J"}, "swift": {letters: "e"},
	"octave": {longs: "--eval"}, "guile": {letters: "c", valued: "lLe"}, "racket": {letters: "e", valued: "ftlpr"}, "sbcl": {longs: "--eval --load"},
	"clojure": {letters: "e", longs: "--eval"}, "clj": {letters: "e", longs: "--eval"}, "bb": {letters: "e", longs: "--eval"},
	"ghc": {letters: "e", valued: "o"}, "gnuplot": {letters: "e"}, "tclsh": {}, "wish": {}, "expect": {letters: "c", valued: "f"},
	"emacs": {longs: "--eval -eval --execute -execute"}, "emacsclient": {letters: "e", valued: "sfad", longs: "--eval"},
	"m4": {valued: "DIU"}, "dc": {letters: "e", valued: "f", longs: "--expression"}, "bpftrace": {letters: "e", valued: "p"}, "jshell": {},
	"mongosh": {longs: "--eval"}, "mongo": {longs: "--eval"}, "irb": {valued: "rI"}, "pry": {letters: "e", valued: "rI"}, "crystal": {}, "deno": {},
}

// interpreterInner reads the code an interpreter is given and what that code runs, writes and reads.
func interpreterInner(_ *analysis, seg *Segment, args []string) inner {
	prog := normProgram(seg.raw, seg.Dialect)
	spec := interpreters[prog]
	if (prog == "deno" || prog == "bun") && len(args) > 0 && args[0] == "run" {
		args = args[1:]
	}
	values := codeValues(prog, spec, args)
	seg.Code = strings.Join(values, "\n")
	if (prog == "deno" || prog == "crystal") && len(args) > 1 && args[0] == "eval" {
		seg.Code = args[len(args)-1]
	}
	if len(values) > 0 && strings.TrimSpace(seg.Code) == "" { // perl -pe '' x prints x
		in := inner{}
		in.argumentFiles(prog, spec, "", args)
		return in
	}
	stdinCode(seg, prog, spec, args)
	if seg.Code == "" {
		return inner{hidden: seg.proc && seg.script == nil}
	}
	seg.Code = expandArguments(prog, expandImports(prog, seg.Code), scriptArguments(prog, spec, args))
	in := codeInner(prog, seg.Code)
	in.by = prog
	in.argumentFiles(prog, spec, seg.Code, args)
	return in
}

// readsCode are the interpreters that run what they read on standard input when they are given neither code nor a file,
// and asksOnly the options with which they run nothing.
var (
	readsCode = set("python", "python3", "py", "pypy3", "ipython", "node", "ts-node", "perl", "ruby", "php", "lua", "luajit", "r", "julia", "tclsh",
		"osascript", "irb", "pry", "octave", "guile", "sbcl")
	asksOnly = set("--version", "-v", "-V", "-h", "--help", "--test", "-l", "--check", "-m")
)

func codeValues(prog string, spec codeSpec, args []string) []string {
	var out []string
	longs := strings.Fields(spec.longs)
	for i := 0; i < len(args); i++ {
		w := args[i]
		if w == "--" {
			break
		}
		if len(w) < 2 || w[0] != '-' {
			if len(out) == 0 && prog != "emacs" && prog != "gnuplot" && prog != "osascript" {
				break // a script file: what follows are its arguments
			}
			continue
		}
		name, val, has := strings.Cut(w, "=")
		if contains(longs, name) {
			if has {
				out = append(out, val)
			} else if i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
			continue
		}
		if strings.HasPrefix(w, "--") {
			continue
		}
		if w == "-pe" || w == "-ep" { // node and bun: print the value of the code
			w = "-e"
		}
		for k := 1; k < len(w); k++ {
			if strings.IndexByte(spec.attached, w[k]) >= 0 && (w[k] != 'l' && w[k] != '0' || k+1 < len(w) && w[k+1] >= '0' && w[k+1] <= '9') {
				if w[k] == 'l' || w[k] == '0' { // perl's -l and -0 take octal digits, then the cluster goes on
					for k+1 < len(w) && w[k+1] >= '0' && w[k+1] <= '9' {
						k++
					}
					continue
				}
				break
			}
			named := strings.IndexByte(spec.letters, w[k]) >= 0
			if !named && strings.IndexByte(spec.valued, w[k]) < 0 {
				continue
			}
			v := w[k+1:]
			if v == "" && i+1 < len(args) {
				i++
				v = args[i]
			} else if v == "" {
				v = computedText // xargs python3 -c: the code comes with the arguments
			}
			if named {
				out = append(out, v)
			}
			break
		}
	}
	return out
}

// stdinCode takes an interpreter's code from what it reads on standard input (a here-document, or the text an earlier
// stage of the pipeline prints) or from a "<(…)" argument, when no inline code and no script file is given.
func stdinCode(seg *Segment, prog string, spec codeSpec, args []string) {
	if seg.Code != "" {
		return
	}
	if files := operands(args, spec.valued+spec.letters); len(files) > 0 && files[0] != "-" && !stdinFile(files[0]) {
		if files[0] == computedText && seg.script != nil {
			seg.Code = *seg.script
		}
		return // a script file reads its own code
	}
	switch {
	case seg.body != "":
		seg.Code = seg.body
	case seg.stdin != nil:
		seg.Code = *seg.stdin
	case seg.pipe && !seg.proc && (readsCode[prog] || contains(args, "-")):
		seg.piped = true
		for _, a := range args {
			seg.piped = seg.piped && !asksOnly[a]
		}
	}
}

// stdinFile reports whether a path is the command's own standard input.
func stdinFile(p string) bool { return p == "/dev/stdin" || p == "/dev/fd/0" || p == "/proc/self/fd/0" }

// Calls that run another program. shellCalls hand their text to a shell; the others take the program and its
// arguments as words or as a list.
var (
	callSites = newPattern(`(?:\b(?:(subprocess|os|asyncio|pty|commands|child_process|cp|Deno|Bun|Kernel|Process|IO|Open3|PTY|vim\.fn|uiop|System|io|plumbum|execa)\s*[.:]{1,2}\s*)?\b` +
		`(system|popen[234]?|Popen|getoutput|getstatusoutput|check_output|check_call|create_subprocess_shell|create_subprocess_exec|` +
		`posix_spawnp?|spawn[lv]p?e?|exec[lv]p?e?|spawnSync|spawn|execSync|execFileSync|execFile|exec|execute|shell_exec|passthru|` +
		`proc_open|pcntl_exec|capture2e?|capture3|jobstart|termopen|systemlist|callCommand|run|call|Command|cmd|shell))` +
		`(?:['"]\s*[\])]|['"]\s*\)\s*)?\s*(\(|["'])`)
	lispCalls = newPattern(`\(\s*(?:[\w-]+:{1,2})?(shell-command(?:-to-string|-on-region)?|async-shell-command|compile|call-process(?:-shell-command)?|` +
		`start-process(?:-shell-command)?|process-lines|run-program|system\*?|sh|shell|process)\s+["(']`)
	elispFiles = newPattern(`\(\s*(delete-file|delete-directory|move-file-to-trash|write-region|write-file|append-to-file|rename-file|copy-file|` +
		`with-temp-file|insert-file-contents(?:-literally)?|find-file(?:-noselect)?|load(?:-file)?)\s+([^()\n]*)`)
	perlPipes = newPattern(`["'](?:\|-|-\|)["']\s*,\s*["']([^"'\n]+)["']|\bopen\b[^;\n]*?["']\s*\|([^"'\n]+)["']|\bopen\b[^;\n]*?["']([^"'\n|]+)\|\s*["']`)
	quotedRun = newPattern(`(?:\bqx|%x)\s*([{(\[/|!<])`)
	doScript  = newPattern(`(?i)\bdo (?:shell )?script\s+`)
	tclRuns   = newPattern(`(?m)(?:^|[;{\[\s])(?:spawn|exec|system)\s+((?:-[\w-]+\s+)*)([^\n;\]]*)`)
	m4Runs    = newPattern("e?syscmd\\s*\\([`\\[]*([^)]*)\\)")
	dcRuns    = newPattern(`(?m)(?:^|\s)!([^<>=\s].*)$`)
	// decoded code: what runs is not in the text.
	decodedRun = newPattern(`(?i)\b(?:exec|eval|system|popen|run|Popen|spawn|Function|loads?)\b\s*\(.{0,120}(?:b64decode|b32decode|a85decode|unhexlify|fromhex|decompress|` +
		`rot_?13|atob|Buffer\.from|base64_decode|unpack|decode64|gzinflate|chr\s*\(|fromCharCode|\[::-1\]|\breversed?\b)`)
	wholeVariable = newPattern(`^\s*(\$\(\)|\$\{?[A-Za-z_]\w*\}?)\s*$`)
	formatHoles   = newPattern(`%[-+ #0-9.]*[sdrixf]|\{[^{}\s"']*\}`)
	shellCalls    = set("system", "getoutput", "getstatusoutput", "create_subprocess_shell", "execSync", "exec", "execute", "shell_exec", "passthru",
		"systemlist", "callCommand", "shell", "popen", "popen2", "popen3", "popen4", "jobstart", "termopen", "capture2", "capture2e", "capture3", "proc_open")
)

// maxCalls bounds how many calls of one script are read.
const maxCalls = 500

// Words without which the slower expressions cannot match.
var (
	callNames = []string{"system", "open", "getoutput", "getstatusoutput", "check_", "create_subprocess", "spawn", "exec", "passthru", "capture", "job",
		"term", "callCommand", "subprocess", "Command", "cmd", "shell"}
	decoders = []string{"decode", "fromhex", "unhexlify", "decompress", "rot", "atob", "Buffer.from", "unpack", "inflate", "chr", "fromCharCode", "[::-1]",
		"revers"}
	split = []string{".agent", "agentready", "AGENTREADY", ".git", ".env", ".e", "hooks", ".opencode", ".claude", ".codex", ".gemini", ".cursor", ".ssh", ".aws"}
)

func containsAny(s string, words []string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// codeInner finds what inline code runs, writes, reads and deletes, as far as its text shows it: the literal
// arguments of the calls that start a program, and the paths beside the calls that open or change a file.
func codeInner(prog, code string) inner {
	var in inner
	if wholeVariable.MatchString(code) && prog != "perl" && prog != "php" || strings.TrimSpace(code) == computedText {
		in.hidden = true
		return in
	}
	if containsAny(code, decoders) && decodedRun.MatchString(code) {
		in.hidden = true
	}
	switch prog {
	case "expect", "tclsh", "wish":
		for _, m := range tclRuns.FindAllStringSubmatch(code, -1) {
			in.partly(strings.NewReplacer("{", "", "}", "", `"`, "").Replace(m[2]), true)
		}
	case "m4":
		for _, m := range m4Runs.FindAllStringSubmatch(code, -1) {
			in.sh(strings.Trim(m[1], "`'[] "))
		}
		return in
	case "dc":
		for _, m := range dcRuns.FindAllStringSubmatch(code, -1) {
			in.sh(m[1])
		}
		return in
	case "osascript":
		for _, m := range doScript.FindAllStringIndex(code, -1) {
			p := codeReader{s: code, i: m[1], join: "&"}
			if x := p.expr(); x.text != "" {
				in.partly(x.text, x.whole)
			}
		}
	}
	var sites [][]int
	if containsAny(code, callNames) {
		if sites = callSites.FindAllStringSubmatchIndex(code, maxCalls); len(sites) == maxCalls {
			in.hidden = true
		}
	}
	var index *codeIndex
	judged := map[string]bool{} // calls with the same variable
	for _, m := range sites {
		object, name := "", code[m[4]:m[5]]
		if m[2] >= 0 {
			object = code[m[2]:m[3]]
		}
		if !runsProgram(prog, object, name, code, m[0]) {
			continue
		}
		p := codeReader{s: code, i: m[6], join: "+"}
		if prog == "perl" || prog == "php" || prog == "lua" || prog == "luajit" {
			p.join = "."
		}
		var args []codeValue
		if code[m[6]] == '(' {
			p.i++
			args = p.list(')')
		} else { // Perl's, Ruby's and Lua's system "…"
			if prog != "perl" && prog != "ruby" && prog != "lua" && prog != "luajit" && prog != "raku" && prog != "elixir" && prog != "pry" && prog != "irb" {
				continue
			}
			args = []codeValue{p.expr()}
			for p.skip(); p.i < len(p.s) && p.s[p.i] == ','; p.skip() {
				p.i++
				args = append(args, p.expr())
			}
		}
		if len(args) == 1 && args[0].ident != "" {
			if key := name + " " + args[0].ident; judged[key] {
				continue
			} else {
				judged[key] = true
			}
		}
		if index == nil && len(args) > 0 && args[0].ident != "" {
			index = newCodeIndex(code)
		}
		values, all := index.assigned(code, p.join, args)
		in.hidden = in.hidden || !all
		for _, v := range values {
			in.call(name, v)
		}
	}
	if prog == "emacs" || prog == "emacsclient" || prog == "guile" || prog == "racket" || prog == "sbcl" || prog == "clojure" || prog == "clj" || prog == "bb" {
		lispInner(&in, code)
	}
	if prog == "perl" || prog == "ruby" || prog == "php" || prog == "julia" || prog == "irb" || prog == "pry" {
		for _, t := range between(code, '`', '`') {
			in.partly(interpolate(t))
		}
		for _, m := range quotedRun.FindAllStringSubmatchIndex(code, -1) {
			open := code[m[2]]
			closer := map[byte]byte{'{': '}', '(': ')', '[': ']', '<': '>'}[open]
			if closer == 0 {
				closer = open
			}
			if end := strings.IndexByte(code[m[3]:], closer); end >= 0 {
				in.partly(interpolate(code[m[3] : m[3]+end]))
			}
		}
	}
	if prog == "perl" {
		for _, m := range perlPipes.FindAllStringSubmatch(code, -1) {
			in.partly(interpolate(m[1] + m[2] + m[3]))
		}
	}
	for _, i := range allIndexes(code, "$`") { // Bun.$`…` and zx
		if end := strings.IndexByte(code[i+2:], '`'); end >= 0 && prog != "perl" && prog != "ruby" && prog != "php" {
			in.partly(interpolate(code[i+2 : i+2+end]))
		}
	}
	codeFiles(&in, code)
	return in
}

// runsProgram reports whether a name that a call uses starts a program in this language: "run" and "exec" are also
// the names of harmless functions.
func runsProgram(prog, object, name, code string, at int) bool {
	python, node := inPython(prog), inNode(prog)
	switch name {
	case "run", "call":
		return object == "subprocess" || python && strings.Contains(code, "from subprocess import")
	case "exec":
		if python {
			return false // runs Python code, which is read like the rest of the text
		}
		if node {
			return strings.Contains(code, "child_process") && (object == "child_process" || object == "cp" || at == 0 || code[at-1] != '.' || strings.HasSuffix(code[:at], ").")) &&
				!strings.HasSuffix(strings.TrimSpace(code[:at]), "/.")
		}
		return true
	case "execute":
		return object == "os" || prog == "groovy"
	case "Command":
		return object == "Deno"
	case "cmd":
		return object == "System" || object == "os" // Elixir's System.cmd, Erlang's os:cmd
	case "shell":
		return object == "System" || prog == "raku"
	case "spawn", "system":
		return true
	}
	return true
}

// call adds what one call runs.
func (in *inner) call(name string, args []codeValue) {
	var list []codeValue
	for _, x := range args {
		if x.name == "" || x.name == "args" || x.name == "command" || x.name == "cmd" {
			list = append(list, x)
		}
	}
	if strings.HasPrefix(name, "spawn") && len(name) > 5 && name != "spawnSync" && len(list) > 1 || strings.HasPrefix(name, "posix_spawn") {
		if name[0] == 's' {
			list = list[1:] // os.spawnl(mode, file, …)
		}
	}
	if len(list) == 0 {
		return
	}
	first := list[0]
	argv := func(words []codeValue) {
		var w []string
		for _, x := range words {
			w = append(w, x.text)
		}
		if len(w) == 0 {
			return
		}
		if w[0] == computedText || strings.Contains(w[0], computedText) {
			in.hidden = true
			return
		}
		in.argvs = append(in.argvs, w)
	}
	if first.list != nil {
		if len(first.list) == 0 && !first.whole {
			in.hidden = true
			return
		}
		argv(first.list)
		return
	}
	if strings.HasPrefix(name, "exec") && len(name) > 4 && strings.ContainsAny(name[4:5], "lv") || strings.HasPrefix(name, "spawnl") || strings.HasPrefix(name, "spawnv") {
		// The program, then its arguments, the first of which is its own name.
		rest := list[1:]
		if len(rest) > 0 && rest[0].list != nil {
			rest = rest[0].list
		}
		argv(append([]codeValue{first}, rest[min(1, len(rest)):]...))
		return
	}
	var rest []codeValue
	for _, x := range list[1:] {
		if x.list != nil {
			rest = x.list
			break
		}
		if x.text != computedText {
			rest = append(rest, x)
		}
	}
	if len(rest) > 0 && (!shellCalls[name] || list[1].list == nil && name != "popen" && name != "proc_open" && name != "exec" && name != "execSync") {
		argv(append([]codeValue{first}, rest...)) // system("rm", "x"), spawn("rm", ["x"])
		return
	}
	in.partly(first.text, first.whole)
}

// codeValue is one argument of a call: its text with computedText where it is not literal, or the elements of a list.
type codeValue struct {
	name  string // a named argument
	ident string // the variable the argument is, when it is nothing else
	text  string
	list  []codeValue
	whole bool // nothing in it is computed
}

// codeReader reads literals out of code in the C-like languages, from a known place on.
type codeReader struct {
	s    string
	i    int
	join string // the operator that joins strings, beside "+"
}

func (p *codeReader) skip() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t' || p.s[p.i] == '\n' || p.s[p.i] == '\r') {
		p.i++
	}
}

// list reads the arguments up to the closer.
func (p *codeReader) list(closer byte) []codeValue {
	out := []codeValue{}
	for len(out) < 256 {
		p.skip()
		if p.i >= len(p.s) {
			return out
		}
		if p.s[p.i] == closer {
			p.i++
			return out
		}
		before := p.i
		out = append(out, p.expr())
		p.skip()
		if p.i < len(p.s) && p.s[p.i] == ',' {
			p.i++
		} else if p.i == before || p.i < len(p.s) && p.s[p.i] != closer {
			p.i++ // something the reader does not know: go on after it
		}
	}
	return out
}

// expr reads one argument: strings joined together, a list, or something computed.
func (p *codeReader) expr() codeValue {
	v := codeValue{whole: true}
	computed := func() {
		v.whole = false
		if !strings.HasSuffix(v.text, computedText) {
			v.text += computedText
		}
	}
	for first := true; ; first = false {
		p.skip()
		if p.i >= len(p.s) {
			return v
		}
		c := p.s[p.i]
		switch {
		case c == ',' || c == ')' || c == ']' || c == '}' || c == ';':
			return v
		case first && (c == '[' || c == '('):
			p.i++
			closer := byte(']')
			if c == '(' {
				closer = ')'
			}
			list := p.list(closer)
			if c == '(' && len(list) == 1 && list[0].list == nil {
				v = list[0]
				continue
			}
			v.list = list
			for _, x := range list {
				v.whole = v.whole && x.whole
			}
			p.rest()
			return v
		case c == '+' || strings.IndexByte(p.join, c) >= 0:
			p.i++
		case c == '%' || c == '*':
			v.text = formatHoles.ReplaceAllString(v.text, computedText)
			v.whole = false
			p.rest()
			return v
		case c == '.':
			// A method of the string: split makes a list, format and join compute it, the others leave it alone.
			end := p.i + 1
			for end < len(p.s) && nameRune(rune(p.s[end]), true) {
				end++
			}
			method := p.s[p.i+1 : end]
			p.i = end
			p.group()
			switch method {
			case "split":
				for _, f := range strings.Fields(v.text) {
					v.list = append(v.list, codeValue{text: f, whole: v.whole})
				}
				p.rest()
				return v
			case "format", "replace", "join", "concat", "translate", "decode":
				v.text = formatHoles.ReplaceAllString(v.text, computedText)
				computed()
			}
		default:
			if text, whole, ok := p.str(); ok {
				v.text += text
				v.whole = v.whole && whole
				continue
			}
			// A name, a number, a call: computed, except a named argument and shlex.split("…").
			start := p.i
			for p.i < len(p.s) && (nameRune(rune(p.s[p.i]), true) || p.s[p.i] == '.' || p.s[p.i] == '$' || p.s[p.i] == ':' || p.s[p.i] == '@') {
				p.i++
			}
			word := p.s[start:p.i]
			if word == "" {
				p.i++
				computed()
				continue
			}
			p.skip()
			if first && p.i < len(p.s) && (p.s[p.i] == '=' && p.i+1 < len(p.s) && p.s[p.i+1] != '=') {
				p.i++
				v.name = word
				if p.i < len(p.s) && p.s[p.i] == '>' {
					p.i++
				}
				sub := p.expr()
				sub.name = word
				return sub
			}
			if word == "shlex.split" && p.i < len(p.s) && p.s[p.i] == '(' {
				p.i++
				if xs := p.list(')'); len(xs) > 0 {
					for _, f := range strings.Fields(xs[0].text) {
						v.list = append(v.list, codeValue{text: f, whole: xs[0].whole})
					}
					v.whole = xs[0].whole
				}
				return v
			}
			called := false
			for p.group() {
				called = true
			}
			computed()
			if p.skip(); first && !called && isName(strings.TrimLeft(word, "$@")) && (p.i >= len(p.s) || strings.IndexByte(",)];\n", p.s[p.i]) >= 0) {
				v.ident = word
				return v
			}
		}
	}
}

// rest skips to the end of the argument.
func (p *codeReader) rest() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ',', ')', ']', '}', ';':
			return
		case '(', '[', '{':
			p.group()
		case '\'', '"', '`':
			if _, _, ok := p.str(); !ok {
				p.i++
			}
		default:
			p.i++
		}
	}
}

// group skips a (…), […] or {…} at the cursor.
func (p *codeReader) group() bool {
	if p.i >= len(p.s) || strings.IndexByte("([{", p.s[p.i]) < 0 {
		return false
	}
	depth := 0
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth--; depth == 0 {
				p.i++
				return true
			}
		case '\'', '"', '`':
			if _, _, ok := p.str(); ok {
				continue
			}
		}
		p.i++
	}
	return false
}

// str reads a string literal at the cursor, with Python's prefixes and triple quotes. whole is false when the
// language fills something into it.
func (p *codeReader) str() (text string, whole, ok bool) {
	i := p.i
	prefix := ""
	for i < len(p.s) && i-p.i < 2 && strings.IndexByte("rRbBuUfFqL", p.s[i]) >= 0 {
		prefix += strings.ToLower(p.s[i : i+1])
		i++
	}
	if i >= len(p.s) || strings.IndexByte("'\"`", p.s[i]) < 0 {
		return "", false, false
	}
	quote := p.s[i : i+1]
	if strings.HasPrefix(p.s[i:], strings.Repeat(quote, 3)) {
		quote = strings.Repeat(quote, 3)
	}
	start := i + len(quote)
	for j := start; j < len(p.s); j++ {
		if p.s[j] == '\\' {
			j++
			continue
		}
		if !strings.HasPrefix(p.s[j:], quote) {
			continue
		}
		p.i = j + len(quote)
		text = p.s[start:j]
		if !strings.Contains(prefix, "r") {
			text = ansiC([]rune(text))
		}
		whole = true
		if strings.Contains(prefix, "f") {
			if t := formatHoles.ReplaceAllString(text, computedText); t != text {
				text, whole = t, false
			}
		}
		if quote != "'" {
			text, whole = interpolateIf(text, whole)
		}
		return text, whole, true
	}
	return "", false, false
}

// interpolations are the forms Ruby and JavaScript fill into a string.
var interpolations = newPattern(`#\{[^}]*\}|\$\{[^}]*\}`)

func interpolate(text string) (string, bool) { return interpolateIf(text, true) }

func interpolateIf(text string, whole bool) (string, bool) {
	t := interpolations.ReplaceAllString(text, computedText)
	return t, whole && t == text
}

// between returns the texts between pairs of delimiters.
func between(s string, open, closer byte) []string {
	var out []string
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] != open {
			continue
		}
		end := strings.IndexByte(s[i+1:], closer)
		if end < 0 {
			break
		}
		out = append(out, s[i+1:i+1+end])
		i += 1 + end
	}
	return out
}

func allIndexes(s, sub string) []int {
	var out []int
	for from := 0; ; {
		i := strings.Index(s[from:], sub)
		if i < 0 {
			return out
		}
		out = append(out, from+i)
		from += i + len(sub)
	}
}

// lispInner reads Emacs Lisp and the Lisps that share its calls.
func lispInner(in *inner, code string) {
	for _, m := range lispCalls.FindAllStringSubmatchIndex(code, -1) {
		p := codeReader{s: code, i: m[1] - 1}
		var words []codeValue
		for p.i < len(p.s) && p.s[p.i] != ')' && len(words) < 64 {
			p.skip()
			if text, whole, ok := p.str(); ok {
				words = append(words, codeValue{text: text, whole: whole})
				continue
			}
			if !p.group() {
				p.i++
			}
		}
		if len(words) == 0 {
			in.hidden = true
			continue
		}
		if name := code[m[2]:m[3]]; strings.HasPrefix(name, "call-process") && name != "call-process-shell-command" || name == "process-lines" || name == "start-process" || name == "system*" {
			if name == "start-process" {
				words = words[min(1, len(words)-1):]
			}
			in.call("spawn", words)
			continue
		}
		in.partly(words[0].text, words[0].whole)
	}
	for _, m := range elispFiles.FindAllStringSubmatch(code, -1) {
		var files []string
		p := codeReader{s: m[2]}
		for p.i < len(p.s) {
			if text, _, ok := p.str(); ok {
				files = append(files, text)
				continue
			}
			p.i++
		}
		switch {
		case strings.HasPrefix(m[1], "delete") || strings.HasPrefix(m[1], "move-file"):
			in.deletes = append(in.deletes, append(files, computedText)[0])
		case strings.HasPrefix(m[1], "insert") || strings.HasPrefix(m[1], "find") || strings.HasPrefix(m[1], "load"):
			in.reads = append(in.reads, files...)
		default:
			in.writes = append(in.writes, files...)
		}
	}
}

var (
	joinSlash = newPattern(`['"]\s*(?:,|\)?\s*/)\s*['"]`)
	joinPlus  = newPattern(`['"]\s*\+\s*['"]`)
	// What stands around a path that is written: open(…, "w"), a write method, or a call that writes.
	writeAfter = newPattern("^['\"`]\\)*\\s*,\\s*(?:(?:mode|flags?)\\s*[=:]\\s*)?(?:['\"](?:[wax]|r\\+|rb\\+)|os\\.O_|O_)|" +
		"^['\"`]\\)*\\s*\\.\\s*(?:write|open\\(\\s*['\"][wax]|unlink|touch|rename|replace|chmod|symlink|hardlink|rmdir|mkdir|delete)")
	writeBefore = newPattern(`(?i)(?:\b(?:write\w*|append\w*|truncate\w*|copy\w*|copy2|cp\w*|rename\w*|renames|move\w*|mv\w*|chmod\w*|symlink\w*|link\w*|unlink\w*|` +
		`file_put_contents|binwrite|putStr|createWriteStream|outputFile\w*|rm\w*|mkdir\w*|utimes?\w*|os\.replace|save\w*|savefig|to_(?:csv|json|parquet|excel)|extractall|` +
		`Create|OpenFile|WriteFile|ln_\w+|install|touch)\s*\(?|["'(,]\s*>{1,2})[^()\n;]*$`)
	readBefore = newPattern(`(?i)\b(?:open\w*|read\w*|load\w*|slurp|file_get_contents|file|Path|createReadStream|cat|parse\w*|dotenv\w*|config|copy\w*|cp\w*|rename\w*|move|fopen|IO)\b[^()\n;]*[(\s][^()\n;]*$`)
	copies     = newPattern(`(?i)\b(?:copy|cp|rename|mov|mv|link|symlink)\w*\s*\(?[^()\n;]*$`)
	assigned   = newPattern(`(?:=|\bin\b)\s*(?:[\w.]+\()*[\[(]?(?:['"][^'"]*['"]\s*,\s*)*['"` + "`" + `]$`)
	anyWrite   = newPattern(`(?i)\bwrite|['"](?:w|a|x|wb|ab|r\+)['"]|\btruncate|\brename|\bcopy|\bmove|\bchmod|\bsymlink|\bos\.replace|O_WRONLY|O_RDWR|put_contents`)
	anyRead    = newPattern(`(?i)\bopen\b|\bread|\bload|get_contents|slurp`)
)

// pathWords returns where the words that follow a quote and look like a path stand in code.
func pathWords(code string) [][2]int {
	var out [][2]int
	start := -1
	path := false
	for i := 0; i <= len(code); i++ {
		if i < len(code) && strings.IndexByte(" \t\r\n'\"`(),;=<>|&{}[]", code[i]) < 0 {
			if start < 0 {
				start, path = i, false
			}
			path = path || code[i] == '.' || code[i] == '/' || code[i] == '\\'
			continue
		}
		if start > 0 && path && i-start > 1 && i-start < 300 && strings.IndexByte("'\"`>", code[start-1]) >= 0 {
			if w := code[start:i]; !strings.Contains(w, "://") && strings.Trim(w, `./\`) != "" {
				out = append(out, [2]int{start, i})
			}
		}
		start = -1
	}
	return out
}

// codeFiles finds the paths that inline code names beside the calls that write or read a file.
func codeFiles(in *inner, code string) {
	texts := []string{code}
	if containsAny(code, split) {
		if t := joinPlus.ReplaceAllString(joinSlash.ReplaceAllString(code, "/"), ""); t != code {
			texts = append(texts, t)
		}
	}
	writes, reads := anyWrite.MatchString(code), anyRead.MatchString(code)
	changed := changedVars(code)
	seen := map[string]bool{}
	for _, text := range texts {
		for _, m := range pathWords(text) {
			w := strings.ReplaceAll(text[m[0]:m[1]], `\\`, `\`)
			if seen[w] {
				continue
			}
			before, after := text[max(0, m[0]-120):m[0]], text[m[1]:min(len(text), m[1]+60)]
			direct := before // the call around "path.join(…)" or "Path(…)"
			for range 3 {
				direct = pathCall.ReplaceAllString(direct, "$1")
			}
			variable := ""
			if v := pathVar.FindStringSubmatch(before); v != nil {
				variable = v[1]
			}
			switch {
			case changed[variable]:
				seen[w] = true
				in.writes = append(in.writes, w)
			case variable != "" && readBefore.MatchString(before):
				seen[w] = true
				if reads {
					in.reads = append(in.reads, w)
				}
				if writes {
					in.touched = append(in.touched, w)
				}
			case writeAfter.MatchString(after) || writeBefore.MatchString(direct):
				seen[w] = true
				in.writes = append(in.writes, w)
				if copies.MatchString(before) {
					in.reads = append(in.reads, w)
				}
			case readBefore.MatchString(before):
				in.reads = append(in.reads, w)
			case assigned.MatchString(before):
				seen[w] = true
				if writes {
					in.touched = append(in.touched, w)
				}
				if reads {
					in.reads = append(in.reads, w)
				}
			}
		}
	}
}
