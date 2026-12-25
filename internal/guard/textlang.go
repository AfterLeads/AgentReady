package guard

import (
	"strings"
)

// awkInner reads an awk program: what system(), a pipe to or from a command and an indirect call run, and the files
// print and getline redirect to and from.
func awkInner(_ *analysis, seg *Segment, args []string) inner {
	var in inner
	var programs []string
	const valued = "Fvfli" // -f file, -l library, -i include: files, not program text
	programs = append(programs, optValues(args, valued, "e", "--source")...)
	ops := operands(args, valued+"e", "--source", "--file", "--assign", "--field-separator", "--include", "--load")
	fromFile := len(optValues(args, "Fvlie", "f", "--file")) > 0
	if len(programs) == 0 && !fromFile && len(ops) > 0 {
		programs, ops = ops[:1], ops[1:]
	}
	programs = append(programs, in.scriptFiles(seg, optValues(args, "Fvlie", "f", "--file"))...)
	for _, i := range optValues(args, "Fvfle", "i", "--include") {
		if strings.HasPrefix(i, "inplace") {
			in.writes = append(in.writes, ops...)
		}
	}
	in.reads = append(in.reads, ops...)
	for _, p := range programs {
		if strings.TrimSpace(p) == computedText {
			in.hidden = true
			continue
		}
		awkProgram(&in, p)
	}
	return in
}

// scriptFiles returns the scripts read from standard input or a "<(…)"; a script in a file is not read.
func (in *inner) scriptFiles(seg *Segment, files []string) []string {
	var out []string
	for _, f := range files {
		switch {
		case f == computedText && seg.script != nil:
			out = append(out, *seg.script)
		case f == "-" || stdinFile(f):
			if text, ok := fedText(seg); ok {
				out = append(out, text)
			} else {
				in.hidden = true
			}
		case f == computedText && seg.proc:
			in.hidden = true
		}
	}
	return out
}

type awkTok struct {
	kind byte // 's' string, 'w' name or number, 'p' punctuation
	text string
}

func awkLex(p string) []awkTok {
	var out []awkTok
	for i := 0; i < len(p); {
		c := p[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\\' && i+1 < len(p) && p[i+1] == '\n':
			i++
			if c == '\\' {
				i++
			}
		case c == '#':
			for i < len(p) && p[i] != '\n' {
				i++
			}
		case c == '"':
			j := i + 1
			for j < len(p) && p[j] != '"' {
				if p[j] == '\\' {
					j++
				}
				j++
			}
			out = append(out, awkTok{'s', ansiC([]rune(p[min(i+1, len(p)):min(j, len(p))]))})
			i = j + 1
		case c == '/' && awkRegexHere(out):
			j := i + 1
			class := false
			for j < len(p) && p[j] != '\n' && (p[j] != '/' || class) {
				switch p[j] {
				case '\\':
					j++
				case '[':
					class = true
				case ']':
					class = false
				}
				j++
			}
			out = append(out, awkTok{'w', "/re/"})
			i = j + 1
		case nameRune(rune(c), true):
			j := i
			for j < len(p) && nameRune(rune(p[j]), true) {
				j++
			}
			out = append(out, awkTok{'w', p[i:j]})
			i = j
		default:
			n := 1
			for _, op := range []string{"|&", "||", "&&", ">>", ">=", "<=", "==", "!=", "+=", "-=", "++", "--"} {
				if strings.HasPrefix(p[i:], op) {
					n = 2
					break
				}
			}
			out = append(out, awkTok{'p', p[i : i+n]})
			i += n
		}
	}
	return out
}

// awkRegexHere reports whether a "/" after these tokens starts a regular expression, not a division.
func awkRegexHere(out []awkTok) bool {
	if len(out) == 0 {
		return true
	}
	switch last := out[len(out)-1]; last.kind {
	case 's':
		return false
	case 'w':
		return contains([]string{"print", "printf", "return", "in", "case"}, last.text)
	default:
		return last.text != ")" && last.text != "]" && last.text != "$"
	}
}

