package engine

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/verify"
)

// The phase gate: a phase closes when every feature is merged (P1), the phase profile passes at the head
// of the target branch (P2), every exit criterion has evidence (P3) and no blocker finding or escalation is open
// (P4); with approval.phase_gate: human it also needs a phase-gate approval bound to that head (P5).

// PhaseCondition is one condition of the phase Definition of Done.
type PhaseCondition struct {
	ID      string   `json:"id"`
	Text    string   `json:"text"`
	Pass    bool     `json:"pass"`
	Detail  []string `json:"detail"`
	Command string   `json:"command,omitempty"`
}

// PhaseFeature is a feature of the phase with whether it is merged.
type PhaseFeature struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Merged bool   `json:"merged"`
}

// PhaseExit is an exit criterion with the evidence found for it ("" when none).
type PhaseExit struct {
	Ref      string `json:"ref"` // <phase>#<n>
	Text     string `json:"text"`
	Evidence string `json:"evidence"`
}

// PhaseDoD is the phase Definition of Done evaluated from evidence.
type PhaseDoD struct {
	Phase  string `json:"phase"`
	Plan   string `json:"plan"`
	Title  string `json:"title"`
	Number int    `json:"number"` // the position of the phase in its plan's roadmap, from 1
	Status string `json:"status"` // open, closed
	Target string `json:"target"` // the branch the features merge into and the profile runs on
	// Integration-branch mode: Target is the phase's integration branch and Into the protected branch it
	// merges into, with --no-ff, when the phase closes. Both are empty otherwise.
	Integration string           `json:"integration,omitempty"`
	Into        string           `json:"into,omitempty"`
	MergeCommit string           `json:"merge_commit,omitempty"`
	Head        string           `json:"head"`
	Profile     string           `json:"profile"`
	Run         string           `json:"run,omitempty"` // the passing run of the profile at the head
	Tag         string           `json:"tag"`           // the tag the phase gets (or got)
	Gate        string           `json:"gate"`          // approval.phase_gate: human or auto
	Approval    string           `json:"approval,omitempty"`
	Ready       bool             `json:"ready"`    // P1 to P4 hold
	Closable    bool             `json:"closable"` // P1 to P5 hold
	Conditions  []PhaseCondition `json:"conditions"`
	Features    []PhaseFeature   `json:"features"`
	Exit        []PhaseExit      `json:"exit_criteria"`
	ClosedAt    string           `json:"closed_at,omitempty"`
}

// findPhase returns a phase, its plan and its number in the plan's roadmap.
func findPhase(s *items.Set, id string) (*items.Phase, *items.Plan, int, error) {
	pid := s.Resolve(id)
	if p := s.Plans[s.Phases[pid]]; p != nil {
		for i := range p.Roadmap {
			if p.Roadmap[i].Phase == pid {
				return &p.Roadmap[i], p, i + 1, nil
			}
		}
	}
	return nil, nil, 0, notFound(id, "phase", "run 'agentready plan show <plan>' to see the phases")
}

// PhaseTagName fills git.tags.phase: {nn} is the phase's number in its plan (two digits), {phase} its identifier and
// {plan} the plan's identifier.
func PhaseTagName(pattern, phase, plan string, n int) string {
	return strings.NewReplacer("{nn}", fmt.Sprintf("%02d", n), "{phase}", phase, "{plan}", plan).Replace(pattern)
}

// PhaseStatus evaluates the Definition of Done of a phase.
func (e *Engine) PhaseStatus(id string) (*PhaseDoD, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	return e.phaseDoD(s, id)
}

