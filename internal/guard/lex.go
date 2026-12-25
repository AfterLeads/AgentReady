package guard

import (
	"errors"
	"strings"
)

// Dialect is the shell language of a command.
type Dialect string

// Dialects.
const (
	POSIX      Dialect = "posix"
	PowerShell Dialect = "powershell"
	Cmd        Dialect = "cmd"
)

// errUnparsable is returned for a command the analyzer cannot read with confidence; the guard denies it.
var errUnparsable = errors.New("unparsable")

type tokKind int

const (
	tWord tokKind = iota
	tSep
	tRedir
)

// tok is one lexical token. A word keeps its unquoted value and the inner text of every substitution it contains
// ($(…), `…`, <(…), and in PowerShell (…), @(…) and {…}); whole is set when the word is nothing but one substitution.
type tok struct {
	kind  tokKind
	val   string
	subs  []string
	whole bool
	// quoted is set when the word is nothing but one quoted string: in PowerShell a value, never a command.
	quoted bool
	lit    bool   // some part of the word is quoted or escaped
	refs   []ref  // what the shell fills in inside the word
	brace  bool   // an unquoted "{" in a POSIX word, which the shell may expand to several words
	glob   bool   // an unquoted "*", "?" or "[" in a POSIX word
	proc   bool   // a process substitution (<(…) or >(…)): the word names a file with the command's output
	call   bool   // PowerShell's "&" stands in front of the word, so it is run whatever it is
	body   string // here-document body, on a "<<" redirection; its refs and subs are those of the body
}

// listSep stands in a PowerShell word for a comma outside quotes, which makes the word a list of values.
const listSep = "\x1f"

// ref is one place in a word that the shell fills in when the command runs: a variable, or the substitution subs[sub].
type ref struct {
	at, end int    // where it stands in the word's value
	name    string // the variable's name; "" for a substitution or an expansion the guard does not follow
	other   string // the default of ${name:-other}
	sub     int    // the substitution's index, or -1
	open    rune   // what opens the substitution: '$' or '(' (its output or value), '{' (a script block), '<' (a file)
	quoted  bool   // inside double quotes: its value stays one word
}

// psAssignHead is the target of a PowerShell assignment with its operator but the "=": $a, $env:NAME, $a.b, $a[0],
// ${a b}, then optionally + - * / % or ??.
var psAssignHead = newPattern(`^\$[A-Za-z_{][\w:{}.\[\]]*([-+*/%]|\?\?)?$`)

type lexer struct {
	s       []rune
	i       int
	d       Dialect
	out     []tok
	pending []int // indexes of "<<" redirections whose body starts after the next newline
	call    bool  // PowerShell's "&" was just read
	scan    *scanner
}

// lex splits a command into words, separators and redirections, honouring the dialect's quoting.
func lex(text string, d Dialect) ([]tok, error) {
	l := &lexer{s: []rune(text), d: d}
	if err := l.run(); err != nil {
		return nil, err
	}
	return l.out, nil
}

func (l *lexer) peek(k int) rune {
	if l.i+k < len(l.s) {
		return l.s[l.i+k]
	}
	return 0
}

// join takes line continuations (a backslash and a newline, which a POSIX shell drops wherever they stand outside
// single quotes) out of the operator at the cursor (n characters at most) or, for n = 2, out of a "$" and the
// character after it, by moving those characters to the right and the cursor with them.
func (l *lexer) join(n int) {
	if l.d != POSIX {
		return
	}
	var keep [4]rune
	k, cut := 0, false
	j := l.i
	for ; j < len(l.s) && k < n; j++ {
		if l.s[j] == '\\' {
			if j+1 >= len(l.s) || l.s[j+1] != '\n' {
				break
			}
			j++
			cut = true
			continue
		}
		if k > 0 && n > 2 && !strings.ContainsRune("&|;<>-(", l.s[j]) {
			break // the operator ends here
		}
		keep[k] = l.s[j]
		k++
	}
	if cut {
		l.i = j - k
		copy(l.s[l.i:], keep[:k])
	}
}

