package engine

import (
	"slices"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/state"
)

// LazyMerge is one merge Lazy mode approved without a person, as the checkpoint report shows it.
type LazyMerge struct {
	Feature  string   `json:"feature"`
	Title    string   `json:"title,omitempty"`
	Area     string   `json:"area,omitempty"`
	Tier     string   `json:"tier"`
	Decision string   `json:"decision"`
	Reasons  []string `json:"reasons"`
	Why      []string `json:"why"`
	Commit   string   `json:"commit,omitempty"`
	Target   string   `json:"target,omitempty"`
	At       string   `json:"at"`
	Files    []string `json:"files"`
	Evidence []string `json:"evidence"` // what the verdict rested on, in plain words
	Try      []string `json:"try"`      // what the person can do to see it working, from the feature's human test
	First    bool     `json:"look_first"`
}

// LazyReport is the checkpoint report: every merge the mandate approved since the person's last look, the ones to
// look at first on top, and the trust each area has earned.
type LazyReport struct {
	Since  string                     `json:"since,omitempty"` // the last checkpoint; empty before the first
	Merges []*LazyMerge               `json:"merges"`
	Max    int                        `json:"max_unseen_merges"`
	Areas  map[string]*state.LazyArea `json:"areas"`
}

// LazyReport builds the checkpoint report from the worklog. It reads only.
func (e *Engine) LazyReport() (*LazyReport, error) {
	r := &LazyReport{Merges: []*LazyMerge{}, Max: e.lazyHolds().MaxUnseenMerges, Areas: map[string]*state.LazyArea{}}
	type done struct{ commit, before string }
	merged := map[string]done{}
	err := e.Log.Each(func(ev eventlog.Event) error {
		switch ev.Type {
		case "mandate.checkpoint":
			r.Since = ev.TS
			looked := map[string]bool{}
			for _, f := range ev.Strs("features") {
				looked[strings.SplitN(f, " ", 2)[0]] = true
			}
			_, listed := ev.Data["features"]
			r.Merges = slices.DeleteFunc(r.Merges, func(m *LazyMerge) bool { return !listed || looked[m.Feature] })
		case "merge.completed":
			d := done{commit: ev.Str("commit")}
			if ps := ev.Strs("parents"); len(ps) > 0 {
				d.before = ps[0]
			}
			merged[ev.Subject["feature"]] = d
		case "lazy.decided":
			id := ev.Subject["feature"]
			m := &LazyMerge{Feature: id, Tier: ev.Str("tier"), Decision: ev.Str("decision"), Reasons: orEmpty(ev.Strs("reasons")),
				Why: orEmpty(ev.Strs("why")), Target: ev.Str("target"), At: ev.TS, Files: []string{}, Evidence: []string{}, Try: []string{}}
			if d, ok := merged[id]; ok {
				m.Commit = d.commit
				if d.before != "" && d.commit != "" {
					if fs, err := e.Repo.ChangedFiles(d.before, d.commit); err == nil {
						m.Files = fs
					}
				}
			}
			r.Merges = append(r.Merges, m)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	for _, m := range r.Merges {
		if f := s.Features[m.Feature]; f != nil {
			m.Title, m.Area = f.Title, f.Epic
			if f.HumanTest != nil {
				for _, st := range f.HumanTest.Steps {
					m.Try = append(m.Try, strings.TrimSpace(st.Do)+" → "+strings.TrimSpace(st.Expect))
				}
			}
		}
		if fs := e.State.Features[m.Feature]; fs != nil {
			if mu := fs.Mutation; mu != nil && mu.Planted > 0 {
				m.Evidence = append(m.Evidence, "the tests caught "+itoa(mu.Caught)+" of "+itoa(mu.Planted)+" planted faults")
			}
			if sr := fs.SealedRun; sr != nil && sr.Passed {
				m.Evidence = append(m.Evidence, "the hidden sealed tests pass")
			}
		}
		m.Evidence = append(m.Evidence, m.Reasons...)
		// Look first at what carries the most risk, at what waited for a checkpoint, and at anything with an open why.
		m.First = m.Tier >= "T2" || m.Decision == "checkpoint" || len(m.Why) > 0
	}
	sort.SliceStable(r.Merges, func(i, j int) bool {
		a, b := r.Merges[i], r.Merges[j]
		if a.First != b.First {
			return a.First
		}
		return a.Tier > b.Tier
	})
	for k, v := range e.State.LazyAreas {
		r.Areas[k] = v
	}
	return r, nil
}

// InboxItem is one thing that waits on the person, with the command that answers it.
type InboxItem struct {
	What    string `json:"what"`
	Command string `json:"command"`
	Why     string `json:"why,omitempty"`
	Blocks  bool   `json:"blocks"` // the run cannot go on until the person answers
}

// LazyInbox lists everything that waits on the person in one place, what blocks the run first. It reads only.
func (e *Engine) LazyInbox(planID string) ([]*InboxItem, error) {
	out := []*InboxItem{}
	add := func(blocks bool, what, cmd, why string) {
		for _, it := range out {
			if it.Command == cmd {
				return
			}
		}
		out = append(out, &InboxItem{What: what, Command: cmd, Why: why, Blocks: blocks})
	}
	if n := len(e.State.LazyUnseen); n > 0 {
		max := e.lazyHolds().MaxUnseenMerges
		why := "the mandate waits for you after " + itoa(max)
		if n >= max {
			why = itoa(n) + " merges since your last look: the mandate approves nothing more until you look"
		}
		add(n >= max, "look at the "+itoa(n)+" merges approved for you, then record it with 'agentready mandate checkpoint'",
			"agentready lazy report", why)
	}
	if st, err := e.LazyNext(planID); err == nil && st.Who == StepPerson && st.Command != "agentready mandate checkpoint" {
		add(true, st.What, st.Command, st.Why)
	}
	reqs, err := e.RequestList("pending")
	if err != nil {
		return nil, err
	}
	for _, v := range reqs {
		why := v.Request.Kind
		if v.Request.Exact != "" {
			why += ": " + v.Request.Exact
		}
		add(false, "decide the agent's request "+v.ID, "agentready approve "+v.ID, why)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Blocks && !out[j].Blocks })
	return out, nil
}
