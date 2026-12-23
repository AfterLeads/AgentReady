package items

import (
	"regexp"
	"strings"
)

// SourceIDPattern matches the identifiers of a source document by default: an upper-case prefix, optional upper-case
// or numeric parts and a number (R-1, REQ-012, AC-3.1 is two tokens, FR-AUTH-7). AgentReady's own identifiers are
// excluded by the caller.
var SourceIDPattern = regexp.MustCompile(`\b[A-Z][A-Z0-9]*(?:-[A-Z0-9]+)*-[0-9]+\b`)

// SourceRow is one row of an adopted table: a requirement, or a criterion of one.
type SourceRow struct {
	Kind     string `json:"kind"` // requirement | criterion
	ID       string `json:"id"`
	Title    string `json:"title,omitempty"`
	Text     string `json:"text"`
	Priority string `json:"priority,omitempty"`
	Parent   string `json:"parent,omitempty"` // a criterion's requirement, as the source names it
	Line     int    `json:"line"`
}

// SourceDoc is what adoption read from one Markdown document.
type SourceDoc struct {
	File   string      `json:"file"`
	Format string      `json:"format,omitempty"` // tables, spec-kit or openspec
	Rows   []SourceRow `json:"rows"`
	// Clarifications are the questions the source left open ([NEEDS CLARIFICATION: …] in Spec Kit).
	Clarifications []string `json:"clarifications,omitempty"`
	// Removed are the requirements an OpenSpec change removes; adoption leaves them out.
	Removed []string    `json:"removed,omitempty"`
	IDs     []SourceRef `json:"ids"` // every source identifier anywhere in the document, first occurrence
}

// SourceRef is a source identifier and the line where it first appears.
type SourceRef struct {
	ID   string `json:"id"`
	Line int    `json:"line"`
}

var (
	idHeaders       = []string{"id", "identifier", "ref", "reference", "key", "#", "no", "no."}
	titleHeaders    = []string{"title", "name", "summary", "short name"}
	priorityHeaders = []string{"priority", "moscow", "prio", "importance"}
	reqTextHeaders  = []string{"statement", "requirement", "description", "text", "shall", "details"}
	acTextHeaders   = []string{"criterion", "criteria", "acceptance", "acceptance criterion", "acceptance criteria", "scenario", "test", "given/when/then", "check", "text", "description"}
	parentHeaders   = []string{"requirement", "requirements", "req", "parent", "for", "requirement id", "traces to", "covers"}
)

// ParseSource reads the Markdown tables of a document. A table with an identifier column and a column whose every
// cell names an identifier (the parent) is a criteria table; any other table with an identifier column and a text
// column is a requirements table. Identifiers that match own (AgentReady's) are not source identifiers, and nothing
// inside fenced code counts.
func ParseSource(file string, data []byte, pattern *regexp.Regexp, own func(string) bool) SourceDoc {
	if pattern == nil {
		pattern = SourceIDPattern
	}
	doc := SourceDoc{File: file, Format: FormatTables, Rows: []SourceRow{}, IDs: []SourceRef{}}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	seen := map[string]bool{}
	inFence := false
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			inFence = !inFence
			continue
		}
		if inFence { // examples in code are not identifiers of the document
			continue
		}
		for _, id := range pattern.FindAllString(l, -1) {
			if !seen[id] && (own == nil || !own(id)) {
				seen[id] = true
				doc.IDs = append(doc.IDs, SourceRef{id, i + 1})
			}
		}
	}
	inFence = false
	for i := 0; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "```") {
			inFence = !inFence
			continue
		}
		if inFence || !isRow(lines[i]) || i+1 >= len(lines) || !isSeparator(lines[i+1]) {
			continue
		}
		header := cells(lines[i])
		var body [][]string
		var at []int
		j := i + 2
		for ; j < len(lines) && isRow(lines[j]); j++ {
			body = append(body, cells(lines[j]))
			at = append(at, j+1)
		}
		doc.Rows = append(doc.Rows, tableRows(header, body, at, pattern, own)...)
		i = j - 1
	}
	return doc
}

