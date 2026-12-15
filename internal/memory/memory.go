// Package memory reads and writes the universal memory: plain Markdown files under the vault's memory/ folder that
// any agent or tool can read without the engine. An entry is a level-3 heading with an
// identifier and a title, a short body, and one metadata comment that carries its provenance and confidence and
// ends the entry.
package memory

import (
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Confidence classes.
var Confidences = []string{"verified", "instruction", "decision", "assumption", "uncertain"}

// SourceKinds are the prefixes of an entry's src. "session" stands alone.
var SourceKinds = []string{"code", "user", "doc", "run", "adr", "session"}

// StandardFiles are created from templates; ACTIVE.md is generated from state.
var StandardFiles = []string{"PROJECT.md", "ARCHITECTURE.md", "CONVENTIONS.md", "DECISIONS.md", "LESSONS.md",
	"KNOWN-ISSUES.md", "OPEN-QUESTIONS.md"}

// Folders hold one file per component, per integration, and the history.
var Folders = []string{"components", "integrations", "history"}

// Entry is one memory entry.
type Entry struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Body       string   `json:"body"`
	File       string   `json:"file"` // memory-relative, with forward slashes
	Line       int      `json:"line"` // the heading's line
	Section    string   `json:"section,omitempty"`
	Conf       string   `json:"conf"`
	Src        string   `json:"src"`
	At         string   `json:"at"`
	By         string   `json:"by"`
	Tool       string   `json:"tool,omitempty"`
	Model      string   `json:"model,omitempty"`
	Tags       []string `json:"tags"`
	Key        string   `json:"key,omitempty"`
	Review     string   `json:"review,omitempty"`
	Expires    string   `json:"expires,omitempty"`
	Supersedes string   `json:"supersedes,omitempty"`
	HasMeta    bool     `json:"-"` // the metadata comment was found
	Unknown    []string `json:"-"` // metadata fields this version does not know
}

// Problem is something wrong with an entry or a file, found while parsing.
type Problem struct {
	Rule string `json:"rule"`
	File string `json:"file"`
	Line int    `json:"line"`
	ID   string `json:"id,omitempty"`
	Msg  string `json:"msg"`
}

var (
	headingRE = regexp.MustCompile(`^###\s+(AR-MEM-[0-9]{4,})\s+[—–-]\s+(.+?)\s*$`)
	looseRE   = regexp.MustCompile(`^###\s+AR-MEM-`)
	metaRE    = regexp.MustCompile(`^<!--\s*ar:\s*(.*?)\s*-->\s*$`)
	fields    = map[string]bool{"conf": true, "src": true, "at": true, "by": true, "tool": true, "model": true, "tags": true,
		"key": true, "review": true, "expires": true, "supersedes": true}
)

// Parse reads the entries of one memory file. A heading inside a code fence is an illustration, never an entry.
func Parse(file string, data []byte) ([]Entry, []Problem) {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	var out []Entry
	var probs []Problem
	var cur *Entry
	var body []string
	section := ""
	flush := func() {
		if cur == nil {
			return
		}
		cur.Body = strings.TrimSpace(strings.Join(body, "\n"))
		out = append(out, *cur)
		cur, body = nil, nil
	}
	fence := false
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = !fence
			if cur != nil {
				body = append(body, l)
			}
			continue
		}
		if fence {
			if cur != nil {
				body = append(body, l)
			}
			continue
		}
		if strings.HasPrefix(l, "## ") || strings.HasPrefix(l, "# ") {
			flush()
			if strings.HasPrefix(l, "## ") {
				section = strings.TrimSpace(l[3:])
			}
			continue
		}
		if m := headingRE.FindStringSubmatch(l); m != nil {
			flush()
			cur = &Entry{ID: m[1], Title: m[2], File: file, Line: i + 1, Section: section, Tags: []string{}}
			continue
		}
		if looseRE.MatchString(l) || (strings.HasPrefix(l, "### ") && cur != nil) {
			flush()
			if looseRE.MatchString(l) {
				probs = append(probs, Problem{"MEM-FORMAT", file, i + 1, "", "an entry heading is '### AR-MEM-NNNN — Title'"})
			}
			continue
		}
		if cur != nil {
			if m := metaRE.FindStringSubmatch(t); m != nil {
				cur.HasMeta = true
				applyMeta(cur, m[1])
				flush() // the metadata line ends the entry; prose after it belongs to the file
				continue
			}
			body = append(body, l)
		}
	}
	flush()
	return out, probs
}

