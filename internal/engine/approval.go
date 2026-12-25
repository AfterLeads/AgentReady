package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/lazy"
	"github.com/afterleads/agentready/internal/memory/secrets"
	"github.com/afterleads/agentready/internal/plan"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/request"
	"github.com/afterleads/agentready/internal/review"
	"github.com/afterleads/agentready/internal/state"
)

// approvalsDir holds the sealed approval records.
const approvalsDir = "records/approvals/"

// ApprovalView is an approval as the commands show it: the record, what holds now and the card.
type ApprovalView struct {
	*approval.Record
	Effective string `json:"effective"` // the status that holds now: the recorded one, or expired, invalidated or unsealed
	Sealed    bool   `json:"sealed"`
	Problem   string `json:"problem,omitempty"` // why it no longer holds
	Card      string `json:"card"`
	Next      string `json:"next,omitempty"`
}

// Policy is the effective approval policy.
func (e *Engine) Policy() approval.Policy { return approval.PolicyOf(e.Cfg) }

func (e *Engine) approvalRoots() []string { return []string{e.V.Root, e.Work.Dir} }

// approvalKey loads the sealing key; create makes it on first use.
func (e *Engine) approvalKey(create bool) ([]byte, error) {
	k, path, err := approval.LoadKey(e.approvalRoots(), create)
	var kp *approval.KeyProblem
	if errors.As(err, &kp) {
		do := "fix the key file (chmod 600 " + path + ") or ask the human to run 'agentready key rotate' in their own terminal"
		if strings.Contains(kp.Reason, "inside the repository") {
			do = "set AGENTREADY_HOME to a folder outside every repository"
		}
		return nil, core.M("AR-E0920", "{reason}", kp.Reason, "{path}", path, "{do}", do)
	}
	return k, err
}

// KeyStatus reports the key for doctor: where it is and what is wrong with it ("" when nothing).
func (e *Engine) KeyStatus() (path, problem string) {
	_, path, err := approval.LoadKey(e.approvalRoots(), false)
	var kp *approval.KeyProblem
	switch {
	case errors.As(err, &kp):
		return path, kp.Reason
	case err != nil:
		return path, err.Error()
	}
	return path, ""
}

func (e *Engine) readApproval(id string) (*approval.Record, error) {
	var r approval.Record
	ok, err := e.V.ReadJSON(approvalsDir+id+".json", &r)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, notFound(id, "approval", "run 'agentready approval list'")
	}
	// The seal covers the identifier inside the record, not the file's name: another approval's sealed record copied
	// over this file is not this approval.
	if r.ID != id {
		return nil, core.M("AR-E0928", "{approval}", id)
	}
	return &r, nil
}

func (e *Engine) writeApproval(key []byte, r *approval.Record) error {
	if err := approval.Sign(key, r); err != nil {
		return err
	}
	return e.V.WriteJSON(approvalsDir+r.ID+".json", r)
}

// sealed reports whether a record carries a valid seal under the current key.
func (e *Engine) sealed(r *approval.Record) bool {
	k, _, err := approval.LoadKey(e.approvalRoots(), false)
	return err == nil && approval.Verify(k, r) == nil
}

// approvalProblem says why a live approval no longer holds: the status it moves to and the reason, or "".
func (e *Engine) approvalProblem(s *items.Set, r *approval.Record) (string, string) {
	if r.Request != nil && r.Request.RanAt != "" {
		return "", "" // carried out; it waits only for the commit that uses it up
	}
	if r.Request != nil && r.Status == approval.Approved && (r.Request.Kind == request.Scope || r.Request.Kind == request.Dependency) {
		// A standing record: the expiry bounds the wait for the decision; once approved, a scope extension lasts while
		// its feature is open and a dependency record stays valid (docs/requests.md).
		return "", ""
	}
	if approval.IsExpired(r, e.Now()) {
		return approval.Expired, "it expired at " + r.ExpiresAt
	}
	sub := r.Subject
	switch r.Kind {
	case approval.KindMerge:
		head, ok, err := e.Work.RevParse("refs/heads/" + sub.Branch)
		if err != nil || !ok {
			return approval.Invalidated, "the branch " + sub.Branch + " no longer exists"
		}
		if head != sub.Head {
			return approval.Invalidated, "a new commit on " + sub.Branch + " (" + gitx.ShortOid(head) + ") after the request"
		}
		if why := e.planMoved(s, r); why != "" {
			return approval.Invalidated, why
		}
	case approval.KindPhaseGate:
		// The head is the head of the branch the phase profile ran on: the protected branch, or the phase's
		// integration branch in integration-branch mode.
		branch := sub.Branch
		if branch == "" {
			branch = sub.Target
		}
		head, ok, err := e.Work.RevParse("refs/heads/" + branch)
		if err != nil || !ok {
			return approval.Invalidated, "the branch " + branch + " no longer exists"
		}
		if head != sub.Head {
			return approval.Invalidated, "a new commit on " + branch + " (" + gitx.ShortOid(head) + ") after the request"
		}
		if ps := e.State.Plans[sub.Plan]; ps != nil && sub.PlanRevision > 0 && ps.Baseline != sub.PlanRevision {
			return approval.Invalidated, "revision " + strconv.Itoa(ps.Baseline) + " of " + sub.Plan + " became the baseline after the request"
		}
	case approval.KindPolicy:
		if r.Request != nil && config.PolicyOf(e.Cfg).Hash() != r.Request.Policy {
			return approval.Invalidated, "config.yaml changed after the request; the approval covers only the configuration it showed"
		}
	case approval.KindPlanRevision:
		ps := e.State.Plans[sub.Plan]
		if r.Status == approval.Pending && (ps == nil || ps.Proposed != sub.PlanRevision) {
			return approval.Invalidated, "revision " + strconv.Itoa(sub.PlanRevision) + " is no longer the proposed revision of " + sub.Plan
		}
		if r.Status == approval.Pending && s != nil {
			if p := s.Plans[sub.Plan]; p != nil && plan.HashOf(plan.ManifestItems(s, p)) != sub.PlanHash {
				return approval.Invalidated, "an item of " + sub.Plan + " changed after revision " + strconv.Itoa(sub.PlanRevision) + " was proposed"
			}
		}
	}
	return "", ""
}

// planMoved reports a later plan revision that changes items the feature rests on.
func (e *Engine) planMoved(s *items.Set, r *approval.Record) string {
	sub := r.Subject
	ps := e.State.Plans[sub.Plan]
	if s == nil || ps == nil || sub.PlanRevision == 0 || ps.Revision <= sub.PlanRevision {
		return ""
	}
	p := s.Plans[sub.Plan]
	if p == nil {
		return ""
	}
	old, err := e.Revision(p, sub.PlanRevision)
	if err != nil {
		return ""
	}
	cur, err := e.Revision(p, ps.Revision)
	if err != nil {
		return ""
	}
	if files := plan.Drifted(old.Items, cur.Items, plan.Affected(s, sub.Feature, "")); len(files) > 0 {
		return "revision " + strconv.Itoa(cur.Revision) + " of " + sub.Plan + " changes " + strings.Join(files, ", ")
	}
	return ""
}

