// Package toml reads TOML documents into plain Go values: map[string]any tables, []any arrays, string, int64,
// float64 and bool. Dates and times are kept as the strings they were written as. It reads what configuration files
// use; it does not write TOML.
package toml

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Parse reads a TOML document. An error names the line it was found on.
func Parse(data []byte) (map[string]any, error) {
	p := &parser{src: string(data), line: 1}
	root := map[string]any{}
	if err := p.document(root); err != nil {
		return nil, fmt.Errorf("line %d: %w", p.line, err)
	}
	return root, nil
}

type parser struct {
	src  string
	pos  int
	line int
}

func (p *parser) eof() bool { return p.pos >= len(p.src) }

func (p *parser) peek() byte {
	if p.eof() {
		return 0
	}
	return p.src[p.pos]
}

func (p *parser) next() byte {
	c := p.src[p.pos]
	p.pos++
	if c == '\n' {
		p.line++
	}
	return c
}

// space skips spaces and tabs; with newlines also line ends and comments.
func (p *parser) space(newlines bool) {
	for !p.eof() {
		switch c := p.peek(); {
		case c == ' ' || c == '\t' || c == '\r':
			p.next()
		case c == '#':
			for !p.eof() && p.peek() != '\n' {
				p.next()
			}
		case c == '\n' && newlines:
			p.next()
		default:
			return
		}
	}
}

// endOfLine expects only a comment or the line's end.
func (p *parser) endOfLine() error {
	p.space(false)
	if p.eof() {
		return nil
	}
	if p.peek() != '\n' {
		return fmt.Errorf("unexpected %q after a value", p.peek())
	}
	p.next()
	return nil
}

func (p *parser) document(root map[string]any) error {
	cur := root
	for {
		p.space(true)
		if p.eof() {
			return nil
		}
		if p.peek() == '[' {
			p.next()
			array := p.peek() == '['
			if array {
				p.next()
			}
			p.space(false)
			keys, err := p.key()
			if err != nil {
				return err
			}
			p.space(false)
			closer := "]"
			if array {
				closer = "]]"
			}
			if !strings.HasPrefix(p.src[p.pos:], closer) {
				return fmt.Errorf("a table header is not closed with %s", closer)
			}
			p.pos += len(closer)
			if cur, err = header(root, keys, array); err != nil {
				return err
			}
			if err := p.endOfLine(); err != nil {
				return err
			}
			continue
		}
		if err := p.keyValue(cur); err != nil {
			return err
		}
		if err := p.endOfLine(); err != nil {
			return err
		}
	}
}

// header finds or makes the table a [a.b] or [[a.b]] header opens.
func header(root map[string]any, keys []string, array bool) (map[string]any, error) {
	t := root
	for i, k := range keys {
		last := i == len(keys)-1
		v, ok := t[k]
		switch {
		case last && array:
			arr, _ := v.([]any)
			if ok && arr == nil {
				return nil, fmt.Errorf("%s is not an array of tables", strings.Join(keys, "."))
			}
			n := map[string]any{}
			t[k] = append(arr, n)
			return n, nil
		case !ok:
			n := map[string]any{}
			t[k] = n
			t = n
		default:
			switch x := v.(type) {
			case map[string]any:
				t = x
			case []any: // a sub-table of the newest entry of an array of tables
				if len(x) == 0 {
					return nil, fmt.Errorf("%s is empty", k)
				}
				m, isMap := x[len(x)-1].(map[string]any)
				if !isMap {
					return nil, fmt.Errorf("%s is not a table", k)
				}
				t = m
			default:
				return nil, fmt.Errorf("%s is a value, not a table", k)
			}
		}
	}
	return t, nil
}

func (p *parser) keyValue(t map[string]any) error {
	keys, err := p.key()
	if err != nil {
		return err
	}
	p.space(false)
	if p.peek() != '=' {
		return fmt.Errorf("expected = after %s", strings.Join(keys, "."))
	}
	p.next()
	p.space(false)
	v, err := p.value()
	if err != nil {
		return err
	}
	for _, k := range keys[:len(keys)-1] {
		n, ok := t[k].(map[string]any)
		if !ok {
			if _, exists := t[k]; exists {
				return fmt.Errorf("%s is a value, not a table", k)
			}
			n = map[string]any{}
			t[k] = n
		}
		t = n
	}
	last := keys[len(keys)-1]
	if _, dup := t[last]; dup {
		return fmt.Errorf("%s is set twice", strings.Join(keys, "."))
	}
	t[last] = v
	return nil
}

// key reads a dotted key of bare and quoted parts.
func (p *parser) key() ([]string, error) {
	var keys []string
	for {
		p.space(false)
		var k string
		switch p.peek() {
		case '"':
			s, err := p.basicString()
			if err != nil {
				return nil, err
			}
			k = s
		case '\'':
			s, err := p.literalString()
			if err != nil {
				return nil, err
			}
			k = s
		default:
			start := p.pos
			for !p.eof() && (isBare(p.peek())) {
				p.next()
			}
			if p.pos == start {
				return nil, fmt.Errorf("expected a key, found %q", p.peek())
			}
			k = p.src[start:p.pos]
		}
		keys = append(keys, k)
		p.space(false)
		if p.peek() != '.' {
			return keys, nil
		}
		p.next()
	}
}