func awkProgram(in *inner, p string) {
	toks := awkLex(p)
	printf := false // the statement is a printf
	// value is the text of the expression in toks[from:to]: strings joined, anything else computed.
	value := func(from, to int) (string, bool) {
		var b strings.Builder
		whole := from < to
		for _, t := range toks[max(0, from):max(0, to)] {
			switch {
			case t.kind == 's':
				b.WriteString(t.text)
			case t.text == "(" || t.text == ")":
			default:
				whole = false
				if !strings.HasSuffix(b.String(), computedText) {
					b.WriteString(computedText)
				}
			}
		}
		return b.String(), whole
	}
	runs := func(from, to int, fed *feed) {
		text, whole := value(from, to)
		if strings.HasPrefix(text, "/inet") {
			in.argvs = append(in.argvs, []string{"nc", text}) // gawk's own network connections
			return
		}
		n := len(in.lines)
		if in.partly(text, whole); fed != nil && len(in.lines) > n {
			in.lines[n].in = fed
		}
	}
	// prints is what a print or printf with its arguments in toks[from:to] writes into a pipe.
	prints := func(from, to int) *feed {
		f := &feed{progs: []string{"awk"}, pipe: true}
		var words []string
		depth, outer := 0, 0
		if from < to && toks[from].kind == 'p' && toks[from].text == "(" {
			outer = 1 // printf("%s", $1)
		}
		for i := from; i <= to && i <= len(toks); i++ {
			if i < to && toks[i].kind == 'p' {
				switch toks[i].text {
				case "(":
					depth++
				case ")":
					depth--
				}
			}
			if i < to && (toks[i].kind != 'p' || toks[i].text != "," || depth > outer) {
				continue
			}
			text, whole := value(from, i)
			if !whole {
				return f
			}
			words, from = append(words, text), i+1
		}
		text := strings.Join(words, " ")
		if len(words) > 0 && printf {
			text = printed("printf", words)
		}
		f.text = &text
		return f
	}
	file := func(from, to int, into *[]string) {
		text, _ := value(from, to)
		if !nullDevice(text) && text != "" && text != "-" {
			*into = append(*into, text)
		}
	}
	ends := func(t awkTok) bool {
		return t.kind == 'p' && (t.text == ";" || t.text == "\n" || t.text == "}" || t.text == "{")
	}
	start, depth, printing := 0, 0, false // the statement's first token, its open parentheses, whether it prints
	for i, t := range toks {
		if t.kind == 'w' && t.text == "system" && i+1 < len(toks) && toks[i+1].text == "(" {
			d, j := 0, i+1
			for ; j < len(toks); j++ {
				if toks[j].text == "(" && toks[j].kind == 'p' {
					d++
				} else if toks[j].text == ")" && toks[j].kind == 'p' {
					if d--; d == 0 {
						break
					}
				}
			}
			runs(i+2, min(j, len(toks)), nil)
		}
		if t.kind == 'p' && t.text == "@" && i+1 < len(toks) && toks[i+1].kind == 'w' && toks[i+1].text != "include" && toks[i+1].text != "load" && toks[i+1].text != "namespace" {
			in.hidden = true // an indirect call: the function's name is computed
		}
		if ends(t) {
			start, depth, printing = i+1, 0, false
			continue
		}
		if t.kind == 'w' && (t.text == "print" || t.text == "printf") {
			start, depth, printing, printf = i+1, 0, true, t.text == "printf"
			continue
		}
		if t.kind != 'p' {
			if t.text == "getline" && i > 0 && (toks[i-1].text == "|" || toks[i-1].text == "|&") {
				from, d := i-2, 0
			back:
				for ; from >= start; from-- {
					switch b := toks[from]; {
					case b.kind == 'p' && b.text == ")":
						d++
					case b.kind == 'p' && b.text == "(":
						if d--; d < 0 {
							break back
						}
					case d == 0 && (b.kind == 'p' && contains([]string{"=", "&&", "||", "!", ","}, b.text) || b.kind == 'w' && contains([]string{"while", "if", "return", "else", "do"}, b.text)):
						break back
					}
				}
				from++
				runs(from, i-1, nil)
			}
			continue
		}
		to := func() int {
			j := i + 1
			for j < len(toks) && !ends(toks[j]) {
				j++
			}
			return j
		}
		switch t.text {
		case "(":
			depth++
		case ")":
			depth--
		case ">", ">>":
			if printing && depth <= 0 {
				file(i+1, to(), &in.writes)
				printing = false
			}
		case "|", "|&":
			if printing && depth <= 0 {
				runs(i+1, to(), prints(start, i))
				printing = false
			}
		case "<":
			if i > 0 && (toks[i-1].text == "getline" || i > 1 && toks[i-2].text == "getline") {
				file(i+1, min(i+2, len(toks)), &in.reads)
			}
		}
	}
}

