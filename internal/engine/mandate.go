package engine

import (
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/lazy"
	"github.com/afterleads/agentready/internal/state"
)

// Mandate states.
const (
	MandateActive  = "active"  // the engine may approve the plan's features within it
	MandateLapsed  = "lapsed"  // it exists but does not hold now; Reason says why
	MandateRevoked = "revoked" // a person revoked it
	MandateNone    = "none"    // the baseline was approved without one
)

// MandateView is the Lazy mode mandate of a plan as the commands show it.
type MandateView struct {
	Plan     string       `json:"plan"`
	Approval string       `json:"approval,omitempty"` // the sealed plan approval that holds it
	Revision int          `json:"revision,omitempty"` // the plan revision it was granted with
	Status   string       `json:"status"`
	Reason   string       `json:"reason,omitempty"`
	At       string       `json:"granted_at,omitempty"`
	Channel  string       `json:"channel,omitempty"`
	Granted  *config.Lazy `json:"granted,omitempty"`   // what the person sealed
	Holds    *config.Lazy `json:"effective,omitempty"` // the stricter of the sealed mandate and config.yaml: what applies
	Lines    []string     `json:"lines,omitempty"`
	// Areas is the trust each area of the plan earned at the person's checkpoints.
	Areas map[string]*state.LazyArea `json:"areas,omitempty"`
}

// mandateOn reports whether plan approvals carry a mandate: profile lazy with the mandate channel.
func (e *Engine) mandateOn() bool {
	return e.Cfg.Profile == "lazy" && e.Policy().Accepts("mandate")
}

// Mandate returns the mandate of a plan: the sealed one of its baseline, and whether it holds now.
func (e *Engine) Mandate(planID string) (*MandateView, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	p, err := e.findPlan(s, planID)
	if err != nil {
		return nil, err
	}
	v := &MandateView{Plan: p.ID, Status: MandateNone}
	ps := e.State.Plans[p.ID]
	switch {
	case ps == nil || ps.Baseline == 0:
		v.Reason = "the plan has no approved revision yet"
		return v, nil
	case ps.Mandate == "" && ps.Revoked != "":
		v.Status, v.Approval, v.Reason = MandateRevoked, ps.Revoked, "a person revoked it; the plan's features ask a person again"
		return v, nil
	case ps.Mandate == "":
		v.Reason = "the baseline was approved without a mandate: Lazy mode was not on when it was approved; a person grants it with 'agentready mandate grant'"
		return v, nil
	}
	r, err := e.readApproval(ps.Mandate)
	if err != nil {
		return nil, err
	}
	v.Approval, v.Revision = r.ID, r.Subject.PlanRevision
	if r.Decision != nil {
		v.At, v.Channel = r.Decision.At, r.Decision.Channel
	}
	lapse := func(why string) (*MandateView, error) {
		v.Status, v.Reason = MandateLapsed, why
		return v, nil
	}
	if r.Mandate == nil {
		return lapse("the approval " + r.ID + " holds no mandate")
	}
	g := r.Mandate.Lazy
	v.Granted = &g
	switch {
	case !e.sealed(r):
		return lapse("the seal of " + r.ID + " is missing or wrong, so the mandate cannot be trusted")
	case r.Decision == nil || !r.Decision.Approved || r.Decision.Channel != "tty":
		return lapse("the plan approval " + r.ID + " was not decided by a person at a terminal")
	case r.Subject.Plan != p.ID:
		return lapse("the approval " + r.ID + " is for " + r.Subject.Plan)
	case r.Subject.PlanRevision > ps.Baseline:
		return lapse("it was granted with revision " + itoa(r.Subject.PlanRevision) + ", after the baseline revision " + itoa(ps.Baseline))
	case e.Cfg.Profile != "lazy":
		return lapse("profile is " + e.Cfg.Profile + ", not lazy")
	case !e.Policy().Accepts("mandate"):
		return lapse("approval.channels no longer lists mandate")
	}
	for n := r.Subject.PlanRevision + 1; n <= ps.Baseline; n++ { // only elaborations, which add tasks, may follow it
		m, err := e.Revision(p, n)
		if err != nil {
			return nil, err
		}
		if m.Status == "approved" && m.Elaborates == "" {
			return lapse("revision " + itoa(n) + " became the baseline without it")
		}
	}
	h := Stricter(g, e.Cfg.Lazy)
	v.Status, v.Holds, v.Lines, v.Areas = MandateActive, &h, approval.MandateLines(h), e.State.LazyAreas
	return v, nil
}

