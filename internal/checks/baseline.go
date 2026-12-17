package checks

import (
	"sort"
	"time"

	"github.com/afterleads/agentready/internal/core"
)

// BaselineEntry accepts up to Count findings of one check and rule in one file: problems that were there when a
// human accepted them, so that only new ones fail.
type BaselineEntry struct {
	Check string `json:"check"`
	Rule  string `json:"rule"`
	File  string `json:"file"`
	Count int    `json:"count"`
}

// Baseline is the accepted findings, as 'agentready check accept' writes them.
type Baseline struct {
	Version  int             `json:"version"`
	Accepted string          `json:"accepted"` // when, RFC 3339
	Reason   string          `json:"reason"`
	Entries  []BaselineEntry `json:"entries"`
}

// Exception excuses one check's findings (one rule's, when Rule is set) in the files Paths matches until the end of
// the day Until (YYYY-MM-DD).
type Exception struct {
	Check  string   `json:"check"`
	Rule   string   `json:"rule,omitempty"`
	Paths  []string `json:"paths"`
	Until  string   `json:"until"`
	Reason string   `json:"reason"`
}

// Active reports whether the exception still applies on day today.
func (x Exception) Active(today time.Time) bool {
	until, err := time.Parse("2006-01-02", x.Until)
	if err != nil {
		return false
	}
	y, m, d := today.Date()
	return !time.Date(y, m, d, 0, 0, 0, 0, time.UTC).After(until)
}

func (x Exception) covers(f Finding) bool {
	return x.Check == f.Check && (x.Rule == "" || x.Rule == f.Rule) && core.GlobAny(x.Paths, f.File)
}

// Sorted is the findings of a run divided by what decides them: new ones fail, known ones are in the baseline,
// excepted ones fall under an active exception.
type Sorted struct {
	New      []Finding `json:"new"`
	Known    []Finding `json:"known"`
	Excepted []Finding `json:"excepted"`
	// Expired are exceptions whose date has passed: they excuse nothing any more.
	Expired []Exception `json:"expired,omitempty"`
}

func key(check, rule, file string) string { return check + "\x00" + rule + "\x00" + file }

// Apply divides found by the exceptions, then the baseline. Each baseline entry accepts at most its count, in the
// order the findings come.
func Apply(found []Finding, b Baseline, xs []Exception, today time.Time) Sorted {
	s := Sorted{New: []Finding{}, Known: []Finding{}, Excepted: []Finding{}}
	left := map[string]int{}
	for _, e := range b.Entries {
		left[key(e.Check, e.Rule, e.File)] += e.Count
	}
	for _, x := range xs {
		if !x.Active(today) {
			s.Expired = append(s.Expired, x)
		}
	}
next:
	for _, f := range found {
		for _, x := range xs {
			if x.Active(today) && x.covers(f) {
				s.Excepted = append(s.Excepted, f)
				continue next
			}
		}
		if k := key(f.Check, f.Rule, f.File); left[k] > 0 {
			left[k]--
			s.Known = append(s.Known, f)
			continue
		}
		s.New = append(s.New, f)
	}
	return s
}

// Entries counts findings by check, rule and file, sorted, for a new baseline.
func Entries(found []Finding) []BaselineEntry {
	n := map[string]*BaselineEntry{}
	for _, f := range found {
		k := key(f.Check, f.Rule, f.File)
		if n[k] == nil {
			n[k] = &BaselineEntry{Check: f.Check, Rule: f.Rule, File: f.File}
		}
		n[k].Count++
	}
	out := make([]BaselineEntry, 0, len(n))
	for _, e := range n {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		return key(out[i].Check, out[i].Rule, out[i].File) < key(out[j].Check, out[j].Rule, out[j].File)
	})
	return out
}