func (e *Engine) phaseDoD(s *items.Set, id string) (*PhaseDoD, error) {
	ph, p, n, err := findPhase(s, id)
	if err != nil {
		return nil, err
	}
	d := &PhaseDoD{Phase: ph.Phase, Plan: p.ID, Title: ph.Title, Number: n, Status: "open", Target: e.State.DefaultBranch,
		Profile: ph.Profile, Gate: e.Cfg.Approval.PhaseGate, Conditions: []PhaseCondition{}, Features: []PhaseFeature{}, Exit: []PhaseExit{}}
	if d.Profile == "" {
		d.Profile = "phase"
	}
	if e.Policy().Auto {
		d.Gate = "auto"
	}
	d.Tag = PhaseTagName(e.Cfg.Git.Tags.Phase, ph.Phase, p.ID, n)
	if ib := IntegrationBranch(p.ID, n); e.phaseIntegrates(s, ph.Phase, ib) {
		if ok, _ := e.Repo.BranchExists(ib); ok {
			d.Integration, d.Into, d.Target = ib, d.Target, ib
		}
	}
	if st := e.State.Phases[ph.Phase]; st != nil && st.Status == "closed" {
		d.Status, d.ClosedAt, d.Head, d.Run, d.Approval = "closed", st.ClosedAt, st.Head, st.Run, st.Approval
		if st.Tag != "" {
			d.Tag = st.Tag
		}
		if st.Integration != "" {
			d.Integration, d.Into, d.Target, d.MergeCommit = st.Integration, e.State.DefaultBranch, st.Integration, st.MergeCommit
		}
	}
	if d.Status != "closed" && d.Target != "" {
		if head, ok, err := e.Work.RevParse("refs/heads/" + d.Target); err == nil && ok {
			d.Head = head
		}
	}

	// P1: every feature of the phase is merged.
	var featureIDs, tasks []string
	for _, fid := range sortedKeys(s.Features) {
		if f := s.Features[fid]; f.Phase == ph.Phase {
			featureIDs = append(featureIDs, fid)
		}
	}
	p1 := PhaseCondition{ID: "P1", Text: "every feature of the phase is merged", Pass: true, Detail: []string{}}
	for _, fid := range featureIDs {
		f, fs := s.Features[fid], e.State.Features[fid]
		pf := PhaseFeature{ID: fid, Title: f.Title, Status: featureStatus(fs)}
		pf.Merged = pf.Status == "merged"
		d.Features = append(d.Features, pf)
		tasks = append(tasks, e.featureTasks(s, fid)...)
		if !pf.Merged {
			p1.Pass = false
			p1.Detail = append(p1.Detail, fid+" is "+pf.Status)
		}
	}
	if !p1.Pass {
		p1.Command = "agentready next"
	}

	// P2: the phase profile passes at the head of the target branch, on a clean tree.
	p2 := PhaseCondition{ID: "P2", Text: "the " + d.Profile + " profile passes at the head of " + d.Target, Detail: []string{}}
	gates, known := e.Cfg.ProfileGates(d.Profile)
	switch {
	case !known:
		p2.Detail = append(p2.Detail, d.Profile+" is not a gate profile; the profiles are task, feature, merge, phase and release")
		p2.Command = "set the phase's profile to phase, or leave it out"
	case len(gates) == 0:
		p2.Detail = append(p2.Detail, "gate_profiles."+d.Profile+" lists no gates; a phase closes only on a passing profile")
		p2.Command = "add the phase gates to gate_profiles." + d.Profile + " in config.yaml"
	case d.Head == "":
		p2.Detail = append(p2.Detail, "the branch "+d.Target+" has no commit")
	default:
		runs := e.verifyRuns(func(r *VerifyRecord) bool { return r.Profile == d.Profile })
		for _, r := range runs {
			if r.Head == d.Head && !r.Dirty && r.Result == "pass" {
				d.Run, p2.Pass = r.ID, true
				break
			}
		}
		if d.Status == "closed" && d.Run != "" {
			p2.Pass = true
		}
		if !p2.Pass {
			if len(runs) == 0 {
				p2.Detail = append(p2.Detail, "no run of the "+d.Profile+" profile yet")
			} else {
				r := runs[0]
				what := r.ID + " " + strings.ToUpper(r.Result) + " at " + gitx.ShortOid(r.Head)
				if r.Dirty {
					what += " on a changed working tree"
				}
				p2.Detail = append(p2.Detail, "the newest run is "+what+"; "+d.Target+" is at "+gitx.ShortOid(d.Head))
			}
			p2.Command = "agentready verify --profile " + d.Profile + " (on " + d.Target + ", with a clean working tree)"
		}
	}
	if d.Status != "closed" && d.Head != "" {
		e.phaseEvidence(&p2, d.Head)
	}
	if d.Status == "closed" {
		p2.Pass = true
	}

	// P3: every exit criterion has evidence: a verified criterion, or a note recorded with evidence add --exit.
	p3 := PhaseCondition{ID: "P3", Text: "every exit criterion has evidence", Pass: true, Detail: []string{}}
	for i, text := range ph.ExitCriteria {
		x := PhaseExit{Ref: ph.Phase + "#" + strconv.Itoa(i+1), Text: text}
		if cid := s.Resolve(strings.TrimSpace(text)); s.Criteria[cid] != nil {
			if run := e.State.Verified[cid]; run != "" {
				x.Evidence = cid + " verified by " + run
			}
		}
		for j := len(e.State.Notes) - 1; j >= 0 && x.Evidence == ""; j-- {
			if nt := e.State.Notes[j]; nt.Kind == "exit" && nt.Ref == x.Ref {
				x.Evidence = nt.Text
			}
		}
		if x.Evidence == "" {
			p3.Pass = false
			p3.Detail = append(p3.Detail, x.Ref+" "+text)
		}
		d.Exit = append(d.Exit, x)
	}
	if !p3.Pass {
		p3.Command = "agentready evidence add --exit " + strings.Fields(p3.Detail[0])[0] + " --note \"<what shows it>\""
	}
	// Under Lazy mode the plan's last phase also needs every item of the production bar met or waived by a person.
	if e.lazyHeld() && n == len(p.Roadmap) && d.Status != "closed" {
		bar := e.Production()
		switch {
		case !bar.Answered:
			p3.Pass = false
			p3.Detail = append(p3.Detail, "production bar: what the product handles is not recorded")
			if p3.Command == "" {
				p3.Command = "agentready production answers --accounts yes|no --personal-data yes|no --payments yes|no --public yes|no --multi-tenant yes|no --uploads yes|no"
			}
		case bar.Open > 0:
			p3.Pass = false
			for _, r := range bar.Items {
				if r.Status == "open" {
					p3.Detail = append(p3.Detail, "production bar "+r.ID+": "+r.Plain)
				}
			}
			if p3.Command == "" {
				p3.Command = "agentready production bar"
			}
		}
	}

	// P4: no open blocker finding and no open escalation on the phase, its features or their tasks.
	p4 := PhaseCondition{ID: "P4", Text: "no open blocker finding and no open escalation", Pass: true, Detail: []string{}}
	for _, id := range sortedKeys(e.State.Findings) {
		f := e.State.Findings[id]
		if f.Severity == "blocker" && (f.Status == "open" || f.Status == "reopened") && contains(featureIDs, f.Feature) {
			p4.Pass = false
			p4.Detail = append(p4.Detail, "blocker finding "+id+" on "+f.Feature)
		}
	}
	for _, id := range sortedKeys(e.State.Escalations) {
		x := e.State.Escalations[id]
		if x.Status == "open" && (x.Subject == ph.Phase || contains(featureIDs, x.Subject) || contains(featureIDs, x.Feature) || contains(tasks, x.Subject)) {
			p4.Pass = false
			p4.Detail = append(p4.Detail, "escalation "+id+" on "+x.Subject)
		}
	}
	if !p4.Pass {
		p4.Command = "agentready status"
	}
	if d.Status == "closed" { // the record of a closed phase does not reopen it
		p1.Pass, p3.Pass, p4.Pass = true, true, true
	}

	// P5: the human's approval, bound to the head.
	p5 := PhaseCondition{ID: "P5", Text: "the human approved the phase gate", Detail: []string{}}
	switch {
	case d.Gate == "auto":
		p5.Pass, p5.Text = true, "approval.phase_gate is auto: no human approval is needed"
	case d.Status == "closed":
		p5.Pass = true
	default:
		for _, aid := range sortedKeys(e.State.Approvals) {
			a := e.State.Approvals[aid]
			if a.Kind != approval.KindPhaseGate || a.Subject != ph.Phase {
				continue
			}
			if ok, _ := e.approvalHolds(s, aid); ok && a.Head == d.Head {
				d.Approval, p5.Pass = aid, true
			} else if approval.Live(a.Status) && a.Status == approval.Pending {
				p5.Detail = append(p5.Detail, aid+" waits for the human")
			}
		}
		if !p5.Pass {
			if len(p5.Detail) == 0 {
				p5.Detail = append(p5.Detail, "no phase-gate approval bound to "+d.Target+" @ "+gitx.ShortOid(d.Head))
			}
			p5.Command = "agentready approval request --phase " + ph.Phase
		}
	}
	d.Conditions = append(d.Conditions, p1, p2, p3, p4, p5)
	d.Ready = p1.Pass && p2.Pass && p3.Pass && p4.Pass
	d.Closable = d.Ready && p5.Pass
	return d, nil
}

