package guard

import (
	"path"
	"strconv"
	"strings"
)

// maxValues bounds the values the guard follows for one variable.
const maxValues = 8

// varKey is a variable's name as the dialect compares names.
func varKey(name string, d Dialect) string {
	switch d {
	case PowerShell:
		return strings.ToLower(name)
	case Cmd:
		return strings.ToUpper(name)
	}
	return name
}

// values are the texts a reference in a word can stand for, as far as the line shows them; none when it does not.
func (a *analysis) values(t tok, r ref, d Dialect, depth int) []string {
	if r.sub >= 0 {
		if r.open == '{' || r.open == '<' || r.sub >= len(t.subs) {
			return nil
		}
		if v, ok := a.output(t.subs[r.sub], d, depth); ok {
			return []string{v}
		}
		return nil
	}
	if r.name == "" {
		return nil
	}
	vs := a.vars[varKey(r.name, d)]
	if r.other != "" && !strings.ContainsAny(r.other, "$`") {
		vs = append(append([]string{}, vs...), strings.Trim(r.other, `"'`))
	}
	return vs
}

// fill returns the words and redirections of a command with every variable, substitution, alias and brace expansion
// filled in whose value the line shows, once for each value (a loop's words). known reports whether nothing
// computed is left in them.
func (a *analysis) fill(words, redirs []tok, d Dialect, depth int) (out [][2][]tok, known bool) {
	known = a.steps < maxFilled // a very long script is judged as it is written
	if !known {
		return nil, false
	}
	n := 0
	for _, ts := range [][]tok{words, redirs} {
		for _, t := range ts {
			if t.brace && len(expandBraces(t.val)) > 1 {
				n = max(n, 1)
			}
			for _, r := range t.refs {
				if r.open == '<' || r.open == '{' {
					continue
				}
				vs := a.values(t, r, d, depth)
				if len(vs) == 0 || r.sub < 0 && (a.unknown["*"] || a.unknown[varKey(r.name, d)]) {
					known = false
				}
				n = max(n, len(vs))
			}
		}
	}
	var alias []string
	if len(words) > 0 && !words[0].quoted && d != Cmd {
		alias = a.aliases[strings.ToLower(words[0].val)]
	}
	if len(alias) > 0 {
		n = max(n, 1)
	}
	for k := 0; k < min(n, maxValues); k++ {
		var v [2][]tok
		for _, t := range words {
			v[0] = append(v[0], a.fillWord(t, d, depth, k)...)
		}
		for i := 0; i+1 < len(redirs); i += 2 {
			if w := a.fillWord(redirs[i+1], d, depth, k); len(w) > 0 {
				v[1] = append(v[1], redirs[i], w[0])
			}
		}
		if len(alias) > 0 {
			var head []tok
			for _, w := range alias {
				head = append(head, tok{kind: tWord, val: w})
			}
			v[0] = append(head, v[0][min(1, len(v[0])):]...)
		}
		out = append(out, v)
	}
	return out, known
}

// fillWord fills in the k-th value of every reference in a word. A value that is not quoted splits into words where
// it holds blanks, as the shell splits it.
func (a *analysis) fillWord(t tok, d Dialect, depth, k int) []tok {
	if len(t.refs) == 0 && !t.brace {
		return []tok{t}
	}
	var texts []string
	var b strings.Builder
	open := t.quoted || len(t.refs) == 0 // a word that is there even when it is empty
	flush := func() {
		if b.Len() > 0 || open {
			texts = append(texts, b.String())
		}
		b.Reset()
		open = false
	}
	pos, filled := 0, false
	for _, r := range t.refs {
		if r.at < pos || r.end > len(t.val) {
			continue
		}
		b.WriteString(t.val[pos:r.at])
		pos = r.end
		vs := a.values(t, r, d, depth)
		if len(vs) == 0 {
			b.WriteString(t.val[r.at:r.end])
			continue
		}
		v := vs[min(k, len(vs)-1)]
		filled = true
		if r.quoted || d == PowerShell {
			if r.quoted {
				v = strings.ReplaceAll(v, listSep, " ")
			}
			b.WriteString(v)
			open = true
			continue
		}
		if strings.TrimLeft(v, " \t\n") != v {
			flush()
		}
		for i, f := range strings.Fields(v) {
			if i > 0 {
				flush()
			}
			b.WriteString(f)
		}
		if strings.TrimRight(v, " \t\n") != v && b.Len() > 0 {
			flush()
		}
	}
	b.WriteString(t.val[pos:])
	flush()
	var out []tok
	for _, text := range texts {
		if filled && d == PowerShell { // (Get-Command x).Source
			for _, p := range []string{".source", ".path", ".definition", ".fullname", ".name"} {
				if strings.HasSuffix(strings.ToLower(text), p) && len(t.subs) > 0 {
					text = text[:len(text)-len(p)]
					break
				}
			}
		}
		alts := []string{text}
		if t.brace {
			alts = expandBraces(text)
		}
		for _, alt := range alts {
			w := t
			w.val, w.refs, w.brace, w.whole = alt, nil, false, t.whole && !filled
			out = append(out, w)
		}
	}
	return out
}