func applyMeta(e *Entry, s string) {
	for _, f := range strings.Fields(s) {
		k, v, ok := strings.Cut(f, "=")
		if !ok {
			e.Unknown = append(e.Unknown, f)
			continue
		}
		switch k {
		case "conf":
			e.Conf = v
		case "src":
			e.Src = v
		case "at":
			e.At = v
		case "by":
			e.By = v
		case "tool":
			e.Tool = v
		case "model":
			e.Model = v
		case "tags":
			for _, t := range strings.Split(v, ",") {
				if t = strings.TrimSpace(t); t != "" {
					e.Tags = append(e.Tags, t)
				}
			}
		case "key":
			e.Key = v
		case "review":
			e.Review = v
		case "expires":
			e.Expires = v
		case "supersedes":
			e.Supersedes = v
		}
		if !fields[k] {
			e.Unknown = append(e.Unknown, k)
		}
	}
}

// Format renders an entry in the file format. Values never contain spaces: tags are joined by commas, and spaces
// in a source reference are replaced with %20.
func Format(e Entry) string {
	var b strings.Builder
	b.WriteString("### " + e.ID + " — " + oneLine(e.Title) + "\n")
	if e.Body != "" {
		b.WriteString(strings.TrimSpace(e.Body) + "\n")
	}
	b.WriteString("<!-- ar:")
	add := func(k, v string) {
		if v != "" {
			b.WriteString(" " + k + "=" + strings.ReplaceAll(v, " ", "%20"))
		}
	}
	add("conf", e.Conf)
	add("src", e.Src)
	add("at", e.At)
	add("by", e.By)
	add("tool", e.Tool)
	add("model", e.Model)
	add("tags", strings.Join(e.Tags, ","))
	add("key", e.Key)
	add("review", e.Review)
	add("expires", e.Expires)
	add("supersedes", e.Supersedes)
	b.WriteString(" -->\n")
	return b.String()
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// Insert adds an entry's text to a file: at the end of the named "## " section when it exists, otherwise at the
// end of the file.
func Insert(data []byte, section, text string) []byte {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	if section != "" {
		lines := strings.Split(s, "\n")
		start := -1
		for i, l := range lines {
			if strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(l, "## ")), section) && strings.HasPrefix(l, "## ") {
				start = i
				break
			}
		}
		if start >= 0 {
			end := len(lines)
			for i := start + 1; i < len(lines); i++ {
				if strings.HasPrefix(lines[i], "## ") || strings.HasPrefix(lines[i], "# ") {
					end = i
					break
				}
			}
			for end > start+1 && strings.TrimSpace(lines[end-1]) == "" {
				end--
			}
			block := "\n" + strings.TrimRight(text, "\n")
			rest := strings.Join(lines[end:], "\n")
			head := strings.Join(lines[:end], "\n")
			if strings.TrimSpace(rest) == "" {
				return []byte(head + "\n" + block + "\n")
			}
			return []byte(head + "\n" + block + "\n\n" + strings.TrimLeft(rest, "\n"))
		}
	}
	return []byte(strings.TrimRight(s, "\n") + "\n\n" + strings.TrimRight(text, "\n") + "\n")
}

// Valid reports whether v is one of the allowed values.
func Valid(v string, allowed []string) bool {
	for _, a := range allowed {
		if a == v {
			return true
		}
	}
	return false
}

// SourceKind is the kind of an entry's src ("code" for "code:path").
func SourceKind(src string) string {
	k, _, _ := strings.Cut(src, ":")
	return k
}