// sweepApprovals records every live approval that no longer holds as invalidated or expired, which clears the
// approval facet of its tasks. Every state-changing command runs it first.
func (e *Engine) sweepApprovals(tx *Tx) error {
	var live []string
	for _, id := range sortedKeys(e.State.Approvals) {
		if approval.Live(e.State.Approvals[id].Status) {
			live = append(live, id)
		}
	}
	if len(live) == 0 {
		return nil
	}
	s, err := e.LoadItems()
	if err != nil {
		s = nil // the binding to the head and the expiry are still checked
	}
	key, _, kerr := approval.LoadKey(e.approvalRoots(), false)
	for _, id := range live {
		r, err := e.readApproval(id)
		if err != nil {
			continue
		}
		if r.Request != nil && r.Request.Kind == request.DeleteFile && (r.Request.RanAt != "" || e.State.Approvals[id].Status == approval.Approved) {
			if c := e.deletionCommitted(r); c != "" && kerr == nil && e.sealed(r) {
				if err := e.consumeRequest(tx, key, r, "the commit "+gitx.ShortOid(c)+" contains the deletion"); err != nil {
					return err
				}
				continue
			}
			if r.Request.RanAt != "" {
				continue
			}
		}
		status, why := e.approvalProblem(s, r)
		if status == "" || (status == approval.Expired && e.InHook) {
			continue
		}
		if err := e.endApproval(tx, r, status, why, key, kerr == nil); err != nil {
			return err
		}
	}
	return nil
}

// endApproval records the end of a live approval and rewrites its record when the seal can be renewed.
func (e *Engine) endApproval(tx *Tx, r *approval.Record, status, why string, key []byte, haveKey bool) error {
	typ := map[string]string{approval.Expired: "approval.expired", approval.Cancelled: "approval.cancelled"}[status]
	if typ == "" {
		typ = "approval.invalidated"
	}
	if err := tx.Emit(eventlog.Event{Type: typ, Subject: approvalSubject(r), Data: map[string]any{"reason": why, "kind": r.Kind}}); err != nil {
		return err
	}
	valid := haveKey && approval.Verify(key, r) == nil
	r.Status, r.EndedAt, r.EndReason = status, e.Stamp(), why
	if valid { // never re-seal a record that did not carry a valid seal
		return e.writeApproval(key, r)
	}
	return nil
}

func approvalSubject(r *approval.Record) map[string]string {
	m := map[string]string{"approval": r.ID}
	if r.Subject.Feature != "" {
		m["feature"] = r.Subject.Feature
	}
	if r.Subject.Plan != "" {
		m["plan"] = r.Subject.Plan
	}
	if r.Subject.Phase != "" {
		m["phase"] = r.Subject.Phase
	}
	if r.Request != nil && r.Request.Task != "" {
		m["task"] = r.Request.Task
	}
	return m
}

// approvalHolds reports whether an approval is approved, sealed and still bound to what it covers.
func (e *Engine) approvalHolds(s *items.Set, id string) (bool, string) {
	a := e.State.Approvals[id]
	if a == nil {
		return false, "unknown approval " + id
	}
	if a.Status != approval.Approved {
		return false, id + " is " + a.Status
	}
	r, err := e.readApproval(id)
	if err != nil {
		return false, err.Error()
	}
	if !e.sealed(r) || r.Decision == nil || !r.Decision.Approved {
		return false, "the seal of " + id + " is missing or wrong; the record is ignored"
	}
	if st, why := e.approvalProblem(s, r); st != "" {
		return false, id + " is " + st + ": " + why
	}
	return true, ""
}

// --- requests -------------------------------------------------------------------------------------------------------

// ApprovalRequestOptions selects what to approve.
type ApprovalRequestOptions struct {
	Feature string
	Phase   string
	Plan    string
}

