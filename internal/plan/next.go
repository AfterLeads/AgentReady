package plan

import (
	"sort"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/state"
)

// Unit is one candidate task with what to do next or why it cannot start.
type Unit struct {
	Task    string   `json:"task"`
	Title   string   `json:"title"`
	Feature string   `json:"feature"`
	Plan    string   `json:"plan"`
	Phase   string   `json:"phase,omitempty"`
	Ready   bool     `json:"ready"`
	Do      []string `json:"do,omitempty"`      // the commands to run, in order
	Reasons []string `json:"reasons,omitempty"` // every unmet condition (Definition of Ready)
	Scope   []string `json:"scope,omitempty"`
}

// Overlap names two units whose scopes overlap.
type OverlapPair struct {
	A    string `json:"a"`
	B    string `json:"b"`
	Path string `json:"path"`
}

// NextResult is what `next` prints.
type NextResult struct {
	Ready      []Unit        `json:"ready"`
	InProgress []Unit        `json:"in_progress,omitempty"`
	Waiting    []Unit        `json:"waiting,omitempty"`
	Awaiting   []string      `json:"awaiting,omitempty"` // human items and escalations when nothing is ready
	Parallel   []Unit        `json:"parallel,omitempty"`
	Overlaps   []OverlapPair `json:"overlaps,omitempty"`
}

// Next evaluates every open task of every plan in priority and roadmap order. session is the acting
// session, for the lease condition; parallel > 0 also selects independent units.
func Next(s *items.Set, snap *state.Snapshot, session string, parallel int) NextResult {
	return NextWith(s, snap, Env{Session: session}, parallel)
}

// Env is what readiness needs beyond the items and the snapshot.
type Env struct {
	Session string
	// Now decides lease expiry; the zero time treats every lease as live.
	Now time.Time
	// Drift returns the drifted files a unit of work rests on; nil means no drift check.
	Drift func(feature, task string) []string
	// Change returns the open change request and the files a unit of work rests on that it changes; work on them
	// waits for its decision. nil means no check.
	Change func(feature, task string) (string, []string)
}

// LeaseLive reports whether a lease still holds at now.
func LeaseLive(l *state.Lease, now time.Time) bool {
	if l == nil {
		return false
	}
	if now.IsZero() {
		return true
	}
	exp, err := core.ParseTime(l.Expires)
	return err != nil || now.Before(exp)
}

// openQuestions maps each item to the open questions that block it.
func openQuestions(s *items.Set) map[string][]string {
	openQ := map[string][]string{}
	for _, q := range s.Questions {
		if q.Status == "open" {
			for _, b := range q.Blocks {
				openQ[s.Resolve(b)] = append(openQ[s.Resolve(b)], q.ID)
			}
		}
	}
	return openQ
}

// Readiness evaluates the Definition of Ready of one task and returns every unmet condition.
func Readiness(s *items.Set, snap *state.Snapshot, taskID string, env Env) []string {
	t := s.Tasks[s.Resolve(taskID)]
	if t == nil {
		return []string{"R2 " + taskID + " does not exist"}
	}
	f := s.Features[s.Resolve(t.Feature)]
	if f == nil {
		return []string{"R2 feature " + t.Feature + " does not exist"}
	}
	r := reasons(s, snap, NewGraph(s), t, f, env, openQuestions(s))
	if ts := snap.Tasks[t.ID]; ts != nil && ts.Work == "blocked" {
		r = append([]string{BlockedReason(t.ID, ts)}, r...)
	}
	if fs := snap.Features[f.ID]; fs == nil || fs.StartedAt == "" {
		r = append([]string{"R2 feature " + f.ID + " is not started: run 'agentready feature start " + f.ID + "'"}, r...)
	}
	return r
}