// continued reports whether the line goes on after the cursor's character: "\" in POSIX shell, "^" in cmd.exe.
func (l *lexer) continued() bool {
	return l.peek(1) == '\n' && (l.d == POSIX && l.peek(0) == '\\' || l.d == Cmd && l.peek(0) == '^')
}

func (l *lexer) emitSep(v string) {
	l.out = append(l.out, tok{kind: tSep, val: v})
}

func (l *lexer) run() error {
	for l.i < len(l.s) {
		if strings.ContainsRune("&|;<>", l.s[l.i]) {
			l.join(4)
		}
		c := l.s[l.i]
		switch {
		case c == '\n':
			l.emitSep("\n")
			l.i++
			if err := l.heredocs(); err != nil {
				return err
			}
		case c == ' ' || c == '\t' || c == '\r':
			l.i++
		case l.continued() || c == '`' && l.d == PowerShell && l.peek(1) == '\n':
			l.i += 2 // line continuation
		case c == '<' && l.d == PowerShell && l.peek(1) == '#':
			// A block comment <# … #>: what follows it on the line still runs.
			if l.i = l.after("#>", l.i+2); l.i < 0 {
				return errUnparsable
			}
		case c == '#' && l.d != Cmd:
			for l.i < len(l.s) && l.s[l.i] != '\n' {
				l.i++
			}
		case l.d == Cmd && (c == 'r' || c == 'R') && l.atRem():
			for l.i < len(l.s) && l.s[l.i] != '\n' {
				l.i++
			}
		default:
			if op := l.sepOp(); op != "" {
				l.emitSep(op)
				continue
			}
			if op := l.redirOp(""); op != "" {
				if err := l.redirect(op); err != nil {
					return err
				}
				continue
			}
			if c == '&' && l.d == PowerShell { // the call operator
				l.i++
				l.call = true
				continue
			}
			start := l.i
			w, err := l.word()
			if err != nil {
				return err
			}
			if l.i == start {
				return errUnparsable // nothing the lexer knows starts here; never loop on it
			}
			// A word of digits directly followed by a redirection is a file descriptor ("2>").
			if l.d == POSIX && isDigits(w.val) && len(w.subs) == 0 && l.i < len(l.s) && (l.s[l.i] == '>' || l.s[l.i] == '<') {
				if op := l.redirOp(w.val); op != "" {
					if err := l.redirect(op); err != nil {
						return err
					}
					continue
				}
			}
			w.call, l.call = l.call, false
			l.out = append(l.out, w)
		}
	}
	if len(l.pending) > 0 {
		return errUnparsable // a here-document without its body
	}
	return nil
}

// redirChar reports whether c starts a redirection that ends the current word.
func (l *lexer) redirChar(c rune) bool {
	switch c {
	case '>':
		return l.d != POSIX || l.peek(1) != '(' // ">(" is a process substitution, part of the word
	case '&':
		return l.d == POSIX && l.peek(1) == '>'
	case '<':
		return l.d == Cmd || l.d == POSIX && l.peek(1) != '('
	}
	return false
}

// sepChar reports whether c starts a command separator in the dialect.
func (l *lexer) sepChar(c rune) bool {
	switch l.d {
	case PowerShell:
		return c == ';' || c == '|' || (c == '&' && l.peek(1) == '&')
	case Cmd:
		return c == '&' || c == '|' || c == '(' || c == ')'
	}
	return c == ';' || c == '|' || c == '(' || c == ')' || (c == '&' && l.peek(1) != '>')
}

func (l *lexer) atRem() bool {
	if l.i+3 > len(l.s) || !strings.EqualFold(string(l.s[l.i:l.i+3]), "rem") {
		return false
	}
	if l.i > 0 && !isSpace(l.s[l.i-1]) && l.s[l.i-1] != '&' && l.s[l.i-1] != '\n' {
		return false
	}
	return l.i+3 == len(l.s) || isSpace(l.s[l.i+3])
}

