package engine

import (
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/plan"
)

// Elaboration is the result of plan elaborate.
type Elaboration struct {
	Plan     string      `json:"plan"`
	Phase    string      `json:"phase"`
	Tasks    []string    `json:"tasks"`                // the tasks the elaboration adds
	Auto     bool        `json:"accepted"`             // accepted automatically as the new baseline
	Revision int         `json:"revision,omitempty"`   // the revision recorded
	Why      []string    `json:"why_review,omitempty"` // why it became a change request
	Change   *ChangeView `json:"change_request,omitempty"`
	Proposal *Proposal   `json:"proposal,omitempty"`
	Next     string      `json:"next"`
}

// Elaborate accepts the tasks written for a feature-level phase. When the difference from the baseline only adds
// task files whose features belong to the phase, plan check passes and planning.elaboration_approval is auto, the
// result becomes the new baseline revision at once; otherwise it is opened and proposed as a change request.
func (e *Engine) Elaborate(planID, phase string) (*Elaboration, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	p, err := e.findPlan(s, planID)
	if err != nil {
		return nil, err
	}
	ph := planPhase(s, p, phase)
	if ph == "" {
		return nil, notFound(phase, "phase of "+p.ID, "run 'agentready plan show "+p.ID+"' for its roadmap")
	}
	ps := e.State.Plans[p.ID]
	if ps == nil || ps.Baseline == 0 {
		return nil, core.M("AR-E0844", "{plan}", p.ID)
	}
	if c := e.openChange(p.ID); c != nil {
		return nil, core.M("AR-E0843", "{plan}", p.ID, "{pcr}", c.ID)
	}
	base := e.baselineOf(p)
	if base == nil {
		return nil, core.M("AR-E0813", "{plan}", p.ID, "{rev}", strconv.Itoa(ps.Baseline))
	}
	d := plan.Compare(base.Items, plan.ManifestItems(s, p))
	if d.Empty() {
		return nil, core.M("AR-E0849", "{plan}", p.ID, "{rev}", strconv.Itoa(ps.Baseline), "{phase}", ph)
	}
	out := &Elaboration{Plan: p.ID, Phase: ph, Tasks: []string{}}
	out.Tasks, out.Why = classifyElaboration(s, ph, d)
	if e.Cfg.Planning.ElaborationApproval == "human" {
		out.Why = append(out.Why, "planning.elaboration_approval is human")
	}
	reason := "elaborate " + ph + ": " + strconv.Itoa(len(out.Tasks)) + " tasks"
	if len(out.Why) > 0 {
		cv, err := e.PCROpen(p.ID, reason+" ("+strings.Join(out.Why, "; ")+")")
		if err != nil {
			return nil, err
		}
		if cv, err = e.PCRPropose(cv.Change.ID); err != nil {
			out.Change = cv
			return out, err
		}
		out.Change, out.Revision, out.Proposal = cv, cv.Change.Revision, cv.Proposal
		out.Next = "the elaboration needs approval: run 'agentready review request --plan " + p.ID + "', then 'agentready approval request --plan " + p.ID + "'"
		return out, nil
	}
	s, p, res, err := e.proposalChecks(p.ID)
	if err != nil {
		out.Proposal = res
		return out, err
	}
	err = e.recordRevision(s, p, reason, nil, res, func(t *Tx, m *plan.Manifest) error {
		m.Status, m.DecidedAt, m.Elaborates = "approved", e.Stamp(), ph
		if err := e.V.WriteJSON(plan.RevisionFile(p.Dir, m.Revision), m); err != nil {
			return err
		}
		if err := t.Emit(eventlog.Event{Type: "plan.elaborated", Subject: map[string]string{"plan": p.ID, "phase": ph},
			Data: map[string]any{"revision": m.Revision, "tasks": out.Tasks}}); err != nil {
			return err
		}
		from := e.State.Plans[p.ID].Status
		return t.Emit(eventlog.Event{Type: "plan.status", Subject: map[string]string{"plan": p.ID},
			Data: map[string]any{"status": plan.StatusApproved, "from": from, "revision": m.Revision, "hash": m.Hash, "by": "plan elaborate " + ph}})
	})
	if err != nil {
		return out, err
	}
	out.Auto, out.Revision, out.Proposal = true, res.Manifest.Revision, res
	out.Next = "revision " + strconv.Itoa(out.Revision) + " is the baseline; run 'agentready next' for the first ready task of " + ph
	return out, nil
}