// Stricter is, key by key, the stricter of two mandates: what holds when config.yaml narrows a sealed mandate.
func Stricter(a, b config.Lazy) config.Lazy {
	rank := func(order []string, v string) int {
		for i, o := range order {
			if o == v {
				return i
			}
		}
		return -1
	}
	low := func(order []string, x, y string) string {
		if rank(order, y) < rank(order, x) {
			return y
		}
		return x
	}
	minInt := func(x, y int) int {
		if y < x {
			return y
		}
		return x
	}
	maxInt := func(x, y int) int {
		if y > x {
			return y
		}
		return x
	}
	indep := func(v string) string { // auto accepts one model, so it ranks as session
		if v == "auto" {
			return "session"
		}
		return v
	}
	out := a
	out.AutoTier = low(config.Tiers, a.AutoTier, b.AutoTier)
	out.CheckpointTier = low(config.Tiers, a.CheckpointTier, b.CheckpointTier)
	if rank(config.Independences, indep(b.Independence)) > rank(config.Independences, indep(a.Independence)) {
		out.Independence = b.Independence
	}
	out.ReviewersT2 = maxInt(a.ReviewersT2, b.ReviewersT2)
	out.MutationMin = maxInt(a.MutationMin, b.MutationMin)
	out.MaxUnseenMerges = minInt(a.MaxUnseenMerges, b.MaxUnseenMerges)
	out.Tripwires.DenialsInARow = minInt(a.Tripwires.DenialsInARow, b.Tripwires.DenialsInARow)
	out.Tripwires.DenialsTotal = minInt(a.Tripwires.DenialsTotal, b.Tripwires.DenialsTotal)
	if rank(config.Tiers, out.AutoTier) > rank(config.Tiers, out.CheckpointTier) {
		out.AutoTier = out.CheckpointTier
	}
	return out
}

// lazyHolds is what applies across the project: config.yaml narrowed by every mandate that holds, key by key. A
// policy request may widen config.yaml, never a sealed mandate, so the tripwires and the count of unseen merges
// never loosen past what the person granted.
func (e *Engine) lazyHolds() config.Lazy {
	h := e.Cfg.Lazy
	for _, id := range sortedKeys(e.State.Plans) {
		if ps := e.State.Plans[id]; ps == nil || ps.Mandate == "" {
			continue
		}
		if mv, err := e.Mandate(id); err == nil && mv.Status == MandateActive && mv.Holds != nil {
			h = Stricter(*mv.Holds, h)
		}
	}
	return h
}

// RevokeMandate ends the mandate of a plan: from then on its features ask a person, as under phase-gated. Revoking
// only takes autonomy away, so anyone may do it, the agent included.
func (e *Engine) RevokeMandate(planID, reason string) (*MandateView, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, core.M("AR-E0709", "{what}", "mandate revoke", "{need}", "--reason", "{why}", "the worklog records why the mandate ended",
			"{do}", "pass --reason \"<why>\"")
	}
	v, err := e.Mandate(planID)
	if err != nil {
		return nil, err
	}
	ps := e.State.Plans[v.Plan]
	if ps == nil || ps.Mandate == "" {
		return v, nil // nothing to revoke: the view says why
	}
	id := ps.Mandate
	err = e.Mutate("mandate revoke", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "mandate.revoked", Subject: map[string]string{"plan": v.Plan, "approval": id},
			Data: map[string]any{"reason": reason}}); err != nil {
			return err
		}
		t.Commit("mandate of " + v.Plan + " (" + id + ") revoked: " + reason)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return e.Mandate(v.Plan)
}