// sepOp reads a command separator at the cursor.
func (l *lexer) sepOp() string {
	c, n := l.s[l.i], l.peek(1)
	take := func(s string) string { l.i += len([]rune(s)); return s }
	switch c {
	case ';':
		if n == ';' {
			return take(";;")
		}
		return take(";")
	case '&':
		if n == '&' {
			return take("&&")
		}
		if l.d == PowerShell || n == '>' {
			return ""
		}
		return take("&")
	case '|':
		if n == '|' {
			return take("||")
		}
		if n == '&' && l.d == POSIX {
			return take("|&")
		}
		return take("|")
	case '(', ')':
		if l.d == PowerShell {
			return ""
		}
		return take(string(c))
	}
	return ""
}

// redirOp reads a redirection operator at the cursor; fd is a file-descriptor prefix already read.
func (l *lexer) redirOp(fd string) string {
	rest := string(l.s[l.i:min(l.i+4, len(l.s))])
	ops := []string{"&>>", "&>", ">>", ">|", ">&", ">", "<<<", "<<-", "<<", "<&", "<"}
	if l.d == PowerShell {
		ops = []string{"*>>", "*>", ">>", ">", "<"}
		if strings.HasPrefix(rest, "<") {
			return "" // PowerShell has no input redirection; "<" is an error there and harmless here
		}
	}
	if l.d == Cmd {
		ops = []string{">>", ">&", ">", "<&", "<"}
	}
	for _, op := range ops {
		if strings.HasPrefix(rest, op) {
			if (op == "<" || op == ">") && l.d == POSIX && l.peek(1) == '(' {
				return "" // process substitution
			}
			l.i += len(op)
			return fd + op
		}
	}
	return ""
}

func (l *lexer) redirect(op string) error {
	for l.i < len(l.s) && (l.s[l.i] == ' ' || l.s[l.i] == '\t') {
		l.i++
	}
	if l.i >= len(l.s) || l.s[l.i] == '\n' {
		return errUnparsable
	}
	w, err := l.word()
	if err != nil {
		return err
	}
	l.out = append(l.out, tok{kind: tRedir, val: op}, w)
	if strings.HasSuffix(op, "<<") && !strings.HasSuffix(op, "<<<") || strings.HasSuffix(op, "<<-") { // "<<<" takes its word
		l.pending = append(l.pending, len(l.out)-2)
	}
	return nil
}

// heredocs reads the bodies of the here-documents opened on the line just ended. The shell fills in the variables and
// substitutions of a body whose delimiter has no quotes, as in a double-quoted string.
func (l *lexer) heredocs() error {
	for _, at := range l.pending {
		word := l.out[at+1]
		delim := word.val
		if len(word.subs) > 0 {
			return errUnparsable // the shell takes the delimiter as it is written
		}
		strip := strings.HasSuffix(l.out[at].val, "<<-")
		var body []string
		found := false
		for l.i < len(l.s) {
			end := l.i
			for end < len(l.s) && l.s[end] != '\n' {
				end++
			}
			line := string(l.s[l.i:end])
			last := end == len(l.s)
			l.i = min(end+1, len(l.s))
			if strip {
				line = strings.TrimLeft(line, "\t")
			}
			if line == delim || last && strings.TrimRight(line, " \t") == delim { // the last line of a substitution: "EOF )"
				found = true
				break
			}
			body = append(body, line)
		}
		if !found {
			return errUnparsable
		}
		op := &l.out[at]
		op.body = strings.Join(body, "\n")
		if !word.lit && strings.ContainsAny(op.body, "$`\\") {
			t, err := expansions(op.body, l.d)
			if err != nil {
				return err
			}
			op.body, op.refs, op.subs = t.val, t.refs, t.subs
		}
	}
	l.pending = nil
	return nil
}

