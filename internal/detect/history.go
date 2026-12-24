package detect

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/gitx"
)

// History is the history analysis of an existing project: where change concentrates, which areas are
// active, and the commit, branch and merge conventions to follow.
type History struct {
	Window       int          `json:"window_days"`
	Commits      int          `json:"commits"`      // in the window
	Hotspots     []Hotspot    `json:"hotspots"`     // files by change count in the window, most first (at most 10)
	Activity     []AreaActive `json:"activity"`     // last commit per top-level directory, newest first
	Conventional float64      `json:"conventional"` // share of commit subjects in the Conventional Commits form, 0..1
	CommitStyle  string       `json:"commit_style"` // conventional | mixed | free
	Types        []string     `json:"commit_types,omitempty"`
	Branches     []string     `json:"branch_patterns"` // prefixes of local and remote branch names, most used first
	MergeStyle   string       `json:"merge_style"`     // merge-commits | linear | mixed | none
	Merges       int          `json:"merges"`
}

// Hotspot is a file and how often it changed.
type Hotspot struct {
	Path    string `json:"path"`
	Changes int    `json:"changes"`
}

// AreaActive is the last activity of a top-level directory ("." for files at the root).
type AreaActive struct {
	Area string `json:"area"`
	Last string `json:"last"` // date of the newest commit touching it, YYYY-MM-DD
}

var conventional = regexp.MustCompile(`^([a-z]+)(\([^)]*\))?!?: \S`)

// AnalyseHistory reads the git history of the repository at root up to now. It never changes the repository.
func AnalyseHistory(root string, now time.Time, windowDays int) (*History, error) {
	r := gitx.Repo{Dir: root}
	h := &History{Window: windowDays, Hotspots: []Hotspot{}, Activity: []AreaActive{}, Branches: []string{}, MergeStyle: "none"}
	if _, ok, err := r.RevParse("HEAD"); err != nil || !ok {
		return h, err
	}
	since := now.AddDate(0, 0, -windowDays)
	// One record per commit: a marker line with date, parents and subject, then the changed files, written as they are
	// named (core.quotePath off), not as octal escapes.
	out, err := r.Run("-c", "core.quotePath=false", "log", "--no-renames", "--name-only", "--format=%x1e%cI%x1f%P%x1f%s", "HEAD")
	if err != nil {
		return nil, err
	}
	changes := map[string]int{}
	last := map[string]string{}
	var subjects []string
	types := map[string]int{}
	merges, total := 0, 0
	for _, rec := range strings.Split(out, "\x1e") {
		rec = strings.TrimSpace(rec)
		if rec == "" {
			continue
		}
		lines := strings.Split(rec, "\n")
		head := strings.SplitN(lines[0], "\x1f", 3)
		if len(head) < 3 {
			continue
		}
		date, parents, subject := head[0], strings.Fields(head[1]), head[2]
		total++
		if len(parents) > 1 {
			merges++
			continue // a merge's files are its branch's commits, counted there
		}
		subjects = append(subjects, subject)
		if m := conventional.FindStringSubmatch(subject); m != nil {
			types[m[1]]++
		}
		// The commit date carries its own offset, so it is compared as a time, not as text.
		at, terr := time.Parse(time.RFC3339, date)
		inWindow := terr == nil && !at.Before(since)
		if inWindow {
			h.Commits++
		}
		day := date
		if len(day) >= 10 {
			day = day[:10]
		}
		for _, f := range lines[1:] {
			f = strings.TrimSpace(f)
			if f == "" {
				continue
			}
			if inWindow {
				changes[f]++
			}
			area := "."
			if i := strings.Index(f, "/"); i > 0 {
				area = f[:i]
			}
			if day > last[area] {
				last[area] = day
			}
		}
	}
	for f, n := range changes {
		h.Hotspots = append(h.Hotspots, Hotspot{f, n})
	}
	sort.Slice(h.Hotspots, func(i, j int) bool {
		if h.Hotspots[i].Changes != h.Hotspots[j].Changes {
			return h.Hotspots[i].Changes > h.Hotspots[j].Changes
		}
		return h.Hotspots[i].Path < h.Hotspots[j].Path
	})
	if len(h.Hotspots) > 10 {
		h.Hotspots = h.Hotspots[:10]
	}
	for a, d := range last {
		h.Activity = append(h.Activity, AreaActive{a, d})
	}
	sort.Slice(h.Activity, func(i, j int) bool {
		if h.Activity[i].Last != h.Activity[j].Last {
			return h.Activity[i].Last > h.Activity[j].Last
		}
		return h.Activity[i].Area < h.Activity[j].Area
	})
	conv := 0
	for _, n := range types {
		conv += n
	}
	if len(subjects) > 0 {
		h.Conventional = float64(int(float64(conv)/float64(len(subjects))*100+0.5)) / 100
	}
	switch {
	case len(subjects) == 0:
		h.CommitStyle = "free"
	case h.Conventional >= 0.8:
		h.CommitStyle = "conventional"
	case h.Conventional >= 0.3:
		h.CommitStyle = "mixed"
	default:
		h.CommitStyle = "free"
	}
	h.Types = ranked(types)
	h.Merges = merges
	switch {
	case total <= 1:
		h.MergeStyle = "none"
	case merges == 0:
		h.MergeStyle = "linear"
	case merges*3 >= total-merges: // about one merge for every few commits: work lands through merges
		h.MergeStyle = "merge-commits"
	default:
		h.MergeStyle = "mixed"
	}
	refs, err := r.Run("for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	prefixes := map[string]int{}
	seen := map[string]bool{}
	for _, ref := range strings.Fields(refs) {
		if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
			ref = name
		} else if name, ok := strings.CutPrefix(ref, "refs/remotes/"); ok {
			if _, after, ok := strings.Cut(name, "/"); ok {
				ref = after
			}
		}
		if seen[ref] || ref == "HEAD" || ref == "main" || ref == "master" || ref == "develop" || ref == "trunk" {
			continue // a branch and its remote copy count once; the long-lived branches have no pattern
		}
		seen[ref] = true
		if i := strings.IndexAny(ref, "/-_"); i > 0 {
			prefixes[ref[:i+1]+"*"]++
		} else {
			prefixes["(no prefix)"]++
		}
	}
	h.Branches = ranked(prefixes)
	return h, nil
}