// Check finds the problems of entries that this feature defines: identifiers, provenance and confidence.
// Lint adds integrity, contradiction and budget rules on top.
func Check(es []Entry) []Problem {
	var out []Problem
	seen := map[string]Entry{}
	for _, e := range es {
		p := func(rule, msg string) { out = append(out, Problem{rule, e.File, e.Line, e.ID, msg}) }
		if prev, dup := seen[e.ID]; dup {
			p("MEM-ID", "the identifier is also used at "+prev.File+":"+itoa(prev.Line))
		}
		seen[e.ID] = e
		if !e.HasMeta {
			p("MEM-PROVENANCE", "the entry has no '<!-- ar: … -->' metadata line with its provenance and confidence")
			continue
		}
		switch {
		case e.Src == "":
			p("MEM-PROVENANCE", "src is missing: code:<path>, user:<ref>, doc:<path>, run:<id>, adr:<id> or session")
		case !Valid(SourceKind(e.Src), SourceKinds):
			p("MEM-PROVENANCE", "src "+e.Src+" has an unknown kind; use "+strings.Join(SourceKinds, ", "))
		case SourceKind(e.Src) != "session" && !strings.Contains(e.Src, ":"):
			p("MEM-PROVENANCE", "src "+e.Src+" needs a reference after the colon")
		}
		if e.At == "" || !dateRE.MatchString(e.At) {
			p("MEM-PROVENANCE", "at must be the date the entry was established (YYYY-MM-DD)")
		}
		if e.By == "" {
			p("MEM-PROVENANCE", "by must name the session (AR-SES-…) or human:<name>")
		}
		if e.Conf == "" {
			p("MEM-CONFIDENCE", "conf is missing; use "+strings.Join(Confidences, ", "))
		} else if !Valid(e.Conf, Confidences) {
			p("MEM-CONFIDENCE", "conf "+e.Conf+" is not a confidence class; use "+strings.Join(Confidences, ", "))
		}
		for _, d := range []struct{ k, v string }{{"review", e.Review}, {"expires", e.Expires}} {
			if d.v != "" && !dateRE.MatchString(d.v) {
				p("MEM-FORMAT", d.k+" must be a date (YYYY-MM-DD)")
			}
		}
		if len(e.Unknown) > 0 {
			u := append([]string(nil), e.Unknown...)
			sort.Strings(u)
			p("MEM-FORMAT", "unknown metadata: "+strings.Join(u, ", "))
		}
	}
	return out
}

var dateRE = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// Index is what INDEX.md declares: the files it lists, whether its frontmatter holds the loading map, and the tag
// vocabulary (nil when the index declares none).
type Index struct {
	Files  []string  `json:"files"`
	HasMap bool      `json:"has_map"`
	Tags   []string  `json:"tags"`
	Map    []MapRule `json:"map"`
}

// MapRule is one rule of the loading map: when its condition holds, read the listed files or sections.
type MapRule struct {
	When any      `yaml:"when" json:"when"` // "always" or a map of role, component, tag, activity
	Read []string `yaml:"read" json:"read"`
}

var indexRowRE = regexp.MustCompile("^\\|\\s*`?([A-Za-z0-9_./-]+\\.md)`?\\s*\\|")

// ParseIndex reads INDEX.md.
func ParseIndex(data []byte) Index {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	var ix Index
	if strings.HasPrefix(s, "---\n") {
		if end := strings.Index(s[4:], "\n---"); end >= 0 {
			var fm struct {
				Map  []MapRule `yaml:"map"`
				Tags []string  `yaml:"tags"`
			}
			if yaml.Unmarshal([]byte(s[4:4+end]), &fm) == nil {
				ix.HasMap, ix.Map, ix.Tags = len(fm.Map) > 0, fm.Map, fm.Tags
			}
		}
	}
	for _, l := range strings.Split(s, "\n") {
		if m := indexRowRE.FindStringSubmatch(l); m != nil {
			ix.Files = append(ix.Files, m[1])
		}
	}
	return ix
}

// CheckIndex reports memory files that INDEX.md does not list, listed files that do not exist, and a missing map.
func CheckIndex(index []byte, files []string) []Problem {
	ix := ParseIndex(index)
	var out []Problem
	if !ix.HasMap {
		out = append(out, Problem{"MEM-INDEX", "INDEX.md", 1, "", "the frontmatter has no loading map ('map:')"})
	}
	listed := map[string]bool{}
	for _, f := range ix.Files {
		listed[f] = true
	}
	have := map[string]bool{}
	for _, f := range files {
		have[f] = true
		if f != "INDEX.md" && !listed[f] && !strings.HasPrefix(f, "history/") {
			out = append(out, Problem{"MEM-INDEX", f, 1, "", "the file is not listed in INDEX.md"})
		}
	}
	for _, f := range ix.Files {
		if !have[f] {
			out = append(out, Problem{"MEM-INDEX", "INDEX.md", 1, "", f + " is listed but does not exist"})
		}
	}
	return out
}

// AddToIndex appends a row for file to the index table, unless it is listed already.
func AddToIndex(index []byte, file, holds string) []byte {
	for _, f := range ParseIndex(index).Files {
		if f == file {
			return index
		}
	}
	return []byte(strings.TrimRight(string(index), "\n") + "\n| " + file + " | " + oneLine(holds) + " |\n")
}