// NextWith is Next with the full readiness environment.
func NextWith(s *items.Set, snap *state.Snapshot, env Env, parallel int) NextResult {
	g := NewGraph(s)
	var res NextResult
	if snap.Stop != nil {
		res.Awaiting = append(res.Awaiting, "stop: "+snap.Stop.Reason+" (a human clears it with 'agentready stop --clear')")
	}
	openQ := openQuestions(s)
	byFeature := map[string][]string{} // one pass over the tasks, not one per feature
	for _, t := range s.Tasks {
		fid := s.Resolve(t.Feature)
		byFeature[fid] = append(byFeature[fid], t.ID)
	}
	for _, fid := range orderedFeatures(s) {
		f := s.Features[fid]
		fs := snap.Features[fid]
		if fs != nil && fs.MergedAt != "" {
			continue
		}
		for _, tid := range g.TopoTasks(byFeature[fid]) {
			t := s.Tasks[tid]
			ts := snap.Tasks[tid]
			u := Unit{Task: tid, Title: t.Title, Feature: fid, Plan: f.Plan, Phase: f.Phase, Scope: t.Scope.Paths}
			if ts != nil && ts.Work == "done" {
				continue
			}
			if ts != nil && ts.Work == "blocked" {
				u.Reasons = []string{BlockedReason(tid, ts)}
				res.Waiting = append(res.Waiting, u)
				continue
			}
			if ts != nil && (ts.Work == "active" || ts.Work == "in_progress") && LeaseLive(ts.Lease, env.Now) {
				holder := ""
				if ts.Lease != nil {
					holder = ts.Lease.Session
				}
				u.Reasons = []string{"in progress" + by(holder)}
				res.InProgress = append(res.InProgress, u)
				continue
			}
			u.Reasons = reasons(s, snap, g, t, f, env, openQ)
			if len(u.Reasons) == 0 {
				u.Ready = true
				if fs == nil || fs.StartedAt == "" {
					u.Do = append(u.Do, "agentready feature start "+fid)
				}
				u.Do = append(u.Do, "agentready task start "+tid)
				res.Ready = append(res.Ready, u)
			} else {
				res.Waiting = append(res.Waiting, u)
			}
		}
	}
	if len(res.Ready) == 0 {
		res.Awaiting = append(res.Awaiting, awaiting(s, snap)...)
	}
	if parallel > 0 {
		res.Parallel, res.Overlaps = pickParallel(s, g, res.Ready, parallel)
	}
	return res
}

func by(session string) string {
	if session == "" {
		return ""
	}
	return " by " + session
}

// orderedFeatures lists features by plan priority, then roadmap order; features outside any roadmap come last.
func orderedFeatures(s *items.Set) []string {
	plans := sortedKeys(s.Plans)
	sort.SliceStable(plans, func(i, j int) bool { return s.Plans[plans[i]].Priority < s.Plans[plans[j]].Priority })
	var out []string
	seen := map[string]bool{}
	for _, pid := range plans {
		for _, ph := range s.Plans[pid].Roadmap {
			for _, ep := range ph.Epics {
				for _, f := range ep.Features {
					f = s.Resolve(f)
					if s.Features[f] != nil && !seen[f] {
						seen[f] = true
						out = append(out, f)
					}
				}
			}
		}
	}
	for _, f := range sortedKeys(s.Features) {
		if !seen[f] {
			out = append(out, f)
		}
	}
	return out
}

func reasons(s *items.Set, snap *state.Snapshot, _ *Graph, t *items.Task, f *items.Feature, env Env, openQ map[string][]string) []string {
	var r []string
	// R1: the plan revision is approved.
	ps := snap.Plans[f.Plan]
	if ps == nil || (ps.Status != "approved" && ps.Status != "active") {
		st := "draft"
		if ps != nil && ps.Status != "" {
			st = ps.Status
		}
		r = append(r, "R1 plan "+f.Plan+" is "+st+": work starts under an approved revision")
	}
	if f.Epic == "" {
		r = append(r, "R1 "+f.ID+" is not in "+f.Plan+"'s roadmap")
	}
	if env.Drift != nil {
		for _, file := range env.Drift(f.ID, t.ID) {
			r = append(r, "R1 "+file+" changed since the approved revision (drift): restore it, or open a change request with 'agentready pcr open'")
		}
	}
	if env.Change != nil {
		if pcr, files := env.Change(f.ID, t.ID); len(files) > 0 {
			r = append(r, "R1 "+strings.Join(files, ", ")+" under change in "+pcr+": work waits for its decision ('agentready pcr show "+pcr+"')")
		}
	}
	// R2: dependencies.
	for _, d := range t.DependsOn {
		d = s.Resolve(d)
		dt := s.Tasks[d]
		if dt == nil {
			r = append(r, "R2 dependency "+d+" does not exist")
			continue
		}
		if s.Resolve(dt.Feature) == f.ID {
			if st := snap.Tasks[d]; st == nil || st.Work != "done" {
				r = append(r, "R2 waits for "+d+" to be done")
			}
		} else if !merged(snap, s.Resolve(dt.Feature)) {
			r = append(r, "R2 waits for "+d+" ("+s.Resolve(dt.Feature)+") to be merged")
		}
	}
	for _, d := range f.DependsOn {
		d = s.Resolve(d)
		switch core.KindOf(d) {
		case core.KindPHASE:
			if ph := snap.Phases[d]; ph == nil || ph.Status != "closed" {
				r = append(r, "R2 waits for phase "+d+" to be closed")
			}
		case core.KindFEAT:
			if !merged(snap, d) && !integrated(snap, d) {
				r = append(r, "R2 waits for "+d+" to be merged")
			}
		}
	}
	for _, d := range s.Plans[f.Plan].DependsOn {
		d = s.Resolve(d)
		if ps := snap.Plans[d]; ps == nil || ps.Status != "completed" {
			r = append(r, "R2 plan "+f.Plan+" waits for plan "+d+" to be completed")
		}
	}
	// R3: every requirement the task's criteria belong to is approved and not deprecated.
	reqs := map[string]bool{}
	for _, a := range t.Acceptance {
		if c := s.Criteria[s.Resolve(a)]; c != nil {
			reqs[c.Requirement] = true
		}
	}
	for _, rid := range sortedKeys(reqs) {
		if req := s.Requirements[rid]; req != nil && req.Status != "approved" {
			r = append(r, "R3 "+rid+" is "+req.Status+", not approved")
		}
	}
	// R4: no open question blocks the task, its feature or its requirements.
	for _, item := range append([]string{t.ID, f.ID}, sortedKeys(reqs)...) {
		for _, q := range openQ[item] {
			r = append(r, "R4 open question "+q+" blocks "+item)
		}
	}
	// R5: every criterion has a verification method and level.
	for _, a := range t.Acceptance {
		if c := s.Criteria[s.Resolve(a)]; c != nil && (c.Verify.Method == "" || c.Verify.Level == "") {
			r = append(r, "R5 "+c.ID+" has no verification method or level")
		}
	}
	// R6: scope and steps.
	if len(t.Scope.Paths) == 0 {
		r = append(r, "R6 no scope paths are declared")
	}
	if len(t.Steps) == 0 {
		r = append(r, "R6 no steps are declared")
	}
	// R7: open escalations or blocking requests.
	for _, id := range sortedKeys(snap.Escalations) {
		e := snap.Escalations[id]
		if e.Status == "open" && (e.Subject == t.ID || e.Subject == f.ID) {
			r = append(r, "R7 escalation "+id+" is open for "+e.Subject)
		}
	}
	// R8: the lease is free or held by the acting session.
	if ts := snap.Tasks[t.ID]; ts != nil && ts.Lease != nil && ts.Lease.Session != env.Session && LeaseLive(ts.Lease, env.Now) {
		r = append(r, "R8 the task is leased by "+ts.Lease.Session+" until "+ts.Lease.Expires)
	}
	// R9: the stop sentinel.
	if snap.Stop != nil {
		r = append(r, "R9 work is stopped: "+snap.Stop.Reason)
	}
	return r
}