// planPhase resolves a phase of the plan by identifier or alias.
func planPhase(s *items.Set, p *items.Plan, id string) string {
	want := s.Resolve(id)
	for _, ph := range p.Roadmap {
		if ph.Phase == id || ph.Phase == want {
			return ph.Phase
		}
	}
	return ""
}

// classifyElaboration returns the tasks a difference adds and every reason it is more than an elaboration of phase.
func classifyElaboration(s *items.Set, phase string, d plan.Diff) (tasks, why []string) {
	byFile := map[string][]string{}
	for id, f := range s.Defined {
		byFile[f] = append(byFile[f], id)
	}
	for _, f := range d.Added {
		ids := byFile[f]
		var task string
		for _, id := range ids {
			if core.KindOf(id) == core.KindTASK {
				task = id
			}
		}
		t := s.Tasks[task]
		switch {
		case task == "" || len(ids) != 1:
			why = append(why, f+" is added and is not a task")
		case s.Features[s.Resolve(t.Feature)] == nil || s.Features[s.Resolve(t.Feature)].Phase != phase:
			why = append(why, task+" belongs to a feature outside "+phase)
		default:
			tasks = append(tasks, task)
		}
	}
	for _, f := range d.Changed {
		why = append(why, f+" is changed")
	}
	for _, f := range d.Removed {
		why = append(why, f+" is removed")
	}
	sort.Strings(tasks)
	if tasks == nil {
		tasks = []string{}
	}
	return tasks, why
}

// PlanningStages are the stages of the planning workflow, in order.
var PlanningStages = []string{"orient", "understand", "clarify", "research", "specify", "decompose", "propose", "review", "approval"}

// StageView is the planning progress of one plan.
type StageView struct {
	Plan      string   `json:"plan"`
	Completed []string `json:"completed"`
	Next      string   `json:"next,omitempty"` // the next stage, "" when planning is complete
}

// CompleteStage records that a planning stage of a plan ended, so an interrupted planning session resumes at the
// next stage. The plan may not exist yet: orient and understand run before its files are written.
func (e *Engine) CompleteStage(planID, stage, note string) (*StageView, error) {
	n := stageNumber(stage)
	if n == 0 {
		return nil, core.M("AR-E0850", "{stage}", stage, "{stages}", strings.Join(PlanningStages, ", "))
	}
	if planID == "" || core.KindOf(planID) != core.KindPLAN {
		s, err := e.LoadItems()
		if err != nil {
			return nil, err
		}
		p, err := e.findPlan(s, planID)
		if err != nil {
			return nil, err
		}
		planID = p.ID
	}
	err := e.Mutate("plan stage", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "plan.stage.completed", Subject: map[string]string{"plan": planID},
			Data: map[string]any{"stage": stage, "number": n, "note": note}}); err != nil {
			return err
		}
		t.Commit("plan " + planID + " stage " + strconv.Itoa(n) + " (" + stage + ") completed")
		return nil
	})
	if err != nil {
		return nil, err
	}
	return e.stageView(planID), nil
}

// PlanningProgress lists every plan whose planning is under way: at least one stage completed and not yet the last.
func (e *Engine) PlanningProgress() []StageView {
	var out []StageView
	ids := make([]string, 0, len(e.State.Plans))
	for id := range e.State.Plans {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if v := e.stageView(id); len(v.Completed) > 0 && v.Next != "" {
			out = append(out, *v)
		}
	}
	return out
}

func (e *Engine) stageView(planID string) *StageView {
	v := &StageView{Plan: planID, Completed: []string{}}
	ps := e.State.Plans[planID]
	last := 0
	if ps != nil {
		v.Completed = append(v.Completed, ps.Stages...)
		for _, st := range ps.Stages {
			if n := stageNumber(st); n > last {
				last = n
			}
		}
		if ps.Baseline > 0 && last < len(PlanningStages) {
			last = len(PlanningStages) // an approved plan has finished planning, whatever was recorded
		}
	}
	if last < len(PlanningStages) {
		v.Next = PlanningStages[last]
	}
	if v.Next == "understand" { // the read-only exploration is for existing projects only
		if s, err := e.LoadItems(); err == nil {
			if p := s.Plans[planID]; p != nil && p.Mode == "new" {
				v.Next = "clarify"
			}
		}
	}
	return v
}

func stageNumber(stage string) int {
	for i, s := range PlanningStages {
		if s == stage {
			return i + 1
		}
	}
	return 0
}