// expansions reads text that the shell expands as in double quotes while a quote in it is an ordinary character: a
// here-document's body, or the inside of a "${…}".
func expansions(text string, d Dialect) (tok, error) {
	l := &lexer{s: []rune(text), d: d}
	var b strings.Builder
	t := tok{kind: tWord, quoted: true}
	if err := l.dquote(&b, &t, false); err != nil {
		return t, err
	}
	t.val = b.String()
	return t, nil
}

// word reads one word, unquoting it and collecting the substitutions inside it.
func (l *lexer) word() (tok, error) {
	var b strings.Builder
	t := tok{kind: tWord}
	parts := 0
	subOnly := true
	quoted := false
loop:
	for l.i < len(l.s) {
		if l.continued() {
			l.i += 2
			continue
		}
		switch l.s[l.i] {
		case '&', '|', ';', '<', '>':
			l.join(4)
		case '$':
			l.join(2)
		}
		c := l.s[l.i]
		if isSpace(c) || c == '\n' {
			break
		}
		if l.d == PowerShell && c == '<' && l.peek(1) == '#' {
			return t, errUnparsable // a block comment inside a word: where it ends the word is not certain
		}
		if l.d == PowerShell && c == '=' && psAssignHead.MatchString(b.String()) {
			// "$a=value": the assignment ends the target; the value is a word of its own, as PowerShell reads it.
			b.WriteRune(c)
			l.i++
			parts++
			subOnly = false
			break loop
		}
		if l.sepChar(c) {
			break
		}
		if l.redirChar(c) {
			break
		}
		parts++
		switch {
		case l.d == PowerShell && c == '@' && l.hereString() > 0:
			subOnly, quoted, t.lit = false, parts == 1, true
			start, end := l.hereString(), l.after("\n"+string(l.s[l.i+1])+"@", l.i+2)
			if end < 0 {
				return t, errUnparsable
			}
			text := string(l.s[start:max(start, end-3)])
			if l.s[l.i+1] == '"' {
				in, err := expansions(text, l.d)
				if err != nil {
					return t, err
				}
				for _, r := range in.refs {
					r.at, r.end = r.at+b.Len(), r.end+b.Len()
					if r.sub >= 0 {
						r.sub += len(t.subs)
					}
					t.refs = append(t.refs, r)
				}
				t.subs = append(t.subs, in.subs...)
				text = in.val
			}
			b.WriteString(text)
			l.i = end
		case c == '\'' && l.d != Cmd:
			subOnly, quoted, t.lit = false, parts == 1, true
			end := l.find('\'', l.i+1)
			if end < 0 {
				return t, errUnparsable
			}
			b.WriteString(string(l.s[l.i+1 : end]))
			l.i = end + 1
			if l.d == PowerShell && l.i < len(l.s) && l.s[l.i] == '\'' { // '' inside a PowerShell literal
				b.WriteRune('\'')
			}
		case c == '"', c == '$' && l.d == POSIX && l.peek(1) == '"': // $"…" is translated text
			if c == '$' {
				l.i++
			}
			l.i++
			subOnly, quoted, t.lit = false, parts == 1, true
			if err := l.dquote(&b, &t, true); err != nil {
				return t, err
			}
		case c == '$' && l.d == POSIX && l.peek(1) == '\'':
			subOnly, t.lit = false, true
			end := l.i + 2
			for end < len(l.s) && l.s[end] != '\'' {
				if l.s[end] == '\\' {
					end++
				}
				end++
			}
			if end >= len(l.s) {
				return t, errUnparsable
			}
			b.WriteString(ansiC(l.s[l.i+2 : end]))
			l.i = end + 1
		case c == '$' && l.d == POSIX && l.peek(1) == '(':
			whole, err := l.substitution(&b, &t, false)
			if err != nil {
				return t, err
			}
			subOnly = subOnly && whole
		case (c == '$' || c == '@') && l.peek(1) == '(' && l.d == PowerShell:
			inner, err := l.balanced(l.i+2, '(', ')')
			if err != nil {
				return t, err
			}
			t.addSub(&b, inner, '$', false)
		case (c == '<' || c == '>') && l.d == POSIX && l.peek(1) == '(':
			inner, err := l.balanced(l.i+2, '(', ')')
			if err != nil {
				return t, err
			}
			t.addSub(&b, inner, '<', false)
			t.proc = true
		case (c == '(' || c == '{') && l.d == PowerShell:
			closer := ')'
			if c == '{' {
				closer = '}'
			}
			inner, err := l.balanced(l.i+1, c, closer)
			if err != nil {
				return t, err
			}
			t.addSub(&b, inner, c, false)
		case c == '`' && l.d == POSIX:
			inner, err := l.backtick(false)
			if err != nil {
				return t, err
			}
			t.addSub(&b, inner, '$', false)
		case c == '$' && l.peek(1) == '{' && l.d != Cmd:
			subOnly = false
			if err := l.expansion(&b, &t, false); err != nil {
				return t, err
			}
		case c == '\\' && l.d == POSIX:
			subOnly, t.lit = false, true
			if l.i+1 < len(l.s) {
				b.WriteRune(l.s[l.i+1])
			}
			l.i += 2
		case c == '`' && l.d == PowerShell:
			subOnly = false
			if l.i+1 < len(l.s) {
				b.WriteRune(l.s[l.i+1])
			}
			l.i += 2
		case c == '^' && l.d == Cmd:
			subOnly = false
			if l.i+1 < len(l.s) {
				b.WriteRune(l.s[l.i+1])
			}
			l.i += 2
		default:
			subOnly = false
			if v, end := l.variable(parts == 1); v != "" {
				t.addVar(&b, v, false)
				l.i = end
				continue
			}
			switch {
			case l.d == POSIX:
				t.brace = t.brace || c == '{'
				t.glob = t.glob || c == '*' || c == '?' || c == '['
			case l.d == PowerShell && c == ',':
				c = []rune(listSep)[0]
			}
			b.WriteRune(c)
			l.i++
		}
	}
	t.val = b.String()
	t.whole = subOnly && len(t.subs) == 1 && parts == 1
	t.quoted = quoted && parts == 1
	return t, nil
}