func merged(snap *state.Snapshot, f string) bool {
	fs := snap.Features[f]
	return fs != nil && fs.MergedAt != ""
}

func integrated(snap *state.Snapshot, f string) bool {
	fs := snap.Features[f]
	return fs != nil && fs.Status == "integrated"
}

// awaiting lists what the system waits for when nothing is ready.
func awaiting(s *items.Set, snap *state.Snapshot) []string {
	var out []string
	for _, id := range sortedKeys(snap.Approvals) {
		if snap.Approvals[id].Status == "pending" {
			out = append(out, "human: approve "+id)
		}
	}
	for _, q := range s.Questions {
		if q.Status == "open" && len(q.Blocks) > 0 {
			out = append(out, "human: answer "+q.ID)
		}
	}
	for _, id := range sortedKeys(snap.Escalations) {
		if snap.Escalations[id].Status == "open" {
			out = append(out, "escalation "+id)
		}
	}
	for _, id := range sortedKeys(s.Plans) {
		if ps := snap.Plans[id]; ps == nil || ps.Status == "" || ps.Status == "draft" {
			out = append(out, "plan "+id+" is not proposed yet: finish it and run 'agentready plan check'")
		} else if ps.Status == "proposed" {
			out = append(out, "plan "+id+" revision "+itoa(ps.Revision)+" waits for review and approval")
		}
	}
	return out
}

// pickParallel takes up to n ready units, at most one per feature, with no dependency path between their features
// and disjoint scopes; it reports the overlaps that kept units apart.
func pickParallel(s *items.Set, g *Graph, ready []Unit, n int) ([]Unit, []OverlapPair) {
	var picked []Unit
	var overlaps []OverlapPair
	used := map[string]bool{}
	for _, u := range ready {
		if len(picked) == n {
			break
		}
		if used[u.Feature] {
			continue
		}
		scope := s.Features[u.Feature].Scope
		ok := true
		for _, p := range picked {
			if g.Reaches(u.Feature, p.Feature) || g.Reaches(p.Feature, u.Feature) {
				ok = false
				break
			}
			if path := Overlap(scope, s.Features[p.Feature].Scope); path != "" {
				overlaps = append(overlaps, OverlapPair{A: p.Feature, B: u.Feature, Path: path})
				ok = false
				break
			}
		}
		if ok {
			used[u.Feature] = true
			picked = append(picked, u)
		}
	}
	return picked, overlaps
}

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

// BlockedReason says why a blocked task waits and what unblocks it.
func BlockedReason(task string, ts *state.Task) string {
	kind, until := ts.BlockKind, ts.BlockUntil
	if kind == "" {
		kind = "unspecified"
	}
	if until == "" {
		until = "the reason is resolved"
	}
	who := "the implementer runs 'agentready task unblock " + task + "'"
	if ts.Escalation != "" {
		who = "a human resolves " + ts.Escalation
	}
	return "blocked (" + kind + "): " + ts.Blocked + "; unblocked when " + until + " (" + who + ")"
}