// ranked lists the keys by count, most first, then by name.
func ranked(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		if m[out[i]] != m[out[j]] {
			return m[out[i]] > m[out[j]]
		}
		return out[i] < out[j]
	})
	return out
}

// FormatHistory renders the analysis as text.
func FormatHistory(h *History) string {
	var b strings.Builder
	b.WriteString("History (" + strconv.Itoa(h.Window) + " days): " + strconv.Itoa(h.Commits) + " commits\n")
	if len(h.Hotspots) > 0 {
		b.WriteString("  hotspots:\n")
		for _, x := range h.Hotspots {
			b.WriteString("    " + strconv.Itoa(x.Changes) + "  " + x.Path + "\n")
		}
	}
	if len(h.Activity) > 0 {
		b.WriteString("  last activity:\n")
		for _, a := range h.Activity {
			b.WriteString("    " + a.Last + "  " + a.Area + "\n")
		}
	}
	b.WriteString("  commits: " + h.CommitStyle + " (" + strconv.Itoa(int(h.Conventional*100+0.5)) + "% Conventional")
	if len(h.Types) > 0 {
		b.WriteString("; types " + strings.Join(h.Types, ", "))
	}
	b.WriteString(")\n")
	if len(h.Branches) > 0 {
		b.WriteString("  branches: " + strings.Join(h.Branches, ", ") + "\n")
	}
	b.WriteString("  merges: " + h.MergeStyle + " (" + strconv.Itoa(h.Merges) + " merge commits)\n")
	return b.String()
}