// ApprovalRequest creates a pending approval and its card. A pending approval for the same subject that
// still holds is shown again instead of a second one.
func (e *Engine) ApprovalRequest(o ApprovalRequestOptions) (*ApprovalView, error) {
	if _, err := e.RequireSession("approval request"); err != nil {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	var r *approval.Record
	switch {
	case o.Feature != "":
		r, err = e.mergeRequest(s, o.Feature)
	case o.Phase != "":
		r, err = e.phaseRequest(s, o.Phase)
	case o.Plan != "":
		r, err = e.planRequest(s, o.Plan)
	default:
		return nil, core.M("AR-E0925")
	}
	if err != nil {
		return nil, err
	}
	pol := e.Policy()
	subject := r.Subject.Feature
	switch r.Kind {
	case approval.KindPlanRevision:
		subject = r.Subject.Plan
	case approval.KindPhaseGate:
		subject = r.Subject.Phase
	}
	var out *approval.Record
	err = e.Mutate("approval request", func(tx *Tx) error {
		// An approval that still holds for exactly this subject is shown again.
		for _, id := range sortedKeys(e.State.Approvals) {
			a := e.State.Approvals[id]
			if a.Subject != subject || a.Kind != r.Kind || !approval.Live(a.Status) {
				continue
			}
			old, err := e.readApproval(id)
			if err != nil || !e.sealed(old) {
				continue
			}
			if st, _ := e.approvalProblem(s, old); st == "" && old.Subject.Head == r.Subject.Head && old.Subject.PlanHash == r.Subject.PlanHash {
				out = old
				return nil
			}
		}
		key, err := e.approvalKey(true)
		if err != nil {
			return err
		}
		id, err := e.V.Allocate(core.KindAPR)
		if err != nil {
			return err
		}
		a := e.Actor()
		r.V, r.ID, r.Status, r.CreatedAt = 1, id, approval.Pending, e.Stamp()
		r.ExpiresAt = core.FormatTime(pol.ExpiresAt(e.Now()))
		r.RequestedBy = approval.Requester{Session: a.Session, Tool: a.Tool, Model: a.Model}
		r.Summary.Sandbox = pol.Auto
		data := map[string]any{"kind": r.Kind, "expires_at": r.ExpiresAt, "tasks": orEmpty(r.Subject.Tasks)}
		if r.Subject.Head != "" {
			data["head"] = r.Subject.Head
		}
		if r.Subject.PlanRevision > 0 {
			data["revision"] = r.Subject.PlanRevision
		}
		if err := tx.Emit(eventlog.Event{Type: "approval.requested", Subject: approvalSubject(r), Data: data}); err != nil {
			return err
		}
		if pol.Auto { // profile sandbox: granted without a human, and visibly so
			r.Decision = &approval.Decision{By: "auto", Channel: "auto", OSUser: a.OSUser, At: e.Stamp(), Approved: true, Note: "profile sandbox"}
			r.Status = approval.Approved
			if err := e.applyDecision(tx, s, r); err != nil {
				return err
			}
		}
		if err := e.writeApproval(key, r); err != nil {
			return err
		}
		out = r
		tx.Commit("approval " + id + " requested: " + approval.Headline(r))
		return nil
	})
	if err != nil {
		return nil, err
	}
	v := e.approvalView(s, out)
	switch v.Effective {
	case approval.Pending:
		v.Next = "show this card to the human and continue with other ready work; the human approves in their own terminal"
	case approval.Approved:
		v.Next = e.afterApproval(out)
	}
	return v, nil
}

// mergeRequest builds the merge approval of a feature: F1–F3 and F5 hold, the policy allows it.
func (e *Engine) mergeRequest(s *items.Set, id string) (*approval.Record, error) {
	f := s.Features[s.Resolve(id)]
	if f == nil {
		return nil, notFound(id, "feature", "run 'agentready plan show <plan>'")
	}
	pol := e.Policy()
	st, err := e.FeatureStatus(f.ID)
	if err != nil {
		return nil, err
	}
	// Under Lazy mode a person approves the merge into the phase branch only when the mandate does not cover it.
	if l := st.Lazy; pol.Granularity == "phase" && l != nil && (l.Decision == string(lazy.Auto) || l.Decision == string(lazy.Checkpoint)) {
		return nil, core.M("AR-E0998", "{feature}", f.ID, "{mandate}", l.Mandate, "{tier}", l.Tier, "{decision}", l.Decision)
	}
	if pol.Granularity == "phase" && (st.Lazy == nil || st.Lazy.Decision == string(lazy.NotReady)) {
		return nil, core.M("AR-E0922", "{granularity}", pol.Granularity)
	}
	var unmet []string
	do := ""
	for _, p := range st.Prerequisites {
		if p.ID == "F4" || p.Pass {
			continue
		}
		unmet = append(unmet, p.ID+" "+p.Text+": "+strings.Join(p.Detail, "; "))
		if do == "" && p.Command != "" {
			do = p.Command
		}
	}
	ht := f.HumanTest
	steps, none := 0, ""
	if ht != nil {
		steps, none = len(ht.Steps), ht.None
	}
	if !pol.HumanTestOK(steps, none) {
		unmet = append(unmet, "the feature has no human test (approval.require_human_test is true)")
		if do == "" {
			do = "add human_test steps to " + f.ID + " through a plan change, or set approval.require_human_test: false"
		}
	}
	if len(unmet) > 0 {
		if do == "" {
			do = "run 'agentready feature status " + f.ID + "'"
		} else if !strings.HasPrefix(do, "a ") && !strings.HasPrefix(do, "add ") {
			do = "run '" + do + "'"
		}
		return nil, core.M("AR-E0921", "{subject}", f.ID, "{conditions}", strings.Join(unmet, "; "), "{do}", do).With("conditions", unmet)
	}
	fs := e.State.Features[f.ID]
	head, _, err := e.Work.RevParse("refs/heads/" + fs.Branch)
	if err != nil {
		return nil, err
	}
	tree, err := e.Work.Tree(head)
	if err != nil {
		return nil, err
	}
	target := e.targetOf(fs)
	base, err := e.Work.MergeBase("refs/heads/"+target, "refs/heads/"+fs.Branch)
	if err != nil {
		return nil, err
	}
	r := &approval.Record{Kind: approval.KindMerge, HumanTest: []approval.Step{}}
	r.Subject = approval.Subject{Feature: f.ID, Branch: fs.Branch, Head: head, Tree: tree, Target: target, Plan: f.Plan,
		Tasks: e.featureTasks(s, f.ID), Reviews: []string{}, Runs: []string{}}
	if ps := e.State.Plans[f.Plan]; ps != nil {
		r.Subject.PlanRevision, r.Subject.PlanHash = ps.Baseline, ps.Hash
	}
	var last *state.Review
	for _, rv := range e.reviewsOf(review.KindFeature, f.ID) {
		if rv.Status != "stale" {
			r.Subject.Reviews = append(r.Subject.Reviews, rv.ID)
			last = rv
		}
	}
	if fs.VerifyRun != "" {
		r.Subject.Runs = append(r.Subject.Runs, fs.VerifyRun)
	}
	if last != nil {
		for _, run := range last.Runs {
			if !contains(r.Subject.Runs, run) {
				r.Subject.Runs = append(r.Subject.Runs, run)
			}
		}
	}
	// The card: size of the change, review and verification summaries, the human test.
	sum := &r.Summary
	sum.Title = f.Title
	if n, err := e.Work.Run("rev-list", "--count", base+".."+head); err == nil {
		sum.Commits, _ = strconv.Atoi(strings.TrimSpace(n))
	}
	if stat, err := e.Work.Run("diff", "--shortstat", base, head); err == nil {
		sum.Files, sum.Insertions, sum.Deletions = parseShortstat(stat)
	}
	for _, q := range f.Requirements {
		sum.Closes = append(sum.Closes, s.Resolve(q))
	}
	if last != nil {
		sum.Review = e.reviewSummary(last)
	}
	sum.Verify = e.verifySummary(fs.VerifyRun)
	if ht != nil {
		for _, st := range ht.Steps {
			r.HumanTest = append(r.HumanTest, approval.Step{Do: st.Do, Expect: st.Expect})
		}
		if len(r.HumanTest) == 0 {
			r.NoTest = ht.None
		}
	}
	if len(r.HumanTest) > 10 {
		r.HumanTest = r.HumanTest[:10]
	}
	return r, nil
}

// planRequest builds the approval of a plan's proposed revision; it needs a PASS plan review of exactly that
// revision.
func (e *Engine) planRequest(s *items.Set, id string) (*approval.Record, error) {
	p, err := e.findPlan(s, id)
	if err != nil {
		return nil, err
	}
	ps := e.State.Plans[p.ID]
	if ps == nil || ps.Proposed == 0 {
		return nil, core.M("AR-E0914", "{plan}", p.ID)
	}
	var last *state.Review
	for _, rv := range e.reviewsOf(review.KindPlan, p.ID) {
		if rv.Status != "stale" {
			last = rv
		}
	}
	rev := strconv.Itoa(ps.Proposed)
	switch {
	case last == nil:
		return nil, core.M("AR-E0924", "{plan}", p.ID, "{revision}", rev, "{why}", "no plan review was requested for it")
	case last.Revision != ps.Proposed || last.RevisionHash != ps.ProposedHash:
		return nil, core.M("AR-E0924", "{plan}", p.ID, "{revision}", rev, "{why}", last.ID+" reviewed revision "+strconv.Itoa(last.Revision)+", not the current proposal")
	case last.Status != "submitted":
		return nil, core.M("AR-E0924", "{plan}", p.ID, "{revision}", rev, "{why}", last.ID+" is "+last.Status)
	case last.Verdict != review.Pass:
		return nil, core.M("AR-E0924", "{plan}", p.ID, "{revision}", rev, "{why}", last.ID+" ended "+strings.ToUpper(last.Verdict))
	}
	m, err := e.Revision(p, ps.Proposed)
	if err != nil {
		return nil, err
	}
	if m.Change != "" && last.Change != m.Change {
		return nil, core.M("AR-E0924", "{plan}", p.ID, "{revision}", rev, "{why}", last.ID+" does not cover the changed items of "+m.Change+" and their impact set")
	}
	r := &approval.Record{Kind: approval.KindPlanRevision, HumanTest: []approval.Step{}}
	r.Subject = approval.Subject{Plan: p.ID, PlanRevision: ps.Proposed, PlanHash: ps.ProposedHash, Tasks: []string{},
		Reviews: []string{last.ID}, Runs: []string{}}
	r.Summary.Title = p.Title
	if m.Diff != nil {
		r.Summary.Files = len(m.Diff.Files())
	}
	r.Summary.Review = e.reviewSummary(last)
	r.Summary.Overview = planOverview(s, p.ID)
	if p.Workflow != "" {
		r.Summary.Workflow, r.Summary.WorkflowReason = items.WorkflowLabel(p.Workflow), p.WorkflowReason
	}
	if ps.Baseline > 0 {
		r.Summary.Overview = append(r.Summary.Overview, "replaces the approved revision "+strconv.Itoa(ps.Baseline))
	}
	if c := e.State.Changes[m.Change]; c != nil && m.Diff != nil {
		r.Summary.Overview = append(r.Summary.Overview, "change request "+c.ID+": "+c.Reason,
			"changes "+strconv.Itoa(len(m.Diff.Added))+" added, "+strconv.Itoa(len(m.Diff.Changed))+" changed, "+strconv.Itoa(len(m.Diff.Removed))+" removed files",
			"impact: "+strconv.Itoa(len(last.Requirements))+" requirements, "+strconv.Itoa(len(last.Criteria))+" criteria, "+strconv.Itoa(len(last.Tasks))+" tasks",
			"a denial restores the content of revision "+strconv.Itoa(c.Base))
	}
	r.NoTest = "a plan revision is checked by its plan review; read the overview"
	if e.mandateOn() {
		r.Mandate = &approval.Mandate{Policy: config.PolicyOf(e.Cfg).Hash(), Lazy: e.Cfg.Lazy}
		iv := e.interviewOf(s, p.ID)
		r.Summary.Overview = append(r.Summary.Overview, "interview: "+core.Count(iv.Settled, "area")+" settled, "+
			strconv.Itoa(iv.Answered)+" answered by you, "+core.Count(len(iv.Assumptions), "assumption")+" to check")
		for _, a := range iv.Assumptions {
			r.Summary.Overview = append(r.Summary.Overview, "assumed: "+a)
		}
		if len(iv.Carried) > 0 {
			r.Summary.Overview = append(r.Summary.Overview, "taken from your earlier approved plans: "+strings.Join(iv.Carried, ", "))
		}
		for _, a := range iv.NotApplying {
			r.Summary.Overview = append(r.Summary.Overview, "not applying: "+a)
		}
		r.Summary.Overview = append(r.Summary.Overview, e.productionLines()[0]) // 'production bar' lists the items
	}
	return r, nil
}

// planOverview counts what a plan holds.
func planOverview(s *items.Set, planID string) []string {
	phases, features, tasks := 0, 0, 0
	reqs, crit := map[string]bool{}, map[string]bool{}
	for _, p := range s.Phases {
		if p == planID {
			phases++
		}
	}
	for _, f := range s.Features {
		if f.Plan != planID {
			continue
		}
		features++
		for _, q := range f.Requirements {
			reqs[s.Resolve(q)] = true
		}
		for _, c := range f.Acceptance {
			crit[s.Resolve(c)] = true
		}
		for _, t := range s.Tasks {
			if s.Resolve(t.Feature) == f.ID {
				tasks++
			}
		}
	}
	return []string{countOf(phases, "phase"), countOf(features, "feature"), countOf(tasks, "task"), countOf(len(reqs), "requirement"),
		countOf(len(crit), "criterion")}
}

func countOf(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if word == "criterion" {
		return strconv.Itoa(n) + " criteria"
	}
	return strconv.Itoa(n) + " " + word + "s"
}

// reviewSummary is "AR-REV-0007 PASS (round 2) · 0 blocker · 0 major · 2 minor", counting the findings still open;
// findings a reviewer confirmed as fixed are counted apart (" · 1 fixed"), so a PASS never reads as an open major.
func (e *Engine) reviewSummary(r *state.Review) string {
	n, fixed := map[string]int{}, 0
	for _, fid := range r.Findings {
		f := e.State.Findings[fid]
		switch {
		case f == nil || f.Status == "withdrawn":
		case f.Status == "confirmed":
			fixed++
		default:
			n[f.Severity]++
		}
	}
	out := fmt.Sprintf("%s %s (round %d) · %d blocker · %d major · %d minor", r.ID, strings.ToUpper(orDash(r.Verdict)), r.Round,
		n["blocker"], n["major"], n["minor"])
	if fixed > 0 {
		out += fmt.Sprintf(" · %d fixed", fixed)
	}
	return out
}

// verifySummary is "AR-RUN-0412 PASS at 3f2a91c · unit 214 passed · coverage 87.2 %".
func (e *Engine) verifySummary(run string) string {
	if run == "" {
		return ""
	}
	var rec VerifyRecord
	if ok, err := e.V.ReadJSON("state/runs/"+run+"/run.json", &rec); err != nil || !ok {
		return run
	}
	parts := []string{run + " " + strings.ToUpper(rec.Result) + " at " + gitx.ShortOid(rec.Head)}
	for _, g := range rec.Gates {
		switch {
		case g.Tests != nil:
			parts = append(parts, fmt.Sprintf("%s %d passed", g.ID, g.Tests.Passed))
		case g.Coverage != nil:
			parts = append(parts, fmt.Sprintf("coverage %.1f %%", *g.Coverage))
		}
		if g.Tests != nil && g.Coverage != nil {
			parts = append(parts, fmt.Sprintf("coverage %.1f %%", *g.Coverage))
		}
	}
	return strings.Join(parts, " · ")
}

// parseShortstat reads "3 files changed, 40 insertions(+), 2 deletions(-)".
func parseShortstat(s string) (files, ins, del int) {
	for _, part := range strings.Split(strings.TrimSpace(s), ",") {
		f := strings.Fields(strings.TrimSpace(part))
		if len(f) < 2 {
			continue
		}
		n, _ := strconv.Atoi(f[0])
		switch {
		case strings.HasPrefix(f[1], "file"):
			files = n
		case strings.HasPrefix(f[1], "insertion"):
			ins = n
		case strings.HasPrefix(f[1], "deletion"):
			del = n
		}
	}
	return files, ins, del
}

// --- human decisions ------------------------------------------------------------------------------------------------

// Decide records a human decision on a pending approval and applies it. The caller has
// proved the human channel.
func (e *Engine) Decide(id string, approve bool, note, channel string) (*ApprovalView, error) {
	id = strings.ToUpper(id)
	if a := e.State.Approvals[id]; a != nil && a.Kind == approval.KindPolicy {
		// A weaker policy is decided by a human at a terminal, whatever approval.channels says. The one exception is the
		// switch of Lazy mode that a person typed in their agent tool, which LazyOn has compared with its preset.
		if channel != "tty" && (channel != ChatChannel || !e.lazySwitch) {
			return nil, core.M("AR-E0923", "{approval}", id, "{status}", "not decided through "+channel,
				"{why}", "a policy request is decided only by a human at a terminal", "{do}", "run 'agentready approve "+id+"' in your own terminal")
		}
	} else if !e.Policy().Accepts(channel) {
		return nil, core.M("AR-E0923", "{approval}", id, "{status}", "not decided through "+channel,
			"{why}", "approval.channels lists the channels this project accepts: "+strings.Join(e.Cfg.Approval.Channels, ", "),
			"{do}", "decide through an accepted channel, or add "+channel+" to approval.channels")
	}
	note = capText(secrets.Redact(note), maxNote) // the record is sealed and kept, so a secret must not get into it
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	var out *approval.Record
	err = e.MutateDuringStop(map[bool]string{true: "approve", false: "deny"}[approve], func(tx *Tx) error {
		r, a, err := e.pendingApproval(id)
		if err != nil {
			return err
		}
		key, err := e.approvalKey(false)
		if err != nil {
			return err
		}
		if a.Status != approval.Pending {
			return e.notPending(id, a)
		}
		actor := e.Actor()
		r.Decision = &approval.Decision{By: "human", Channel: channel, OSUser: actor.OSUser, At: e.Stamp(), Approved: approve, Note: note}
		r.Status = map[bool]string{true: approval.Approved, false: approval.Denied}[approve]
		if err := e.applyDecision(tx, s, r); err != nil {
			return err
		}
		if err := e.writeApproval(key, r); err != nil {
			return err
		}
		out = r
		tx.Commit("approval " + id + " " + r.Status + " by a human (" + channel + "): " + approval.Headline(r))
		return nil
	})
	if err != nil {
		return nil, err
	}
	v := e.approvalView(s, out)
	if approve {
		v.Next = e.afterApproval(out)
	} else {
		v.Next = e.afterDenial(out)
	}
	return v, nil
}

// maxNote bounds a person's note in a record.
const maxNote = 4000

// PendingCard returns the card of a pending approval for the human channel to show before the code is asked for.
func (e *Engine) PendingCard(id string) (string, error) {
	r, a, err := e.pendingApproval(strings.ToUpper(id))
	if err != nil {
		return "", err
	}
	if a.Status != approval.Pending {
		return "", e.notPending(r.ID, a)
	}
	s, _ := e.LoadItems()
	if st, why := e.approvalProblem(s, r); st != "" {
		return "", core.M("AR-E0923", "{approval}", r.ID, "{status}", st, "{why}", why, "{do}", "ask the agent for a new approval request")
	}
	return approval.Card(r), nil
}

func (e *Engine) pendingApproval(id string) (*approval.Record, *state.Approval, error) {
	a := e.State.Approvals[id]
	if a == nil {
		return nil, nil, notFound(id, "approval", "run 'agentready approval list'")
	}
	r, err := e.readApproval(id)
	if err != nil {
		return nil, nil, err
	}
	if !e.sealed(r) {
		return nil, nil, core.M("AR-E0928", "{approval}", id)
	}
	return r, a, nil
}

func (e *Engine) notPending(id string, a *state.Approval) error {
	why := "only a pending approval can be decided"
	if a.Reason != "" {
		why = a.Reason
	}
	do := "nothing to decide"
	if a.Status == approval.Invalidated || a.Status == approval.Expired {
		do = "ask the agent for a new approval request"
	}
	return core.M("AR-E0923", "{approval}", id, "{status}", a.Status, "{why}", why, "{do}", do)
}

// applyDecision records the decision and its effect: covered tasks approved, a plan baseline, or the denial note as
// a blocker finding for the next review round.
func (e *Engine) applyDecision(tx *Tx, s *items.Set, r *approval.Record) error {
	d := r.Decision
	if err := tx.Emit(eventlog.Event{Type: "approval.decided", Subject: approvalSubject(r), Data: map[string]any{
		"approved": d.Approved, "channel": d.Channel, "note": d.Note, "kind": r.Kind}}); err != nil {
		return err
	}
	switch r.Kind {
	case approval.KindMerge:
		if !d.Approved {
			return e.denialFinding(tx, r)
		}
	case approval.KindPlanRevision:
		return e.decidePlan(tx, s, r)
	}
	return nil
}

// denialFinding turns a denial note into a blocker finding of the last review.
func (e *Engine) denialFinding(tx *Tx, r *approval.Record) error {
	if len(r.Subject.Reviews) == 0 {
		return nil
	}
	rv := e.State.Reviews[r.Subject.Reviews[len(r.Subject.Reviews)-1]]
	if rv == nil {
		return nil
	}
	fid, err := e.V.Allocate(core.KindFND)
	if err != nil {
		return err
	}
	text := "denied by the human at approval " + r.ID
	if strings.TrimSpace(r.Decision.Note) != "" {
		text += ": " + r.Decision.Note
	}
	if err := tx.Emit(eventlog.Event{Type: "review.finding.added", Subject: map[string]string{"finding": fid, "review": rv.ID, "feature": rv.Feature},
		Data: map[string]any{"round": rv.Round, "severity": "blocker", "lens": "human", "text": text, "evidence": r.ID}}); err != nil {
		return err
	}
	return e.writeReviewRecord(rv)
}

// decidePlan makes an approved revision the baseline, or records a denied one as rejected.
func (e *Engine) decidePlan(tx *Tx, s *items.Set, r *approval.Record) error {
	sub := r.Subject
	p := s.Plans[sub.Plan]
	if p == nil {
		return notFound(sub.Plan, "plan", "run 'agentready plan list'")
	}
	m, err := e.Revision(p, sub.PlanRevision)
	if err != nil {
		return err
	}
	from := "draft"
	if ps := e.State.Plans[p.ID]; ps != nil && ps.Status != "" {
		from = ps.Status
	}
	data := map[string]any{"revision": sub.PlanRevision, "hash": sub.PlanHash, "approval": r.ID}
	if r.Decision.Approved && r.Mandate != nil {
		data["mandate"] = r.ID
	}
	if r.Decision.Approved {
		m.Status = "approved"
		if from == plan.StatusDraft || from == plan.StatusProposed {
			if err := e.TransitionPlan(tx, p.ID, plan.StatusApproved, data); err != nil {
				return err
			}
		} else { // a later revision replaces the baseline of an approved or active plan
			data["status"], data["from"] = plan.StatusApproved, from
			if err := tx.Emit(eventlog.Event{Type: "plan.status", Subject: map[string]string{"plan": p.ID}, Data: data}); err != nil {
				return err
			}
		}
		if err := e.unblockReplanned(tx, s, p.ID); err != nil {
			return err
		}
		r.Status = approval.Consumed
		now := e.Stamp()
		r.ConsumedAt = &now
		if err := tx.Emit(eventlog.Event{Type: "approval.consumed", Subject: approvalSubject(r), Data: map[string]any{"by": "revision " + strconv.Itoa(sub.PlanRevision) + " became the baseline"}}); err != nil {
			return err
		}
	} else {
		m.Status = "rejected"
		if from == plan.StatusProposed {
			if err := e.TransitionPlan(tx, p.ID, plan.StatusDraft, data); err != nil {
				return err
			}
		} else {
			data["status"], data["from"] = "rejected", from
			if err := tx.Emit(eventlog.Event{Type: "plan.status", Subject: map[string]string{"plan": p.ID}, Data: data}); err != nil {
				return err
			}
		}
	}
	m.DecidedAt = e.Stamp()
	if err := e.V.WriteJSON(plan.RevisionFile(p.Dir, m.Revision), m); err != nil {
		return err
	}
	return e.decideChange(tx, s, p, sub.PlanRevision, r.Decision.Approved, r.ID)
}

// unblockReplanned returns the tasks a human sent to re-planning to work once a new revision is approved.
func (e *Engine) unblockReplanned(tx *Tx, s *items.Set, planID string) error {
	for _, xid := range sortedKeys(e.State.Escalations) {
		x := e.State.Escalations[xid]
		f := s.Features[s.Resolve(x.Feature)]
		if x.Waiting && f != nil && f.Plan == planID {
			if err := tx.Emit(eventlog.Event{Type: "escalation.settled", Subject: map[string]string{"escalation": xid, "feature": f.ID},
				Data: map[string]any{"by": "a new revision of " + planID + " was approved"}}); err != nil {
				return err
			}
		}
	}
	for _, tid := range sortedKeys(e.State.Tasks) {
		t := e.State.Tasks[tid]
		f := s.Features[s.Resolve(t.Feature)]
		if t.Work == "blocked" && t.BlockKind == "replan" && f != nil && f.Plan == planID {
			if err := tx.Emit(eventlog.Event{Type: "task.unblocked", Subject: map[string]string{"task": tid, "feature": t.Feature},
				Data: map[string]any{"reason": "a new revision of " + planID + " was approved", "reset_attempts": "yes"}}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *Engine) afterApproval(r *approval.Record) string {
	switch r.Kind {
	case approval.KindRequest:
		return "the agent carries it out with 'agentready request run " + r.ID + "'"
	case approval.KindPolicy:
		return "the next command adopts the settings as the approved policy"
	case approval.KindPlanRevision:
		return "revision " + strconv.Itoa(r.Subject.PlanRevision) + " of " + r.Subject.Plan + " is the baseline; the agent continues with 'agentready next'"
	case approval.KindPhaseGate:
		return "the agent continues with 'agentready phase close " + r.Subject.Phase + "'"
	}
	return "the agent continues with 'agentready merge " + r.Subject.Feature + "'"
}

func (e *Engine) afterDenial(r *approval.Record) string {
	switch r.Kind {
	case approval.KindRequest, approval.KindPolicy:
		return "the agent goes on without it, or asks again in another way"
	case approval.KindPlanRevision:
		return "revision " + strconv.Itoa(r.Subject.PlanRevision) + " is rejected; the agent changes the plan and proposes again"
	case approval.KindPhaseGate:
		return "the phase stays open; the agent works on what the note names and asks again"
	}
	return "the note is a blocker finding; the agent fixes it and asks for the next review round"
}

// --- escalations ----------------------------------------------------------------------------------------------------

// Decisions on escalations.
const (
	DecisionExtend   = "extend"
	DecisionReplan   = "replan"
	DecisionTakeover = "takeover"
	DecisionCancel   = "cancel"
	DecisionAccept   = "accept" // an integrity escalation: the human accepts the repository as it is
)

// ResolveResult is what resolve reports.
type ResolveResult struct {
	Escalation *state.Escalation `json:"escalation"`
	Decision   string            `json:"decision"`
	Record     string            `json:"record"`
	Tasks      []string          `json:"tasks"`
	Next       string            `json:"next"`
}

// EscalationCard describes an open escalation for the human channel.
func (e *Engine) EscalationCard(id string) (string, error) {
	x, err := e.openEscalationByID(id)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	// The cause and the detail can carry text an agent wrote (a blocked reviewer's summary): one line each.
	fmt.Fprintf(&b, "AgentReady decision needed — %s (%s)\n", x.ID, approval.Printable(x.Subject))
	fmt.Fprintf(&b, "%-8s: %s\n", "Cause", approval.Printable(x.Cause))
	if x.Detail != "" {
		fmt.Fprintf(&b, "%-8s: %s\n", "Detail", approval.Printable(x.Detail))
	}
	fmt.Fprintf(&b, "%-8s: %s\n", "Decide", strings.Join(allowedDecisions(x), " | "))
	return b.String(), nil
}

func (e *Engine) openEscalationByID(id string) (*state.Escalation, error) {
	x := e.State.Escalations[strings.ToUpper(id)]
	if x == nil {
		return nil, core.M("AR-E0929", "{escalation}", strings.ToUpper(id))
	}
	if x.Status != "open" {
		return nil, core.M("AR-E0927", "{escalation}", x.ID, "{decision}", orDash(x.Decision))
	}
	return x, nil
}

func escalationKind(x *state.Escalation) string {
	if x.Kind == "" && x.Feature != "" && x.Subject != x.Feature {
		return "attempts"
	}
	return x.Kind
}

func allowedDecisions(x *state.Escalation) []string {
	switch escalationKind(x) {
	case "integrity":
		return []string{DecisionAccept}
	case "attempts", "review_rounds":
		return []string{"extend:<n>", DecisionReplan, DecisionTakeover, DecisionCancel}
	case "budget":
		return []string{DecisionAccept, DecisionReplan, DecisionTakeover, DecisionCancel}
	}
	return []string{DecisionReplan, DecisionTakeover, DecisionCancel}
}

// Resolve records a human decision on an escalation and applies it. The caller has proved the
// human channel.
func (e *Engine) Resolve(id, decision, note, channel string) (*ResolveResult, error) {
	x, err := e.openEscalationByID(id)
	if err != nil {
		return nil, err
	}
	name, n := decision, 0
	if strings.HasPrefix(decision, DecisionExtend+":") {
		name = DecisionExtend
		n, err = strconv.Atoi(strings.TrimPrefix(decision, DecisionExtend+":"))
		if err != nil || n < 1 || n > 20 {
			return nil, core.M("AR-E0926", "{decision}", decision, "{escalation}", x.ID, "{why}", "extend takes a number from 1 to 20: the extra attempts or review rounds",
				"{allowed}", strings.Join(allowedDecisions(x), ", "))
		}
	}
	allowed := allowedDecisions(x)
	ok := false
	for _, a := range allowed {
		if a == name || (name == DecisionExtend && strings.HasPrefix(a, DecisionExtend)) {
			ok = true
		}
	}
	if !ok {
		why := "the decisions for an escalation of kind " + orDash(escalationKind(x)) + " are listed below"
		return nil, core.M("AR-E0926", "{decision}", decision, "{escalation}", x.ID, "{why}", why, "{allowed}", strings.Join(allowed, ", "))
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	res := &ResolveResult{Decision: decision, Tasks: []string{}}
	err = e.MutateDuringStop("resolve", func(tx *Tx) error {
		x = e.State.Escalations[x.ID]
		if x.Status != "open" {
			return core.M("AR-E0927", "{escalation}", x.ID, "{decision}", orDash(x.Decision))
		}
		key, err := e.approvalKey(true)
		if err != nil {
			return err
		}
		var tasks []string
		feature := x.Feature
		if t := e.State.Tasks[x.Subject]; t != nil {
			tasks = []string{x.Subject}
			feature = t.Feature
		} else if feature != "" {
			tasks = e.featureTasks(s, feature)
		}
		res.Tasks = orEmpty(tasks)
		// The decision is a sealed record of kind escalation, consumed at once by its effect.
		rid, err := e.V.Allocate(core.KindAPR)
		if err != nil {
			return err
		}
		actor := e.Actor()
		now := e.Stamp()
		rec := &approval.Record{V: 1, ID: rid, Kind: approval.KindEscalation, Status: approval.Consumed, CreatedAt: now, ExpiresAt: now,
			Subject: approval.Subject{Feature: feature, Tasks: orEmpty(tasks), Reviews: []string{}, Runs: []string{}}, HumanTest: []approval.Step{},
			Summary:  approval.Summary{Title: x.ID + ": " + x.Cause},
			Decision: &approval.Decision{By: "human", Channel: channel, OSUser: actor.OSUser, At: now, Approved: true, Note: decision + noteSuffix(note)}, ConsumedAt: &now}
		res.Record = rid
		subj := map[string]string{"escalation": x.ID}
		if len(tasks) == 1 && e.State.Tasks[tasks[0]] != nil && x.Subject == tasks[0] {
			subj["task"] = tasks[0]
		}
		if feature != "" {
			subj["feature"] = feature
		}
		if err := tx.Emit(eventlog.Event{Type: "escalation.resolved", Subject: subj, Data: map[string]any{
			"decision": decision, "extra": n, "note": note, "channel": channel, "record": rid}}); err != nil {
			return err
		}
		if err := e.applyResolution(tx, x, name, tasks); err != nil {
			return err
		}
		if name == DecisionAccept && escalationKind(x) == "integrity" {
			if err := e.acceptIntegrity(tx, x); err != nil {
				return err
			}
		}
		if err := e.writeApproval(key, rec); err != nil {
			return err
		}
		res.Escalation = e.State.Escalations[x.ID]
		res.Next = resolutionNext(x, name, n)
		tx.Commit("escalation " + x.ID + " resolved by a human: " + decision)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func noteSuffix(note string) string {
	if strings.TrimSpace(note) == "" {
		return ""
	}
	return " — " + note
}

// applyResolution carries out the decision on the tasks the escalation concerns.
func (e *Engine) applyResolution(tx *Tx, x *state.Escalation, decision string, tasks []string) error {
	for _, tid := range tasks {
		t := e.State.Tasks[tid]
		if t == nil {
			continue
		}
		subj := map[string]string{"task": tid, "feature": t.Feature}
		blockedHere := t.Work == "blocked" && t.Escalation == x.ID
		switch decision {
		case DecisionAccept:
			if escalationKind(x) != "budget" {
				continue
			}
			if err := tx.Emit(eventlog.Event{Type: "budget.accepted", Subject: map[string]string{"task": tid, "feature": t.Feature, "escalation": x.ID},
				Data: map[string]any{"budgets": strings.Join(t.Exceeded, ",")}}); err != nil {
				return err
			}
			if blockedHere {
				if err := tx.Emit(eventlog.Event{Type: "task.unblocked", Subject: subj, Data: map[string]any{"reason": x.ID + ": the human accepted the budgets"}}); err != nil {
					return err
				}
			}
		case DecisionExtend:
			if blockedHere {
				if err := tx.Emit(eventlog.Event{Type: "task.unblocked", Subject: subj, Data: map[string]any{"reason": x.ID + ": extended", "reset_repeats": "yes"}}); err != nil {
					return err
				}
			}
		case DecisionTakeover:
			if t.Lease != nil {
				if err := tx.Emit(eventlog.Event{Type: "lease.released", Subject: subj, Data: map[string]any{"session": t.Lease.Session, "reason": "the human takes over (" + x.ID + ")"}}); err != nil {
					return err
				}
			}
			if blockedHere {
				if err := tx.Emit(eventlog.Event{Type: "task.unblocked", Subject: subj, Data: map[string]any{"reason": x.ID + ": the human takes over", "reset_attempts": "yes"}}); err != nil {
					return err
				}
			}
		case DecisionReplan, DecisionCancel:
			if t.Work == "done" && decision == DecisionReplan {
				continue
			}
			kind, until := "replan", "a new revision of the plan is approved"
			if decision == DecisionCancel {
				kind, until = "cancelled", "a plan change removes or replaces it"
			}
			if t.Lease != nil {
				if err := tx.Emit(eventlog.Event{Type: "lease.released", Subject: subj, Data: map[string]any{"session": t.Lease.Session, "reason": x.ID + ": " + decision}}); err != nil {
					return err
				}
			}
			if err := tx.Emit(eventlog.Event{Type: "task.blocked", Subject: subj, Data: map[string]any{
				"reason": "the human decided " + decision + " on " + x.ID, "kind": kind, "until": until}}); err != nil {
				return err
			}
		}
	}
	return nil
}

func resolutionNext(x *state.Escalation, decision string, n int) string {
	switch decision {
	case DecisionAccept:
		if escalationKind(x) == "budget" {
			return "the exceeded budgets are accepted for this task: they still warn but no longer block; the agent continues the task"
		}
		return "the repository is accepted as it is; 'agentready resume --check' passes and work continues"
	case DecisionExtend:
		if escalationKind(x) == "review_rounds" {
			return fmt.Sprintf("%d more review rounds are allowed; the agent requests the next round", n)
		}
		return fmt.Sprintf("%d more attempts are allowed; the agent continues the task", n)
	case DecisionReplan:
		return "the agent changes the plan ('agentready plan propose … --reason …'), has it reviewed and asks for approval; the tasks wait until then"
	case DecisionTakeover:
		return "the human continues the work; the agent works on something else ('agentready next')"
	case DecisionCancel:
		return "the work is cancelled; the tasks stay blocked until a plan change removes or replaces them"
	}
	return ""
}

// extraAttempts are the attempts granted by extend decisions on a task's escalations.
func (e *Engine) extraAttempts(task string) int {
	n := 0
	for _, x := range e.State.Escalations {
		if x.Subject == task && x.Status == "resolved" && strings.HasPrefix(x.Decision, DecisionExtend+":") {
			n += x.Extra
		}
	}
	return n
}

// --- key rotation ---------------------------------------------------------------------------------------------------

// KeyRotateResult is what key rotate reports.
type KeyRotateResult struct {
	Path        string   `json:"path"`
	Resealed    []string `json:"resealed"`
	Invalidated []string `json:"invalidated"`
	Unsealed    []string `json:"unsealed"` // records that carried no valid seal under the old key; left as they were
}

// KeyRotate replaces the key: every live approval becomes invalid, and every validly sealed record is sealed again
// with the new key. The caller has proved the human channel.
func (e *Engine) KeyRotate() (*KeyRotateResult, error) {
	path, err := approval.KeyPath()
	if err != nil {
		return nil, err
	}
	res := &KeyRotateResult{Path: path, Resealed: []string{}, Invalidated: []string{}, Unsealed: []string{}}
	err = e.MutateDuringStop("key rotate", func(tx *Tx) error {
		old, _, oerr := approval.LoadKey(e.approvalRoots(), false)
		var kp *approval.KeyProblem
		if oerr != nil && !errors.As(oerr, &kp) {
			return oerr
		}
		next, err := approval.NewKey()
		if err != nil {
			return err
		}
		records, err := e.approvalRecords()
		if err != nil {
			return err
		}
		var write []*approval.Record
		for _, r := range records {
			if old == nil || approval.Verify(old, r) != nil {
				res.Unsealed = append(res.Unsealed, r.ID)
				continue
			}
			if a := e.State.Approvals[r.ID]; a != nil && approval.Live(a.Status) {
				if err := tx.Emit(eventlog.Event{Type: "approval.invalidated", Subject: approvalSubject(r), Data: map[string]any{"reason": "the key was rotated", "kind": r.Kind}}); err != nil {
					return err
				}
				r.Status, r.EndedAt, r.EndReason = approval.Invalidated, e.Stamp(), "the key was rotated"
				res.Invalidated = append(res.Invalidated, r.ID)
			}
			write = append(write, r)
		}
		reseal := e.resealTrust(old)
		if err := approval.WriteKey(next); err != nil {
			return err
		}
		reseal(next)
		for _, r := range write {
			if err := e.writeApproval(next, r); err != nil {
				return err
			}
			res.Resealed = append(res.Resealed, r.ID)
		}
		if err := tx.Emit(eventlog.Event{Type: "key.rotated", Data: map[string]any{"resealed": len(res.Resealed), "invalidated": res.Invalidated}}); err != nil {
			return err
		}
		tx.Commit("approval key rotated; " + strconv.Itoa(len(res.Invalidated)) + " live approvals invalidated")
		return nil
	})
	return res, err
}

func (e *Engine) approvalRecords() ([]*approval.Record, error) {
	entries, err := platform.ListDir(e.V.Path(approvalsDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var out []*approval.Record
	for _, d := range entries {
		f := d.Name()
		if d.IsDir() || !strings.HasSuffix(f, ".json") {
			continue
		}
		var r approval.Record
		if ok, err := e.V.ReadJSON(approvalsDir+f, &r); err != nil || !ok {
			continue
		}
		out = append(out, &r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// UnsealedApprovals lists the records whose seal is missing or wrong (doctor).
func (e *Engine) UnsealedApprovals() []string {
	k, _, err := approval.LoadKey(e.approvalRoots(), false)
	recs, _ := e.approvalRecords()
	var out []string
	for _, r := range recs {
		if err != nil || approval.Verify(k, r) != nil {
			out = append(out, r.ID)
		}
	}
	return out
}

// --- views ----------------------------------------------------------------------------------------------------------

func (e *Engine) approvalView(s *items.Set, r *approval.Record) *ApprovalView {
	v := &ApprovalView{Record: r, Effective: r.Status, Card: approval.Card(r)}
	if a := e.State.Approvals[r.ID]; a != nil {
		v.Effective = a.Status
	}
	v.Sealed = e.sealed(r)
	switch {
	case !v.Sealed:
		v.Effective, v.Problem = "unsealed", "the seal is missing or wrong; the record is ignored"
	case approval.Live(v.Effective):
		if st, why := e.approvalProblem(s, r); st != "" {
			v.Effective, v.Problem = st, why
		}
	case r.EndReason != "" && (v.Effective == approval.Invalidated || v.Effective == r.Status):
		v.Problem = r.EndReason // already recorded, for example by the post-commit hook's sweep
	}
	if v.Effective == approval.Pending {
		v.Next = "a human runs 'agentready approve " + r.ID + "' or 'agentready deny " + r.ID + " --note …' in their own terminal"
	}
	return v
}

// ApprovalShow returns one approval, or the latest approval of a feature or plan.
func (e *Engine) ApprovalShow(id string) (*ApprovalView, error) {
	id = strings.ToUpper(id)
	s, _ := e.LoadItems()
	if e.State.Approvals[id] == nil {
		subject := id
		if s != nil {
			subject = s.Resolve(id)
		}
		var latest string
		for _, aid := range sortedKeys(e.State.Approvals) {
			if a := e.State.Approvals[aid]; a.Subject == subject {
				latest = aid
			}
		}
		if latest == "" {
			return nil, notFound(id, "approval", "run 'agentready approval list'")
		}
		id = latest
	}
	r, err := e.readApproval(id)
	if err != nil {
		return nil, err
	}
	return e.approvalView(s, r), nil
}

// ApprovalList lists approvals, optionally of one subject.
func (e *Engine) ApprovalList(subject string) ([]*ApprovalView, error) {
	s, _ := e.LoadItems()
	if subject != "" && s != nil {
		subject = s.Resolve(subject)
	}
	recs, err := e.approvalRecords()
	if err != nil {
		return nil, err
	}
	out := []*ApprovalView{}
	for _, r := range recs {
		if subject != "" && r.Subject.Feature != subject && r.Subject.Plan != subject {
			continue
		}
		out = append(out, e.approvalView(s, r))
	}
	return out, nil
}

// approvalPrerequisite is F4: a valid approval covers the head and the plan revision.
func (e *Engine) approvalPrerequisite(s *items.Set, feature string) Prerequisite {
	p := Prerequisite{ID: "F4", Text: "a valid approval covers the head and the plan revision", Detail: []string{},
		Command: "agentready approval request --feature " + feature}
	var latest *state.Approval
	for _, id := range sortedKeys(e.State.Approvals) {
		if a := e.State.Approvals[id]; a.Kind == approval.KindMerge && a.Feature == feature {
			latest = a
		}
	}
	switch {
	case latest == nil:
		p.Detail = append(p.Detail, "no approval yet")
	case latest.Status == approval.Pending:
		p.Detail = append(p.Detail, latest.ID+" waits for the human")
		p.Command = "a human runs 'agentready approve " + latest.ID + "'"
		if r, err := e.readApproval(latest.ID); err == nil {
			if st, why := e.approvalProblem(s, r); st != "" {
				p.Detail, p.Command = []string{latest.ID + " is " + st + ": " + why}, "agentready approval request --feature "+feature
			}
		}
	default:
		if ok, why := e.approvalHolds(s, latest.ID); ok {
			p.Pass, p.Command = true, ""
			p.Detail = append(p.Detail, latest.ID+" approved through "+orDash(latest.Channel))
		} else {
			p.Detail = append(p.Detail, why)
		}
	}
	return p
}

func init() {
	DoctorChecks = append(DoctorChecks, func(e *Engine, _ bool) []Check {
		recs, _ := e.approvalRecords()
		path, problem := e.KeyStatus()
		var out []Check
		switch {
		case problem == "":
			out = append(out, Check{Name: "approval key", Result: "ok", Detail: path + " (owner only, outside the repository)"})
		case len(recs) == 0 && strings.HasPrefix(problem, "no key yet"):
			out = append(out, Check{Name: "approval key", Result: "ok", Detail: "no key yet; the first approval request creates it at " + path})
		default:
			out = append(out, Check{Name: "approval key", Result: "fail", Detail: problem + " (" + path + ")",
				Do: "fix the file's permissions or ask the human to run 'agentready key rotate' in their own terminal"})
		}
		if bad := e.UnsealedApprovals(); len(bad) > 0 && problem == "" {
			out = append(out, Check{Name: "approval seals", Result: "fail", Detail: "the seal is missing or wrong on " + strings.Join(bad, ", ") + "; these records are ignored",
				Do: "find out who changed them; a human asks for a new approval with 'agentready approval request'"})
		}
		return out
	})
}