// sedInner reads GNU sed's scripts: the e command and the e flag run a command, w writes a file, r reads one.
func sedInner(_ *analysis, seg *Segment, args []string) inner {
	var in inner
	for _, a := range args {
		if a == "--sandbox" {
			return in // refuses e, r and w itself
		}
	}
	args = append([]string{}, args...)
	for i, a := range args { // -i takes an attached suffix, which is no list of options
		if j := strings.IndexByte(a, 'i'); len(a) > 1 && a[0] == '-' && a[1] != '-' && j > 0 && !strings.ContainsAny(a[1:j], "efl") {
			args[i] = a[:j+1]
			if len(a) == j+1 && i+2 < len(args) && bsdSuffix.MatchString(args[i+1]) {
				args = append(args[:i+1], args[i+2:]...) // macOS writes the suffix as a word of its own
			}
			break
		}
	}
	seg.Args = args
	const valued = "fl"
	scripts := optValues(args, valued, "e", "--expression")
	ops := operands(args, valued+"e", "--expression", "--file", "--line-length")
	files := optValues(args, "el", "f", "--file")
	if len(scripts) == 0 && len(files) == 0 && len(ops) > 0 {
		scripts, ops = ops[:1], ops[1:]
	}
	scripts = append(scripts, in.scriptFiles(seg, files)...)
	in.reads = append(in.reads, ops...)
	if len(scripts) > 0 {
		sedScript(&in, strings.Join(scripts, "\n"))
	}
	return in
}

var bsdSuffix = newPattern(`^(?:\.\w+)?$`)