// dquote reads the inside of a double-quoted string and its closing quote; with closed unset it reads to the end of the
// text, where a quote is an ordinary character.
func (l *lexer) dquote(b *strings.Builder, t *tok, closed bool) error {
	for l.i < len(l.s) {
		if l.d == POSIX && l.continued() {
			l.i += 2
			continue
		}
		if l.s[l.i] == '$' {
			l.join(2)
		}
		c := l.s[l.i]
		switch {
		case c == '"' && closed:
			if l.d == PowerShell && l.peek(1) == '"' {
				b.WriteRune('"')
				l.i += 2
				continue
			}
			l.i++
			return nil
		case c == '\\' && l.d == POSIX && l.peek(1) != 0 && (strings.ContainsRune("$`\\", l.peek(1)) || l.peek(1) == '"' && closed):
			b.WriteRune(l.peek(1))
			l.i += 2
		case c == '`' && l.d == PowerShell && l.peek(1) != 0:
			b.WriteRune(l.peek(1))
			l.i += 2
		case c == '$' && l.peek(1) == '(' && l.d == POSIX:
			if _, err := l.substitution(b, t, true); err != nil {
				return err
			}
		case c == '$' && l.peek(1) == '(' && l.d == PowerShell:
			inner, err := l.balanced(l.i+2, '(', ')')
			if err != nil {
				return err
			}
			t.addSub(b, inner, '$', true)
		case c == '`' && l.d == POSIX:
			inner, err := l.backtick(closed)
			if err != nil {
				return err
			}
			t.addSub(b, inner, '$', true)
		case c == '$' && l.d != Cmd && l.peek(1) == '{':
			if err := l.expansion(b, t, true); err != nil {
				return err
			}
		default:
			if v, end := l.variable(false); v != "" {
				t.addVar(b, v, true)
				l.i = end
				continue
			}
			b.WriteRune(c)
			l.i++
		}
	}
	if closed {
		return errUnparsable
	}
	return nil
}

