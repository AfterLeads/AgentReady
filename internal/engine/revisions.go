package engine

import (
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/plan"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/speccheck"
	"github.com/afterleads/agentready/internal/state"
)

// Revisions returns every revision manifest of a plan, oldest first.
func (e *Engine) Revisions(p *items.Plan) ([]plan.Manifest, error) {
	if !platform.IsDir(e.V.Path(p.Dir, "revisions")) {
		return nil, nil
	}
	ents, err := platform.ListDir(e.V.Path(p.Dir, "revisions"))
	if err != nil {
		return nil, err
	}
	var out []plan.Manifest
	for _, ent := range ents {
		name := ent.Name()
		if ent.IsDir() || !strings.HasPrefix(name, "r") || !strings.HasSuffix(name, ".json") {
			continue
		}
		var m plan.Manifest
		if ok, err := e.V.ReadJSON(path.Join(p.Dir, "revisions", name), &m); err != nil {
			return nil, err
		} else if ok {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Revision < out[j].Revision })
	return out, nil
}

// Revision returns revision n of a plan.
func (e *Engine) Revision(p *items.Plan, n int) (*plan.Manifest, error) {
	var m plan.Manifest
	ok, err := e.V.ReadJSON(plan.RevisionFile(p.Dir, n), &m)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, core.M("AR-E0813", "{plan}", p.ID, "{rev}", strconv.Itoa(n))
	}
	// The file lies among the plan's items, where an agent can write: it counts only while its items give its hash
	// and, for the baseline and the proposed revision, that hash is the one the worklog recorded.
	ps := e.State.Plans[p.ID]
	switch {
	case plan.HashOf(m.Items) != m.Hash,
		ps != nil && n == ps.Baseline && ps.Hash != "" && m.Hash != ps.Hash,
		ps != nil && n == ps.Proposed && ps.ProposedHash != "" && m.Hash != ps.ProposedHash:
		return nil, core.M("AR-E0863", "{plan}", p.ID, "{rev}", strconv.Itoa(n), "{file}", plan.RevisionFile(p.Dir, n), "{tag}", plan.RevisionTag(p.ID, n))
	}
	return &m, nil
}

// brokenBaseline is the record of a plan's approved revision when it is missing or was changed, as the one drifted
// file of the plan: nothing can be compared with it, so work on the plan stops until it is restored. It is "" when
// the plan has no baseline or its record is sound.
func (e *Engine) brokenBaseline(p *items.Plan) string {
	ps := e.State.Plans[p.ID]
	if ps == nil || ps.Baseline == 0 || e.baselineOf(p) != nil {
		return ""
	}
	return plan.RevisionFile(p.Dir, ps.Baseline)
}

// baselineOf returns the approved revision's manifest of a plan, or nil.
func (e *Engine) baselineOf(p *items.Plan) *plan.Manifest {
	ps := e.State.Plans[p.ID]
	if ps == nil || ps.Baseline == 0 {
		return nil
	}
	m, err := e.Revision(p, ps.Baseline)
	if err != nil {
		return nil
	}
	return m
}

// DriftFunc returns the drift check for readiness: the files a feature or task rests on that differ from its plan's
// approved baseline.
func (e *Engine) DriftFunc(s *items.Set) func(feature, task string) []string {
	cache := map[string]*plan.Manifest{}
	return func(feature, task string) []string {
		f := s.Features[s.Resolve(feature)]
		if f == nil {
			return nil
		}
		p := s.Plans[f.Plan]
		if p == nil || e.openChange(p.ID) != nil {
			return nil // under an open change request the files are under change, not drift
		}
		m, seen := cache[p.ID]
		if !seen {
			m = e.baselineOf(p)
			cache[p.ID] = m
		}
		if m == nil {
			if b := e.brokenBaseline(p); b != "" {
				return []string{b}
			}
			return nil
		}
		return plan.Drifted(m.Items, plan.ManifestItems(s, p), plan.Affected(s, f.ID, s.Resolve(task)))
	}
}

// requireNoDrift refuses a state-changing command on a feature or task whose approved files drifted, or that rests on
// items an open change request changes.
func (e *Engine) requireNoDrift(s *items.Set, feature, task string) error {
	if err := e.requireNotUnderChange(s, feature, task); err != nil {
		return err
	}
	files := e.DriftFunc(s)(feature, task)
	if len(files) == 0 {
		return nil
	}
	f := s.Features[s.Resolve(feature)]
	ps := e.State.Plans[f.Plan]
	return core.M("AR-E0803", "{n}", strconv.Itoa(len(files)), "{rev}", strconv.Itoa(ps.Baseline), "{plan}", f.Plan,
		"{files}", strings.Join(files, ", ")).With("files", files)
}