// sedScript walks a sed script command by command. A script it cannot follow (a variable in an odd place) ends the
// walk: sed itself would read the filled-in text, which the guard judges when the line shows it.
func sedScript(in *inner, s string) {
	i := 0
	skip := func(chars string) {
		for i < len(s) && strings.IndexByte(chars, s[i]) >= 0 {
			i++
		}
	}
	// delimited reads up to an unescaped delimiter; brackets keep it.
	delimited := func(d byte) string {
		start, class := i, false
		for i < len(s) {
			switch {
			case s[i] == '\\':
				i++
			case s[i] == '[' && !class:
				class = true
				if i+1 < len(s) && s[i+1] == '^' {
					i++
				}
				if i+1 < len(s) && s[i+1] == ']' {
					i++
				}
			case s[i] == ']':
				class = false
			case s[i] == d && !class:
				text := s[start:i]
				i++
				return text
			}
			i++
		}
		return s[min(start, len(s)):]
	}
	restOfLine := func() string {
		start := i
		for i < len(s) && s[i] != '\n' {
			i++
		}
		return strings.TrimSpace(s[start:i])
	}
	address := func() {
		for i < len(s) {
			switch c := s[i]; {
			case c >= '0' && c <= '9' || c == '~' || c == '+' || c == ',' || c == ' ' || c == '\t' || c == '!':
				i++
			case c == '$':
				i++
				if i < len(s) && (s[i] == '{' || s[i] == '(') { // a shell variable in the script
					for i < len(s) && s[i] != '}' && s[i] != ')' {
						i++
					}
					i++
				}
			case c == '/':
				i++
				delimited('/')
				skip("IM")
			case c == '\\' && i+1 < len(s):
				d := s[i+1]
				i += 2
				delimited(d)
				skip("IM")
			default:
				return
			}
		}
	}
	for i < len(s) {
		skip(" \t\n;")
		if i >= len(s) {
			return
		}
		if s[i] == '#' {
			restOfLine()
			continue
		}
		address()
		if i >= len(s) {
			return
		}
		c := s[i]
		i++
		switch c {
		case '{', '}', '=', 'd', 'D', 'g', 'G', 'h', 'H', 'n', 'N', 'p', 'P', 'x', 'z', 'F':
		case 'q', 'Q', 'l', 'L':
			skip(" 0123456789")
		case 'a', 'i', 'c':
			for restOfLine(); strings.HasSuffix(s[:i], `\`) && i < len(s); restOfLine() {
				i++
			}
		case ':', 'b', 't', 'T', 'v':
			for i < len(s) && s[i] != '\n' && s[i] != ';' && s[i] != '}' {
				i++
			}
		case 'r', 'R':
			if f := restOfLine(); f != "" && !stdinFile(f) {
				in.reads = append(in.reads, f)
			}
		case 'w', 'W':
			if f := restOfLine(); f != "" && !nullDevice(f) {
				in.writes = append(in.writes, f)
			}
		case 'e':
			if cmd := restOfLine(); cmd != "" {
				in.sh(cmd)
			} else {
				in.hidden = true // runs the line it read
			}
		case 's', 'y':
			if i >= len(s) {
				return
			}
			d := s[i]
			i++
			delimited(d)
			repl := delimitedPlain(s, &i, d)
			if c == 'y' {
				continue
			}
			for i < len(s) && strings.IndexByte("gpIiMm0123456789", s[i]) >= 0 {
				i++
			}
			if i < len(s) && s[i] == 'e' {
				in.hidden = true // runs the line after the replacement
				in.sh(repl)
				i++
				skip("gpIiMm0123456789")
			}
			if i < len(s) && s[i] == 'w' {
				i++
				if f := restOfLine(); f != "" && !nullDevice(f) {
					in.writes = append(in.writes, f)
				}
			}
		default:
			return
		}
	}
}

// delimitedPlain reads up to an unescaped delimiter, where brackets mean nothing.
func delimitedPlain(s string, i *int, d byte) string {
	start := *i
	for *i < len(s) {
		switch s[*i] {
		case '\\':
			*i++
		case d:
			text := s[start:*i]
			*i++
			return text
		}
		*i++
	}
	return s[min(start, len(s)):]
}

// vimInner reads the commands Vim and its relatives are started with, and ex's on standard input.
func vimInner(_ *analysis, seg *Segment, args []string) inner {
	var in inner
	prog := normProgram(seg.raw, seg.Dialect)
	ex := prog == "ex"
	var cmds, files []string
	for i := 0; i < len(args); i++ {
		w := args[i]
		next := func() string {
			if i++; i < len(args) {
				return args[i]
			}
			return ""
		}
		switch {
		case w == "--":
			files = append(files, args[i+1:]...)
			i = len(args)
		case w == "--cmd":
			cmds = append(cmds, next())
		case strings.HasPrefix(w, "--cmd="):
			cmds = append(cmds, w[6:])
		case strings.HasPrefix(w, "+") && len(w) > 1:
			cmds = append(cmds, w[1:])
		case w == "--listen" || w == "--server" || w == "--servername":
			next()
		case w == "--remote-expr" || w == "--remote-send":
			in.hidden = true // another editor runs it
			next()
		case strings.HasPrefix(w, "--") || w == "-clean":
		case strings.HasPrefix(w, "-") && len(w) > 1:
			// Letters stand together ("-esc"); one that takes a value takes the rest of the word or the next word.
		letters:
			for k := 1; k < len(w); k++ {
				value := func() string {
					if k+1 < len(w) {
						return w[k+1:]
					}
					return next()
				}
				switch w[k] {
				case 'e', 'E':
					ex = true
				case 's':
					if !ex {
						value()
						break letters
					}
				case 'c':
					cmds = append(cmds, value())
					break letters
				case 'S', 'u', 'U', 'i', 'T', 't', 'q', 'P':
					value()
					break letters
				case 'w', 'W':
					in.writes = append(in.writes, value())
					break letters
				case 'V', 'r', 'L':
					break letters // an attached value, if any
				}
			}
		default:
			files = append(files, w)
		}
	}
	if ex || len(files) == 1 && files[0] == "-" {
		if text, ok := fedText(seg); ok && ex {
			cmds = append(cmds, strings.Split(text, "\n")...)
		} else if ex && len(cmds) == 0 && len(seg.FedBy) > 0 {
			in.hidden = true
		}
	}
	in.reads = append(in.reads, files...)
	for _, c := range cmds {
		if exCommand(&in, c, 0) {
			in.writes = append(in.writes, files...)
		}
	}
	return in
}

// fedText is what a command reads on standard input, when the line shows it.
func fedText(seg *Segment) (string, bool) {
	switch {
	case seg.body != "":
		return seg.body, true
	case seg.stdin != nil:
		return *seg.stdin, true
	}
	return "", false
}

var (
	exRange    = newPattern(`^(?:[%.$*]|\d+|'[<>\[\]a-zA-Z]|/[^/]*/|\?[^?]*\?|[+-]\d*|[,;\s])+`)
	exModifier = newPattern(`^(?:sil(?:e(?:n(?:t)?)?)?!?|noa(?:utocmd)?|keep\w*|lockm\w*|verb\w*|unsil\w*|conf\w*|hid\w*|bo\w*|to\w*|vert\w*|tab|abo\w*|bel\w*|lefta\w*|rightb\w*|windo|bufdo|argdo|tabdo|cdo|cfdo|ldo|lfdo)\s+|^(?:sil!|:|\s)+`)
	exGlobal   = newPattern(`^(?:g(?:lobal)?!?|v(?:global)?)\s*([/#,@|+])`)
	exShell    = newPattern(`^(?:!+|r(?:ead)?\s*!|w(?:rite)?!?\s+!|ter(?:minal)?!?\s+(?:\+\+\S+\s+)*|bo\w*\s+ter\w*\s+)`)
	exWrite    = newPattern(`^(w(?:rite)?|wq|wqa(?:ll)?|wa(?:ll)?|x(?:it)?|xa(?:ll)?|exi(?:t)?|up(?:date)?|sav(?:eas)?|wn(?:ext)?|wp\w*|wN\w*|mk(?:session|vimrc|exrc|view)\w*|redi?r?)(!?)(?:\s+(?:>>\s*)?(.*))?$`)
	exRead     = newPattern(`^(?:r(?:ead)?|e(?:dit)?!?|sp(?:lit)?|vs(?:plit)?|tabe\w*|tabnew|vie(?:w)?|find|badd|arge\w*|new|vnew)\s+(.+)$`)
	exCode     = newPattern(`^(?:lua|py(?:thon)?x?3?|pythonx|pyx|perl|ruby|tcl|mz\w*)!?\s+(?:<<\s*\w*\s*)?(.*)$`)
	exExec     = newPattern(`^exe(?:c(?:u(?:t(?:e)?)?)?)?\s+(.*)$`)
	exNormal   = newPattern(`^norm(?:a(?:l)?)?!?\s+(.*)$`)
	exFunction = newPattern(`\b(delete|writefile|rename|readfile)\s*\(`)
)

// exCommand judges one line of Ex commands and reports whether it writes the file being edited.
func exCommand(in *inner, c string, depth int) (writesFile bool) {
	if depth > 6 {
		in.hidden = true
		return false
	}
	c = strings.TrimSpace(c)
	for {
		before := c
		c = strings.TrimSpace(exModifier.ReplaceAllString(c, ""))
		c = strings.TrimSpace(exRange.ReplaceAllString(c, ""))
		if c == before {
			break
		}
	}
	if c == "" || c[0] == '"' {
		return false
	}
	if m := exShell.FindString(c); m != "" {
		in.sh(strings.TrimSpace(c[len(m):])) // the rest of the line, bars included
		return false
	}
	if m := exGlobal.FindStringSubmatch(c); m != nil {
		rest := c[len(m[0]):]
		i := 0
		delimitedPlain(rest, &i, m[1][0])
		return exCommand(in, rest[min(i, len(rest)):], depth+1)
	}
	if m := exNormal.FindStringSubmatch(c); m != nil {
		if i := strings.IndexByte(m[1], ':'); i >= 0 {
			return exCommand(in, strings.TrimRight(strings.NewReplacer("^M", "", "\r", "", "<cr>", "", "<CR>", "").Replace(m[1][i+1:]), "\n"), depth+1)
		}
		if i := strings.Index(m[1], "!"); i >= 0 && i < len(m[1])-1 {
			in.sh(m[1][i+1:]) // "!!cmd" and "!Gcmd" filter lines through a command
		}
		return strings.Contains(m[1], "ZZ")
	}
	if m := exExec.FindStringSubmatch(c); m != nil {
		p := codeReader{s: m[1], join: "."}
		v := p.expr()
		in.hidden = in.hidden || !v.whole
		return exCommand(in, v.text, depth+1)
	}
	if m := exCode.FindStringSubmatch(c); m != nil {
		lang := "python3"
		switch {
		case strings.HasPrefix(c, "lua"):
			lang = "lua"
		case strings.HasPrefix(c, "perl"):
			lang = "perl"
		case strings.HasPrefix(c, "ruby"):
			lang = "ruby"
		}
		in.merge(codeInner(lang, m[1]))
		in.deletes = append(in.deletes, codeDeletes(m[1])...)
		return false
	}
	// Other commands end at a bar.
	first, rest, more := cutBar(c)
	first = strings.TrimSpace(first)
	switch m, r := exWrite.FindStringSubmatch(first), exRead.FindStringSubmatch(first); {
	case m != nil && strings.HasPrefix(m[1], "red"):
		if f := strings.TrimSpace(strings.TrimLeft(m[3], ">! ")); f != "" && f != "END" && !strings.HasPrefix(f, "@") && !strings.HasPrefix(f, "=") {
			in.writes = append(in.writes, f)
		}
	case m != nil && strings.TrimSpace(m[3]) != "":
		for _, f := range strings.Fields(m[3]) {
			if !strings.HasPrefix(f, "++") && f != "%" {
				in.writes = append(in.writes, f)
			}
		}
	case m != nil:
		writesFile = true
	case r != nil:
		in.reads = append(in.reads, strings.Fields(r[1])...)
	default:
		in.merge(codeInner("vim", first))
		for _, m := range exFunction.FindAllStringSubmatchIndex(first, -1) {
			p := codeReader{s: first, i: m[1], join: "."}
			var files []string
			for _, v := range p.list(')') {
				if v.list == nil {
					files = append(files, v.text)
				}
			}
			switch name := first[m[2]:m[3]]; {
			case len(files) == 0:
			case name == "delete":
				in.deletes = append(in.deletes, files[0])
			case name == "readfile":
				in.reads = append(in.reads, files[0])
			case name == "writefile":
				in.writes = append(in.writes, files[0])
			default:
				in.writes = append(in.writes, files...)
			}
		}
	}
	if more {
		writesFile = exCommand(in, rest, depth+1) || writesFile
	}
	return writesFile
}

func (in *inner) merge(o inner) {
	in.lines, in.argvs, in.trials = append(in.lines, o.lines...), append(in.argvs, o.argvs...), append(in.trials, o.trials...)
	in.writes, in.reads, in.touched = append(in.writes, o.writes...), append(in.reads, o.reads...), append(in.touched, o.touched...)
	in.deletes = append(in.deletes, o.deletes...)
	in.hidden = in.hidden || o.hidden
}

var deleteCall = newPattern(`\b(?:os\.remove|os\.unlink|os\.rmdir|shutil\.rmtree|File\.delete|unlink)\s*\(?\s*['"]([^'"]+)['"]`)

func codeDeletes(code string) []string {
	var out []string
	for _, m := range deleteCall.FindAllStringSubmatch(code, -1) {
		out = append(out, m[1])
	}
	return out
}

// cutBar cuts an Ex line at the first bar outside quotes and patterns.
func cutBar(c string) (first, rest string, found bool) {
	quote := byte(0)
	for i := 0; i < len(c); i++ {
		switch {
		case c[i] == '\\':
			i++
		case quote != 0:
			if c[i] == quote {
				quote = 0
			}
		case c[i] == '\'' && strings.Contains(c[i+1:], "'"), c[i] == '"' && strings.Contains(c[i+1:], `"`):
			quote = c[i]
		case c[i] == '|':
			return c[:i], c[i+1:], true
		}
	}
	return c, "", false
}

// edInner reads ed's commands on standard input.
func edInner(_ *analysis, seg *Segment, args []string) inner {
	var in inner
	files := operands(args, "p", "--prompt")
	for _, f := range files {
		if cmd, ok := strings.CutPrefix(f, "!"); ok {
			in.sh(cmd)
		}
	}
	in.reads = append(in.reads, files...)
	text, ok := fedText(seg)
	if !ok {
		in.hidden = len(seg.FedBy) > 0
		return in
	}
	typing := false
	for _, l := range strings.Split(text, "\n") {
		if typing {
			typing = strings.TrimSpace(l) != "."
			continue
		}
		l = strings.TrimSpace(exRange.ReplaceAllString(strings.TrimSpace(l), ""))
		switch {
		case l == "a" || l == "i" || l == "c":
			typing = true
		case strings.HasPrefix(l, "!"):
			in.sh(strings.TrimLeft(l, "!"))
		case strings.HasPrefix(l, "w") || strings.HasPrefix(l, "W"):
			f := strings.TrimSpace(strings.TrimPrefix(l[1:], "q"))
			switch {
			case strings.HasPrefix(f, "!"):
				in.sh(f[1:])
			case f != "":
				in.writes = append(in.writes, f)
			default:
				in.writes = append(in.writes, files...)
			}
		case strings.HasPrefix(l, "r") || strings.HasPrefix(l, "e") || strings.HasPrefix(l, "E"):
			f := strings.TrimSpace(l[1:])
			if cmd, ok := strings.CutPrefix(f, "!"); ok {
				in.sh(cmd)
			} else if f != "" {
				in.reads = append(in.reads, f)
			}
		case strings.HasPrefix(l, "g") || strings.HasPrefix(l, "v"):
			if i := strings.LastIndexByte(l, '!'); i >= 0 {
				in.sh(l[i+1:])
			}
		}
	}
	return in
}

// pagerInner reads the commands less and more are started with ("+!cmd") and the log file they write.
func pagerInner(args []string) inner {
	var in inner
	for i := 0; i < len(args); i++ {
		w := args[i]
		c, ok := strings.CutPrefix(w, "+")
		if !ok {
			c, ok = strings.CutPrefix(w, "-+")
		}
		if ok {
			if j := strings.IndexAny(c, "!|#"); j >= 0 && j <= 1 {
				if c[j] == '|' && j+2 < len(c) {
					j++ // "|<mark>cmd"
				}
				in.sh(c[j+1:])
			}
			continue
		}
		if (w == "-o" || w == "-O" || w == "--log-file" || w == "--LOG-FILE") && i+1 < len(args) {
			i++
			in.writes = append(in.writes, args[i])
		} else if v, ok := strings.CutPrefix(w, "--log-file="); ok {
			in.writes = append(in.writes, v)
		} else if !strings.HasPrefix(w, "-") {
			in.reads = append(in.reads, w)
		}
	}
	return in
}