// scanner returns the reader that finds the ends of nested text; it is kept, so that the whole text has one budget.
func (l *lexer) scanner() *scanner {
	if l.scan == nil {
		l.scan = newScanner(l.s)
	}
	return l.scan
}

// substitution reads a "$(…)" or an arithmetic "$((…))" at the cursor; whole is false for arithmetic, which runs
// nothing but the substitutions inside it.
func (l *lexer) substitution(b *strings.Builder, t *tok, quoted bool) (whole bool, err error) {
	if l.peek(2) == '(' {
		if end := l.scanner().arith(l.i + 3); end > 0 {
			text := string(l.s[l.i:end])
			in, err := expansions(string(l.s[l.i+3:end-2]), l.d)
			if err != nil {
				return false, err
			}
			l.i = end
			t.addVar(b, text, quoted)
			t.subs = append(t.subs, in.subs...)
			return false, nil
		}
	}
	inner, err := l.balanced(l.i+2, '(', ')')
	if err == nil {
		t.addSub(b, inner, '$', quoted)
	}
	return true, err
}

// backtick reads a "`…`" at the cursor and returns its commands, from which the shell takes the backslashes in front of
// "`", "\" and "$" (and of a quote inside double quotes).
func (l *lexer) backtick(quoted bool) (string, error) {
	end := l.scanner().backtick(l.i + 1)
	if end < 0 {
		return "", errUnparsable
	}
	inner := l.s[l.i+1 : end-1]
	l.i = end
	var b strings.Builder
	for i := 0; i < len(inner); i++ {
		if inner[i] == '\\' && i+1 < len(inner) && (strings.ContainsRune("`\\$", inner[i+1]) || quoted && inner[i+1] == '"') {
			i++
		}
		b.WriteRune(inner[i])
	}
	return b.String(), nil
}

// expansion reads a "${…}" at the cursor. A substitution inside it ("${x:-$(rm y)}") runs like any other.
func (l *lexer) expansion(b *strings.Builder, t *tok, quoted bool) error {
	start := l.i
	if l.d == PowerShell { // ${env:NAME} and ${a b}: a variable whose name may hold any character
		end := l.find('}', start+2)
		if end < 0 {
			return errUnparsable
		}
		name := strings.Map(func(r rune) rune {
			if nameRune(r, true) || r == ':' {
				return r
			}
			return '_'
		}, string(l.s[start+2:end]))
		l.i = end + 1
		t.addVar(b, "$"+name, quoted)
		return nil
	}
	end := l.scanner().brace(start+2, quoted)
	if end < 0 { // a quote that closes nothing, such as ${x%'}: up to the first brace
		if end = l.find('}', start+2) + 1; end == 0 {
			return errUnparsable
		}
	}
	inner := string(l.s[start+2 : end-1])
	l.i = end
	t.addVar(b, strings.ReplaceAll(string(l.s[start:end]), "\\\n", ""), quoted)
	if strings.Contains(inner, "$(") || strings.Contains(inner, "$\\\n") || strings.Contains(inner, "`") {
		in, err := expansions(inner, l.d)
		if err != nil {
			return err
		}
		t.subs = append(t.subs, in.subs...)
	}
	return nil
}

// addSub records a substitution; "$()" stands for its output in the word.
func (t *tok) addSub(b *strings.Builder, text string, open rune, quoted bool) {
	t.refs = append(t.refs, ref{at: b.Len(), end: b.Len() + len("$()"), sub: len(t.subs), open: open, quoted: quoted})
	t.subs = append(t.subs, text)
	b.WriteString("$()")
}

