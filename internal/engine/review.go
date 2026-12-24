package engine

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/lazy"
	"github.com/afterleads/agentready/internal/review"
	"github.com/afterleads/agentready/internal/speccheck"
	"github.com/afterleads/agentready/internal/state"
	"github.com/afterleads/agentready/internal/trace"
	"github.com/afterleads/agentready/internal/verify"
)

// ReviewDir is where the review records are written in the vault.
const ReviewDir = "records/reviews"

// ReviewView is a review with what the record shows beside the state: the commits of its range, its runs, its
// findings and its checklists. Token is set only by review start, the one time it is printed.
type ReviewView struct {
	*state.Review
	Stale      bool             `json:"stale"`
	Current    string           `json:"current,omitempty"` // the branch head now, or the proposed revision now
	Commits    []ReviewCommit   `json:"commits"`
	RunDetails []ReviewRun      `json:"run_details"`
	Found      []*state.Finding `json:"finding_details"`
	Checklists []ChecklistView  `json:"checklists"`
	Token      string           `json:"token,omitempty"`
	Warnings   []string         `json:"warnings,omitempty"`
	Next       string           `json:"next,omitempty"`
}

// ReviewCommit is one commit of a review range.
type ReviewCommit struct {
	Oid     string `json:"oid"`
	Subject string `json:"subject"`
}

// ReviewRun is one verification run attached to a review.
type ReviewRun struct {
	ID       string   `json:"id"`
	Session  string   `json:"session"`
	Result   string   `json:"result"`
	Head     string   `json:"head"`
	Dirty    bool     `json:"dirty"`
	Commands []string `json:"commands"`
}

// ChecklistView is one lens with its items and answers.
type ChecklistView struct {
	Lens   string          `json:"lens"`
	Title  string          `json:"title"`
	Why    string          `json:"why,omitempty"`
	Items  []ChecklistItem `json:"items"`
	Done   bool            `json:"done"`
	Holder string          `json:"session,omitempty"` // the reviewer part that covers the lens
}

// ChecklistItem is one checklist item and its answer.
type ChecklistItem struct {
	N      int    `json:"n"`
	Text   string `json:"text"`
	Result string `json:"result,omitempty"`
	Note   string `json:"note,omitempty"`
}

// --- requests -----------------------------------------------------------------------------------------------------

// reviewsOf lists the reviews of a feature or a plan, oldest round first.
func (e *Engine) reviewsOf(kind, subject string) []*state.Review {
	var out []*state.Review
	for _, r := range e.State.Reviews {
		if r.Kind == kind && (r.Feature == subject || r.Plan == subject) {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Round < out[j].Round || (out[i].Round == out[j].Round && out[i].ID < out[j].ID)
	})
	return out
}

// current returns where the review's subject stands now: the feature branch head, or the proposed revision.
func (e *Engine) current(r *state.Review) string {
	if r.Kind == review.KindPlan {
		if p := e.State.Plans[r.Plan]; p != nil && p.Proposed > 0 {
			return strconv.Itoa(p.Proposed)
		}
		return ""
	}
	head, _, _ := e.Work.RevParse("refs/heads/" + r.Branch)
	return head
}

// isStale reports whether a review that is not already stale has fallen behind its subject.
func (e *Engine) isStale(r *state.Review) bool {
	if r.Status == "stale" {
		return true
	}
	if r.Kind == review.KindPlan {
		return e.current(r) != strconv.Itoa(r.Revision)
	}
	return e.current(r) != r.Head
}

func (e *Engine) emitStale(tx *Tx, r *state.Review, why string) error {
	return tx.Emit(eventlog.Event{Type: "review.stale", Subject: reviewSubject(r), Data: map[string]any{"why": why, "now": e.current(r)}})
}

func reviewSubject(r *state.Review) map[string]string {
	subj := map[string]string{"review": r.ID}
	if r.Feature != "" {
		subj["feature"] = r.Feature
	}
	if r.Plan != "" {
		subj["plan"] = r.Plan
	}
	return subj
}

// roundLimit is the configured limit plus the extensions a human granted on the subject.
func (e *Engine) roundLimit(subject string) int {
	limit := e.Cfg.Limits.ReviewRounds
	for _, x := range e.State.Escalations {
		if x.Kind == "review_rounds" && x.Feature == subject && x.Status == "resolved" {
			limit += x.Extra
		}
	}
	return limit
}

// roundsWithoutPass counts the submitted rounds since the last PASS.
func roundsWithoutPass(rs []*state.Review) int {
	n := 0
	for _, r := range rs {
		switch {
		case r.Verdict == review.Pass:
			n = 0
		case r.Verdict != "":
			n++
		}
	}
	return n
}

// openEscalation returns an open escalation on the subject or on one of its tasks.
func (e *Engine) openEscalation(subject string, tasks []string) *state.Escalation {
	for _, id := range sortedKeys(e.State.Escalations) {
		x := e.State.Escalations[id]
		if x.Status == "open" && (x.Subject == subject || x.Feature == subject || contains(tasks, x.Subject)) {
			return x
		}
	}
	return nil
}

