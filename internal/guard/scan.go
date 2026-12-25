package guard

import "strings"

// scanner finds where the quoted texts, substitutions and here-documents of POSIX shell text end, as bash reads them:
// a ")" inside a comment, a here-document's body, a quoted text or a case pattern closes nothing. Every method takes
// the place where the text to skip starts and returns the place after it, or -1 when it does not end or cannot be
// followed.
type scanner struct {
	s     []rune
	depth int
	steps int // what is left of the steps the text is worth, so that nested attempts cannot multiply
}

func newScanner(s []rune) *scanner { return &scanner{s: s, steps: 64*len(s) + 4096} }

// maxNest bounds how deep substitutions may be nested in one word.
const maxNest = 100

// hereDoc is a here-document whose body starts on the next line.
type hereDoc struct {
	delim string
	strip bool // "<<-": tabs in front of the body's lines do not count
}

func (c *scanner) at(i int) rune {
	if i >= 0 && i < len(c.s) {
		return c.s[i]
	}
	return 0
}

// joined reports whether a line continuation, a backslash and a newline, stands at i.
func (c *scanner) joined(i int) bool { return c.at(i) == '\\' && c.at(i+1) == '\n' }

func (c *scanner) enter() bool { c.depth++; return c.depth <= maxNest }

// more reports whether text is left at i, and counts a step.
func (c *scanner) more(i int) bool { c.steps--; return i < len(c.s) && c.steps > 0 }

// plainWords are the reserved words after which another command starts.
var plainWords = set("then", "do", "else", "elif", "if", "while", "until", "time", "coproc", "!", "{", "}", "fi", "done", "esac")

// sub skips the commands of a "$(…)" or "<(…)" from after its "(" to after its ")".
func (c *scanner) sub(i int) int {
	defer func() { c.depth-- }()
	if !c.enter() {
		return -1
	}
	open := []int{0} // for every "(" that is open, the case statements open in it
	var docs []hereDoc
	word, command := true, true // a word can start here, and it would name a command
	inner := func(j int) bool { // the skipped text may hold no newline while a here-document waits for its body
		if j < 0 {
			return false
		}
		for k := i; len(docs) > 0 && k < j; k++ {
			if c.s[k] == '\n' && !c.joined(k-1) {
				return false
			}
		}
		i, word, command = j, false, false
		return true
	}
	for c.more(i) {
		ch := c.s[i]
		if ch == '(' && c.at(i+1) == '(' && command {
			if j := c.arith(i + 2); j > 0 {
				if !inner(j) {
					return -1
				}
				continue
			}
		}
		switch {
		case c.joined(i):
			i += 2
		case ch == '\n':
			if i++; len(docs) > 0 {
				if i = c.bodies(i, docs); i < 0 {
					return -1
				}
				docs = nil
			}
			word, command = true, true
		case isSpace(ch):
			i++
			word = true
		case ch == '#' && word:
			for i < len(c.s) && c.s[i] != '\n' {
				i++
			}
		case ch == '\\':
			i += 2
			word, command = false, false
		case ch == '\'', ch == '"', ch == '`', ch == '$' && c.at(i+1) != 0 && strings.ContainsRune(`({'"`, c.at(i+1)):
			if !inner(c.quoted(i)) {
				return -1
			}
		case ch == '(':
			open = append(open, 0)
			i++
			word, command = true, true
		case ch == ')':
			i++
			if n := len(open) - 1; open[n] > 0 {
				word, command = true, true // the end of a case pattern
			} else if open = open[:n]; n == 0 {
				if len(docs) > 0 {
					return -1
				}
				return i
			} else {
				word, command = true, true // "f() {": a command follows
			}
		case ch == '<' && c.at(i+1) == '<' && c.at(i+2) == '<':
			i += 3
			word, command = true, false
		case ch == '<' && c.at(i+1) == '<':
			d, j := c.hereDoc(i + 2)
			if j < 0 {
				return -1
			}
			docs = append(docs, d)
			i = j
			word = false
		case ch == ';' || ch == '|' || ch == '&' && c.at(i+1) != '>' && (i == 0 || c.s[i-1] != '>' && c.s[i-1] != '<'):
			i++
			word, command = true, true
		case ch == '<' || ch == '>' || ch == '&':
			i++
			word = true
		case word && command:
			j := i
			for j < len(c.s) && !isSpace(c.s[j]) && !strings.ContainsRune("\n;|&()<>\\'\"`$", c.s[j]) {
				j++
			}
			w := string(c.s[i:j])
			n := len(open) - 1
			switch {
			case w == "case":
				open[n]++
			case w == "esac" && open[n] > 0:
				open[n]--
			}
			command = plainWords[w]
			word = false
			i = max(j, i+1)
		default:
			i++
			word, command = false, false
		}
	}
	return -1
}

// quoted skips the quoted text, the substitution or the expansion that starts at i.
func (c *scanner) quoted(i int) int {
	switch c.at(i) {
	case '\'':
		for i++; i < len(c.s); i++ {
			if c.s[i] == '\'' {
				return i + 1
			}
		}
	case '"':
		return c.double(i + 1)
	case '`':
		return c.backtick(i + 1)
	case '$':
		switch c.at(i + 1) {
		case '(':
			if c.at(i+2) == '(' {
				if j := c.arith(i + 3); j > 0 {
					return j
				}
			}
			return c.sub(i + 2)
		case '{':
			return c.brace(i+2, false)
		case '"':
			return c.double(i + 2)
		case '\'':
			for i += 2; i < len(c.s); i++ {
				switch c.s[i] {
				case '\\':
					i++
				case '\'':
					return i + 1
				}
			}
		}
	}
	return -1
}

