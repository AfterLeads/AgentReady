package memory

import (
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Budgets bound the memory so that agents can read what they need whole.
type Budgets struct {
	FileLines  int `json:"file_lines"`
	EntryChars int `json:"entry_chars"`
	IndexLines int `json:"index_lines"`
}

// LintInput is everything lint looks at. The callbacks keep the package free of the file system and the item model.
type LintInput struct {
	Entries  []Entry
	Problems []Problem           // parse problems
	Lines    map[string]int      // memory file → line count, INDEX.md included
	Index    []byte              // INDEX.md, nil when missing
	Today    string              // YYYY-MM-DD
	Budgets  Budgets             //
	Path     func(string) bool   // a project-relative path exists
	Memory   func(string) bool   // a memory-relative file exists
	Item     func(string) string // "" for a live item, "missing" or "deprecated"
}

// LintReport holds the errors, which fail lint, and the entries that are due for review or have expired, which
// lint lists without failing.
type LintReport struct {
	Problems []Problem `json:"problems"`
	Due      []Problem `json:"due"`
}

var (
	itemRefRE = regexp.MustCompile(`\bAR-(?:REQ|NFR|AC|SPEC|ADR|ASM|Q|RISK|PLAN|PHASE|EPIC|FEAT|TASK|MEM)-[0-9]{4,}\b`)
	codeRE    = regexp.MustCompile("`([^`\\s]+)`")
	linkRE    = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)\)`)
	pathishRE = regexp.MustCompile(`^[A-Za-z0-9_.@-]+(?:/[A-Za-z0-9_.@-]+)+/?$`)
)

// Lint runs every memory rule: the checks of Check, the index, contradictions and duplicates, stale references,
// broken links, unknown tags, due dates and budgets.
func Lint(in LintInput) LintReport {
	r := LintReport{Problems: append([]Problem{}, in.Problems...), Due: []Problem{}}
	r.Problems = append(r.Problems, Check(in.Entries)...)
	files := make([]string, 0, len(in.Lines))
	for f := range in.Lines {
		files = append(files, f)
	}
	sort.Strings(files)
	var vocab []string
	if in.Index == nil {
		r.Problems = append(r.Problems, Problem{"MEM-INDEX", "INDEX.md", 1, "", "memory/INDEX.md is missing; run 'agentready init' to restore the templates"})
	} else {
		r.Problems = append(r.Problems, CheckIndex(in.Index, files)...)
		vocab = ParseIndex(in.Index).Tags
	}
	byKey := map[string][]Entry{}
	byTitle := map[string]Entry{}
	ids := map[string]bool{}
	titleOf := func(e Entry) string { return strings.ToLower(strings.Join(strings.Fields(e.Title), " ")) }
	for _, e := range in.Entries {
		ids[e.ID] = true
		// The oldest entry (lowest identifier) keeps a title; later ones are the duplicates, whatever the file order.
		if prev, ok := byTitle[titleOf(e)]; !ok || e.ID < prev.ID {
			byTitle[titleOf(e)] = e
		}
	}
	for _, e := range in.Entries {
		p := func(rule, msg string) { r.Problems = append(r.Problems, Problem{rule, e.File, e.Line, e.ID, msg}) }
		expired := e.Expires != "" && e.Expires < in.Today
		switch {
		case expired:
			r.Due = append(r.Due, Problem{"MEM-EXPIRED", e.File, e.Line, e.ID, "expired on " + e.Expires + "; it is left out of context output; remove it or supersede it"})
		case e.Review != "" && e.Review <= in.Today:
			r.Due = append(r.Due, Problem{"MEM-REVIEW", e.File, e.Line, e.ID, "due for review since " + e.Review + "; check it and move the date"})
		}
		if !expired && e.Key != "" {
			byKey[e.Key] = append(byKey[e.Key], e)
		}
		if first := byTitle[titleOf(e)]; first.ID != e.ID {
			p("MEM-DUPLICATE", "the title is also used by "+first.ID+" ("+first.File+":"+strconv.Itoa(first.Line)+"); merge them or supersede one")
		}
		if in.Path != nil && SourceKind(e.Src) == "code" {
			if ref := strings.TrimPrefix(e.Src, "code:"); ref != "" && !in.Path(strings.ReplaceAll(ref, "%20", " ")) {
				p("MEM-PATH", "src cites "+ref+", which does not exist")
			}
		}
		text := e.Title + "\n" + e.Body
		if in.Path != nil {
			for _, m := range codeRE.FindAllStringSubmatch(text, -1) {
				c := strings.TrimSuffix(m[1], "/")
				if pathishRE.MatchString(m[1]) && !strings.Contains(c, "://") && !in.Path(c) {
					p("MEM-PATH", "refers to "+c+", which does not exist in the project")
				}
			}
		}
		for _, m := range linkRE.FindAllStringSubmatch(text, -1) {
			if target := linkTarget(e.File, m[1]); target != "" && in.Memory != nil && !in.Memory(target) &&
				(in.Path == nil || !in.Path(strings.TrimPrefix(m[1], "/"))) {
				p("MEM-LINK", "the link "+m[1]+" leads nowhere")
			}
		}
		for _, id := range itemRefRE.FindAllString(text, -1) {
			if strings.HasPrefix(id, "AR-MEM-") {
				if !ids[id] {
					p("MEM-STALE", "refers to "+id+", which is not a live memory entry")
				}
				continue
			}
			if in.Item != nil {
				if st := in.Item(id); st != "" {
					p("MEM-STALE", "refers to "+id+", which is "+st)
				}
			}
		}
		if vocab != nil {
			for _, tg := range e.Tags {
				if !TagKnown(vocab, tg) {
					p("MEM-TAG", "the tag "+tg+" is not in the vocabulary of INDEX.md (tags:); add it there or use a known tag")
				}
			}
		}
		if max := in.Budgets.EntryChars; max > 0 && len([]rune(e.Body)) > max {
			p("MEM-BUDGET", "the entry is "+strconv.Itoa(len([]rune(e.Body)))+" characters, over the limit of "+strconv.Itoa(max)+"; keep the fact and move the detail to a component file or a decision record")
		}
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		es := byKey[k]
		for _, e := range es[1:] {
			if norm(e.Title+" "+e.Body) != norm(es[0].Title+" "+es[0].Body) {
				r.Problems = append(r.Problems, Problem{"MEM-CONTRADICTION", e.File, e.Line, e.ID,
					"the key " + k + " has another value in " + es[0].ID + " (" + es[0].File + ":" + strconv.Itoa(es[0].Line) + "); keep one with 'agentready memory supersede'"})
			}
		}
	}
	for _, f := range files {
		n := in.Lines[f]
		switch {
		case f == "INDEX.md" && in.Budgets.IndexLines > 0 && n > in.Budgets.IndexLines:
			r.Problems = append(r.Problems, Problem{"MEM-BUDGET", f, 1, "", "the index has " + strconv.Itoa(n) + " lines, over the limit of " + strconv.Itoa(in.Budgets.IndexLines) + "; group component files into fewer lines or merge small files"})
		case f != "INDEX.md" && f != "ACTIVE.md" && !strings.HasPrefix(f, "history/") && in.Budgets.FileLines > 0 && n > in.Budgets.FileLines:
			r.Problems = append(r.Problems, Problem{"MEM-BUDGET", f, 1, "", "the file has " + strconv.Itoa(n) + " lines, over the limit of " + strconv.Itoa(in.Budgets.FileLines) + "; consolidate: merge overlapping entries, supersede old ones, move details to components/"})
		}
	}
	sort.SliceStable(r.Problems, func(i, j int) bool {
		if r.Problems[i].File != r.Problems[j].File {
			return r.Problems[i].File < r.Problems[j].File
		}
		return r.Problems[i].Line < r.Problems[j].Line
	})
	return r
}

// Live reports whether an entry still holds on the given day (YYYY-MM-DD): an expired entry is left out of
// context output.
func Live(e Entry, today string) bool { return e.Expires == "" || e.Expires >= today }

// TagKnown reports whether a tag is in the vocabulary; a vocabulary word that ends in * matches by prefix.
func TagKnown(vocab []string, tag string) bool {
	for _, v := range vocab {
		if v == tag || (strings.HasSuffix(v, "*") && strings.HasPrefix(tag, strings.TrimSuffix(v, "*"))) {
			return true
		}
	}
	return false
}

func norm(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// linkTarget resolves a Markdown link of a memory file to a memory-relative path; "" for links it does not check
// (web addresses, anchors, mail).
func linkTarget(file, href string) string {
	if strings.Contains(href, "://") || strings.HasPrefix(href, "#") || strings.HasPrefix(href, "mailto:") {
		return ""
	}
	href, _, _ = strings.Cut(href, "#")
	if href == "" {
		return ""
	}
	if strings.HasPrefix(href, "/") {
		return strings.TrimPrefix(href, "/")
	}
	return path.Clean(path.Join(path.Dir(file), href))
}

// FileStats describes one memory file for memory stats.
type FileStats struct {
	File    string         `json:"file"`
	Lines   int            `json:"lines"`
	Entries int            `json:"entries"`
	Limit   int            `json:"limit,omitempty"`
	ByConf  map[string]int `json:"by_conf"`
}
