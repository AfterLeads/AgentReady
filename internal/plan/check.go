// Package plan holds the plan-level rules: plan check, the dependency graph and the
// ready computation behind `next`, including the parallel analysis.
package plan

import (
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/state"
)

// Check runs the plan rules over every plan, or only over the plans named. Diagnostics carry the identifiers.
func Check(s *items.Set, snap *state.Snapshot, only ...string) []items.Diag {
	want := func(plan string) bool {
		if len(only) == 0 {
			return true
		}
		for _, p := range only {
			if s.Resolve(p) == plan {
				return true
			}
		}
		return false
	}
	var out []items.Diag
	add := func(rule, sev, file, item, msg string) {
		out = append(out, items.Diag{Rule: rule, Severity: sev, File: file, Item: item, Message: msg})
	}

	// PLC-01: every approved requirement is allocated to a feature.
	allocated := map[string]bool{}
	for _, f := range s.Features {
		for _, r := range f.Requirements {
			allocated[s.Resolve(r)] = true
		}
	}
	for _, id := range sortedKeys(s.Requirements) {
		r := s.Requirements[id]
		if r.Status != "approved" || r.Priority == "wont" || allocated[id] || r.Baseline == "existing" {
			continue
		}
		add("PLC-01", items.Error, r.File, id, id+" is approved but no feature closes it: add it to a feature's requirements")
	}

	tasksOf := map[string][]*items.Task{}
	for _, id := range sortedKeys(s.Tasks) {
		t := s.Tasks[id]
		tasksOf[s.Resolve(t.Feature)] = append(tasksOf[s.Resolve(t.Feature)], t)
	}
	for _, fid := range sortedKeys(s.Features) {
		f := s.Features[fid]
		if !want(f.Plan) {
			continue
		}
		closes := map[string]bool{}
		for _, r := range f.Requirements {
			closes[s.Resolve(r)] = true
		}
		// PLC-08: a requirement the feature closes that is not approved keeps every task of it from being ready (R3),
		// and once the revision is approved the requirement changes only through a change request. The human approves
		// the requirements with the revision, so they are marked approved before it is proposed.
		for _, rid := range f.Requirements {
			if r := s.Requirements[s.Resolve(rid)]; r != nil && (r.Status == "draft" || r.Status == "proposed") {
				add("PLC-08", items.Warn, r.File, r.ID, r.ID+" is "+r.Status+" but "+fid+" closes it: its tasks become ready only "+
					"when it is approved, so set status: approved before proposing the plan (the human approves it with the revision)")
			}
		}
		// PLC-02: every feature criterion belongs to a requirement the feature closes.
		for _, a := range f.Acceptance {
			c, ok := s.Criteria[s.Resolve(a)]
			if !ok {
				continue // lint reports unknown references
			}
			if !closes[c.Requirement] {
				add("PLC-02", items.Error, f.File, fid, a+" belongs to "+c.Requirement+", which "+fid+" does not close: add "+c.Requirement+" to its requirements or move the criterion")
			}
		}
		// PLC-03: the tasks cover every criterion of the feature. A feature without tasks is not elaborated yet
		// (rolling wave) and is reported as a note.
		ts := tasksOf[fid]
		if len(ts) == 0 {
			add("PLC-05", items.Warn, f.File, fid, fid+" has no tasks yet; elaborate them before the feature starts")
			continue
		}
		covered := map[string]bool{}
		for _, t := range ts {
			for _, a := range t.Acceptance {
				covered[s.Resolve(a)] = true
			}
		}
		for _, a := range f.Acceptance {
			if !covered[s.Resolve(a)] {
				add("PLC-03", items.Error, f.File, fid, a+" is a criterion of "+fid+" but no task covers it")
			}
		}
	}
	// PLC-04: every task declares a scope.
	for _, tid := range sortedKeys(s.Tasks) {
		t := s.Tasks[tid]
		if want(t.Plan) && len(t.Scope.Paths) == 0 {
			add("PLC-04", items.Error, t.File, tid, tid+" declares no scope paths")
		}
	}
	// PLC-06: features of two active plans whose scopes overlap.
	active := func(p string) bool {
		ps := snap.Plans[p]
		return ps != nil && (ps.Status == "approved" || ps.Status == "active")
	}
	fids := sortedKeys(s.Features)
	for i, a := range fids {
		for _, b := range fids[i+1:] {
			fa, fb := s.Features[a], s.Features[b]
			if fa.Plan == fb.Plan || !active(fa.Plan) || !active(fb.Plan) || (!want(fa.Plan) && !want(fb.Plan)) {
				continue
			}
			if p := Overlap(fa.Scope, fb.Scope); p != "" {
				add("PLC-06", items.Warn, fa.File, a, a+" ("+fa.Plan+") and "+b+" ("+fb.Plan+") both change "+p)
			}
		}
	}
	// PLC-07: a feature that closes a requirement of an existing capability rebuilds it, which needs a recorded reason
	// (rebuild_reason); the plan's approval covers that reason.
	existing := map[string][]string{}
	for _, c := range s.Inventory {
		if c.Classification != "existing" {
			continue
		}
		for _, r := range c.Requirements {
			existing[s.Resolve(r)] = append(existing[s.Resolve(r)], c.ID)
		}
	}
	for _, id := range sortedKeys(s.Requirements) {
		if s.Requirements[id].Baseline == "existing" && len(existing[id]) == 0 {
			existing[id] = []string{"baseline: existing"}
		}
	}
	for _, fid := range sortedKeys(s.Features) {
		f := s.Features[fid]
		if !want(f.Plan) || strings.TrimSpace(f.RebuildReason) != "" {
			continue
		}
		for _, r := range f.Requirements {
			if caps := existing[s.Resolve(r)]; len(caps) > 0 {
				add("PLC-07", items.Error, f.File, fid, fid+" closes "+s.Resolve(r)+", which is an existing capability ("+strings.Join(caps, ", ")+
					"): plan its gaps instead, or record why it is rebuilt in rebuild_reason")
				break
			}
		}
	}
	// PLC-09, PLC-10, PLC-11: the plan's shape against the workflow the planning agent chose for it.
	for _, pid := range sortedKeys(s.Plans) {
		if want(pid) {
			out = append(out, workflowShape(s, snap, s.Plans[pid])...)
		}
	}
	// The graph: cycles and missing references.
	for _, d := range NewGraph(s).Validate() {
		if want(planOf(s, d.Item)) || d.Item == "" {
			out = append(out, d)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Severity != out[j].Severity {
			return out[i].Severity == items.Error
		}
		return out[i].Rule < out[j].Rule
	})
	return out
}