// addVar records a variable, which stays in the word as it is written.
func (t *tok) addVar(b *strings.Builder, text string, quoted bool) {
	name := strings.Trim(text, "${}%!")
	other := ""
	if strings.HasPrefix(text, "${") {
		for _, op := range []string{":-", "-", ":=", "="} {
			if n, o, ok := strings.Cut(name, op); ok && isName(n) {
				name, other = n, o
				break
			}
		}
		if !isName(name) && !isDigits(name) {
			name = "" // ${x//a/b}, ${!x} and the like: not followed
		}
	} else if strings.HasPrefix(text, "$((") {
		name = "" // a number the guard does not compute
	}
	t.refs = append(t.refs, ref{at: b.Len(), end: b.Len() + len(text), name: name, other: other, sub: -1, quoted: quoted})
	b.WriteString(text)
}

// variable returns the plain variable at the cursor as it is written ("$x", "$env:X", "%X%", "!X!") and the place after
// it, or "". first is set at the start of a word, where PowerShell's "@x" gives a command the values of $x.
func (l *lexer) variable(first bool) (string, int) {
	c := l.s[l.i]
	if l.d == Cmd {
		if c != '%' && c != '!' {
			return "", 0
		}
		end := l.i + 1
		for end < len(l.s) && nameRune(l.s[end], end > l.i+1) {
			end++
		}
		if end == l.i+1 || end >= len(l.s) || l.s[end] != c {
			return "", 0
		}
		return string(l.s[l.i : end+1]), end + 1
	}
	splat := l.d == PowerShell && c == '@' && first
	if c != '$' && !splat {
		return "", 0
	}
	if l.d == POSIX && l.peek(1) != 0 && strings.ContainsRune("@*#?$!-0123456789", l.peek(1)) {
		return string(l.s[l.i : l.i+2]), l.i + 2
	}
	name := []rune{'$'}
	end := l.i + 1
	for end < len(l.s) {
		if l.d == POSIX && l.s[end] == '\\' && end+1 < len(l.s) && l.s[end+1] == '\n' {
			end += 2
			continue
		}
		if !nameRune(l.s[end], len(name) > 1) {
			break
		}
		name = append(name, l.s[end])
		end++
	}
	if len(name) == 1 {
		return "", 0
	}
	if splat && end < len(l.s) && !isSpace(l.s[end]) && !strings.ContainsRune("\n;|&", l.s[end]) {
		return "", 0
	}
	if l.d == PowerShell && end+1 < len(l.s) && l.s[end] == ':' && nameRune(l.s[end+1], false) { // $env:NAME, $script:x
		for name, end = append(name, ':'), end+1; end < len(l.s) && nameRune(l.s[end], true); end++ {
			name = append(name, l.s[end])
		}
	}
	return string(name), end
}

func isName(s string) bool {
	for i, r := range s {
		if !nameRune(r, i > 0) {
			return false
		}
	}
	return s != ""
}