// notReady is the refusal that lists every unmet condition among P1 to P4.
func (d *PhaseDoD) notReady(code, subjectKey string) error {
	var unmet []string
	do := ""
	for _, c := range d.Conditions[:4] {
		if c.Pass {
			continue
		}
		unmet = append(unmet, c.ID+" "+c.Text+": "+strings.Join(c.Detail, "; "))
		if do == "" && c.Command != "" {
			do = c.Command
		}
	}
	if strings.HasPrefix(do, "agentready ") {
		do = "run '" + do + "'"
	}
	if do == "" {
		do = "run 'agentready report dod --phase " + d.Phase + "'"
	}
	return core.M(code, subjectKey, d.Phase, "{conditions}", strings.Join(unmet, "; "), "{do}", do).With("conditions", unmet)
}

// phaseRequest builds the phase-gate approval: P1 to P4 hold at the head of the target branch.
func (e *Engine) phaseRequest(s *items.Set, id string) (*approval.Record, error) {
	d, err := e.phaseDoD(s, id)
	if err != nil {
		return nil, err
	}
	if d.Status == "closed" {
		return nil, core.M("AR-E0946", "{phase}", d.Phase, "{at}", d.ClosedAt, "{tag}", d.Tag)
	}
	if d.Gate == "auto" {
		return nil, core.M("AR-E0947", "{phase}", d.Phase)
	}
	if !d.Ready {
		return nil, d.notReady("AR-E0921", "{subject}")
	}
	tree, err := e.Work.Tree(d.Head)
	if err != nil {
		return nil, err
	}
	r := &approval.Record{Kind: approval.KindPhaseGate, HumanTest: []approval.Step{}}
	into := d.Target
	if d.Into != "" {
		into = d.Into
	}
	r.Subject = approval.Subject{Phase: d.Phase, Plan: d.Plan, Branch: d.Target, Target: into, Head: d.Head, Tree: tree,
		Tasks: []string{}, Reviews: []string{}, Runs: []string{d.Run}}
	for _, f := range d.Features {
		r.Subject.Tasks = append(r.Subject.Tasks, e.featureTasks(s, f.ID)...)
	}
	if ps := e.State.Plans[d.Plan]; ps != nil {
		r.Subject.PlanRevision, r.Subject.PlanHash = ps.Baseline, ps.Hash
	}
	r.Summary.Title = d.Title
	r.Summary.Verify = e.verifySummary(d.Run)
	r.Summary.Overview = phaseOverview(d)
	if e.lazyHeld() || len(e.State.LazyUnseen) > 0 {
		for _, entry := range e.State.LazyUnseen {
			r.Summary.Overview = append(r.Summary.Overview, "approved under the mandate, not looked at yet: "+entry)
		}
		r.Summary.Overview = append(r.Summary.Overview, e.productionLines()...)
		// The person has not looked at what the mandate approved: this card is their one look, so it carries the
		// hands-on checks of those features.
		for _, entry := range e.State.LazyUnseen {
			if f := s.Features[s.Resolve(strings.SplitN(entry, " ", 2)[0])]; f != nil && f.HumanTest != nil {
				for _, st := range f.HumanTest.Steps {
					r.HumanTest = append(r.HumanTest, approval.Step{Do: f.ID + ": " + st.Do, Expect: st.Expect})
				}
			}
		}
	}
	if len(r.HumanTest) == 0 {
		r.NoTest = "each feature of the phase passed its own review and approval; read the summary"
		if len(e.State.LazyUnseen) > 0 {
			r.NoTest = "each feature of the phase passed its own review; the summary names the ones the mandate approved for you"
		}
	}
	return r, nil
}