// double skips the inside of a double-quoted text and its closing quote.
func (c *scanner) double(i int) int {
	defer func() { c.depth-- }()
	if !c.enter() {
		return -1
	}
	for c.more(i) {
		switch ch := c.s[i]; {
		case ch == '"':
			return i + 1
		case ch == '\\':
			i += 2
		case ch == '`', ch == '$' && (c.at(i+1) == '(' || c.at(i+1) == '{'):
			if ch == '$' && c.at(i+1) == '{' {
				i = c.brace(i+2, true)
			} else {
				i = c.quoted(i)
			}
			if i < 0 {
				return -1
			}
		default:
			i++
		}
	}
	return -1
}

func (c *scanner) backtick(i int) int {
	for ; i < len(c.s); i++ {
		switch c.s[i] {
		case '\\':
			i++
		case '`':
			return i + 1
		}
	}
	return -1
}

// brace skips the inside of a "${…}" and its "}"; inside double quotes a single quote is text.
func (c *scanner) brace(i int, quoted bool) int {
	defer func() { c.depth-- }()
	if !c.enter() {
		return -1
	}
	for c.more(i) {
		switch ch := c.s[i]; {
		case ch == '}':
			return i + 1
		case ch == '\\':
			i += 2
		case ch == '"', ch == '`', ch == '\'' && !quoted, ch == '$' && (c.at(i+1) == '(' || c.at(i+1) == '{'):
			if ch == '$' && c.at(i+1) == '{' {
				i = c.brace(i+2, quoted)
			} else {
				i = c.quoted(i)
			}
			if i < 0 {
				return -1
			}
		default:
			i++
		}
	}
	return -1
}

// arith skips the inside of a "((…))" and its "))"; -1 also when the parentheses do not end together, which makes it
// two nested groups of commands.
func (c *scanner) arith(i int) int {
	defer func() { c.depth-- }()
	if !c.enter() {
		return -1
	}
	depth := 0
	for c.more(i) {
		switch ch := c.s[i]; {
		case ch == '\\':
			i += 2
		case ch == '"', ch == '`', ch == '$' && (c.at(i+1) == '(' || c.at(i+1) == '{'):
			if i = c.quoted(i); i < 0 {
				return -1
			}
		case ch == '(':
			depth++
			i++
		case ch == ')':
			if i++; depth == 0 {
				if c.at(i) == ')' {
					return i + 1
				}
				return -1
			}
			depth--
		case ch == '\n' || ch == ';':
			return -1 // commands, for all the guard can tell
		default:
			i++
		}
	}
	return -1
}

// hereDoc reads what follows a "<<": the "-" and the delimiter, without its quotes.
func (c *scanner) hereDoc(i int) (hereDoc, int) {
	var d hereDoc
	if c.at(i) == '-' {
		d.strip = true
		i++
	}
	for i < len(c.s) && (c.s[i] == ' ' || c.s[i] == '\t' || c.joined(i)) {
		if c.joined(i) {
			i++
		}
		i++
	}
	var b strings.Builder
	from := i
	for i < len(c.s) {
		switch ch := c.s[i]; {
		case ch == '\'' || ch == '"':
			j := i + 1
			for j < len(c.s) && c.s[j] != ch {
				if ch == '"' && c.s[j] == '\\' {
					return d, -1
				}
				b.WriteRune(c.s[j])
				j++
			}
			i = j + 1
		case c.joined(i):
			i += 2
		case ch == '\\':
			b.WriteRune(c.at(i + 1))
			i += 2
		case ch == '$' || ch == '`':
			return d, -1 // the shell takes it as it is written; nobody writes one
		case isSpace(ch) || strings.ContainsRune("\n;|&()<>", ch):
			d.delim = b.String()
			if i == from {
				return d, -1
			}
			return d, i
		default:
			b.WriteRune(ch)
			i++
		}
	}
	return d, -1
}

// bodies skips the bodies of here-documents inside a substitution, which start at i. Bash also ends one at a line
// that starts with its delimiter and holds a ")" ("EOF)"): what follows the delimiter is a command again. Where only
// bash 5.2 reads a line so, the text means different things to different shells, and the scan gives up.
func (c *scanner) bodies(i int, docs []hereDoc) int {
	for n, d := range docs {
		for {
			if i >= len(c.s) {
				return -1
			}
			end := i
			for end < len(c.s) && c.s[end] != '\n' {
				end++
			}
			from := i
			for d.strip && from < end && c.s[from] == '\t' {
				from++
			}
			line := string(c.s[from:end])
			if line == d.delim && end < len(c.s) {
				i = end + 1
				break
			}
			if rest, ok := strings.CutPrefix(line, d.delim); ok && strings.Contains(rest, ")") {
				if n < len(docs)-1 || !strings.HasPrefix(strings.TrimLeft(rest, " \t"), ")") {
					return -1
				}
				return from + len([]rune(d.delim))
			}
			i = min(end+1, len(c.s))
			if end >= len(c.s) {
				return -1
			}
		}
	}
	return i
}
