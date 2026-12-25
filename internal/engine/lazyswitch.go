package engine

import (
	"slices"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/plan"
	"github.com/afterleads/agentready/internal/state"
)

// ChatChannel is the channel of a decision the person typed in their agent tool, which the tool's hook or plugin
// hands to the engine before the agent sees it.
const ChatChannel = "prompt-hook"

// LazyPreview is what switching Lazy mode on would change.
type LazyPreview struct {
	*ConfigPreview
	// Looser lists the lazy settings in config.yaml that let the engine approve more than the defaults do. An agent may
	// change them while another profile is on, where they do nothing, so a person sees them before they count.
	Looser []string `json:"looser"`
	// Behind lists the ways config.yaml is weaker than the approved policy already, before the switch.
	Behind []string `json:"behind"`
	next   config.Config
}

// LazySwitched is what switching Lazy mode on or off did.
type LazySwitched struct {
	On      bool           `json:"on"`
	Changed bool           `json:"changed"`
	Profile string         `json:"profile"`
	Changes []ConfigChange `json:"changes"`
	Kept    []string       `json:"kept,omitempty"`   // off: settings Lazy mode made stricter that stay, because no person asked
	Policy  string         `json:"policy,omitempty"` // the policy request filed and approved with the switch
	Next    []string       `json:"next,omitempty"`   // what the person can do now
}

// PreviewLazyOn says what switching Lazy mode on would change. It writes nothing.
func (e *Engine) PreviewLazyOn() (*LazyPreview, error) {
	p := &LazyPreview{next: e.Cfg.WithLazy(), Behind: []string{}, Looser: []string{}}
	var err error
	if p.ConfigPreview, err = e.PreviewConfig(p.next); err != nil {
		return nil, err
	}
	if e.Cfg.Profile != "lazy" { // under Lazy mode the policy guards them already
		p.Looser = append(p.Looser, config.LazyLooser(config.Defaults().Lazy, e.Cfg.Lazy)...)
	}
	behind, err := e.behindPolicy()
	if err != nil {
		return nil, err
	}
	p.Behind = append(p.Behind, behind...)
	return p, nil
}

// chatMayLoosen lists what the switch itself loosens: the profile, one approval for a phase, and the mandate channel.
// The mandate, the part that lets the engine approve, is granted apart from it, at a terminal.
var chatMayLoosen = []string{"profile changes from ", "approval.granularity changes from feature to phase", "approval.channels now contains mandate"}

// lazyFromChat says why the switch may not be made from the chat, or "".
func (e *Engine) lazyFromChat(p *LazyPreview) string {
	switch {
	case e.Cfg.Approval.LazyAtTerminal:
		return "approval.lazy_at_terminal is true: this project switches Lazy mode on only at the terminal or in the settings page"
	case len(p.Behind) > 0:
		return "config.yaml already loosens more than this switch, and nobody approved that yet: " + joinSemi(p.Behind)
	case len(p.Looser) > 0:
		return "config.yaml has Lazy mode settings that let the engine approve more than usual, so see them first: " + joinSemi(p.Looser)
	}
	for _, w := range p.Weakens {
		if !slices.ContainsFunc(chatMayLoosen, func(s string) bool { return strings.HasPrefix(w, s) }) {
			return "the switch would also loosen something else: " + w
		}
	}
	return ""
}

// LazyOn switches Lazy mode on: the profile and its whole preset, as one change that 'agentready undo' and LazyOff take
// back. It approves nothing by itself: the engine approves features only under a mandate, which a person grants at
// a terminal when they approve a plan. The caller has proved the person behind channel. From the chat it makes exactly
// this change and refuses when anything else would loosen with it.
func (e *Engine) LazyOn(channel, reason string) (*LazySwitched, error) {
	if err := e.adoptApproved(); err != nil {
		return nil, err
	}
	p, err := e.PreviewLazyOn()
	if err != nil {
		return nil, err
	}
	out := &LazySwitched{On: true, Profile: "lazy", Changes: p.Changes}
	if len(p.Changes) == 0 && !p.NeedsPerson {
		out.Next = e.lazyNextSteps()
		return out, nil
	}
	if channel == ChatChannel {
		if why := e.lazyFromChat(p); why != "" {
			return nil, core.M("AR-E0718", "{way}", "on", "{why}", why)
		}
	}
	data := map[string]any{"on": true, "channel": channel}
	if ev := e.lazySwitchEvent(p.next, channel); ev != nil {
		data = ev.Data
	}
	res, err := e.lazySave(p.next, true, channel, reason, "agentready lazy on", data)
	if err != nil {
		return nil, err
	}
	out.Changed, out.Policy, out.Next = res.Saved, res.Policy, e.lazyNextSteps()
	return out, nil
}