// MandateNotes are the status lines of Lazy mode: for each plan with a baseline, whether its mandate holds.
func (e *Engine) MandateNotes() []string {
	if e.Cfg.Profile != "lazy" {
		return nil
	}
	var out []string
	if w := e.LazyWarning(); w != "" {
		return append(out, w)
	}
	for _, id := range sortedKeys(e.State.Plans) {
		if ps := e.State.Plans[id]; ps == nil || ps.Baseline == 0 {
			continue
		}
		v, err := e.Mandate(id)
		if err != nil {
			continue
		}
		switch v.Status {
		case MandateActive:
			out = append(out, "profile lazy: the engine may approve features of "+id+" within the mandate of "+v.Approval+" (agentready mandate show)")
		default:
			out = append(out, "profile lazy: no mandate holds for "+id+" ("+v.Status+": "+v.Reason+"); its features ask a person")
		}
	}
	return out
}

// MandateLook is what a person's look at the merges approved under the mandate recorded.
type MandateLook struct {
	Seen       []string                   `json:"features"`
	TurnedDown []string                   `json:"turned_down"`
	Areas      map[string]*state.LazyArea `json:"areas"`
}

// MandateCheckpoint records that a person looked at the merges Lazy mode approved since the last checkpoint, so the
// mandate may approve up to lazy.max_unseen_merges more. Each merge the person accepted adds to its area's earned
// trust; each one turned down drops the area a level. The caller has proved the human channel.
func (e *Engine) MandateCheckpoint(channel string, turnDown []string, note string) (*MandateLook, error) {
	cp := &MandateLook{Seen: append([]string{}, e.State.LazyUnseen...), TurnedDown: []string{}, Areas: map[string]*state.LazyArea{}}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	down := map[string]bool{}
	for _, id := range turnDown {
		down[s.Resolve(id)] = true
	}
	up := lazy.UpAfter
	if l := e.lazyHolds(); l.Independence != "family" { // one model may share the builder's blind spots: trust climbs slower
		up = lazy.UpAfterOneModel
	}
	ledgers := map[string]lazy.Ledger{}
	listed := map[string]bool{}
	for _, entry := range cp.Seen {
		id := strings.Fields(entry)[0]
		listed[id] = true
		f := s.Features[id]
		if f == nil || f.Epic == "" {
			continue
		}
		l, ok := ledgers[f.Epic]
		if !ok {
			l = e.areaLedger(f.Epic)
		}
		l.Up = up
		outcome := lazy.Accepted
		if down[id] {
			outcome = lazy.TurnedDown
			cp.TurnedDown = append(cp.TurnedDown, id)
		}
		ledgers[f.Epic] = l.Record(outcome)
	}
	for id := range down {
		if !listed[id] {
			return nil, core.M("AR-E0005", "{value}", id, "{name}", "--turn-down", "{reason}", "only a merge approved under the mandate since the last checkpoint can be turned down",
				"{allowed}", strings.Join(cp.Seen, ", "))
		}
	}
	areas := map[string]any{}
	for epic, l := range ledgers {
		a := &state.LazyArea{Level: levelName(l.Level), Streak: l.Streak}
		cp.Areas[epic] = a
		areas[epic] = map[string]any{"level": a.Level, "streak": a.Streak}
	}
	err = e.Mutate("mandate checkpoint", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "mandate.checkpoint", Data: map[string]any{"features": orEmpty(cp.Seen), "turned_down": cp.TurnedDown,
			"note": note, "areas": areas, "channel": channel}}); err != nil {
			return err
		}
		t.Commit("mandate checkpoint: " + itoa(len(cp.Seen)) + " merges looked at, " + itoa(len(cp.TurnedDown)) + " turned down")
		return nil
	})
	return cp, err
}