// phaseOverview is the phase summary of the card and the views: the features and the exit criteria with evidence.
func phaseOverview(d *PhaseDoD) []string {
	ids := make([]string, 0, len(d.Features))
	for _, f := range d.Features {
		ids = append(ids, f.ID)
	}
	merged := countOf(len(ids), "feature") + " merged"
	if len(ids) > 0 {
		merged += ": " + strings.Join(ids, ", ")
	}
	out := []string{merged}
	for _, x := range d.Exit {
		out = append(out, x.Ref+" "+x.Text+" — "+x.Evidence)
	}
	return out
}

// PhaseCloseResult is what phase close reports.
type PhaseCloseResult struct {
	Phase    string `json:"phase"`
	Closed   bool   `json:"closed"`
	Already  bool   `json:"already"` // the phase was closed before; nothing changed
	Tag      string `json:"tag"`
	Head     string `json:"head"`
	VaultTag string `json:"vault_tag"`
	Run      string `json:"run,omitempty"`
	Approval string `json:"approval,omitempty"`
	// Integration-branch mode: the integration branch, the protected branch it merged into and the merge commit.
	Integration string    `json:"integration,omitempty"`
	Into        string    `json:"into,omitempty"`
	MergeCommit string    `json:"merge_commit,omitempty"`
	Pushed      []string  `json:"pushed,omitempty"`
	Looked      []string  `json:"looked,omitempty"` // merges approved under the mandate that the approved phase card showed the person
	Summary     []string  `json:"summary"`
	DoD         *PhaseDoD `json:"dod"`
	Next        string    `json:"next"`
}