// behindPolicy lists the ways config.yaml is weaker than the approved policy already. While nothing is approved yet,
// whatever is looser than usual is nobody's word.
func (e *Engine) behindPolicy() ([]string, error) {
	approved, err := e.approvedPolicy()
	if err != nil {
		return nil, err
	}
	if approved == nil {
		usual := config.PolicyOf(config.Defaults())
		approved = &usual
	}
	return config.Weakenings(*approved, config.PolicyOf(e.Cfg)), nil
}

// lazySwitchEvent is the event for writing next over the configuration in place when that switches Lazy mode, or nil:
// on, with what it replaces, also when it completes a half switch nobody recorded; or off by a person.
func (e *Engine) lazySwitchEvent(next config.Config, channel string) *eventlog.Event {
	was := e.Cfg.Profile == "lazy"
	switch {
	case next.Profile == "lazy" && (!was || e.State.LazyFrom == nil && len(e.Cfg.LazyGaps()) > 0 && len(next.LazyGaps()) == 0):
		return &eventlog.Event{Type: "lazy.switched", Data: map[string]any{"on": true, "channel": channel, "from": e.lazyFrom()}}
	case was && next.Profile != "lazy":
		return &eventlog.Event{Type: "lazy.switched", Data: map[string]any{"on": false, "channel": channel, "restored": true}}
	}
	return nil
}

// lazyFrom is what switching Lazy mode on over the configuration in place replaces, as its event holds it. A setting
// that an earlier switch made stricter and that stayed, because nobody asked to put it back, counts as what it was
// before that switch.
func (e *Engine) lazyFrom() map[string]any {
	c := e.Cfg
	f := state.LazyFrom{Profile: c.Profile, Granularity: c.Approval.Granularity, PhaseGate: c.Approval.PhaseGate,
		Scope: c.Scope.Enforcement, Budgets: c.Budgets.Mode, MinCompleteness: c.Planning.MinCompleteness}
	if old := e.State.LazyFrom; old != nil && old.Kept {
		if f.Scope == "block" && old.Scope != "" {
			f.Scope = old.Scope
		}
		if f.Budgets == "block" && old.Budgets != "" {
			f.Budgets = old.Budgets
		}
		if f.PhaseGate == "human" && old.PhaseGate != "" {
			f.PhaseGate = old.PhaseGate
		}
		if f.MinCompleteness == config.LazyMinCompleteness && old.MinCompleteness > 0 {
			f.MinCompleteness = old.MinCompleteness
		}
	}
	return map[string]any{"profile": f.Profile, "granularity": f.Granularity, "phase_gate": f.PhaseGate,
		"scope": f.Scope, "budgets": f.Budgets, "min_completeness": f.MinCompleteness}
}

// lazySave writes a configuration for the switch, with its event in the same change.
func (e *Engine) lazySave(next config.Config, person bool, channel, reason, where string, data map[string]any) (*ConfigSaveResult, error) {
	e.lazySwitch = true
	defer func() { e.lazySwitch = false }()
	return e.saveConfig(next, person, configSave{Reason: reason, Where: where, Channel: channel, Note: "Lazy mode switched by a person",
		Extra: func(t *Tx) error { return t.Emit(eventlog.Event{Type: "lazy.switched", Data: data}) }})
}