// requireNotUnderChange refuses work on a feature or task that rests on items an open change request changes.
func (e *Engine) requireNotUnderChange(s *items.Set, feature, task string) error {
	if pcr, files := e.UnderChangeFunc(s)(feature, task); len(files) > 0 {
		unit := s.Resolve(task)
		if unit == "" {
			unit = s.Resolve(feature)
		}
		return core.M("AR-E0842", "{unit}", unit, "{pcr}", pcr, "{files}", strings.Join(files, ", ")).With("files", files)
	}
	return nil
}

// Proposal is the result of plan propose.
type Proposal struct {
	Manifest *plan.Manifest    `json:"manifest"`
	File     string            `json:"file"`
	Withdrew int               `json:"withdrew,omitempty"`
	Diags    []items.Diag      `json:"problems,omitempty"`
	Score    *speccheck.Report `json:"completeness,omitempty"`
}

// Propose runs the plan checks (lint, plan check, trace, the completeness score and the specification checks) and
// records the next revision of a plan as proposed. Once a plan has an approved baseline it changes only
// through a change request: the proposal is refused and names 'pcr open'.
func (e *Engine) Propose(planID, reason string) (*Proposal, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, core.M("AR-E0709", "{what}", "plan propose", "{need}", "--reason", "{why}", "every revision records why it was made", "{do}", "pass --reason \"<why this revision>\"")
	}
	if s, err := e.LoadItems(); err != nil {
		return nil, err
	} else if p, err := e.findPlan(s, planID); err != nil {
		return nil, err
	} else if ps := e.State.Plans[p.ID]; ps != nil && ps.Baseline > 0 {
		do := "open one with 'agentready pcr open --plan " + p.ID + " --reason …', edit the items, then run 'agentready pcr propose'"
		if ps.Change != "" {
			do = "run 'agentready pcr propose " + ps.Change + "'"
		}
		return nil, core.M("AR-E0841", "{plan}", p.ID, "{rev}", strconv.Itoa(ps.Baseline), "{do}", do)
	}
	s, p, res, err := e.proposalChecks(planID)
	if err != nil {
		return res, err
	}
	return res, e.recordRevision(s, p, reason, nil, res, nil)
}

// proposalChecks loads the items and runs every check a proposal needs. The result carries the problems found.
func (e *Engine) proposalChecks(planID string) (*items.Set, *items.Plan, *Proposal, error) {
	s, diags, err := e.PlanCheck()
	if err != nil {
		return nil, nil, nil, err
	}
	p, err := e.findPlan(s, planID)
	if err != nil {
		return nil, nil, nil, err
	}
	res := &Proposal{}
	var lintErrs, planErrs int
	for _, d := range diags {
		if d.Severity != items.Error {
			continue
		}
		res.Diags = append(res.Diags, d)
		if strings.HasPrefix(d.Rule, "PLC-") {
			planErrs++
		} else {
			lintErrs++
		}
	}
	if lintErrs > 0 {
		return s, p, res, core.M("AR-E0701", "{n}", core.Count(lintErrs+planErrs, "error"))
	}
	if planErrs > 0 {
		return s, p, res, core.M("AR-E0705", "{n}", strconv.Itoa(planErrs))
	}
	if tr, err := e.Trace(); err != nil {
		return s, p, res, err
	} else if len(tr.Gaps) > 0 {
		for _, g := range tr.Gaps {
			res.Diags = append(res.Diags, items.Diag{Rule: g.Rule, Severity: items.Error, Item: g.Item, Message: g.Message})
		}
		return s, p, res, core.M("AR-E0706", "{n}", strconv.Itoa(len(tr.Gaps)))
	}
	if err := e.specGate(s, p, res); err != nil {
		return s, p, res, err
	}
	if err := e.interviewGate(s, p); err != nil {
		return s, p, res, err
	}
	return s, p, res, nil
}

