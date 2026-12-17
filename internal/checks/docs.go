package checks

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/core"
)

// DocsGate is the documentation check: required files, documentation that must change with code, changelog
// entries and documents past their review date.
const DocsGate = "builtin:docs"

// Coupling says that a change to When needs a change to Need in the same work.
type Coupling struct {
	When []string `yaml:"when" json:"when"`
	Need []string `yaml:"need" json:"need"`
}

// DocsInput is what builtin:docs looks at: the settings, the files changed by the work under check and its commit
// messages.
type DocsInput struct {
	Required        []string
	MinBytes        int
	Coupling        []Coupling
	NotNeeded       string   // the trailer that says a change needs no documentation, e.g. Docs-Not-Needed
	ChangelogFile   string   // e.g. CHANGELOG.md
	ChangelogTypes  []string // commit types that need a changelog entry; "breaking" for breaking changes
	StaleDays       int      // 0: no review dates are checked
	StaleKey        string   // the front-matter key that holds a document's last review date
	DocGlobs        []string // the documents whose review date is checked
	Changed         []string // files the work changes
	Messages        []string // the work's commit messages
	Today           time.Time
	Src             Source
	DependsOnChange bool // false: no range of work is known, so coupling and changelog are not checked
}

var (
	commitHeader = regexp.MustCompile(`^([a-z]+)(\([^()\s]*\))?(!)?: \S`)
	reviewDate   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// Docs runs builtin:docs.
func Docs(in DocsInput) []Finding {
	var out []Finding
	add := func(rule, file, msg string) {
		out = append(out, Finding{Check: DocsGate, Rule: rule, File: file, Message: msg})
	}
	for _, p := range in.Required {
		switch b, ok := in.Src.Read(p); {
		case !ok:
			add("required", p, "missing; docs.required names it")
		case len(strings.TrimSpace(string(b))) < in.MinBytes:
			add("required", p, "has less than "+strconv.Itoa(in.MinBytes)+" characters of content")
		}
	}
	if in.DependsOnChange {
		excused := false
		for _, m := range in.Messages {
			if v, ok := trailer(m, in.NotNeeded); ok && len([]rune(v)) >= 10 {
				excused = true
			}
		}
		for _, c := range in.Coupling {
			if excused {
				break
			}
			var when string
			for _, p := range in.Changed {
				if core.GlobAny(c.When, p) {
					when = p
					break
				}
			}
			if when == "" {
				continue
			}
			met := false
			for _, p := range in.Changed {
				met = met || core.GlobAny(c.Need, p)
			}
			if !met {
				add("coupling", when, "changes "+strings.Join(c.When, ", ")+" but not "+strings.Join(c.Need, ", ")+
					"; update the documentation, or give the reason in a '"+in.NotNeeded+": …' trailer")
			}
		}
		if in.ChangelogFile != "" && len(in.ChangelogTypes) > 0 && needsChangelog(in.Messages, in.ChangelogTypes) {
			changed := false
			for _, p := range in.Changed {
				changed = changed || p == in.ChangelogFile
			}
			if !changed {
				add("changelog", in.ChangelogFile, "the work has commits of a type docs.changelog.types names but no entry in "+in.ChangelogFile)
			}
		}
	}
	if in.StaleDays > 0 {
		for _, p := range in.Src.Paths() {
			if !strings.HasSuffix(strings.ToLower(p), ".md") || !core.GlobAny(in.DocGlobs, p) {
				continue
			}
			b, ok := in.Src.Read(p)
			if !ok {
				continue
			}
			v := frontMatter(string(b), in.StaleKey)
			if v == "" || !reviewDate.MatchString(v) {
				continue
			}
			d, err := time.Parse("2006-01-02", v)
			if err == nil && in.Today.Sub(d) > time.Duration(in.StaleDays)*24*time.Hour {
				add("stale", p, in.StaleKey+" is "+v+", more than "+strconv.Itoa(in.StaleDays)+" days ago; review it and update the date")
			}
		}
	}
	return out
}

// needsChangelog reports a message whose conventional type, or whose breaking change, docs.changelog.types names.
func needsChangelog(msgs, types []string) bool {
	want := map[string]bool{}
	for _, t := range types {
		want[t] = true
	}
	for _, m := range msgs {
		header, _, _ := strings.Cut(strings.TrimSpace(m), "\n")
		h := commitHeader.FindStringSubmatch(header)
		if h == nil {
			continue
		}
		breaking := h[3] == "!" || strings.Contains(m, "\nBREAKING CHANGE:") || strings.Contains(m, "\nBREAKING-CHANGE:")
		if want[h[1]] || (breaking && want["breaking"]) {
			return true
		}
	}
	return false
}

// trailer returns the value of the trailer key in a commit message (any case), if there is one.
func trailer(msg, key string) (string, bool) {
	if key == "" {
		return "", false
	}
	for _, l := range strings.Split(msg, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), key) {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

// frontMatter returns the value of key in a Markdown file's YAML front matter, or "".
func frontMatter(md, key string) string {
	md = strings.TrimPrefix(md, "\ufeff")
	if !strings.HasPrefix(md, "---\n") && !strings.HasPrefix(md, "---\r\n") {
		return ""
	}
	for _, l := range strings.Split(md, "\n")[1:] {
		l = strings.TrimRight(l, "\r")
		if l == "---" || l == "..." {
			break
		}
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == key {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}