// ReviewRequest creates the next review round of a feature.
func (e *Engine) ReviewRequest(id string) (*ReviewView, error) {
	if _, err := e.RequireSession("review request"); err != nil {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	f := s.Features[s.Resolve(id)]
	if f == nil {
		return nil, notFound(id, "feature", "run 'agentready plan show <plan>'")
	}
	st, err := e.FeatureStatus(f.ID)
	if err != nil {
		return nil, err
	}
	var unmet []string
	do := ""
	for _, p := range st.Prerequisites {
		if (p.ID == "F1" || p.ID == "F2") && !p.Pass {
			unmet = append(unmet, p.ID+" "+p.Text+": "+strings.Join(p.Detail, "; "))
			if do == "" {
				do = "run '" + strings.TrimPrefix(p.Command, "a human runs ") + "'"
				do = strings.ReplaceAll(do, "''", "'")
			}
		}
	}
	if len(unmet) > 0 {
		return nil, core.M("AR-E0900", "{feature}", f.ID, "{conditions}", strings.Join(unmet, "; "), "{do}", do).With("conditions", unmet)
	}
	fs := e.State.Features[f.ID]
	tasks := e.featureTasks(s, f.ID)
	var out *state.Review
	err = e.Mutate("review request", func(tx *Tx) error {
		head, _, err := e.Work.RevParse("refs/heads/" + fs.Branch)
		if err != nil {
			return err
		}
		prev := e.reviewsOf(review.KindFeature, f.ID)
		var last *state.Review
		if len(prev) > 0 {
			last = prev[len(prev)-1]
		}
		if last != nil && last.Status != "stale" {
			stale := e.isStale(last)
			switch {
			case !stale && (last.Status == "requested" || last.Status == "started"):
				return core.M("AR-E0901", "{review}", last.ID, "{subject}", f.ID, "{round}", strconv.Itoa(last.Round), "{status}", last.Status)
			case !stale && last.Verdict == review.RequestChanges:
				return core.M("AR-E0910", "{review}", last.ID, "{status}", "REQUEST_CHANGES at the current head", "{why}", "nothing changed on "+fs.Branch+" since the findings",
					"{do}", "fix the findings with new commits, resolve each with 'agentready finding resolve <finding> --commit <commit>', then request the next round")
			case !stale && last.Verdict == review.Pass && st.Lazy != nil && lazy.WantsReviewer(st.Lazy.Why):
				// Lazy mode: the change needs another independent reviewer, so a further round at the same head is
				// a second opinion, not a repeat; the passing reviews before it still count.
			case !stale && last.Verdict == review.Pass:
				return core.M("AR-E0910", "{review}", last.ID, "{status}", "PASS at the current head", "{why}", "nothing changed on "+fs.Branch+" since the review",
					"{do}", "continue with 'agentready approval request --feature "+f.ID+"'")
			case stale:
				if err := e.emitStale(tx, last, "the branch moved to "+gitx.ShortOid(head)); err != nil {
					return err
				}
			}
		}
		if x := e.openEscalation(f.ID, tasks); x != nil && x.Kind == "review_rounds" {
			return core.M("AR-E0902", "{subject}", f.ID, "{limit}", strconv.Itoa(e.roundLimit(f.ID)), "{rounds}", strconv.Itoa(roundsWithoutPass(prev)), "{escalation}", x.ID)
		}
		if n, limit := roundsWithoutPass(prev), e.roundLimit(f.ID); n >= limit {
			esc, err := e.V.Allocate(core.KindESC)
			if err != nil {
				return err
			}
			cause := strconv.Itoa(n) + " review rounds ended without PASS (limit " + strconv.Itoa(limit) + ")"
			if err := tx.Emit(eventlog.Event{Type: "escalation.opened", Subject: map[string]string{"escalation": esc, "feature": f.ID},
				Data: map[string]any{"cause": cause, "kind": "review_rounds", "detail": "no further review starts until a human decides"}}); err != nil {
				return err
			}
			tx.Commit("escalation " + esc + ": " + cause)
			return core.M("AR-E0902", "{subject}", f.ID, "{limit}", strconv.Itoa(limit), "{rounds}", strconv.Itoa(n), "{escalation}", esc).With("escalation", esc)
		}
		base, err := e.Work.MergeBase("refs/heads/"+e.targetOf(fs), "refs/heads/"+fs.Branch)
		if err != nil {
			return err
		}
		files, err := e.Work.ChangedFiles(base, head)
		if err != nil {
			return err
		}
		var delta []string
		round := 1
		previous := ""
		if last != nil {
			round, previous = last.Round+1, last.ID
			if last.Head != "" && last.Head != head {
				if delta, err = e.Work.ChangedFiles(last.Head, head); err != nil {
					return err
				}
			}
		}
		var carried []string
		for _, fid := range sortedKeys(e.State.Findings) {
			x := e.State.Findings[fid]
			if x.Feature == f.ID && (x.Status == "open" || x.Status == "resolved" || x.Status == "reopened") {
				carried = append(carried, fid)
			}
		}
		reasons := review.Required(e.lensSelection(s, f, tasks, files))
		lenses, why := []string{}, []string{}
		for _, r := range reasons {
			lenses = append(lenses, r.Lens)
			why = append(why, r.Lens+"\t"+r.Why)
		}
		var criteria []string
		for _, c := range f.Acceptance {
			criteria = append(criteria, s.Resolve(c))
		}
		rid, err := e.V.Allocate(core.KindREV)
		if err != nil {
			return err
		}
		planRev := 0
		if p := e.State.Plans[f.Plan]; p != nil {
			planRev = p.Baseline
		}
		if err := tx.Emit(eventlog.Event{Type: "review.requested", Subject: map[string]string{"review": rid, "feature": f.ID}, Data: map[string]any{
			"kind": review.KindFeature, "round": round, "previous": previous, "branch": fs.Branch, "merge_base": base, "head": head,
			"files": files, "delta": orEmpty(delta), "tasks": tasks, "requirements": orEmpty(f.Requirements), "criteria": orEmpty(criteria),
			"plan_revision": planRev, "lenses": lenses, "why": why, "carried": orEmpty(carried)}}); err != nil {
			return err
		}
		out = e.State.Reviews[rid]
		if err := e.writeReviewRecord(out); err != nil {
			return err
		}
		tx.Commit("review request " + rid + " (" + f.ID + " round " + strconv.Itoa(round) + ")")
		return nil
	})
	if err != nil {
		return nil, err
	}
	v, err := e.reviewView(out)
	if err != nil {
		return nil, err
	}
	v.Next = "a reviewer session runs 'agentready review start " + out.ID + "' in its own context"
	return v, nil
}

// targetOf is the branch a feature merges into.
func (e *Engine) targetOf(fs *state.Feature) string {
	switch {
	case fs.Target != "":
		return fs.Target
	case fs.Base != "":
		return fs.Base
	}
	return e.State.DefaultBranch
}

// featureTasks lists the tasks of a feature in identifier order.
func (e *Engine) featureTasks(s *items.Set, feature string) []string {
	var out []string
	for _, tid := range sortedKeys(s.Tasks) {
		if s.Resolve(s.Tasks[tid].Feature) == feature {
			out = append(out, tid)
		}
	}
	return out
}

var specRef = regexp.MustCompile(`AR-SPEC-\d+`)

// lensSelection gathers what the required lenses of a feature review follow from.
func (e *Engine) lensSelection(s *items.Set, f *items.Feature, tasks []string, files []string) review.Selection {
	sel := review.Selection{Defaults: e.Cfg.Review.RequiredLenses, Declared: f.Lenses, Risk: f.Risk, Files: files, SecurityGlobs: e.Cfg.Review.SecurityGlobs}
	types := map[string]bool{}
	cite := func(ref string) {
		for _, id := range specRef.FindAllString(ref, -1) {
			if sp := s.Specs[s.Resolve(id)]; sp != nil {
				types[sp.Type] = true
			}
		}
	}
	reg := s.Components()
	for _, tid := range tasks {
		t := s.Tasks[tid]
		for _, c := range t.Cites {
			cite(c)
		}
		for _, c := range t.Components {
			if comp, ok := reg[c]; ok {
				sel.Components = append(sel.Components, comp.Paths...)
			}
		}
	}
	for _, rid := range f.Requirements {
		if r := s.Requirements[s.Resolve(rid)]; r != nil {
			for _, sp := range r.Links.Specs {
				cite(sp)
			}
		}
	}
	for _, id := range sortedKeys(reg) {
		sel.AllComponents = append(sel.AllComponents, reg[id].Paths...)
	}
	for t := range types {
		sel.SpecTypes = append(sel.SpecTypes, t)
	}
	sort.Strings(sel.SpecTypes)
	return sel
}

// ReviewRequestPlan creates a review of a plan's proposed revision with the plan lenses.
func (e *Engine) ReviewRequestPlan(id string) (*ReviewView, error) {
	if _, err := e.RequireSession("review request --plan"); err != nil {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	p := s.Plans[s.Resolve(id)]
	if p == nil {
		return nil, notFound(id, "plan", "run 'agentready plan list'")
	}
	ps := e.State.Plans[p.ID]
	if ps == nil || ps.Proposed == 0 {
		return nil, core.M("AR-E0914", "{plan}", p.ID)
	}
	m, err := e.Revision(p, ps.Proposed)
	if err != nil {
		return nil, err
	}
	var out *state.Review
	err = e.Mutate("review request", func(tx *Tx) error {
		prev := e.reviewsOf(review.KindPlan, p.ID)
		round, previous := 1, ""
		if len(prev) > 0 {
			last := prev[len(prev)-1]
			round, previous = last.Round+1, last.ID
			if last.Status != "stale" {
				stale := e.isStale(last)
				switch {
				case !stale && (last.Status == "requested" || last.Status == "started"):
					return core.M("AR-E0901", "{review}", last.ID, "{subject}", p.ID+" r"+strconv.Itoa(last.Revision), "{round}", strconv.Itoa(last.Round), "{status}", last.Status)
				case !stale && last.Verdict == review.RequestChanges:
					return core.M("AR-E0910", "{review}", last.ID, "{status}", "REQUEST_CHANGES for the proposed revision", "{why}", "revision "+strconv.Itoa(last.Revision)+" is still the one proposed",
						"{do}", "change the plan items, propose a new revision with 'agentready plan propose', then request its review")
				case !stale && last.Verdict == review.Pass:
					return core.M("AR-E0910", "{review}", last.ID, "{status}", "PASS for the proposed revision", "{why}", "revision "+strconv.Itoa(last.Revision)+" is still the one proposed",
						"{do}", "continue with 'agentready approval request --plan "+p.ID+"'")
				case stale:
					if err := e.emitStale(tx, last, "revision "+strconv.Itoa(ps.Proposed)+" is now proposed"); err != nil {
						return err
					}
				}
			}
		}
		var files []string
		if m.Diff != nil && m.Previous > 0 {
			files = append(append(append(files, m.Diff.Added...), m.Diff.Changed...), m.Diff.Removed...)
			sort.Strings(files)
		} else {
			files = sortedKeys(m.Items)
		}
		var pairs []string
		for _, c := range speccheck.Candidates(speccheck.Select(s, p)) {
			pairs = append(pairs, speccheck.PairKey(c[0], c[1]))
		}
		var reqs, crit, tasks []string
		if m.Change != "" { // a change request's revision: the changed items and their impact set
			im := trace.ImpactOf(s, e.State, changedItems(s, files))
			reqs, crit, tasks = im.Requirements, im.Criteria, im.Tasks
		}
		lenses, why := review.LensIDs(review.KindPlan), []string{}
		for _, l := range lenses {
			why = append(why, l+"\tevery plan review")
		}
		rid, err := e.V.Allocate(core.KindREV)
		if err != nil {
			return err
		}
		if err := tx.Emit(eventlog.Event{Type: "review.requested", Subject: map[string]string{"review": rid, "plan": p.ID}, Data: map[string]any{
			"kind": review.KindPlan, "round": round, "previous": previous, "revision": ps.Proposed, "revision_hash": m.Hash, "files": orEmpty(files),
			"lenses": lenses, "why": why, "proposed_by": m.By, "pairs": orEmpty(pairs), "change_request": m.Change,
			"requirements": orEmpty(reqs), "criteria": orEmpty(crit), "tasks": orEmpty(tasks)}}); err != nil {
			return err
		}
		out = e.State.Reviews[rid]
		if err := e.writeReviewRecord(out); err != nil {
			return err
		}
		tx.Commit("review request " + rid + " (" + p.ID + " revision " + strconv.Itoa(ps.Proposed) + ")")
		return nil
	})
	if err != nil {
		return nil, err
	}
	v, err := e.reviewView(out)
	if err != nil {
		return nil, err
	}
	v.Next = "a reviewer session, not the one that proposed the revision, runs 'agentready review start " + out.ID + "'"
	return v, nil
}

// --- starting a review --------------------------------------------------------------------------------------------

// implementers returns the sessions that worked on any of the tasks: started, stepped, linked or finished them.
func (e *Engine) implementers(tasks []string) (map[string]bool, error) {
	out := map[string]bool{}
	kinds := map[string]bool{"task.started": true, "task.step.completed": true, "task.done": true, "task.done.refused": true,
		"commit.linked": true, "checkpoint.created": true, "lease.acquired": true}
	err := e.Log.Each(func(ev eventlog.Event) error {
		if kinds[ev.Type] && ev.Actor.Session != "" && contains(tasks, ev.Subject["task"]) {
			out[ev.Actor.Session] = true
		}
		return nil
	})
	return out, err
}

// separation refuses a session that implemented a task in scope, or proposed the plan revision.
func (e *Engine) separation(r *state.Review, session string) error {
	subject := r.Feature
	if r.Kind == review.KindPlan {
		subject = r.Plan + " revision " + strconv.Itoa(r.Revision)
		s, err := e.LoadItems()
		if err != nil {
			return err
		}
		if p := s.Plans[r.Plan]; p != nil {
			if m, err := e.Revision(p, r.Revision); err == nil && m.By == session {
				return core.M("AR-E0903", "{session}", session, "{subject}", subject, "{why}", "this session proposed the revision; a plan review needs another session", "{do}", e.reviewerSessionDo())
			}
		}
		return nil
	}
	imp, err := e.implementers(r.Tasks)
	if err != nil {
		return err
	}
	if imp[session] {
		return core.M("AR-E0903", "{session}", session, "{subject}", subject, "{why}", "this session worked on a task of the feature; the reviewer is a separate session", "{do}", e.reviewerSessionDo())
	}
	return nil
}

// reviewerSessionDo is the Do line of AR-E0903. When no --session was given and a reviewer session is live in this
// worktree, the command most likely came from that reviewer and only lacked --session: say so, naming it.
func (e *Engine) reviewerSessionDo() string {
	if live := e.liveRoleSession([]string{"reviewer"}); e.Env.Session == "" && live != "" {
		return "the reviewer session " + live + " is live in this worktree: run the command again with --session " + live +
			" (a reviewer beside another session names itself on every command)"
	}
	return "start a separate session with 'agentready session start --role reviewer' in its own context, and pass --session <its id> on every command"
}

// knownModel reports whether a recorded model names an actual model.
func knownModel(m string) bool {
	m = strings.ToLower(strings.TrimSpace(m))
	return m != "" && m != "unknown"
}

// modelDiversity applies review.model_diversity: it compares the reviewer session's recorded model
// with the models of the sessions that implemented the feature's tasks or proposed the plan revision. With "warn" a
// match (or an unrecorded reviewer model) comes back as a warning; with "require" it is refused; "off" skips it.
func (e *Engine) modelDiversity(r *state.Review, ses *state.Session) (string, error) {
	policy := e.Cfg.Review.ModelDiversity
	if policy == "off" {
		return "", nil
	}
	authors := map[string]bool{}
	if r.Kind == review.KindPlan {
		s, err := e.LoadItems()
		if err != nil {
			return "", err
		}
		if p := s.Plans[r.Plan]; p != nil {
			if m, err := e.Revision(p, r.Revision); err == nil && m.By != "" {
				authors[m.By] = true
			}
		}
	} else {
		imp, err := e.implementers(r.Tasks)
		if err != nil {
			return "", err
		}
		authors = imp
	}
	mine := strings.ToLower(strings.TrimSpace(ses.Model))
	var why string
	if !knownModel(mine) {
		why = "the reviewer session has no recorded model, so it cannot be compared"
	} else {
		for _, id := range sortedKeys(authors) {
			if a := e.State.Sessions[id]; a != nil && strings.ToLower(strings.TrimSpace(a.Model)) == mine {
				why = "it runs on " + ses.Model + ", the model of " + id + ", which worked on the subject"
				break
			}
		}
	}
	if why == "" {
		return "", nil
	}
	subject := r.Feature
	if r.Kind == review.KindPlan {
		subject = r.Plan + " revision " + strconv.Itoa(r.Revision)
	}
	if policy == "require" {
		return "", core.M("AR-E0917", "{session}", ses.ID, "{subject}", subject, "{why}", why)
	}
	return "model diversity: " + why + "; a reviewer on a different model family finds more (review.model_diversity: warn)", nil
}

// ReviewStart starts a reviewer part of a review and mints its single-use role token.
func (e *Engine) ReviewStart(id string, lenses []string) (*ReviewView, error) {
	ses, err := e.RequireSession("review start")
	if err != nil {
		return nil, err
	}
	r, err := e.reviewByID(id)
	if err != nil {
		return nil, err
	}
	// Separation first: the refusal says why this session can never review the subject, whatever its role.
	if err := e.separation(r, ses.ID); err != nil {
		return nil, err
	}
	if err := e.RequireRole("review start", "reviewer"); err != nil {
		return nil, err
	}
	diversity, err := e.modelDiversity(r, ses)
	if err != nil {
		return nil, err
	}
	token, err := newToken()
	if err != nil {
		return nil, err
	}
	err = e.Mutate("review start", func(tx *Tx) error {
		r = e.State.Reviews[r.ID]
		if err := e.reviewOpen(tx, r); err != nil {
			return err
		}
		subject := r.Feature
		if subject == "" {
			subject = r.Plan
		}
		if x := e.openEscalation(subject, r.Tasks); x != nil {
			return core.M("AR-E0915", "{subject}", subject, "{escalation}", x.ID, "{cause}", x.Cause)
		}
		covered := map[string]string{}
		for _, p := range r.Parts {
			if p.Session == ses.ID && p.Submitted == "" {
				return core.M("AR-E0910", "{review}", r.ID, "{status}", "already started by this session", "{why}", "one session holds one part of a review",
					"{do}", "answer the checklists and submit with the token printed by the first 'review start'")
			}
			if p.Submitted == "" || p.Verdict == review.Pass {
				for _, l := range p.Lenses {
					covered[l] = p.Session
				}
			}
		}
		var mine []string
		if len(lenses) == 0 {
			for _, l := range r.Lenses {
				if covered[l] == "" {
					mine = append(mine, l)
				}
			}
			if len(mine) == 0 {
				return core.M("AR-E0910", "{review}", r.ID, "{status}", "covered by other reviewer parts", "{why}", "every required lens is held by a started or passed part",
					"{do}", "wait for those parts, or pass --lens for a lens that is still open")
			}
		} else {
			for _, l := range lenses {
				if !contains(r.Lenses, l) {
					return core.M("AR-E0906", "{lens}", l, "{review}", r.ID, "{lenses}", strings.Join(r.Lenses, ", "))
				}
				if covered[l] != "" {
					return core.M("AR-E0906", "{lens}", l, "{review}", r.ID, "{lenses}", "those not already held: "+strings.Join(missingLenses(r.Lenses, covered), ", "))
				}
				mine = append(mine, l)
			}
		}
		head := r.Head
		if err := tx.Emit(eventlog.Event{Type: "review.started", Subject: reviewSubject(r), Data: map[string]any{
			"lenses": mine, "token_hash": hashToken(token), "head": head, "tool": ses.Tool, "model": ses.Model,
			"same_model": diversity != ""}}); err != nil {
			return err
		}
		if err := e.writeReviewRecord(r); err != nil {
			return err
		}
		tx.Commit("review start " + r.ID + " (" + strings.Join(mine, ", ") + ")")
		return nil
	})
	if err != nil {
		return nil, err
	}
	v, err := e.reviewView(e.State.Reviews[r.ID])
	if err != nil {
		return nil, err
	}
	v.Token = token
	if diversity != "" {
		v.Warnings = append(v.Warnings, diversity)
	}
	if r.Kind == review.KindFeature {
		v.Next = "read the feature and the diff, run 'agentready verify --review " + r.ID + "', answer every checklist, then 'agentready review submit --token <token>'"
	} else {
		v.Next = "read the revision, answer every plan lens checklist, then 'agentready review submit --token <token>'"
	}
	return v, nil
}

func missingLenses(all []string, covered map[string]string) []string {
	var out []string
	for _, l := range all {
		if covered[l] == "" {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return []string{"none"}
	}
	return out
}

// reviewOpen refuses a review that is submitted or stale, marking it stale when its subject moved.
func (e *Engine) reviewOpen(tx *Tx, r *state.Review) error {
	if r.Status == "submitted" {
		return core.M("AR-E0910", "{review}", r.ID, "{status}", "submitted ("+r.Verdict+")", "{why}", "a submitted review is final",
			"{do}", "request the next round with 'agentready review request'")
	}
	if e.isStale(r) {
		if r.Status != "stale" {
			now := e.current(r)
			if err := e.emitStale(tx, r, "the subject moved to "+gitx.ShortOid(now)); err != nil {
				return err
			}
			tx.Commit("review " + r.ID + " is stale")
		}
		do := "request a new round with 'agentready review request " + r.Feature + "'"
		if r.Kind == review.KindPlan {
			do = "request a review of the new revision with 'agentready review request --plan " + r.Plan + "'"
		}
		return core.M("AR-E0910", "{review}", r.ID, "{status}", "stale", "{why}", "its subject changed after the review was requested", "{do}", do)
	}
	return nil
}

func (e *Engine) reviewByID(id string) (*state.Review, error) {
	r := e.State.Reviews[strings.ToUpper(id)]
	if r == nil {
		r = e.State.Reviews[id]
	}
	if r == nil {
		return nil, notFound(id, "review", "run 'agentready review list'")
	}
	return r, nil
}

func newToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", core.Internal(err)
	}
	return "art_" + hex.EncodeToString(b), nil
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// openPart returns the review and the unsubmitted part this session holds; with an explicit review, that one.
func (e *Engine) openPart(id string) (*state.Review, *state.ReviewPart, error) {
	ses := e.SessionID()
	if ses == "" {
		_, err := e.RequireSession("review")
		return nil, nil, err
	}
	for _, rid := range sortedKeys(e.State.Reviews) {
		r := e.State.Reviews[rid]
		if id != "" && !strings.EqualFold(rid, id) {
			continue
		}
		for _, p := range r.Parts {
			if p.Session == ses && p.Submitted == "" {
				return r, p, nil
			}
		}
	}
	if id != "" {
		if _, err := e.reviewByID(id); err != nil {
			return nil, nil, err
		}
	}
	return nil, nil, core.M("AR-E0911")
}

// --- checklists and findings --------------------------------------------------------------------------------------

// ReviewAnswer records the answer to one checklist item.
func (e *Engine) ReviewAnswer(id, lens, item, result, note string) (*state.Answer, error) {
	r, part, err := e.openPart(id)
	if err != nil {
		return nil, err
	}
	if lens == review.Adversarial && r.Kind == review.KindFeature {
		if result == "" {
			result = "answered"
		}
		if !review.AnswerOK(note) {
			return nil, core.M("AR-E0913", "{item}", item)
		}
	} else if !contains(part.Lenses, lens) {
		return nil, core.M("AR-E0906", "{lens}", lens, "{review}", r.ID, "{lenses}", strings.Join(partLenses(r, part), ", "))
	}
	l, _ := review.LensOf(r.Kind, lens)
	n, err := strconv.Atoi(item)
	if err != nil || n < 1 || n > len(l.Items) {
		return nil, core.M("AR-E0907", "{item}", item, "{lens}", lens, "{n}", strconv.Itoa(len(l.Items)), "{review}", r.ID)
	}
	if lens != review.Adversarial && !contains(review.Results, result) {
		return nil, core.M("AR-E0908", "{flag}", "--result", "{values}", strings.Join(review.Results, ", "), "{what}", "a checklist item is answered pass, fail or na")
	}
	if strings.TrimSpace(note) == "" {
		return nil, core.M("AR-E0840", "{what}", "review checklist answer", "{need}", "--note", "{why}", "every answer says what was checked", "{do}", "pass --note \"<what you checked>\"")
	}
	var out *state.Answer
	err = e.Mutate("review checklist answer", func(tx *Tx) error {
		r = e.State.Reviews[r.ID]
		if err := e.reviewOpen(tx, r); err != nil {
			return err
		}
		if err := tx.Emit(eventlog.Event{Type: "review.checklist.answered", Subject: reviewSubject(r),
			Data: map[string]any{"lens": lens, "item": strconv.Itoa(n), "result": result, "note": note}}); err != nil {
			return err
		}
		out = r.Answers[lens][strconv.Itoa(n)]
		if err := e.writeReviewRecord(r); err != nil {
			return err
		}
		tx.Commit("review " + r.ID + ": " + lens + " item " + strconv.Itoa(n) + " " + result)
		return nil
	})
	return out, err
}

// Judgements of contradiction candidates.
const (
	Consistent  = "consistent"
	Conflicting = "conflicting"
)

// ReviewJudge records the plan reviewer's judgement of one contradiction candidate pair. Only a part that holds the
// consistency lens judges; a pair judged conflicting needs a finding of that lens before the part can pass.
func (e *Engine) ReviewJudge(id, pair, judgement, note string) (*state.Judgement, error) {
	r, part, err := e.openPart(id)
	if err != nil {
		return nil, err
	}
	if r.Kind != review.KindPlan || !contains(part.Lenses, "consistency") {
		return nil, core.M("AR-E0906", "{lens}", "consistency", "{review}", r.ID, "{lenses}", strings.Join(partLenses(r, part), ", "))
	}
	a, b, _ := strings.Cut(strings.NewReplacer("|", ",", " ", ",").Replace(pair), ",")
	key := speccheck.PairKey(strings.TrimSpace(a), strings.TrimSpace(b))
	if !contains(r.Pairs, key) {
		pairs := "none"
		if len(r.Pairs) > 0 {
			pairs = strings.ReplaceAll(strings.Join(r.Pairs, "; "), "|", ",")
		}
		return nil, core.M("AR-E0916", "{pair}", pair, "{review}", r.ID, "{pairs}", pairs)
	}
	if judgement != Consistent && judgement != Conflicting {
		return nil, core.M("AR-E0908", "{flag}", "--judgement", "{values}", Consistent+", "+Conflicting,
			"{what}", "consistent: the two requirements can both hold; conflicting: they cannot, and a finding says how to resolve it")
	}
	if strings.TrimSpace(note) == "" {
		return nil, core.M("AR-E0840", "{what}", "review pair judge", "{need}", "--note", "{why}", "every judgement says why the pair agrees or conflicts", "{do}", "pass --note \"<why>\"")
	}
	var out *state.Judgement
	err = e.Mutate("review pair judge", func(tx *Tx) error {
		r = e.State.Reviews[r.ID]
		if err := e.reviewOpen(tx, r); err != nil {
			return err
		}
		if err := tx.Emit(eventlog.Event{Type: "review.pair.judged", Subject: reviewSubject(r),
			Data: map[string]any{"pair": key, "judgement": judgement, "note": note}}); err != nil {
			return err
		}
		out = r.Judgements[key]
		if err := e.writeReviewRecord(r); err != nil {
			return err
		}
		tx.Commit("review " + r.ID + ": " + strings.ReplaceAll(key, "|", " and ") + " " + judgement)
		return nil
	})
	return out, err
}

func partLenses(r *state.Review, p *state.ReviewPart) []string {
	if r.Kind == review.KindFeature {
		return append(append([]string{}, p.Lenses...), review.Adversarial)
	}
	return p.Lenses
}

// FindingInput is a new finding.
type FindingInput struct {
	Review, Severity, Lens, File, Item, Criterion, Text, Fix, Evidence string
	Line                                                               int
}

// FindingAdd records a finding of the reviewer's open part.
func (e *Engine) FindingAdd(in FindingInput) (*state.Finding, error) {
	r, part, err := e.openPart(in.Review)
	if err != nil {
		return nil, err
	}
	var missing []string
	if in.Severity == "" {
		missing = append(missing, "--severity")
	}
	if in.Lens == "" {
		missing = append(missing, "--lens")
	}
	if in.File == "" && in.Item == "" {
		missing = append(missing, "--file (or --item for a plan review)")
	}
	if strings.TrimSpace(in.Text) == "" {
		missing = append(missing, "--text")
	}
	if len(missing) > 0 {
		return nil, core.M("AR-E0909", "{missing}", strings.Join(missing, ", "))
	}
	if !contains(review.Severities, in.Severity) {
		return nil, core.M("AR-E0908", "{flag}", "--severity", "{values}", strings.Join(review.Severities, ", "),
			"{what}", "blocker breaks a requirement, criterion or rule; major is wrong or missing behaviour; minor is maintainability; nit is cosmetic")
	}
	if !contains(part.Lenses, in.Lens) {
		return nil, core.M("AR-E0906", "{lens}", in.Lens, "{review}", r.ID, "{lenses}", strings.Join(part.Lenses, ", "))
	}
	if in.Line < 0 {
		return nil, core.M("AR-E0909", "{missing}", "a line of 1 or more")
	}
	var out *state.Finding
	err = e.Mutate("review finding add", func(tx *Tx) error {
		r = e.State.Reviews[r.ID]
		if err := e.reviewOpen(tx, r); err != nil {
			return err
		}
		fid, err := e.V.Allocate(core.KindFND)
		if err != nil {
			return err
		}
		subj := reviewSubject(r)
		subj["finding"] = fid
		data := map[string]any{"round": r.Round, "severity": in.Severity, "lens": in.Lens, "text": in.Text}
		for k, v := range map[string]string{"file": in.File, "item": in.Item, "criterion": in.Criterion, "fix": in.Fix, "evidence": in.Evidence} {
			if v != "" {
				data[k] = v
			}
		}
		if in.Line > 0 {
			data["line"] = in.Line
		}
		if err := tx.Emit(eventlog.Event{Type: "review.finding.added", Subject: subj, Data: data}); err != nil {
			return err
		}
		out = e.State.Findings[fid]
		if err := e.writeReviewRecord(r); err != nil {
			return err
		}
		tx.Commit("finding " + fid + " (" + in.Severity + ", " + in.Lens + ") in " + r.ID)
		return nil
	})
	return out, err
}

// FindingUpdate is the reviewer's decision on a finding: confirmed (a resolution is accepted), reopened or withdrawn,
// optionally with a new severity.
func (e *Engine) FindingUpdate(id, status, severity, note, reviewID string) (*state.Finding, error) {
	f := e.State.Findings[strings.ToUpper(id)]
	if f == nil {
		return nil, notFound(id, "finding", "run 'agentready finding list'")
	}
	r, _, err := e.openPart(reviewID)
	if err != nil {
		return nil, err
	}
	if (f.Feature != "" && f.Feature != r.Feature) || (f.Plan != "" && f.Plan != r.Plan) {
		return nil, core.M("AR-E0912", "{finding}", f.ID, "{from}", f.Status, "{to}", status, "{why}", "the finding belongs to another subject than "+r.ID,
			"{do}", "update it from a review of its own feature or plan")
	}
	if severity != "" && !contains(review.Severities, severity) {
		return nil, core.M("AR-E0908", "{flag}", "--severity", "{values}", strings.Join(review.Severities, ", "), "{what}", "the severity of a finding")
	}
	allowed := map[string][]string{"confirmed": {"resolved"}, "reopened": {"resolved", "confirmed"}, "withdrawn": {"open", "resolved", "reopened"}, "": {"open", "resolved", "reopened", "confirmed"}}
	from, ok := allowed[status]
	if !ok {
		return nil, core.M("AR-E0908", "{flag}", "--status", "{values}", "confirmed, reopened, withdrawn", "{what}", "the reviewer confirms or reopens a resolution, or withdraws a finding")
	}
	if !contains(from, f.Status) {
		why := "a finding is " + status + " only from " + strings.Join(from, " or ")
		return nil, core.M("AR-E0912", "{finding}", f.ID, "{from}", f.Status, "{to}", status, "{why}", why, "{do}", "'agentready finding list' shows its status")
	}
	// A human's denial (lens human) stands until a fix closes it: the reviewer confirms or reopens the resolution, but
	// never withdraws it or lowers its severity, which would set the human's decision aside.
	if f.Lens == "human" && (status == "withdrawn" || (severity != "" && severity != f.Severity)) {
		to := status
		if to == "" {
			to = severity
		}
		return nil, core.M("AR-E0912", "{finding}", f.ID, "{from}", f.Status, "{to}", to, "{why}", "it is a human's denial; only a fix the reviewer confirms closes it",
			"{do}", "the implementer fixes it and records the commit with 'agentready finding resolve "+f.ID+" --commit <commit>'; then confirm or reopen it")
	}
	if status == "" && severity == "" {
		return nil, core.M("AR-E0840", "{what}", "review finding update", "{need}", "--status or --severity", "{why}", "an update changes something", "{do}", "pass --status confirmed|reopened|withdrawn or --severity")
	}
	err = e.Mutate("review finding update", func(tx *Tx) error {
		r = e.State.Reviews[r.ID]
		if err := e.reviewOpen(tx, r); err != nil {
			return err
		}
		subj := reviewSubject(r)
		subj["finding"] = f.ID
		data := map[string]any{"note": note}
		if status != "" {
			data["status"] = status
		}
		if severity != "" {
			data["severity"] = severity
		}
		if err := tx.Emit(eventlog.Event{Type: "review.finding.updated", Subject: subj, Data: data}); err != nil {
			return err
		}
		if err := e.writeReviewRecord(r); err != nil {
			return err
		}
		tx.Commit("finding " + f.ID + " " + orDash(status) + " in " + r.ID)
		return nil
	})
	return e.State.Findings[f.ID], err
}

// FindingResolve is the implementer's report that a finding is fixed, with the fixing commit (or, for a plan
// finding, a note naming the change). The reviewer of the next round confirms or reopens it.
func (e *Engine) FindingResolve(id, commit, note string) (*state.Finding, error) {
	if _, err := e.RequireSession("finding resolve"); err != nil {
		return nil, err
	}
	if err := e.RequireRole("finding resolve", "implementer"); err != nil {
		return nil, err
	}
	f := e.State.Findings[strings.ToUpper(id)]
	if f == nil {
		return nil, notFound(id, "finding", "run 'agentready finding list'")
	}
	if f.Status != "open" && f.Status != "reopened" {
		return nil, core.M("AR-E0912", "{finding}", f.ID, "{from}", f.Status, "{to}", "resolved", "{why}", "only an open or reopened finding is resolved",
			"{do}", "'agentready finding list --feature "+orDash(f.Feature)+"' shows the open ones")
	}
	oid := ""
	if f.Feature != "" {
		if commit == "" {
			return nil, core.M("AR-E0840", "{what}", "finding resolve", "{need}", "--commit", "{why}", "a feature finding is resolved by a commit on the feature branch",
				"{do}", "pass --commit <the fixing commit>")
		}
		fs := e.State.Features[f.Feature]
		var err error
		if oid, err = e.branchCommit(fs, commit); err != nil {
			return nil, err
		}
	} else if strings.TrimSpace(note) == "" {
		return nil, core.M("AR-E0840", "{what}", "finding resolve", "{need}", "--note", "{why}", "a plan finding is resolved by a change to the plan items", "{do}", "pass --note \"<what changed>\"")
	}
	err := e.Mutate("finding resolve", func(tx *Tx) error {
		subj := map[string]string{"finding": f.ID}
		if f.Feature != "" {
			subj["feature"] = f.Feature
		} else {
			subj["plan"] = f.Plan
		}
		data := map[string]any{"status": "resolved", "note": note}
		if oid != "" {
			data["commit"] = oid
		}
		if err := tx.Emit(eventlog.Event{Type: "review.finding.updated", Subject: subj, Data: data}); err != nil {
			return err
		}
		if r := e.State.Reviews[f.Review]; r != nil {
			if err := e.writeReviewRecord(r); err != nil {
				return err
			}
		}
		tx.Commit("finding " + f.ID + " resolved")
		return nil
	})
	return e.State.Findings[f.ID], err
}

// branchCommit resolves a commit that must lie on the feature branch after its base.
func (e *Engine) branchCommit(fs *state.Feature, commit string) (string, error) {
	if fs == nil || fs.Branch == "" {
		return "", core.M("AR-E0838", "{commit}", commit, "{branch}", "the feature branch", "{base}", "its base")
	}
	oid, ok, err := e.Work.RevParse(commit + "^{commit}")
	if err != nil {
		return "", err
	}
	onBranch := false
	if ok {
		if onBranch, err = e.Work.IsAncestor(oid, "refs/heads/"+fs.Branch); err != nil {
			return "", err
		}
		if onBranch && fs.BaseCommit != "" {
			inBase, err := e.Work.IsAncestor(oid, fs.BaseCommit)
			if err != nil {
				return "", err
			}
			onBranch = !inBase
		}
	}
	if !onBranch {
		return "", core.M("AR-E0838", "{commit}", commit, "{branch}", fs.Branch, "{base}", gitx.ShortOid(fs.BaseCommit))
	}
	return oid, nil
}

// --- the verdict ----------------------------------------------------------------------------------------------------

// ReviewSubmit submits the verdict of the reviewer's part and decides the review when the parts are complete.
func (e *Engine) ReviewSubmit(id, verdict, token, summary string) (*ReviewView, error) {
	if !contains(review.Verdicts, verdict) {
		return nil, core.M("AR-E0908", "{flag}", "--verdict", "{values}", strings.Join(review.Verdicts, ", "),
			"{what}", "pass approves the change for approval; request_changes needs a blocker or major finding; blocked means the review cannot be done")
	}
	if n := len(strings.Split(strings.TrimSpace(summary), "\n")); n > 5 {
		return nil, core.M("AR-E0840", "{what}", "review submit", "{need}", "a summary of at most five lines", "{why}", "the summary has "+strconv.Itoa(n)+" lines",
			"{do}", "shorten --summary; details belong in findings")
	}
	r, part, err := e.openPart(id)
	if err != nil {
		return nil, err
	}
	if token == "" || hashToken(token) != part.Token {
		return nil, core.M("AR-E0904", "{review}", r.ID)
	}
	if err := e.separation(r, part.Session); err != nil {
		return nil, err
	}
	var final string
	err = e.Mutate("review submit", func(tx *Tx) error {
		r = e.State.Reviews[r.ID]
		if err := e.reviewOpen(tx, r); err != nil {
			return err
		}
		failures, err := e.verdictFailures(r, part, verdict, summary)
		if err != nil {
			return err
		}
		if len(failures) > 0 {
			do := "fix what is listed, then submit again with the same token"
			if verdict == review.RequestChanges {
				do = "record the finding with 'agentready review finding add --severity major …', or submit another verdict"
			}
			return core.M("AR-E0905", "{verdict}", verdict, "{review}", r.ID, "{failures}", strings.Join(failures, "; "), "{do}", do).With("conditions", failures)
		}
		final = e.reviewVerdict(r, part, verdict)
		subj := reviewSubject(r)
		if final == review.Blocked {
			esc, err := e.V.Allocate(core.KindESC)
			if err != nil {
				return err
			}
			escSubj := map[string]string{"escalation": esc, "review": r.ID}
			if r.Feature != "" {
				escSubj["feature"] = r.Feature
			} else {
				escSubj["plan"] = r.Plan
			}
			if err := tx.Emit(eventlog.Event{Type: "escalation.opened", Subject: escSubj,
				Data: map[string]any{"cause": "the reviewer cannot complete " + r.ID + ": " + firstLine(summary), "kind": "review_blocked", "detail": summary}}); err != nil {
				return err
			}
			subj["escalation"] = esc
		}
		if err := tx.Emit(eventlog.Event{Type: "review.submitted", Subject: subj, Data: map[string]any{"verdict": verdict, "summary": summary, "review_verdict": final}}); err != nil {
			return err
		}
		if err := e.writeReviewRecord(e.State.Reviews[r.ID]); err != nil {
			return err
		}
		msg := "review submit " + r.ID + ": " + verdict
		if final != "" && final != verdict {
			msg += " (review " + final + ")"
		}
		tx.Commit(msg)
		return nil
	})
	if err != nil {
		return nil, err
	}
	v, err := e.reviewView(e.State.Reviews[r.ID])
	if err != nil {
		return nil, err
	}
	switch final {
	case review.Pass:
		if r.Kind == review.KindPlan {
			v.Next = "agentready approval request --plan " + r.Plan
		} else if e.lazyOn() {
			v.Next = "agentready lazy next (the mandate decides the merge, or names what it still needs)"
		} else {
			v.Next = "agentready approval request --feature " + r.Feature
		}
	case review.RequestChanges:
		v.Next = "the implementer fixes the findings, runs 'agentready finding resolve <finding> --commit <commit>' and requests the next round"
	case review.Blocked:
		v.Next = "a human decides on " + v.Escalation
	default:
		v.Next = "waiting for the other reviewer parts: " + strings.Join(missingLenses(r.Lenses, coveredBy(v.Review)), ", ")
	}
	return v, nil
}

// coveredBy maps each lens to the session of a part that passed it.
func coveredBy(r *state.Review) map[string]string {
	out := map[string]string{}
	for _, p := range r.Parts {
		if p.Verdict == review.Pass {
			for _, l := range p.Lenses {
				out[l] = p.Session
			}
		}
	}
	return out
}

// reviewVerdict decides the review after this part's verdict: request_changes and blocked decide at once; pass
// decides when every required lens has passed.
func (e *Engine) reviewVerdict(r *state.Review, part *state.ReviewPart, verdict string) string {
	if verdict != review.Pass {
		return verdict
	}
	covered := coveredBy(r)
	for _, l := range part.Lenses {
		covered[l] = part.Session
	}
	for _, l := range r.Lenses {
		if covered[l] == "" {
			return ""
		}
	}
	return review.Pass
}

// verdictFailures lists every rule the verdict breaks.
func (e *Engine) verdictFailures(r *state.Review, part *state.ReviewPart, verdict, summary string) ([]string, error) {
	var out []string
	blocking := e.blockingFindings(r)
	switch verdict {
	case review.RequestChanges:
		if len(blocking) == 0 {
			out = append(out, "request_changes needs at least one open blocker or major finding")
		}
		return out, nil
	case review.Blocked:
		if strings.TrimSpace(summary) == "" {
			out = append(out, "blocked needs --summary saying why the review cannot be done")
		}
		return out, nil
	}
	for _, f := range blocking {
		if f.Status == "resolved" {
			out = append(out, f.ID+" ("+f.Severity+", resolved) is not confirmed fixed: check the fix, then 'agentready review finding update "+f.ID+" --status confirmed' or '--status reopened'")
			continue
		}
		out = append(out, f.ID+" ("+f.Severity+", "+f.Status+") is not confirmed fixed")
	}
	for _, l := range part.Lenses {
		lens, _ := review.LensOf(r.Kind, l)
		var unanswered []string
		for i := range lens.Items {
			a := r.Answers[l][strconv.Itoa(i+1)]
			if a == nil {
				unanswered = append(unanswered, strconv.Itoa(i+1))
				continue
			}
			if a.Result == "fail" && !e.hasFinding(r, l) {
				out = append(out, l+" item "+strconv.Itoa(i+1)+" failed without a finding of the "+l+" lens in this round ('agentready review finding add --lens "+l+" …'; a finding of an earlier round does not count)")
			}
		}
		if len(unanswered) > 0 {
			out = append(out, "the "+l+" checklist has unanswered items: "+strings.Join(unanswered, ", "))
		}
	}
	if e.reviewVerdict(r, part, review.Pass) == review.Pass && r.Kind == review.KindFeature {
		var missing []string
		for i := range review.AdversarialQuestions() {
			if a := r.Answers[review.Adversarial][strconv.Itoa(i+1)]; a == nil || !review.AnswerOK(a.Note) {
				missing = append(missing, strconv.Itoa(i+1))
			}
		}
		if len(missing) > 0 {
			out = append(out, "the adversarial checklist has unanswered questions: "+strings.Join(missing, ", "))
		}
	}
	if r.Kind == review.KindPlan && contains(part.Lenses, "consistency") {
		var unjudged []string
		for _, k := range r.Pairs {
			if j := r.Judgements[k]; j == nil {
				unjudged = append(unjudged, strings.ReplaceAll(k, "|", " and "))
			} else if j.Judgement == Conflicting && !e.hasFinding(r, "consistency") {
				out = append(out, strings.ReplaceAll(k, "|", " and ")+" was judged conflicting without a finding of the consistency lens")
			}
		}
		if len(unjudged) > 0 {
			out = append(out, "contradiction candidates not judged: "+strings.Join(unjudged, "; ")+" (agentready review pair judge)")
		}
	}
	if r.Kind == review.KindPlan {
		_, diags, err := e.PlanCheck(r.Plan)
		if err != nil {
			return nil, err
		}
		for _, d := range diags {
			if d.Severity == items.Warn && (d.Rule == "PLC-10" || d.Rule == "PLC-11") {
				continue // advice on the workflow's size, for the reviewer to weigh (the workflow lens), not a refusal
			}
			out = append(out, "plan check: "+d.Item+": "+d.Message)
		}
		return out, nil
	}
	dirty, err := e.dirtyFiles()
	if err != nil {
		return nil, err
	}
	if len(dirty) > 0 {
		out = append(out, "the working tree is not clean: "+strings.Join(dirty, ", "))
	}
	if !e.reviewerRunPassed(r, part.Session) {
		out = append(out, "no passing run by this reviewer session at "+gitx.ShortOid(r.Head)+": run 'agentready verify --review "+r.ID+"'")
	}
	return out, nil
}

// blockingFindings lists the findings of the review's subject that stop a PASS.
func (e *Engine) blockingFindings(r *state.Review) []*state.Finding {
	var out []*state.Finding
	for _, id := range sortedKeys(e.State.Findings) {
		f := e.State.Findings[id]
		same := (r.Feature != "" && f.Feature == r.Feature) || (r.Plan != "" && f.Plan == r.Plan)
		if same && review.Blocking(f.Severity, f.Status) {
			out = append(out, f)
		}
	}
	return out
}

func (e *Engine) hasFinding(r *state.Review, lens string) bool {
	for _, id := range r.Findings {
		if f := e.State.Findings[id]; f != nil && f.Lens == lens && f.Review == r.ID {
			return true
		}
	}
	return false
}

// reviewerRunPassed reports whether the reviewer session ran the verification itself at the reviewed head on a
// clean tree and it passed.
func (e *Engine) reviewerRunPassed(r *state.Review, session string) bool {
	for _, id := range r.Runs {
		var rec VerifyRecord
		if ok, err := e.V.ReadJSON("state/runs/"+id+"/run.json", &rec); err != nil || !ok {
			continue
		}
		if rec.Session == session && rec.Head == r.Head && !rec.Dirty && rec.Result == verify.Pass {
			return true
		}
	}
	return false
}

// --- views ----------------------------------------------------------------------------------------------------------

// ReviewShow returns one review, or the latest review of a feature or plan.
func (e *Engine) ReviewShow(id string) (*ReviewView, error) {
	r := e.State.Reviews[strings.ToUpper(id)]
	if r == nil {
		for _, kind := range []string{review.KindFeature, review.KindPlan} {
			if rs := e.reviewsOf(kind, strings.ToUpper(id)); len(rs) > 0 {
				r = rs[len(rs)-1]
			}
		}
	}
	if r == nil {
		return nil, notFound(id, "review", "run 'agentready review list'")
	}
	return e.reviewView(r)
}

// ReviewList lists reviews, optionally of one feature or plan.
func (e *Engine) ReviewList(subject string) []*state.Review {
	out := []*state.Review{}
	for _, id := range sortedKeys(e.State.Reviews) {
		r := e.State.Reviews[id]
		if subject == "" || strings.EqualFold(r.Feature, subject) || strings.EqualFold(r.Plan, subject) {
			out = append(out, r)
		}
	}
	return out
}

// FindingList lists findings, optionally of one feature or plan and only those still open.
func (e *Engine) FindingList(subject string, open bool) []*state.Finding {
	out := []*state.Finding{}
	for _, id := range sortedKeys(e.State.Findings) {
		f := e.State.Findings[id]
		if subject != "" && !strings.EqualFold(f.Feature, subject) && !strings.EqualFold(f.Plan, subject) && !strings.EqualFold(f.Review, subject) {
			continue
		}
		if open && (f.Status == "confirmed" || f.Status == "withdrawn") {
			continue
		}
		out = append(out, f)
	}
	return out
}

func (e *Engine) reviewView(r *state.Review) (*ReviewView, error) {
	v := &ReviewView{Review: r, Commits: []ReviewCommit{}, RunDetails: []ReviewRun{}, Found: []*state.Finding{}, Checklists: []ChecklistView{}}
	v.Stale = e.isStale(r)
	v.Current = e.current(r)
	if r.Kind == review.KindFeature && r.Base != "" && r.Head != "" {
		commits, err := e.Work.Log(r.Base, r.Head, "Refs")
		if err != nil {
			return nil, err
		}
		for _, c := range commits {
			v.Commits = append(v.Commits, ReviewCommit{Oid: c.Oid, Subject: c.Subject})
		}
	}
	for _, id := range r.Runs {
		var rec VerifyRecord
		if ok, err := e.V.ReadJSON("state/runs/"+id+"/run.json", &rec); err != nil || !ok {
			continue
		}
		run := ReviewRun{ID: id, Session: rec.Session, Result: rec.Result, Head: rec.Head, Dirty: rec.Dirty, Commands: []string{}}
		for _, g := range rec.Gates {
			run.Commands = append(run.Commands, g.ID+": "+g.Command)
		}
		v.RunDetails = append(v.RunDetails, run)
	}
	seen := map[string]bool{}
	for _, id := range append(append([]string{}, r.Carried...), r.Findings...) {
		if f := e.State.Findings[id]; f != nil && !seen[id] {
			seen[id] = true
			v.Found = append(v.Found, f)
		}
	}
	holders := map[string]string{}
	for _, p := range r.Parts {
		for _, l := range p.Lenses {
			if holders[l] == "" || p.Submitted == "" {
				holders[l] = p.Session
			}
		}
	}
	lenses := append([]string{}, r.Lenses...)
	if r.Kind == review.KindFeature {
		lenses = append(lenses, review.Adversarial)
	}
	for _, l := range lenses {
		lens, ok := review.LensOf(r.Kind, l)
		if !ok {
			lens = review.Lens{ID: l, Title: l}
		}
		cv := ChecklistView{Lens: l, Title: lens.Title, Why: r.Why[l], Items: []ChecklistItem{}, Done: true, Holder: holders[l]}
		for i, text := range lens.Items {
			it := ChecklistItem{N: i + 1, Text: text}
			if a := r.Answers[l][strconv.Itoa(i+1)]; a != nil {
				it.Result, it.Note = a.Result, a.Note
			} else {
				cv.Done = false
			}
			cv.Items = append(cv.Items, it)
		}
		v.Checklists = append(v.Checklists, cv)
	}
	return v, nil
}

// writeReviewRecord writes records/reviews/<id>.md: the frontmatter carries the record, the body is the report.
func (e *Engine) writeReviewRecord(r *state.Review) error {
	v, err := e.reviewView(r)
	if err != nil {
		return err
	}
	return e.V.Write(ReviewDir+"/"+r.ID+".md", []byte(RenderReview(v)))
}

// reviewPrerequisite is F3 of feature status: the latest review round is PASS at head with no open blocker or
// major finding.
func (e *Engine) reviewPrerequisite(feature, head string) Prerequisite {
	p := Prerequisite{ID: "F3", Text: "the latest review round is PASS at head with no open blocker or major finding", Detail: []string{},
		Command: "agentready review request " + feature}
	rs := e.reviewsOf(review.KindFeature, feature)
	var last *state.Review
	for i := len(rs) - 1; i >= 0; i-- {
		if rs[i].Status != "stale" {
			last = rs[i]
			break
		}
	}
	switch {
	case last == nil:
		p.Detail = append(p.Detail, "no review yet")
	case last.Status != "submitted":
		p.Detail = append(p.Detail, last.ID+" is "+last.Status)
		p.Command = "a reviewer session finishes " + last.ID
	case last.Verdict != review.Pass:
		p.Detail = append(p.Detail, last.ID+" ended "+strings.ToUpper(last.Verdict))
	case last.Head != head:
		p.Detail = append(p.Detail, last.ID+" passed at "+gitx.ShortOid(last.Head)+"; the head is now "+gitx.ShortOid(head))
	default:
		p.Pass, p.Command = true, ""
		p.Detail = append(p.Detail, last.ID+" passed at "+gitx.ShortOid(head))
	}
	for _, f := range e.blockingFindings(&state.Review{Feature: feature}) {
		p.Pass = false
		p.Detail = append(p.Detail, f.ID+" ("+f.Severity+") is "+f.Status)
	}
	return p
}