// recordRevision records the current files of a plan as its next revision, proposed. For a change request the diff
// is taken against the request's base revision, and extra records the request's own events and files in the same
// change.
func (e *Engine) recordRevision(s *items.Set, p *items.Plan, reason string, c *state.Change, res *Proposal, extra func(t *Tx, m *plan.Manifest) error) error {
	revs, err := e.Revisions(p)
	if err != nil {
		return err
	}
	cur := plan.ManifestItems(s, p)
	hash := plan.HashOf(cur)
	m := &plan.Manifest{Plan: p.ID, Status: "proposed", Reason: reason, Created: e.Stamp(), By: e.ActorName(), Hash: hash, Items: cur,
		Description: p.Title}
	if n := len(revs); n > 0 {
		last := revs[n-1]
		if last.Hash == hash && (last.Status == "proposed" || last.Status == "approved") {
			return core.M("AR-E0814", "{rev}", strconv.Itoa(last.Revision), "{plan}", p.ID)
		}
		m.Revision = last.Revision + 1
		m.Previous = last.Revision
		d := plan.Compare(last.Items, cur)
		m.Diff = &d
	} else {
		m.Revision = 1
	}
	if c != nil {
		base, err := e.Revision(p, c.Base)
		if err != nil {
			return err
		}
		d := plan.Compare(base.Items, cur)
		m.Previous, m.Diff, m.Change = c.Base, &d, c.ID
	}
	m.Tag = plan.RevisionTag(p.ID, m.Revision)
	res.Manifest, res.File = m, plan.RevisionFile(p.Dir, m.Revision)
	err = e.Mutate("plan propose", func(t *Tx) error {
		if ps := e.State.Plans[p.ID]; ps != nil && ps.Proposed > 0 {
			old, err := e.Revision(p, ps.Proposed)
			if err == nil && old.Status == "proposed" {
				old.Status, old.DecidedAt = "withdrawn", e.Stamp()
				if err := e.V.WriteJSON(plan.RevisionFile(p.Dir, old.Revision), old); err != nil {
					return err
				}
				res.Withdrew = old.Revision
			}
		}
		if err := e.V.WriteJSON(res.File, m); err != nil {
			return err
		}
		changed := 0
		if m.Diff != nil {
			changed = len(m.Diff.Files())
		}
		if err := t.Emit(eventlog.Event{Type: "plan.proposed", Subject: map[string]string{"plan": p.ID},
			Data: map[string]any{"revision": m.Revision, "hash": hash, "reason": reason, "file": res.File, "changed": changed}}); err != nil {
			return err
		}
		if extra != nil {
			if err := extra(t, m); err != nil {
				return err
			}
		}
		t.Commit("plan " + p.ID + " revision " + strconv.Itoa(m.Revision) + " proposed: " + reason)
		return nil
	})
	if err != nil {
		return err
	}
	return e.V.Tag(m.Tag, "plan "+p.ID+" revision "+strconv.Itoa(m.Revision)+" proposed: "+reason)
}

// TransitionPlan records a lifecycle move of a plan inside a change, refusing an illegal one.
func (e *Engine) TransitionPlan(t *Tx, planID, to string, data map[string]any) error {
	from := "draft"
	if ps := e.State.Plans[planID]; ps != nil && ps.Status != "" {
		from = ps.Status
	}
	if from == to {
		return nil
	}
	if !plan.CanTransition(from, to) {
		allowed := strings.Join(plan.Allowed(from), ", ")
		if allowed == "" {
			allowed = "nothing (final)"
		}
		do := "follow the plan lifecycle: draft → proposed → approved → active → completed"
		return core.M("AR-E0812", "{plan}", planID, "{from}", from, "{to}", to, "{allowed}", allowed, "{do}", do)
	}
	if data == nil {
		data = map[string]any{}
	}
	data["status"], data["from"] = to, from
	return t.Emit(eventlog.Event{Type: "plan.status", Subject: map[string]string{"plan": planID}, Data: data})
}

// RevisionRow is one revision in plan status.
type RevisionRow struct {
	Revision int    `json:"revision"`
	Status   string `json:"status"`
	Reason   string `json:"reason"`
	Created  string `json:"created"`
	By       string `json:"by"`
	Changed  int    `json:"changed"`
	Hash     string `json:"hash"`
}

// PlanState is what plan status shows.
type PlanState struct {
	Plan        string        `json:"plan"`
	Title       string        `json:"title"`
	Status      string        `json:"status"`
	Baseline    int           `json:"baseline"`
	Proposed    int           `json:"proposed"`
	Allowed     []string      `json:"allowed_next"`
	Drift       []string      `json:"drift"`
	Change      string        `json:"change_request,omitempty"`
	UnderChange []string      `json:"under_change"`
	Revisions   []RevisionRow `json:"revisions"`
	Next        string        `json:"next"`
}