// lazyOffConfig is config.yaml with Lazy mode off. The profile and what decides approvals go back to what they were
// before, never below guarded (from sandbox too); with person, so do the settings Lazy mode holds stricter, each only when it still has
// the value the switch gave it. kept lists the ones that stay stricter without a person.
func (e *Engine) lazyOffConfig(person bool) (next config.Config, kept []string) {
	c, from := e.Cfg, e.State.LazyFrom
	if from == nil {
		from = &state.LazyFrom{Granularity: "feature", PhaseGate: c.Approval.PhaseGate, Scope: c.Scope.Enforcement, Budgets: c.Budgets.Mode,
			MinCompleteness: c.Planning.MinCompleteness}
	}
	if c.Profile == "lazy" {
		c.Profile, c.Approval.Granularity = "guarded", "feature"
		if from.Profile == "phase-gated" {
			c.Profile = "phase-gated"
		}
		if from.Granularity == "phase" {
			c.Approval.Granularity = "phase"
		}
		c.Approval.Channels = slices.DeleteFunc(slices.Clone(c.Approval.Channels), func(ch string) bool { return ch == "mandate" })
	}
	back := func(name, was, set string, cur *string) {
		if *cur == set && was != set && was != "" {
			if person {
				*cur = was
			} else {
				kept = append(kept, name+" stays "+set+" (it was "+was+")")
			}
		}
	}
	back("scope.enforcement", from.Scope, "block", &c.Scope.Enforcement)
	back("budgets.mode", from.Budgets, "block", &c.Budgets.Mode)
	if from.Profile != "sandbox" { // guarded is as far as the way back goes: sandbox's own settings stay behind
		back("approval.phase_gate", from.PhaseGate, "human", &c.Approval.PhaseGate)
	}
	if n := &c.Planning.MinCompleteness; *n == config.LazyMinCompleteness && from.MinCompleteness > 0 && from.MinCompleteness < *n {
		if person {
			*n = from.MinCompleteness
		} else {
			kept = append(kept, "planning.min_completeness stays "+strconv.Itoa(*n)+" (it was "+strconv.Itoa(from.MinCompleteness)+")")
		}
	}
	return c, kept
}

// PreviewLazyOff says what a person switching Lazy mode off would change, with the settings put back.
func (e *Engine) PreviewLazyOff() (*ConfigPreview, error) {
	return e.PreviewConfig(e.LazyOffConfig())
}

// LazyOffConfig is the configuration that 'lazy off' of a person writes.
func (e *Engine) LazyOffConfig() config.Config {
	next, _ := e.lazyOffConfig(true)
	return next
}

// LazyHeldOff reports whether Lazy mode is off because somebody else than the person switched it off: what it asks on
// top still counts then.
func (e *Engine) LazyHeldOff() bool {
	return e.Cfg.Profile != "lazy" && e.State.LazyFrom != nil && e.State.LazyFrom.Kept
}

// LazyKept names the settings that stay stricter for that reason.
func (e *Engine) LazyKept() []string {
	if !e.LazyHeldOff() {
		return []string{}
	}
	_, kept := e.lazyOffConfig(false)
	for i, k := range kept {
		kept[i], _, _ = strings.Cut(k, " ")
	}
	return kept
}