// remember records what an assignment, a loop or an alias on the line gives a name.
func (a *analysis) remember(words []tok, d Dialect, depth int) {
	for d == POSIX && len(words) > 0 && !words[0].quoted && keywords[words[0].val] {
		words = words[1:]
	}
	if len(words) == 0 {
		return
	}
	forget := func(name string) { a.unknown[varKey(name, d)] = true }
	set := func(name, value string) {
		k := varKey(name, d)
		if !contains(a.vars[k], value) && len(a.vars[k]) < maxValues {
			a.vars[k] = append(a.vars[k], value)
		}
	}
	// text evaluates a word as one value; ok is false when part of it is not known.
	text := func(t tok, k int) (string, bool) {
		q := t
		q.brace, q.quoted = false, true
		q.refs = append([]ref{}, t.refs...)
		for i, r := range q.refs {
			if len(a.values(t, r, d, depth)) == 0 {
				return "", false
			}
			q.refs[i].quoted = r.quoted || d != PowerShell // PowerShell's list stays one
		}
		if w := a.fillWord(q, d, depth, k); len(w) == 1 {
			return w[0].val, true
		}
		return "", false
	}
	prog := strings.ToLower(words[0].val)
	switch d {
	case POSIX:
		switch prog {
		case "for", "select":
			if len(words) > 3 && words[2].val == "in" {
				for _, t := range words[3:] {
					for _, w := range a.fillWord(t, d, depth, 0) {
						if strings.Contains(w.val, "$") || w.glob {
							forget(words[1].val)
						}
						if !strings.Contains(w.val, "$") {
							set(words[1].val, w.val)
						}
					}
				}
			} else if len(words) > 1 {
				forget(words[1].val)
			}
			return
		case "read", "mapfile", "readarray", "printf", "getopts", "let", "unset", "wait":
			if prog == "printf" && (len(words) < 2 || words[1].val != "-v") {
				return
			}
			for _, t := range words[1:] {
				if isName(t.val) {
					forget(t.val)
				}
			}
			return
		case "source", ".":
			forget("*") // the file can set any variable
			return
		case "alias":
			for _, t := range words[1:] {
				if v, ok := text(t, 0); ok {
					if name, value, ok := strings.Cut(v, "="); ok {
						a.alias(name, value, d)
					}
				}
			}
			return
		case "export", "declare", "typeset", "local", "readonly":
			words = words[1:]
		default:
			for _, t := range words {
				if !isAssign(strings.Replace(t.val, "+=", "=", 1)) {
					return
				}
			}
		}
		for _, t := range words {
			for k := 0; k < maxValues; k++ {
				v, ok := text(t, k)
				if !ok {
					name, _, _ := strings.Cut(t.val, "=")
					forget(strings.TrimSuffix(name, "+"))
					break
				}
				name, value, _ := strings.Cut(v, "=")
				if base, more := strings.CutSuffix(name, "+"); more && isName(base) {
					for _, old := range append([]string{}, a.vars[base]...) {
						set(base, old+value)
					}
				} else if isName(name) {
					set(name, value)
				}
				if len(t.refs) == 0 {
					break
				}
			}
		}
	case PowerShell:
		if n, _, ok := psAssignment(words); ok {
			name := strings.TrimLeft(strings.TrimRight(words[0].val, "=+-*/%? "), "$")
			for k := 0; k < maxValues; k++ {
				v, ok := psText(words[n:], func(t tok) (string, bool) { return text(t, k) })
				if !ok {
					forget(name)
					break
				}
				set(name, v)
			}
			return
		}
		switch prog {
		case "set-alias", "new-alias", "sal", "nal", "set-variable", "new-variable", "sv", "nv":
			var pos []string
			name, value := "", ""
			for i := 1; i < len(words); i++ {
				v, ok := text(words[i], 0)
				if !ok {
					return
				}
				next := ""
				if i+1 < len(words) {
					next, _ = text(words[i+1], 0)
				}
				switch p, _, _ := strings.Cut(strings.ToLower(v), ":"); {
				case len(p) > 1 && strings.HasPrefix("-name", p):
					name, i = next, i+1
				case len(p) > 1 && strings.HasPrefix("-value", p):
					value, i = next, i+1
				case strings.HasPrefix(v, "-"):
				default:
					pos = append(pos, v)
				}
			}
			if name == "" && len(pos) > 0 {
				name, pos = pos[0], pos[1:]
			}
			if value == "" && len(pos) > 0 {
				value = pos[0]
			}
			if strings.Contains(prog, "alias") || prog == "sal" || prog == "nal" {
				a.alias(name, value, d)
			} else {
				set(name, value)
			}
		}
	case Cmd:
		if prog != "set" || len(words) < 2 || strings.HasPrefix(words[1].val, "/") {
			return
		}
		var parts []string
		for _, t := range words[1:] {
			v, ok := text(t, 0)
			if !ok {
				return
			}
			parts = append(parts, v)
		}
		if name, value, ok := strings.Cut(strings.Join(parts, " "), "="); ok && isName(name) {
			set(name, strings.TrimSpace(value))
		}
	}
}