func tableRows(header []string, body [][]string, at []int, pattern *regexp.Regexp, own func(string) bool) []SourceRow {
	h := make([]string, len(header))
	for i, c := range header {
		h[i] = strings.ToLower(strings.Trim(strings.TrimSpace(c), "*_`"))
	}
	cell := func(row []string, col int) string {
		if col < 0 || col >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[col])
	}
	idOf := func(s string) string {
		s = strings.Trim(s, "*_`[] ")
		if m := pattern.FindString(s); m != "" && m == s && (own == nil || !own(m)) {
			return m
		}
		return ""
	}
	idCol := find(h, idHeaders)
	if idCol < 0 { // no named column: the first column whose cells are all identifiers
		for c := range h {
			if allCells(body, func(r []string) bool { return idOf(cell(r, c)) != "" }) {
				idCol = c
				break
			}
		}
	}
	if idCol < 0 || len(body) == 0 {
		return nil
	}
	var rows [][]string // the rows this tool would import: those with a foreign identifier
	for _, r := range body {
		if idOf(cell(r, idCol)) != "" {
			rows = append(rows, r)
		}
	}
	parentCol := -1
	for c := range h {
		if c != idCol && len(rows) > 0 && in(parentHeaders, h[c]) && allCells(rows, func(r []string) bool { return idsIn(cell(r, c), pattern, own) != nil }) {
			parentCol = c
			break
		}
	}
	kind, texts := "requirement", reqTextHeaders
	if parentCol >= 0 {
		kind, texts = "criterion", acTextHeaders
	}
	textCol := -1
	for _, name := range texts {
		for c := range h {
			if c != idCol && c != parentCol && h[c] == name {
				textCol = c
				break
			}
		}
		if textCol >= 0 {
			break
		}
	}
	if textCol < 0 { // the column with the longest text
		best := 0
		for c := range h {
			if c == idCol || c == parentCol {
				continue
			}
			n := 0
			for _, r := range body {
				n += len(cell(r, c))
			}
			if n > best {
				best, textCol = n, c
			}
		}
	}
	if textCol < 0 {
		return nil
	}
	titleCol, prioCol := find(h, titleHeaders), find(h, priorityHeaders)
	var out []SourceRow
	for k, r := range body {
		id := idOf(cell(r, idCol))
		text := cell(r, textCol)
		if id == "" || text == "" {
			continue
		}
		row := SourceRow{Kind: kind, ID: id, Text: unescape(text), Line: at[k]}
		if titleCol >= 0 && titleCol != textCol {
			row.Title = unescape(cell(r, titleCol))
		}
		if prioCol >= 0 {
			row.Priority = cell(r, prioCol)
		}
		if parentCol >= 0 {
			if ps := idsIn(cell(r, parentCol), pattern, own); len(ps) > 0 {
				row.Parent = ps[0]
			}
		}
		out = append(out, row)
	}
	return out
}

// AdoptPriority maps a source priority to must, should, could or wont; "" when it cannot tell.
func AdoptPriority(p string) string {
	switch strings.ToLower(strings.Trim(strings.TrimSpace(p), "*_`")) {
	case "must", "m", "must have", "high", "critical", "p0", "p1", "mandatory", "required":
		return "must"
	case "should", "s", "should have", "medium", "p2", "important":
		return "should"
	case "could", "c", "could have", "low", "p3", "nice to have", "optional":
		return "could"
	case "wont", "won't", "w", "won't have", "out of scope", "no":
		return "wont"
	}
	return ""
}

// AdoptTitle derives a title from a statement: its first words, at most about sixty characters.
func AdoptTitle(text string) string {
	words := strings.Fields(text)
	var b strings.Builder
	for _, w := range words {
		if b.Len()+len(w) > 60 {
			break
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(w)
	}
	return strings.TrimRight(b.String(), ".,;:")
}

func isRow(l string) bool {
	t := strings.TrimSpace(l)
	return strings.HasPrefix(t, "|") && strings.Count(t, "|") >= 2
}

var separator = regexp.MustCompile(`^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)*\|?\s*$`)

func isSeparator(l string) bool { return separator.MatchString(l) }

// cells splits a table row at unescaped pipes.
func cells(l string) []string {
	t := strings.TrimSpace(l)
	t = strings.TrimPrefix(t, "|")
	if strings.HasSuffix(t, "|") && !strings.HasSuffix(t, `\|`) {
		t = t[:len(t)-1]
	}
	var out []string
	var cur strings.Builder
	for i := 0; i < len(t); i++ {
		if t[i] == '\\' && i+1 < len(t) && t[i+1] == '|' {
			cur.WriteString(`\|`)
			i++
			continue
		}
		if t[i] == '|' {
			out = append(out, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(t[i])
	}
	return append(out, cur.String())
}

func unescape(s string) string {
	s = strings.ReplaceAll(s, `\|`, "|")
	s = strings.ReplaceAll(s, "<br>", " ")
	s = strings.ReplaceAll(s, "<br/>", " ")
	return strings.Join(strings.Fields(s), " ")
}

func find(h []string, names []string) int {
	for c, x := range h {
		if in(names, x) {
			return c
		}
	}
	return -1
}

func allCells(body [][]string, ok func([]string) bool) bool {
	for _, r := range body {
		if !ok(r) {
			return false
		}
	}
	return len(body) > 0
}

func idsIn(s string, pattern *regexp.Regexp, own func(string) bool) []string {
	var out []string
	for _, m := range pattern.FindAllString(s, -1) {
		if own == nil || !own(m) {
			out = append(out, m)
		}
	}
	return out
}
