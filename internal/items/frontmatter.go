// Package items reads, checks and scaffolds the authored items of a vault: requirements, specifications, decisions,
// registers, plans, features and tasks. Items are Markdown with YAML frontmatter, or YAML for plans and
// registers. Nothing here writes engine state; status that the engine derives is never a frontmatter key.
package items

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Diag is one finding of a check: a rule, a severity, where, and what is wrong.
type Diag struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // error | warn
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Item     string `json:"item,omitempty"`
	Message  string `json:"message"`
}

// Severities.
const (
	Error = "error"
	Warn  = "warn"
)

// FormatProblems reports what an authored file may not hold: a byte-order mark, CRLF line endings and a
// missing final newline.
func FormatProblems(data []byte) []string {
	var p []string
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		p = append(p, "starts with a byte-order mark")
	}
	if bytes.Contains(data, []byte("\r\n")) {
		p = append(p, "uses CRLF line endings")
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		p = append(p, "has no final newline")
	}
	return p
}

// Split separates YAML frontmatter from the Markdown body. line is the file line of the first frontmatter line.
func Split(data []byte) (front []byte, line int, body string, ok bool) {
	s := strings.ReplaceAll(strings.TrimPrefix(string(data), "\uFEFF"), "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return nil, 0, s, false
	}
	rest := s[4:]
	end := strings.Index(rest, "\n---\n")
	switch {
	case end >= 0:
		return []byte(rest[:end+1]), 2, rest[end+5:], true
	case strings.HasSuffix(rest, "\n---"):
		return []byte(rest[:len(rest)-3]), 2, "", true
	case strings.HasPrefix(rest, "---\n"):
		return nil, 2, rest[4:], true
	}
	return nil, 0, s, false
}

var lineRE = regexp.MustCompile(`line (\d+): ([^\n]*)`)

// decode reads YAML strictly into out. Every problem is returned with its file line (offset is the file line of
// the YAML's first line).
func decode(data []byte, out any, offset int) []lineMsg {
	err := yaml.Load(data, out, yaml.WithKnownFields())
	if err == nil {
		return nil
	}
	var msgs []lineMsg
	for _, m := range lineRE.FindAllStringSubmatch(err.Error(), -1) {
		n, _ := strconv.Atoi(m[1])
		msgs = append(msgs, lineMsg{n + offset - 1, cleanYAMLMessage(m[2])})
	}
	if len(msgs) == 0 {
		msgs = append(msgs, lineMsg{offset, cleanYAMLMessage(strings.TrimPrefix(err.Error(), "yaml: "))})
	}
	return msgs
}

type lineMsg struct {
	line int
	msg  string
}

func cleanYAMLMessage(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "field "); i >= 0 && strings.Contains(s, " not found in type") {
		f := s[i+6 : strings.Index(s, " not found in type")]
		return "unknown key " + strconv.Quote(f)
	}
	s = regexp.MustCompile(` into [a-z0-9_.*\[\]]+\.[A-Za-z]+`).ReplaceAllString(s, "")
	return strings.ReplaceAll(s, "cannot construct", "cannot read")
}

// keyLines maps each top-level key of a YAML mapping to its file line.
func keyLines(data []byte, offset int) map[string]int {
	var n yaml.Node
	if yaml.Load(data, &n) != nil || len(n.Content) == 0 || n.Content[0].Kind != yaml.MappingNode {
		return map[string]int{}
	}
	m := map[string]int{}
	c := n.Content[0].Content
	for i := 0; i+1 < len(c); i += 2 {
		m[c[i].Value] = c[i].Line + offset - 1
	}
	return m
}

// Section is one "## " heading of a Markdown body.
type Section struct {
	Title string
	Text  string
	Line  int // line within the body, from 1
}

// Sections splits a Markdown body at its second-level headings. Text before the first heading is dropped.
func Sections(body string) []Section {
	var out []Section
	fence := false
	for i, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			fence = !fence
		}
		if !fence && strings.HasPrefix(l, "## ") {
			out = append(out, Section{Title: strings.TrimSpace(l[3:]), Line: i + 1})
			continue
		}
		if len(out) > 0 {
			out[len(out)-1].Text += l + "\n"
		}
	}
	for i := range out {
		out[i].Text = strings.TrimSpace(out[i].Text)
	}
	return out
}

// Placeholder reports whether text is empty, only a placeholder such as TBD, or only template hints written in
// angle brackets ("<describe the context>").
func Placeholder(text string) bool {
	t := strings.TrimSpace(text)
	hints := true
	for _, l := range strings.Split(t, "\n") {
		l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "-*0123456789. "))
		if l != "" && (!strings.HasPrefix(l, "<") || !strings.HasSuffix(l, ">")) {
			hints = false
		}
	}
	if hints {
		return true
	}
	switch strings.ToUpper(strings.Trim(t, "-*_.: ")) {
	case "TBD", "TODO", "???", "TBA", "FIXME":
		return true
	}
	return false
}

func jsonCompact(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}