func (a *analysis) alias(name, value string, d Dialect) {
	toks, err := lex(value, d)
	if name == "" || err != nil {
		return
	}
	var ws []string
	for _, t := range toks {
		if t.kind == tWord {
			ws = append(ws, t.val)
		}
	}
	if len(ws) > 0 {
		a.aliases[strings.ToLower(name)] = ws
	}
}

// psText is the value of a PowerShell expression of literals: one word, several joined with "+", or a list, whose
// values listSep parts.
func psText(words []tok, text func(tok) (string, bool)) (string, bool) {
	b, open := "", true
	for _, w := range words {
		if w.val == "+" && !w.quoted && !open {
			open = true
			continue
		}
		v, ok := text(w)
		if !ok || !open && !strings.HasSuffix(b, listSep) && !strings.HasPrefix(v, listSep) {
			return "", false
		}
		b += v
		open = false
	}
	return b, len(words) > 0 && !open
}

// output is what a substitution prints when the guard can tell without running it: echo and printf, a here-document
// through cat, the lookups that name a program (which, command -v, Get-Command) and the folder, and the current
// branch, for which HEAD stands.
func (a *analysis) output(text string, d Dialect, depth int) (string, bool) {
	if depth > maxDepth || len(text) > 1<<16 {
		return "", false
	}
	if a.steps++; a.steps > maxSteps {
		return "", false
	}
	if d == PowerShell {
		text = strings.ReplaceAll(text, "'+'", "' + '") // 'r'+'m' is an expression, not one word
		text = strings.ReplaceAll(text, `"+"`, `" + "`)
	}
	toks, err := lex(text, d)
	if err != nil {
		return "", false
	}
	var words []tok
	body := ""
	for i := 0; i < len(toks); i++ {
		switch t := toks[i]; t.kind {
		case tSep:
			if t.val != "\n" {
				return "", false
			}
		case tRedir:
			i++
			switch {
			case i >= len(toks):
				return "", false
			case t.body != "":
				body = t.body
			case !nullDevice(toks[i].val) && !isDigits(toks[i].val):
				return "", false
			}
		default:
			words = append(words, t)
		}
	}
	if len(words) == 0 {
		return "", false
	}
	filled, known := a.fill(words, nil, d, depth+1)
	if !known {
		return "", false
	}
	if len(filled) > 0 {
		words = filled[len(filled)-1][0]
	}
	if len(words) == 0 {
		return "", false
	}
	if d == PowerShell && psExpression(words[0]) {
		return psText(words, func(t tok) (string, bool) { return t.val, len(t.subs) == 0 || !strings.Contains(t.val, "$()") })
	}
	prog := normProgram(words[0].val, d)
	args := make([]string, 0, len(words))
	var pos []string
	for _, w := range words[1:] {
		args = append(args, w.val)
		if !strings.HasPrefix(w.val, "-") {
			pos = append(pos, w.val)
		}
	}
	last := ""
	if len(pos) > 0 {
		last = pos[len(pos)-1]
	}
	switch prog {
	case "echo", "printf", "write-output":
		if d == POSIX {
			return strings.TrimRight(printed(prog, args), "\n"), true
		}
		return strings.Join(args, " "), true
	case "cat":
		return body, body != "" && len(args) == 0
	case "pwd", "get-location":
		return ".", true
	case "get-childitem", "get-item":
		files := append(psParam(args, "path literalpath"), psOperands(args)...)
		return strings.Join(files, listSep), len(files) > 0
	case "which", "whereis", "where", "get-command", "gcm", "readlink", "realpath", "resolve-path", "greadlink", "grealpath":
		return last, last != ""
	case "command", "type":
		return last, last != "" && len(args) > 1
	case "find", "fd":
		return findSensitive(args)
	case "basename":
		if len(pos) > 0 {
			return path.Base(pos[0]), true
		}
	case "dirname":
		if len(pos) > 0 {
			return path.Dir(pos[0]), true
		}
	case "git":
		if len(args) == 3 && args[0] == "rev-parse" && args[1] == "--git-path" {
			return path.Join(a.root, ".git", args[2]), true
		}
		switch strings.Join(args, " ") {
		case "rev-parse --show-toplevel":
			return a.root, a.root != ""
		case "rev-parse --git-dir", "rev-parse --git-common-dir", "rev-parse --absolute-git-dir":
			return path.Join(a.root, ".git"), true
		case "branch --show-current", "rev-parse --abbrev-ref HEAD", "symbolic-ref --short HEAD", "symbolic-ref HEAD":
			return "HEAD", true
		}
	}
	return "", false
}

