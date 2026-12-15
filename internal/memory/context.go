package memory

import (
	"sort"
	"strings"
)

// Subject is what context is asked for: a role, an activity, and the components and tags of a task or feature.
type Subject struct {
	Role       string
	Activity   string
	Components []string
	Tags       []string
}

// Read is one place to read: a memory file, or one "## " section of it.
type Read struct {
	File    string `json:"file"`
	Section string `json:"section,omitempty"`
	Why     string `json:"why"`
}

// Resolve evaluates the loading map against a subject and returns the places to read, each once, in map
// order. {component} and {name} are filled from the subject; a tag rule "integration:*" matches the tags
// "integration:stripe" and gives {name} = stripe.
func Resolve(rules []MapRule, s Subject) []Read {
	var out []Read
	seen := map[string]bool{}
	add := func(spec, why string) {
		file, section, _ := strings.Cut(spec, "#")
		key := file + "#" + strings.ToLower(section)
		if seen[key] || seen[file+"#"] {
			return
		}
		seen[key] = true
		out = append(out, Read{File: file, Section: section, Why: why})
	}
	for _, r := range rules {
		switch w := r.When.(type) {
		case string:
			if w == "always" {
				for _, x := range r.Read {
					add(x, "always")
				}
			}
		case map[string]any:
			for k, v := range w {
				pat, _ := v.(string)
				switch k {
				case "role":
					if s.Role != "" && match(pat, s.Role) {
						for _, x := range r.Read {
							add(x, "role "+s.Role)
						}
					}
				case "activity":
					if s.Activity != "" && match(pat, s.Activity) {
						for _, x := range r.Read {
							add(x, "activity "+s.Activity)
						}
					}
				case "component":
					for _, c := range s.Components {
						if match(pat, c) {
							for _, x := range r.Read {
								add(strings.ReplaceAll(x, "{component}", c), "component "+c)
							}
						}
					}
				case "tag":
					for _, t := range s.Tags {
						if match(pat, t) {
							name := t
							if i := strings.Index(t, ":"); i >= 0 {
								name = t[i+1:]
							}
							for _, x := range r.Read {
								add(strings.ReplaceAll(x, "{name}", name), "tag "+t)
							}
						}
					}
				}
			}
		}
	}
	return out
}

func match(pat, v string) bool {
	if pat == "*" || pat == v {
		return true
	}
	if strings.HasSuffix(pat, "*") {
		return strings.HasPrefix(v, strings.TrimSuffix(pat, "*"))
	}
	return false
}

// Section returns the lines of one "## " section of a file (heading included), or the whole file when section is
// empty; ok is false when the section does not exist.
func Section(data []byte, section string) (string, bool) {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	if section == "" {
		return s, true
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "## ") && strings.EqualFold(strings.TrimSpace(l[3:]), section) {
			end := len(lines)
			for j := i + 1; j < len(lines); j++ {
				if strings.HasPrefix(lines[j], "## ") || strings.HasPrefix(lines[j], "# ") {
					end = j
					break
				}
			}
			return strings.TrimRight(strings.Join(lines[i:end], "\n"), "\n") + "\n", true
		}
	}
	return "", false
}

// Related are the live entries outside the listed files whose tags meet the subject's tags or components, most tags
// in common first.
func Related(es []Entry, s Subject, listed map[string]bool, today string) []Entry {
	want := map[string]bool{}
	for _, t := range s.Tags {
		want[strings.ToLower(t)] = true
	}
	for _, c := range s.Components {
		want[strings.ToLower(c)] = true
		want["component:"+strings.ToLower(c)] = true
	}
	type scored struct {
		e Entry
		n int
	}
	var hits []scored
	for _, e := range es {
		if listed[e.File] || !Live(e, today) {
			continue
		}
		n := 0
		for _, t := range e.Tags {
			if want[t] {
				n++
			}
		}
		if n > 0 {
			hits = append(hits, scored{e, n})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].n > hits[j].n })
	out := []Entry{}
	for _, h := range hits {
		out = append(out, h.e)
	}
	return out
}
