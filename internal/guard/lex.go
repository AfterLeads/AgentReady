package guard

import (
	"errors"
	"regexp"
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
	body   string // here-document body, on a "<<" redirection
}

// psAssignHead is the target of a PowerShell assignment with its operator but the "=": $a, $env:NAME, $a.b, $a[0],
// ${a b}, then optionally + - * / % or ??.
var psAssignHead = regexp.MustCompile(`^\$[A-Za-z_{][\w:{}.\[\]]*([-+*/%]|\?\?)?$`)

type lexer struct {
	s       []rune
	i       int
	d       Dialect
	out     []tok
	pending []int // indexes of "<<" redirections whose body starts after the next newline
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

func (l *lexer) emitSep(v string) {
	l.out = append(l.out, tok{kind: tSep, val: v})
}

func (l *lexer) run() error {
	for l.i < len(l.s) {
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
		case c == '\\' && l.d == POSIX && l.peek(1) == '\n':
			l.i += 2 // line continuation
		case c == '`' && l.d == PowerShell && l.peek(1) == '\n':
			l.i += 2
		case c == '^' && l.d == Cmd && l.peek(1) == '\n':
			l.i += 2
		case c == '<' && l.d == PowerShell && l.peek(1) == '#':
			// A block comment <# … #>: what follows it on the line still runs.
			end := strings.Index(string(l.s[l.i+2:]), "#>")
			if end < 0 {
				return errUnparsable
			}
			l.i += 2 + len([]rune(string(l.s[l.i+2:])[:end])) + 2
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

// heredocs reads the bodies of the here-documents opened on the line just ended.
func (l *lexer) heredocs() error {
	for _, at := range l.pending {
		delim := l.out[at+1].val
		strip := strings.HasSuffix(l.out[at].val, "<<-")
		var body []string
		found := false
		for l.i < len(l.s) {
			end := l.i
			for end < len(l.s) && l.s[end] != '\n' {
				end++
			}
			line := string(l.s[l.i:end])
			l.i = min(end+1, len(l.s))
			check := line
			if strip {
				check = strings.TrimLeft(line, "\t")
			}
			if check == delim {
				found = true
				break
			}
			body = append(body, line)
		}
		if !found {
			return errUnparsable
		}
		l.out[at].body = strings.Join(body, "\n")
	}
	l.pending = nil
	return nil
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
		case c == '\'' && l.d != Cmd:
			subOnly, quoted = false, parts == 1
			end := l.find('\'', l.i+1)
			if end < 0 {
				return t, errUnparsable
			}
			b.WriteString(string(l.s[l.i+1 : end]))
			l.i = end + 1
			if l.d == PowerShell && l.i < len(l.s) && l.s[l.i] == '\'' { // '' inside a PowerShell literal
				b.WriteRune('\'')
			}
		case c == '"':
			subOnly, quoted = false, parts == 1
			if err := l.dquote(&b, &t); err != nil {
				return t, err
			}
		case c == '$' && l.d == POSIX && l.peek(1) == '\'':
			subOnly = false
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
		case (c == '$' && l.peek(1) == '(' && l.d != Cmd) || (c == '@' && l.peek(1) == '(' && l.d == PowerShell):
			inner, err := l.balanced(l.i+2, '(', ')')
			if err != nil {
				return t, err
			}
			t.subs = append(t.subs, inner)
			b.WriteString("$()")
		case (c == '<' || c == '>') && l.d == POSIX && l.peek(1) == '(':
			inner, err := l.balanced(l.i+2, '(', ')')
			if err != nil {
				return t, err
			}
			t.subs = append(t.subs, inner)
			b.WriteString("$()")
		case (c == '(' || c == '{') && l.d == PowerShell:
			closer := ')'
			if c == '{' {
				closer = '}'
			}
			inner, err := l.balanced(l.i+1, c, closer)
			if err != nil {
				return t, err
			}
			t.subs = append(t.subs, inner)
			b.WriteString("$()")
		case c == '`' && l.d == POSIX:
			end := l.find('`', l.i+1)
			if end < 0 {
				return t, errUnparsable
			}
			t.subs = append(t.subs, string(l.s[l.i+1:end]))
			b.WriteString("$()")
			l.i = end + 1
		case c == '$' && l.peek(1) == '{' && l.d == POSIX:
			subOnly = false
			end := l.find('}', l.i+2)
			if end < 0 {
				return t, errUnparsable
			}
			b.WriteString(string(l.s[l.i : end+1]))
			l.i = end + 1
		case c == '\\' && l.d == POSIX:
			subOnly = false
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
			b.WriteRune(c)
			l.i++
		}
	}
	t.val = b.String()
	t.whole = subOnly && len(t.subs) == 1 && parts == 1
	t.quoted = quoted && parts == 1
	return t, nil
}

// dquote reads a double-quoted string at the cursor.
func (l *lexer) dquote(b *strings.Builder, t *tok) error {
	l.i++
	for l.i < len(l.s) {
		c := l.s[l.i]
		switch {
		case c == '"':
			if l.d == PowerShell && l.peek(1) == '"' {
				b.WriteRune('"')
				l.i += 2
				continue
			}
			l.i++
			return nil
		case c == '\\' && l.d == POSIX && strings.ContainsRune("$`\"\\\n", l.peek(1)):
			b.WriteRune(l.peek(1))
			l.i += 2
		case c == '`' && l.d == PowerShell:
			b.WriteRune(l.peek(1))
			l.i += 2
		case c == '$' && l.peek(1) == '(' && l.d != Cmd:
			inner, err := l.balanced(l.i+2, '(', ')')
			if err != nil {
				return err
			}
			t.subs = append(t.subs, inner)
			b.WriteString("$()")
		case c == '`' && l.d == POSIX:
			end := l.find('`', l.i+1)
			if end < 0 {
				return errUnparsable
			}
			t.subs = append(t.subs, string(l.s[l.i+1:end]))
			b.WriteString("$()")
			l.i = end + 1
		default:
			b.WriteRune(c)
			l.i++
		}
	}
	return errUnparsable
}

// balanced returns the text from start to the closer that balances the opener before start, skipping quoted text,
// and moves the cursor past the closer.
func (l *lexer) balanced(start int, open, closer rune) (string, error) {
	depth := 1
	for j := start; j < len(l.s); j++ {
		switch c := l.s[j]; {
		case c == '\\' && l.d == POSIX:
			j++
		case c == '`' && l.d == PowerShell:
			j++
		case c == '\'' && l.d != Cmd:
			k := l.find('\'', j+1)
			if k < 0 {
				return "", errUnparsable
			}
			j = k
		case c == '"':
			k := j + 1
			for k < len(l.s) && l.s[k] != '"' {
				if (l.s[k] == '\\' && l.d == POSIX) || (l.s[k] == '`' && l.d == PowerShell) {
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