// PlanStatus reports a plan's lifecycle status, revisions and drift against the approved baseline.
func (e *Engine) PlanStatus(planID string) (*PlanState, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	p, err := e.findPlan(s, planID)
	if err != nil {
		return nil, err
	}
	st := &PlanState{Plan: p.ID, Title: p.Title, Status: "draft", Drift: []string{}, UnderChange: []string{}, Revisions: []RevisionRow{}}
	if ps := e.State.Plans[p.ID]; ps != nil {
		st.Status, st.Baseline, st.Proposed = ps.Status, ps.Baseline, ps.Proposed
	}
	st.Allowed = plan.Allowed(st.Status)
	revs, err := e.Revisions(p)
	if err != nil {
		return nil, err
	}
	for _, m := range revs {
		row := RevisionRow{Revision: m.Revision, Status: m.Status, Reason: m.Reason, Created: m.Created, By: m.By, Hash: m.Hash}
		switch {
		case m.Revision == st.Baseline:
			row.Status = "approved"
		case m.Revision == st.Proposed:
			row.Status = "proposed"
		case m.Status == "approved" || m.Status == "proposed":
			row.Status = "superseded"
		}
		if m.Diff != nil {
			row.Changed = len(m.Diff.Files())
		}
		st.Revisions = append(st.Revisions, row)
	}
	if c := e.openChange(p.ID); c != nil {
		st.Change, st.UnderChange = c.ID, orEmpty(e.underChange(s, p, c))
	} else if b := e.baselineOf(p); b != nil {
		st.Drift = plan.Compare(b.Items, plan.ManifestItems(s, p)).Files()
	} else if broken := e.brokenBaseline(p); broken != "" {
		st.Drift = []string{broken}
	}
	switch {
	case st.Change != "" && st.Proposed == 0:
		st.Next = "change request " + st.Change + " is open: edit the items, then 'agentready pcr propose " + st.Change + "'"
	case st.Change != "":
		st.Next = "revision " + strconv.Itoa(st.Proposed) + " of change request " + st.Change + " waits for review and approval"
	case len(st.Drift) > 0 && st.Proposed == 0:
		st.Next = "approved files changed: restore them, or open a change request with 'agentready pcr open --plan " + p.ID + " --reason …'"
	case st.Proposed > 0:
		st.Next = "revision " + strconv.Itoa(st.Proposed) + " waits for review and approval"
	case st.Status == "draft":
		st.Next = "complete the plan, then 'agentready plan propose " + p.ID + " --reason …'"
	default:
		st.Next = "'agentready next' shows the ready work"
	}
	return st, nil
}

// PlanDiff is the difference between two states of a plan.
type PlanDiff struct {
	Plan  string    `json:"plan"`
	From  int       `json:"from"`
	To    int       `json:"to"` // 0: the current files
	Diff  plan.Diff `json:"diff"`
	Patch string    `json:"patch,omitempty"`
}

// DiffPlan compares revision from with revision to, or with the current files when to is 0. from 0 means the
// baseline, or the latest revision when there is none.
func (e *Engine) DiffPlan(planID string, from, to int, patch bool) (*PlanDiff, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	p, err := e.findPlan(s, planID)
	if err != nil {
		return nil, err
	}
	if from == 0 {
		if ps := e.State.Plans[p.ID]; ps != nil && ps.Baseline > 0 {
			from = ps.Baseline
		} else if revs, _ := e.Revisions(p); len(revs) > 0 {
			from = revs[len(revs)-1].Revision
		} else {
			return nil, core.M("AR-E0813", "{plan}", p.ID, "{rev}", "1")
		}
	}
	a, err := e.Revision(p, from)
	if err != nil {
		return nil, err
	}
	cur := plan.ManifestItems(s, p)
	toRef := ""
	if to > 0 {
		b, err := e.Revision(p, to)
		if err != nil {
			return nil, err
		}
		cur, toRef = b.Items, b.Tag
	}
	res := &PlanDiff{Plan: p.ID, From: from, To: to, Diff: plan.Compare(a.Items, cur)}
	if patch && !res.Diff.Empty() {
		if res.Patch, err = e.V.Diff(a.Tag, toRef, res.Diff.Files()...); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// RevisionContent returns a file of a plan as it was at revision n (default: the plan file).
func (e *Engine) RevisionContent(planID string, n int, file string) (*plan.Manifest, string, []byte, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, "", nil, err
	}
	p, err := e.findPlan(s, planID)
	if err != nil {
		return nil, "", nil, err
	}
	m, err := e.Revision(p, n)
	if err != nil {
		return nil, "", nil, err
	}
	if file == "" {
		file = p.Dir + "/plan.yaml"
	}
	if _, ok := m.Items[file]; !ok {
		return nil, "", nil, core.M("AR-E0702", "{id}", file, "{what}", "file of revision "+strconv.Itoa(n), "{do}", "pass one of the files listed by 'agentready plan show "+p.ID+" --rev "+strconv.Itoa(n)+" --json'")
	}
	b, ok, err := e.V.Show(m.Tag, file)
	if err != nil {
		return nil, "", nil, err
	}
	if !ok {
		return m, file, nil, core.M("AR-E0813", "{plan}", p.ID, "{rev}", strconv.Itoa(n))
	}
	return m, file, b, nil
}