// expandBraces is a word after bash's brace expansion: "a{b,c}" is "ab" and "ac". Without a brace expansion it is the
// word itself.
func expandBraces(s string) []string {
	for i := 0; i < len(s); i++ {
		if s[i] != '{' || i > 0 && s[i-1] == '$' {
			continue
		}
		end, parts := braceParts(s, i)
		if len(parts) == 0 {
			continue // "{x}" stays as it is; a later brace may still expand
		}
		var out []string
		rests := expandBraces(s[end+1:])
		for _, p := range parts {
			for _, in := range expandBraces(p) {
				for _, rest := range rests {
					if len(out) >= 64 {
						return out
					}
					out = append(out, s[:i]+in+rest)
				}
			}
		}
		return out
	}
	return []string{s}
}

// braceParts returns the end of the brace expression at i and the words it stands for, none when it is no expansion.
func braceParts(s string, i int) (end int, parts []string) {
	depth, start := 0, i+1
	for j := i; j < len(s); j++ {
		switch s[j] {
		case '{':
			depth++
		case ',':
			if depth == 1 {
				parts, start = append(parts, s[start:j]), j+1
			}
		case '}':
			if depth--; depth > 0 {
				continue
			}
			if len(parts) > 0 {
				return j, append(parts, s[start:j])
			}
			return j, braceRange(s[i+1 : j])
		}
	}
	return 0, nil
}

// braceRange is the sequence a "{a..c}" or "{1..3}" stands for, when it is short.
func braceRange(s string) []string {
	from, to, ok := strings.Cut(s, "..")
	if !ok || from == "" || to == "" {
		return nil
	}
	x, xerr := strconv.Atoi(from)
	y, yerr := strconv.Atoi(to)
	format := func(n int) string { return strconv.Itoa(n) }
	if xerr != nil || yerr != nil {
		if len(from) != 1 || len(to) != 1 {
			return nil
		}
		x, y = int(from[0]), int(to[0])
		format = func(n int) string { return string(rune(n)) }
	}
	step := 1
	if y < x {
		step = -1
	}
	var out []string
	for n := x; len(out) < 32; n += step {
		out = append(out, format(n))
		if n == y {
			return out
		}
	}
	return nil
}
