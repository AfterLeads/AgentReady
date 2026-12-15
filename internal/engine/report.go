package engine

import (
	"encoding/json"
	"sort"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/state"
)

// Change is one thing that moved between two vault states.
type Change struct {
	Kind string `json:"kind"` // plan, phase, feature, task, criterion, item
	ID   string `json:"id"`
	From string `json:"from"`
	To   string `json:"to"`
}

// StatePoint names one end of a comparison.
type StatePoint struct {
	Rev    string `json:"rev"`
	Commit string `json:"commit,omitempty"`
	Event  int64  `json:"event"`
}

// ProgressDiff is the difference between two tagged vault states.
type ProgressDiff struct {
	From    StatePoint     `json:"from"`
	To      StatePoint     `json:"to"`
	Events  int64          `json:"events"`
	Changes []Change       `json:"changes"`
	Counts  map[string]int `json:"counts"` // per kind
}

// snapshotAt reads the committed snapshot of a vault state; rev is a tag or a commit.
func (e *Engine) snapshotAt(rev string) (*state.Snapshot, string, error) {
	commit, ok, err := e.V.Repo().RevParse(rev + "^{commit}")
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "", core.M("AR-E0111", "{rev}", rev)
	}
	b, ok, err := e.V.Show(commit, "state/state.json")
	if err != nil {
		return nil, "", err
	}
	s := state.New()
	if ok {
		if err := json.Unmarshal(b, s); err != nil {
			return nil, "", core.M("AR-E0114", "{file}", rev, "{reason}", "its snapshot cannot be read: "+err.Error())
		}
	}
	s.Normalise()
	return s, commit, nil
}

// ProgressSince compares the vault state at from with the state at to, or with the current state when to is empty.
func (e *Engine) ProgressSince(from, to string) (*ProgressDiff, error) {
	a, ca, err := e.snapshotAt(from)
	if err != nil {
		return nil, err
	}
	b, cb := e.State, ""
	toName := "now"
	if to != "" {
		if b, cb, err = e.snapshotAt(to); err != nil {
			return nil, err
		}
		toName = to
	}
	d := &ProgressDiff{From: StatePoint{Rev: from, Commit: ca, Event: a.LastSeq}, To: StatePoint{Rev: toName, Commit: cb, Event: b.LastSeq},
		Events: b.LastSeq - a.LastSeq, Changes: []Change{}, Counts: map[string]int{}}
	add := func(kind, id, x, y string) {
		if x != y {
			d.Changes = append(d.Changes, Change{Kind: kind, ID: id, From: x, To: y})
			d.Counts[kind]++
		}
	}
	for _, id := range keyUnion(keys(a.Plans), keys(b.Plans)) {
		add("plan", id, planStatus(a.Plans[id]), planStatus(b.Plans[id]))
	}
	for _, id := range keyUnion(keys(a.Phases), keys(b.Phases)) {
		add("phase", id, phaseStatus(a.Phases[id]), phaseStatus(b.Phases[id]))
	}
	for _, id := range keyUnion(keys(a.Features), keys(b.Features)) {
		add("feature", id, featureStatus(a.Features[id]), featureStatus(b.Features[id]))
	}
	for _, id := range keyUnion(keys(a.Tasks), keys(b.Tasks)) {
		add("task", id, taskStatusIn(a, id), taskStatusIn(b, id))
	}
	for _, id := range keyUnion(keys(a.Verified), keys(b.Verified)) {
		add("criterion", id, verifiedStatus(a.Verified, id), verifiedStatus(b.Verified, id))
	}
	for _, id := range keyUnion(keys(a.Items), keys(b.Items)) {
		_, x := a.Items[id]
		_, y := b.Items[id]
		add("item", id, present(x), present(y))
	}
	return d, nil
}

func keyUnion(x, y []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range [][]string{x, y} {
		for _, k := range l {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	sort.Strings(out)
	return out
}

func present(ok bool) string {
	if ok {
		return "created"
	}
	return "absent"
}

func planStatus(p *state.Plan) string {
	if p == nil {
		return "absent"
	}
	return p.Status
}

func phaseStatus(p *state.Phase) string {
	if p == nil || p.Status == "" {
		return "open"
	}
	return p.Status
}

func featureStatus(f *state.Feature) string {
	switch {
	case f == nil:
		return "planned"
	case f.MergedAt != "":
		return "merged"
	case f.Status == "":
		return "planned"
	}
	return f.Status
}

func taskStatusIn(s *state.Snapshot, id string) string {
	t := s.Tasks[id]
	if t == nil {
		return "planned"
	}
	return TaskSummary(t, s.Features[t.Feature])
}

func verifiedStatus(m map[string]string, id string) string {
	if _, ok := m[id]; ok {
		return "verified"
	}
	return "not verified"
}
