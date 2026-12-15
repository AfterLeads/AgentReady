package trace

import (
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/state"
)

// Impact is what changing a set of items would affect.
type Impact struct {
	Items        []string `json:"items"`
	Requirements []string `json:"requirements"`
	Criteria     []string `json:"criteria"`
	Specs        []string `json:"specs"`
	Features     []string `json:"features"`
	Tasks        []string `json:"tasks"`
	Tests        []string `json:"tests"`
	Reviews      []string `json:"reviews"`
	Approvals    []string `json:"approvals"`
	Unknown      []string `json:"unknown,omitempty"`
}

type set map[string]bool

func (m set) add(xs ...string) {
	for _, x := range xs {
		if x != "" {
			m[x] = true
		}
	}
}

func (m set) sorted() []string {
	out := make([]string, 0, len(m))
	for x := range m {
		out = append(out, x)
	}
	sort.Strings(out)
	return out
}

// ImpactOf follows the trace from each item to what depends on it. A requirement reaches its criteria and the
// requirements that depend on it; a specification or decision reaches the requirements and tasks that cite it; a
// feature or task reaches its criteria. From the criteria it reaches the features and tasks that verify them, the
// specifications their requirements link, the tests named for them, and the reviews and approvals of those features
// and their plans that a change would make stale: reviews not yet stale, approvals pending or approved.
func ImpactOf(s *items.Set, snap *state.Snapshot, ids []string) Impact {
	reqs, crit, specs, feats, tasks := set{}, set{}, set{}, set{}, set{}
	var in, unknown []string
	for _, raw := range ids {
		id := s.Resolve(strings.TrimSpace(raw))
		in = append(in, id)
		switch {
		case s.Requirements[id] != nil:
			reqs.add(id)
		case s.Criteria[id] != nil:
			crit.add(id)
			reqs.add(s.Criteria[id].Requirement)
		case s.Specs[id] != nil, s.ADRs[id] != nil:
			if s.Specs[id] != nil {
				specs.add(id)
			}
			for rid, r := range s.Requirements {
				if contains(r.Links.Specs, id) || contains(r.Links.Decisions, id) {
					reqs.add(rid)
				}
			}
			for tid, t := range s.Tasks {
				if contains(t.Cites, id) {
					tasks.add(tid)
				}
			}
		case s.Features[id] != nil:
			feats.add(id)
			for _, a := range s.Features[id].Acceptance {
				crit.add(s.Resolve(a))
			}
		case s.Tasks[id] != nil:
			tasks.add(id)
			for _, a := range s.Tasks[id].Acceptance {
				crit.add(s.Resolve(a))
			}
		default:
			unknown = append(unknown, raw)
		}
	}
	// Requirements that depend on an affected requirement are affected too, transitively.
	for changed := true; changed; {
		changed = false
		for rid, r := range s.Requirements {
			if reqs[rid] {
				continue
			}
			for _, d := range r.DependsOn {
				if reqs[s.Resolve(d)] {
					reqs.add(rid)
					changed = true
					break
				}
			}
		}
	}
	for rid := range reqs {
		r := s.Requirements[rid]
		if r == nil {
			continue
		}
		specs.add(r.Links.Specs...)
		if !contains(in, rid) && crit.anyOf(r) {
			continue
		}
		for _, a := range r.Acceptance {
			crit.add(a.ID)
		}
	}
	for c := range crit {
		if ref := s.Criteria[c]; ref != nil {
			reqs.add(ref.Requirement)
			specs.add(s.Requirements[ref.Requirement].Links.Specs...)
		}
	}
	for fid, f := range s.Features {
		for _, a := range f.Acceptance {
			if crit[s.Resolve(a)] {
				feats.add(fid)
			}
		}
	}
	for tid, t := range s.Tasks {
		if feats[s.Resolve(t.Feature)] && len(t.Acceptance) == 0 {
			tasks.add(tid)
		}
		for _, a := range t.Acceptance {
			if crit[s.Resolve(a)] {
				tasks.add(tid)
			}
		}
	}
	tests := set{}
	for tid := range tasks {
		if ts := snap.Tasks[tid]; ts != nil {
			for c, names := range ts.Tests {
				if crit[s.Resolve(c)] {
					tests.add(names...)
				}
			}
		}
	}
	plans := set{}
	for fid := range feats {
		plans.add(s.Features[fid].Plan)
	}
	reviews, approvals := set{}, set{}
	for id, r := range snap.Reviews {
		if r.Status != "stale" && (feats[r.Feature] || (r.Feature == "" && plans[r.Plan])) {
			reviews.add(id)
		}
	}
	for id, a := range snap.Approvals {
		if (a.Status == "pending" || a.Status == "approved") && (feats[a.Feature] || (a.Feature == "" && plans[a.Plan])) {
			approvals.add(id)
		}
	}
	return Impact{Items: in, Requirements: reqs.sorted(), Criteria: crit.sorted(), Specs: specs.sorted(),
		Features: feats.sorted(), Tasks: tasks.sorted(), Tests: tests.sorted(), Reviews: reviews.sorted(),
		Approvals: approvals.sorted(), Unknown: unknown}
}

// anyOf reports whether one of a requirement's criteria is already in the set, so that naming a single criterion
// does not pull in its siblings.
func (m set) anyOf(r *items.Requirement) bool {
	for _, a := range r.Acceptance {
		if m[a.ID] {
			return true
		}
	}
	return false
}

func contains(l []string, x string) bool {
	for _, y := range l {
		if y == x {
			return true
		}
	}
	return false
}

// FormatImpact renders an impact for a terminal.
func FormatImpact(im Impact) string {
	var b strings.Builder
	b.WriteString("impact of " + strings.Join(im.Items, ", ") + "\n")
	for _, part := range []struct {
		name string
		ids  []string
	}{{"requirements", im.Requirements}, {"criteria", im.Criteria}, {"specifications", im.Specs},
		{"features", im.Features}, {"tasks", im.Tasks}, {"tests", im.Tests}, {"reviews", im.Reviews},
		{"approvals", im.Approvals}} {
		b.WriteString("  " + part.name + ": " + list(part.ids) + "\n")
	}
	if len(im.Unknown) > 0 {
		b.WriteString("  unknown: " + strings.Join(im.Unknown, ", ") + "\n")
	}
	return b.String()
}