// LazyOff switches Lazy mode off: from then on the person approves every feature again, and a mandate lapses. It only
// takes autonomy away, so anyone may do it; the settings Lazy mode holds stricter go back to what they were only when
// person is true, because that loosens them.
func (e *Engine) LazyOff(channel string, person bool, reason string) (*LazySwitched, error) {
	if err := e.adoptApproved(); err != nil {
		return nil, err
	}
	next, kept := e.lazyOffConfig(person)
	out := &LazySwitched{Profile: next.Profile, Kept: kept}
	if e.Cfg.Profile != "lazy" && (e.State.LazyFrom == nil || !e.State.LazyFrom.Kept) {
		out.Profile, out.Kept, out.Changes = e.Cfg.Profile, nil, []ConfigChange{}
		return out, nil // Lazy mode is off, and no switch left anything to put back
	}
	if channel == ChatChannel && person {
		// The person's word is for the switch. A setting that somebody loosened without an approval would be approved with
		// it, so the terminal shows it first.
		if behind, err := e.behindPolicy(); err != nil {
			return nil, err
		} else if len(behind) > 0 {
			return nil, core.M("AR-E0718", "{way}", "off", "{why}", "config.yaml loosens protection in a way nobody approved yet: "+joinSemi(behind))
		}
	}
	p, err := e.PreviewConfig(next)
	if err != nil {
		return nil, err
	}
	out.Changes = p.Changes
	if len(p.Changes) == 0 {
		if !person { // switched off already, and what it asks on top stays until the person switches it off too
			return out, nil
		}
		return out, e.Mutate("lazy off", func(t *Tx) error {
			t.Commit("lazy off: by a person")
			return t.Emit(eventlog.Event{Type: "lazy.switched", Data: map[string]any{"on": false, "channel": channel, "restored": true}})
		})
	}
	if p.NeedsPerson && !person {
		return nil, core.M("AR-E1201", "{changes}", joinSemi(p.Weakens)).With("weakens", p.Weakens)
	}
	res, err := e.lazySave(next, person, channel, reason, "agentready lazy off", map[string]any{"on": false, "channel": channel, "restored": person})
	if err != nil {
		return nil, err
	}
	out.Changed, out.Policy = res.Saved, res.Policy
	return out, nil
}

// lazyNextSteps are what a person can do once Lazy mode is on, per plan with a baseline.
func (e *Engine) lazyNextSteps() []string {
	var out []string
	for _, id := range sortedKeys(e.State.Plans) {
		if ps := e.State.Plans[id]; ps == nil || ps.Baseline == 0 || ps.Status == plan.StatusCompleted {
			continue
		}
		mv, err := e.Mandate(id)
		switch {
		case err != nil:
		case mv.Status == MandateActive:
			out = append(out, id+": the mandate of "+mv.Approval+" holds, so AgentReady approves its routine merges for you")
		default:
			out = append(out, id+" was approved without a mandate, so its features still ask you; to let AgentReady approve the routine ones, run in your own terminal: agentready mandate grant --plan "+id)
		}
	}
	if len(out) == 0 {
		out = append(out, "nothing is approved for you yet: approving a plan at your terminal grants the mandate for it")
	}
	return out
}

// LazyWarning says why Lazy mode is only half on, or "".
func (e *Engine) LazyWarning() string {
	gaps := e.Cfg.LazyGaps()
	if len(gaps) == 0 {
		return ""
	}
	return "profile is lazy, but Lazy mode is only half on, so nothing is approved for you: " + strings.Join(gaps, "; ") +
		" (a setting written in config.yaml wins over the profile); run 'agentready lazy on' to switch it on fully"
}

func init() {
	DoctorChecks = append(DoctorChecks, func(e *Engine, _ bool) []Check {
		if w := e.LazyWarning(); w != "" {
			return []Check{{Name: "lazy mode", Result: "warn", Detail: w, Do: "run 'agentready lazy on' in your own terminal, or 'agentready lazy off'"}}
		}
		return nil
	})
}

// --- the mandate of a plan that is approved already -------------------------------------------------------------------