// balanced returns the text from start to the closer that balances the opener before start, skipping quoted text,
// comments and here-documents, and moves the cursor past the closer.
func (l *lexer) balanced(start int, open, closer rune) (string, error) {
	if l.d == POSIX {
		end := l.scanner().sub(start)
		if end < 0 {
			return "", errUnparsable
		}
		l.i = end
		return string(l.s[start : end-1]), nil
	}
	depth := 1
	for j := start; j < len(l.s); j++ {
		switch c := l.s[j]; {
		case c == '`':
			j++
		case c == '@' && j+1 < len(l.s) && l.hereStringAt(j) > 0:
			k := l.after("\n"+string(l.s[j+1])+"@", j+2)
			if k < 0 {
				return "", errUnparsable
			}
			j = k - 1
		case c == '<' && j+1 < len(l.s) && l.s[j+1] == '#':
			k := l.after("#>", j+2)
			if k < 0 {
				return "", errUnparsable
			}
			j = k - 1
		case c == '#' && (j == start || isSpace(l.s[j-1]) || strings.ContainsRune("\n;|&({", l.s[j-1])):
			for j+1 < len(l.s) && l.s[j+1] != '\n' {
				j++
			}
		case c == '\'':
			k := l.find('\'', j+1)
			if k < 0 {
				return "", errUnparsable
			}
			j = k
		case c == '"':
			k := j + 1
			for k < len(l.s) && l.s[k] != '"' {
				if l.s[k] == '`' {
					k++
				}
				k++
			}
			if k >= len(l.s) {
				return "", errUnparsable
			}
			j = k
		case c == open:
			depth++
		case c == closer:
			depth--
			if depth == 0 {
				l.i = j + 1
				return string(l.s[start:j]), nil
			}
		}
	}
	return "", errUnparsable
}

// hereString returns where the text of a PowerShell here-string (@'…'@ or @"…"@) at the cursor starts, or 0.
func (l *lexer) hereString() int { return l.hereStringAt(l.i) }

func (l *lexer) hereStringAt(i int) int {
	if i+2 >= len(l.s) || l.s[i] != '@' || l.s[i+1] != '\'' && l.s[i+1] != '"' {
		return 0
	}
	for i += 2; i < len(l.s) && isSpace(l.s[i]); i++ {
		continue
	}
	if i < len(l.s) && l.s[i] == '\n' {
		return i + 1
	}
	return 0
}

// after returns the place after the next occurrence of a text from a place on, or -1.
func (l *lexer) after(text string, from int) int {
	t := []rune(text)
search:
	for j := from; j+len(t) <= len(l.s); j++ {
		for k, r := range t {
			if l.s[j+k] != r {
				continue search
			}
		}
		return j + len(t)
	}
	return -1
}

// ansiC is the value of the inside of a $'…' string: bash's backslash escapes decoded, so that $'\x72m' reads as rm.
func ansiC(s []rune) string {
	var b strings.Builder
	digits := func(i, max, base int) (int, int) {
		v, n := 0, 0
		for n < max && i+n < len(s) {
			d := hexDigit(s[i+n])
			if d < 0 || d >= base {
				break
			}
			v = v*base + d
			n++
		}
		return v, n
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteRune(s[i])
			continue
		}
		i++
		switch c := s[i]; c {
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'e', 'E':
			b.WriteByte(0x1b)
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		case 'c':
			if i+1 < len(s) {
				i++
				b.WriteRune(s[i] & 0x1f)
			}
		case 'x', 'u', 'U':
			max := map[rune]int{'x': 2, 'u': 4, 'U': 8}[c]
			v, n := digits(i+1, max, 16)
			if n == 0 {
				b.WriteRune('\\')
				b.WriteRune(c)
				continue
			}
			if c == 'x' {
				b.WriteByte(byte(v))
			} else {
				b.WriteRune(rune(v))
			}
			i += n
		case '0', '1', '2', '3', '4', '5', '6', '7':
			v, n := digits(i, 3, 8)
			b.WriteByte(byte(v))
			i += n - 1
		case '\\', '\'', '"', '?':
			b.WriteRune(c)
		default:
			b.WriteRune('\\')
			b.WriteRune(c)
		}
	}
	return b.String()
}

func hexDigit(r rune) int {
	switch {
	case r >= '0' && r <= '9':
		return int(r - '0')
	case r >= 'a' && r <= 'f':
		return int(r-'a') + 10
	case r >= 'A' && r <= 'F':
		return int(r-'A') + 10
	}
	return -1
}

func (l *lexer) find(r rune, from int) int {
	for j := from; j < len(l.s); j++ {
		if l.s[j] == r {
			return j
		}
	}
	return -1
}

func isSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\r' }

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