func isBare(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

func (p *parser) value() (any, error) {
	switch c := p.peek(); {
	case p.eof():
		return nil, fmt.Errorf("a value is missing")
	case c == '"':
		if strings.HasPrefix(p.src[p.pos:], `"""`) {
			return p.multiline(`"""`, true)
		}
		return p.basicString()
	case c == '\'':
		if strings.HasPrefix(p.src[p.pos:], `'''`) {
			return p.multiline(`'''`, false)
		}
		return p.literalString()
	case c == '[':
		return p.array()
	case c == '{':
		return p.inlineTable()
	}
	start := p.pos
	for !p.eof() && !strings.ContainsRune(",]}#\n\r", rune(p.peek())) {
		p.next()
	}
	tok := strings.TrimSpace(p.src[start:p.pos])
	switch tok {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "inf", "+inf", "-inf", "nan", "+nan", "-nan":
		f, _ := strconv.ParseFloat(strings.Replace(tok, "inf", "Inf", 1), 64)
		return f, nil
	}
	clean := strings.ReplaceAll(tok, "_", "")
	if n, err := strconv.ParseInt(clean, 0, 64); err == nil {
		return n, nil
	}
	if f, err := strconv.ParseFloat(clean, 64); err == nil && !strings.ContainsAny(tok, ":T") {
		return f, nil
	}
	if tok != "" && (tok[0] >= '0' && tok[0] <= '9') && strings.ContainsAny(tok, "-:") {
		return tok, nil // a date or time, kept as written
	}
	return nil, fmt.Errorf("cannot read the value %q", tok)
}

func (p *parser) basicString() (string, error) {
	p.next() // "
	var b strings.Builder
	for {
		if p.eof() || p.peek() == '\n' {
			return "", fmt.Errorf("a string is not closed")
		}
		c := p.next()
		switch c {
		case '"':
			return b.String(), nil
		case '\\':
			if err := p.escape(&b); err != nil {
				return "", err
			}
		default:
			b.WriteByte(c)
		}
	}
}

func (p *parser) escape(b *strings.Builder) error {
	if p.eof() {
		return fmt.Errorf("a string ends in a backslash")
	}
	c := p.next()
	switch c {
	case 'n':
		b.WriteByte('\n')
	case 't':
		b.WriteByte('\t')
	case 'r':
		b.WriteByte('\r')
	case 'b':
		b.WriteByte('\b')
	case 'f':
		b.WriteByte('\f')
	case 'e':
		b.WriteByte(0x1b)
	case '"', '\\':
		b.WriteByte(c)
	case 'u', 'U':
		n := 4
		if c == 'U' {
			n = 8
		}
		if p.pos+n > len(p.src) {
			return fmt.Errorf("a \\%c escape is cut short", c)
		}
		r, err := strconv.ParseUint(p.src[p.pos:p.pos+n], 16, 32)
		if err != nil || !utf8.ValidRune(rune(r)) {
			return fmt.Errorf("a \\%c escape is not a character", c)
		}
		p.pos += n
		b.WriteRune(rune(r))
	default:
		return fmt.Errorf("the escape \\%c is not TOML", c)
	}
	return nil
}

func (p *parser) literalString() (string, error) {
	p.next() // '
	start := p.pos
	for !p.eof() && p.peek() != '\'' {
		if p.peek() == '\n' {
			return "", fmt.Errorf("a string is not closed")
		}
		p.next()
	}
	if p.eof() {
		return "", fmt.Errorf("a string is not closed")
	}
	s := p.src[start:p.pos]
	p.next()
	return s, nil
}

func (p *parser) multiline(quote string, escapes bool) (string, error) {
	p.pos += 3
	if strings.HasPrefix(p.src[p.pos:], "\r\n") {
		p.pos += 2
		p.line++
	} else if p.peek() == '\n' {
		p.next()
	}
	var b strings.Builder
	for {
		if p.eof() {
			return "", fmt.Errorf("a multi-line string is not closed")
		}
		if strings.HasPrefix(p.src[p.pos:], quote) {
			p.pos += 3
			for i := 0; i < 2 && strings.HasPrefix(p.src[p.pos:], quote[:1]); i++ { // up to two quotes may end the text
				b.WriteByte(p.next())
			}
			return b.String(), nil
		}
		c := p.next()
		if c == '\\' && escapes {
			rest := p.src[p.pos:]
			if trimmed := strings.TrimLeft(rest, " \t\r"); strings.HasPrefix(trimmed, "\n") { // a line-ending backslash
				for !p.eof() && strings.ContainsRune(" \t\r\n", rune(p.peek())) {
					p.next()
				}
				continue
			}
			if err := p.escape(&b); err != nil {
				return "", err
			}
			continue
		}
		b.WriteByte(c)
	}
}

func (p *parser) array() ([]any, error) {
	p.next() // [
	out := []any{}
	for {
		p.space(true)
		if p.eof() {
			return nil, fmt.Errorf("an array is not closed")
		}
		if p.peek() == ']' {
			p.next()
			return out, nil
		}
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		p.space(true)
		switch p.peek() {
		case ',':
			p.next()
		case ']':
		default:
			return nil, fmt.Errorf("expected , or ] in an array")
		}
	}
}

func (p *parser) inlineTable() (map[string]any, error) {
	p.next() // {
	t := map[string]any{}
	for {
		p.space(false)
		if p.peek() == '}' {
			p.next()
			return t, nil
		}
		if err := p.keyValue(t); err != nil {
			return nil, err
		}
		p.space(false)
		switch p.peek() {
		case ',':
			p.next()
		case '}':
		default:
			return nil, fmt.Errorf("expected , or } in an inline table")
		}
	}
}