// PhaseVaultTag names the vault tag of a closed phase.
func PhaseVaultTag(phase string) string { return "phase/" + phase }

// PhaseClose closes a phase: it refuses while P1 to P4 do not hold; with approval.phase_gate: human it
// asks for the phase-gate approval (or shows the pending one) and refuses until the human approved it; then it
// creates the annotated tag at the head that passed the phase profile, records phase.closed, tags the vault and
// reminds to back up. Closing a closed phase again changes nothing.
func (e *Engine) PhaseClose(id string) (*PhaseCloseResult, error) {
	if _, err := e.RequireSession("phase close"); err != nil {
		return nil, err
	}
	// The policy check comes first, as for every changing command: the Definition of Done and the human gate below
	// read config.yaml, and in integration-branch mode the phase merges into the protected branch before its record.
	// A weaker configuration (approval.phase_gate: auto, a gate taken out of the phase profile) must not get that far.
	if err := e.Mutate("phase close", func(*Tx) error { return nil }); err != nil {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	d, err := e.phaseDoD(s, id)
	if err != nil {
		return nil, err
	}
	res := &PhaseCloseResult{Phase: d.Phase, Tag: d.Tag, Head: d.Head, VaultTag: PhaseVaultTag(d.Phase), Run: d.Run, Approval: d.Approval,
		Summary: phaseOverview(d), DoD: d}
	if d.Status == "closed" {
		res.Closed, res.Already = true, true
		res.Next = d.Phase + " was closed at " + d.ClosedAt + " with the tag " + d.Tag + "; nothing changed"
		return res, nil
	}
	if !d.Ready {
		return nil, d.notReady("AR-E0941", "{phase}")
	}
	// git tag refuses a name that starts with a dash, which check-ref-format accepts inside refs/tags/; on the command
	// line such a name would be read as an option.
	if ok, _ := e.Work.Ok("check-ref-format", "refs/tags/"+d.Tag); !ok || strings.HasPrefix(d.Tag, "-") {
		return nil, core.M("AR-E0944", "{tag}", d.Tag)
	}
	if at, ok, err := e.Work.RevParse("refs/tags/" + d.Tag + "^{commit}"); err != nil {
		return nil, err
	} else if ok && at != d.Head {
		return nil, core.M("AR-E0943", "{tag}", d.Tag, "{commit}", gitx.ShortOid(at), "{phase}", d.Phase, "{head}", gitx.ShortOid(d.Head))
	}
	if !d.Closable { // the human gate: ask, or show what is pending
		v, err := e.ApprovalRequest(ApprovalRequestOptions{Phase: d.Phase})
		if err != nil {
			return nil, err
		}
		if v.Effective != approval.Approved {
			return nil, core.M("AR-E0942", "{phase}", d.Phase, "{approval}", v.ID, "{target}", d.Target, "{head}", gitx.ShortOid(d.Head)).
				With("approval", v.ID).With("card", v.Card)
		}
		res.Approval = v.ID
	}
	msg := "AgentReady: phase " + d.Phase + " (" + d.Title + ") of " + d.Plan + " passed its gate\n\nProfile: " + d.Profile + " " + d.Run
	if res.Approval != "" {
		msg += "\nApproval: " + res.Approval
	}
	if d.Into != "" { // integration-branch mode: the integration branch goes into the protected branch first
		d.Approval = res.Approval
		commit, err := e.mergeIntegration(d)
		if err != nil {
			return nil, err
		}
		res.Integration, res.Into, res.MergeCommit = d.Integration, d.Into, commit
		msg += "\nIntegration: " + d.Integration + " merged into " + d.Into + " at " + gitx.ShortOid(commit)
	}
	err = e.Mutate("phase close", func(tx *Tx) error {
		if st := e.State.Phases[d.Phase]; st != nil && st.Status == "closed" {
			res.Already = true
			return nil
		}
		if head, _, err := e.Work.RevParse("refs/heads/" + d.Target); err != nil {
			return err
		} else if head != d.Head {
			return core.M("AR-E0115", "{cmd}", "phase close", "{cause}", d.Target+" moved to "+gitx.ShortOid(head), "{why}", "the phase closes at the head that passed its profile",
				"{do}", "run 'agentready verify --profile "+d.Profile+"' at the new head, then close the phase again")
		}
		if _, ok, err := e.Work.RevParse("refs/tags/" + d.Tag); err != nil {
			return err
		} else if !ok {
			if _, err := e.Work.Run("tag", "-a", "-m", msg, "--", d.Tag, d.Head); err != nil {
				return gitx.Wrap(err)
			}
		}
		if res.Approval != "" {
			r, err := e.readApproval(res.Approval)
			if err != nil {
				return err
			}
			key, err := e.approvalKey(false)
			if err != nil {
				return err
			}
			if err := e.consumeRequest(tx, key, r, "phase "+d.Phase+" closed with the tag "+d.Tag); err != nil {
				return err
			}
		}
		feats := make([]string, 0, len(d.Features))
		for _, f := range d.Features {
			feats = append(feats, f.ID)
		}
		data := map[string]any{"tag": d.Tag, "head": d.Head, "run": d.Run, "profile": d.Profile, "features": feats}
		if res.Approval != "" {
			data["approval"] = res.Approval
		}
		if res.MergeCommit != "" {
			data["integration"], data["merge_commit"] = res.Integration, res.MergeCommit
		}
		if err := tx.Emit(eventlog.Event{Type: "phase.closed", Subject: map[string]string{"phase": d.Phase, "plan": d.Plan}, Data: data}); err != nil {
			return err
		}
		if err := e.WriteProgress(); err != nil { // the phase summary is part of the closing commit
			return err
		}
		tx.Commit("phase " + d.Phase + " closed: tag " + d.Tag + " at " + gitx.ShortOid(d.Head))
		return nil
	})
	if err != nil {
		return nil, err
	}
	res.Closed = true
	if res.Already {
		res.Next = d.Phase + " is already closed; nothing changed"
		return res, nil
	}
	if err := e.V.Tag(res.VaultTag, "phase "+d.Phase+" closed: tag "+d.Tag+" at "+d.Head); err != nil {
		return nil, err
	}
	// The person approved a phase card that listed the merges the mandate approved and their hands-on checks: that is
	// their look at them, so it counts as a checkpoint and they are not asked again.
	if d.Approval != "" && len(e.State.LazyUnseen) > 0 {
		if look, err := e.MandateCheckpoint("phase gate "+d.Approval, nil, "approved the phase card that listed these merges"); err == nil {
			res.Looked = look.Seen
		}
	}
	if res.MergeCommit != "" && e.Cfg.Git.Push == "auto" && e.Repo.HasRemote(e.Cfg.Git.Remote) {
		if err := e.pushBranch(d.Into, d.Phase, "phase close"); err == nil {
			res.Pushed = append(res.Pushed, d.Into)
		}
	}
	res.Next = "back up the vault now: 'agentready vault export <file>' (keep the file outside the project); then continue with 'agentready next'"
	return res, nil
}

// AllPhases evaluates every phase, in roadmap order of the plans.
func (e *Engine) AllPhases() ([]*PhaseDoD, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	out := []*PhaseDoD{}
	for _, pid := range sortedKeys(s.Plans) {
		for _, ph := range s.Plans[pid].Roadmap {
			d, err := e.phaseDoD(s, ph.Phase)
			if err != nil {
				return nil, err
			}
			out = append(out, d)
		}
	}
	return out, nil
}

// phaseEvidence adds to P2 the test levels and environments that evidence.phase requires: each needs a
// gate that passed at head, in a verification run on a clean tree or in a result file imported for that commit.
func (e *Engine) phaseEvidence(p2 *PhaseCondition, head string) {
	want := e.Cfg.Evidence.Phase
	if len(want.Levels)+len(want.Environments) == 0 {
		return
	}
	levels, envs := map[string]bool{}, map[string]bool{}
	for _, r := range e.runRecords(func(r *VerifyRecord) bool { return r.Head == head && !r.Dirty }) {
		for _, g := range r.Gates {
			if g.Result != verify.Pass {
				continue
			}
			for _, t := range g.Tags {
				levels[t] = true
			}
			if g.Environment != "" {
				envs[g.Environment] = true
			}
		}
	}
	short := gitx.ShortOid(head)
	var command string
	for _, l := range want.Levels {
		if !levels[l] {
			p2.Detail = append(p2.Detail, "level "+l+": no gate tagged "+l+" passed at "+short)
			if command == "" {
				command = "agentready evidence import <report> --level " + l + " --head " + short
			}
		}
	}
	for _, env := range want.Environments {
		if !envs[env] {
			p2.Detail = append(p2.Detail, "environment "+env+": no gate passed there at "+short)
			if command == "" {
				command = "agentready evidence import <report> --environment " + env + " --head " + short
			}
		}
	}
	if command == "" {
		return
	}
	if p2.Pass || p2.Command == "" {
		p2.Command = command
	}
	p2.Pass = false
}