func planOf(s *items.Set, id string) string {
	switch {
	case s.Tasks[id] != nil:
		return s.Tasks[id].Plan
	case s.Features[id] != nil:
		return s.Features[id].Plan
	case s.Phases[id] != "":
		return s.Phases[id]
	}
	return id
}

// Overlap returns a path that both scope lists may change, or "". Patterns overlap when the literal part of one
// (up to the first wildcard) lies inside the literal part of the other.
func Overlap(a, b []string) string {
	for _, x := range a {
		for _, y := range b {
			px, py := literal(x), literal(y)
			if within(px, py) || within(py, px) {
				if len(px) >= len(py) {
					return x
				}
				return y
			}
		}
	}
	return ""
}

func literal(p string) []string {
	p = strings.TrimPrefix(strings.TrimSpace(p), "./")
	var out []string
	for _, seg := range strings.Split(p, "/") {
		if strings.ContainsAny(seg, "*?[{") {
			return out
		}
		if seg != "" {
			out = append(out, seg)
		}
	}
	return append(out, "\x00") // an exact path: only overlaps with itself or a pattern above it
}

// within reports whether path segments p start with the segments of prefix (a trailing exact marker excluded).
func within(p, prefix []string) bool {
	if n := len(prefix); n > 0 && prefix[n-1] == "\x00" {
		if len(p) != len(prefix) {
			return false
		}
	}
	if len(prefix) > len(p) {
		return false
	}
	for i := range prefix {
		if prefix[i] != p[i] {
			return false
		}
	}
	return true
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