// MandateGrantCard is what a person reads before they grant the mandate for a plan's approved revision.
func (e *Engine) MandateGrantCard(planID string) (*approval.Record, string, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, "", err
	}
	p, err := e.findPlan(s, planID)
	if err != nil {
		return nil, "", err
	}
	refuse := func(why, do string) (*approval.Record, string, error) {
		return nil, "", core.M("AR-E0719", "{plan}", p.ID, "{why}", why, "{do}", do)
	}
	ps := e.State.Plans[p.ID]
	switch {
	case !e.mandateOn():
		return refuse("Lazy mode is off, and a mandate counts only under it", "switch it on first: agentready lazy on")
	case ps == nil || ps.Baseline == 0:
		return refuse("no revision of it is approved yet", "approve the plan at your terminal: under Lazy mode that grants the mandate too")
	}
	if mv, err := e.Mandate(p.ID); err != nil {
		return nil, "", err
	} else if mv.Status == MandateActive {
		return refuse("the mandate of "+mv.Approval+" holds already", "nothing to do; 'agentready mandate show' prints it")
	}
	m, err := e.Revision(p, ps.Baseline)
	if err != nil {
		return nil, "", err
	}
	r := &approval.Record{V: 1, Kind: approval.KindPlanRevision, HumanTest: []approval.Step{},
		Subject: approval.Subject{Plan: p.ID, PlanRevision: ps.Baseline, PlanHash: ps.Hash, Tasks: []string{}, Reviews: []string{}, Runs: []string{}},
		Mandate: &approval.Mandate{Policy: config.PolicyOf(e.Cfg).Hash(), Lazy: e.Cfg.Lazy}}
	r.Summary.Title = p.Title
	r.Summary.Overview = append(planOverview(s, p.ID), "the mandate for a revision that is approved already")
	r.NoTest = "a mandate is checked by reading what it allows"
	lines := []string{"Grant the Lazy mode mandate for " + p.ID + " (" + p.Title + "), revision " + strconv.Itoa(m.Revision) + ", approved already:"}
	lines = append(lines, "  "+strings.Join(planOverview(s, p.ID), " · "))
	for _, l := range approval.MandateLines(e.Cfg.Lazy) {
		lines = append(lines, "  "+l)
	}
	if iv := e.interviewOf(s, p.ID); !iv.Done {
		lines = append(lines, "  this plan was approved without the finished Lazy mode interview ("+iv.Why+"), so the agent may ask you more during the build")
	}
	return r, strings.Join(lines, "\n"), nil
}

// MandateGrant grants the mandate for a plan's approved revision, as approving the plan under Lazy mode does: a sealed
// record of what the person saw. The caller has proved the person at a terminal, on the card of the same record.
func (e *Engine) MandateGrant(r *approval.Record) (*MandateView, error) {
	err := e.Mutate("mandate grant", func(tx *Tx) error {
		ps := e.State.Plans[r.Subject.Plan]
		if ps == nil || ps.Baseline != r.Subject.PlanRevision || ps.Hash != r.Subject.PlanHash || config.PolicyOf(e.Cfg).Hash() != r.Mandate.Policy || e.ConfigFileSHA() != e.cfgSHA {
			return core.M("AR-E0719", "{plan}", r.Subject.Plan, "{why}", "the plan or the settings changed after you saw them", "{do}", "run 'agentready mandate grant' again")
		}
		key, err := e.approvalKey(true)
		if err != nil {
			return err
		}
		if r.ID, err = e.V.Allocate(core.KindAPR); err != nil {
			return err
		}
		a, now := e.Actor(), e.Stamp()
		r.CreatedAt, r.ExpiresAt, r.ConsumedAt, r.Status = now, core.FormatTime(e.Policy().ExpiresAt(e.Now())), &now, approval.Consumed
		r.RequestedBy = approval.Requester{Session: a.Session, Tool: a.Tool, Model: a.Model}
		r.Decision = &approval.Decision{By: "human", Channel: "tty", OSUser: a.OSUser, At: now, Approved: true, Note: "mandate granted for the approved revision"}
		subj := approvalSubject(r)
		for _, ev := range []eventlog.Event{
			{Type: "approval.requested", Subject: subj, Data: map[string]any{"kind": r.Kind, "expires_at": r.ExpiresAt, "tasks": []string{}, "revision": r.Subject.PlanRevision}},
			{Type: "approval.decided", Subject: subj, Data: map[string]any{"approved": true, "channel": "tty", "note": r.Decision.Note, "kind": r.Kind}},
			{Type: "approval.consumed", Subject: subj, Data: map[string]any{"by": "the mandate of revision " + strconv.Itoa(r.Subject.PlanRevision)}},
			{Type: "mandate.granted", Subject: subj, Data: map[string]any{"revision": r.Subject.PlanRevision}},
		} {
			if err := tx.Emit(ev); err != nil {
				return err
			}
		}
		tx.Commit("mandate of " + r.Subject.Plan + " granted by a human (" + r.ID + ")")
		return e.writeApproval(key, r)
	})
	if err != nil {
		return nil, err
	}
	return e.Mandate(r.Subject.Plan)
}
