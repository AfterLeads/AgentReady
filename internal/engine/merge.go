package engine

import (
	"errors"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/lazy"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/request"
	"github.com/afterleads/agentready/internal/review"
)

// MergeResult is the outcome of merge.
type MergeResult struct {
	Feature    string   `json:"feature"`
	Branch     string   `json:"branch"`
	Head       string   `json:"head"`
	Target     string   `json:"target"`
	Commit     string   `json:"commit"`
	Parents    []string `json:"parents"`
	Approval   string   `json:"approval"`
	Review     string   `json:"review"`
	Profile    string   `json:"profile"`  // the gate profile that ran on the merged tree
	Run        string   `json:"run"`      // that run
	PostRun    string   `json:"post_run"` // the run that verifies the committed target
	PostResult string   `json:"post_result"`
	Synced     bool     `json:"synced"` // the target was fast-forwarded from the remote first
	Pushed     []string `json:"pushed"`
	Archived   string   `json:"archived,omitempty"`
	// DeleteRequest is the delete-branch request filed for the archived branch: the branch is deleted only after a
	// human approves it.
	DeleteRequest string   `json:"delete_request,omitempty"`
	Escalation    string   `json:"escalation,omitempty"`
	Message       string   `json:"message"`
	Evidence      string   `json:"evidence"` // the hash of the evidence manifest, also in the commit's trailer
	Warnings      []string `json:"warnings"`
	// Lazy is the mandate's decision when Lazy mode approved the merge into the phase branch.
	Lazy *LazyVerdict `json:"lazy,omitempty"`
}

// mergeLockWait is how long a merge waits for another merge to finish: merges are serialised, not refused.
// A merge runs gates, so it waits longer than a state change.
func (e *Engine) mergeLockWait() time.Duration {
	w := time.Duration(e.Cfg.Limits.LockWaitSeconds) * time.Second
	if w < 10*time.Minute {
		w = 10 * time.Minute
	}
	return w
}

// Merge integrates a feature into its target, in this order: merge lock, eligibility, clean tree,
// fast-forward-only sync, `git merge --no-ff --no-commit`, the merge profile on the merged tree, a token, the merge
// commit with its trailers, the consumed approval, the push and git.merge.after_merge. Every refusal before the
// commit leaves branch and target as they were.
func (e *Engine) Merge(id string, progress func(config.Gate, *GateResult)) (*MergeResult, error) {
	if e.SessionID() != "" {
		if _, err := e.RequireSession("merge"); err != nil {
			return nil, err
		}
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	f := s.Features[s.Resolve(id)]
	if f == nil {
		return nil, notFound(id, "feature", "run 'agentready plan show <plan>'")
	}
	if e.Cfg.Git.Merge.Mode == "pr" {
		return nil, core.M("AR-E0975", "{target}", e.State.DefaultBranch)
	}
	lock, err := e.V.Acquire("merge.lock", "merge "+f.ID, e.mergeLockWait())
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	// Another merge may have finished while this one waited: read the state it left.
	if err := e.loadState(); err != nil {
		return nil, err
	}
	if e.State.Stop != nil {
		return nil, e.StopError()
	}
	fs := e.State.Features[f.ID]
	if fs == nil || fs.Branch == "" {
		return nil, core.M("AR-E0817", "{id}", f.ID, "{n}", "1", "{conditions}", "the feature is not started: run 'agentready feature start "+f.ID+"'")
	}
	target := e.targetOf(fs)
	if fs.Status == "integrated" {
		return nil, core.M("AR-E0974", "{feature}", f.ID, "{target}", target, "{commit}", gitx.ShortOid(fs.MergeCommit), "{approval}", orDash(e.latestMergeApproval(f.ID)))
	}
	// C13 on the target, and any open integrity escalation, before anything else.
	if err := e.integrityGuard("merge "+f.ID, target); err != nil {
		return nil, err
	}
	res := &MergeResult{Feature: f.ID, Branch: fs.Branch, Target: target, Parents: []string{}, Pushed: []string{}, Warnings: []string{}}
	head, ok, err := e.Repo.RevParse("refs/heads/" + fs.Branch)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, notFound(fs.Branch, "feature branch", "the branch of "+f.ID+" is gone; restore it from its archive tag or the reflog")
	}
	res.Head = head
	if err := e.mergeEligible(f.ID); err != nil {
		return nil, err
	}
	res.Approval = e.latestMergeApproval(f.ID)
	res.Review = e.passedReview(f.ID)
	if e.lazyOn() && IsIntegration(target) {
		if st, err := e.FeatureStatus(f.ID); err == nil && st.Lazy != nil &&
			(st.Lazy.Decision == string(lazy.Auto) || st.Lazy.Decision == string(lazy.Checkpoint)) {
			res.Lazy = st.Lazy
		}
	}

	// Where the merge happens: the worktree that has the target checked out, or this one, switched to the target.
	tw := e.checkedOutIn("refs/heads/" + target)
	place := e.Work
	switched, orig := false, ""
	if tw != "" {
		place = gitx.Repo{Dir: tw}
	}
	if dirty, err := e.dirtyIn(place); err != nil {
		return nil, err
	} else if len(dirty) > 0 {
		return nil, core.M("AR-E0804", "{cmd}", "merge", "{files}", strings.Join(dirty, ", ")).With("files", dirty)
	}
	if tw == "" {
		if dirty, err := e.dirtyIn(e.Work); err != nil {
			return nil, err
		} else if len(dirty) > 0 {
			return nil, core.M("AR-E0804", "{cmd}", "merge", "{files}", strings.Join(dirty, ", ")).With("files", dirty)
		}
	}
	targetHead, ok, err := e.Repo.RevParse("refs/heads/" + target)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, notFound(target, "target branch", "create the default branch first")
	}
	err = e.Mutate("merge", func(tx *Tx) error {
		subj := map[string]string{"feature": f.ID}
		if res.Approval != "" {
			subj["approval"] = res.Approval
		}
		if res.Review != "" {
			subj["review"] = res.Review
		}
		if err := tx.Emit(eventlog.Event{Type: "merge.started", Subject: subj,
			Data: map[string]any{"branch": fs.Branch, "head": head, "target": target, "target_head": targetHead}}); err != nil {
			return err
		}
		tx.Commit("merge " + f.ID + " into " + target + " started")
		return nil
	})
	if err != nil {
		return nil, err
	}
	aborted := func(stage, reason, run string, files []string, cause error) error {
		if switched {
			if _, err := e.Work.Run("switch", "--quiet", orig); err != nil {
				reason += "; could not switch back to " + orig + ": " + firstLine(gitx.Wrap(err).Error())
			}
		}
		subj := map[string]string{"feature": f.ID}
		if run != "" {
			subj["run"] = run
		}
		_ = e.MutateDuringStop("merge", func(tx *Tx) error {
			if err := tx.Emit(eventlog.Event{Type: "merge.aborted", Subject: subj,
				Data: map[string]any{"branch": fs.Branch, "target": target, "stage": stage, "reason": reason, "files": orEmpty(files)}}); err != nil {
				return err
			}
			tx.Commit("merge " + f.ID + " into " + target + " aborted at " + stage)
			return nil
		})
		return cause
	}
	if tw == "" {
		orig, _ = e.Work.Branch()
		if _, err := e.Work.Run("switch", "--quiet", target); err != nil {
			return nil, aborted("switch", firstLine(err.Error()), "", nil, gitx.Wrap(err))
		}
		switched = true
		place = e.Work
	}
	// Fast-forward-only sync of the target: divergence stops the merge.
	moved, serr := e.syncBranch(place, target)
	if serr != nil {
		return nil, aborted("sync", firstLine(serr.Error()), "", nil, serr)
	}
	res.Synced = moved
	if moved {
		if targetHead, _, err = e.Repo.RevParse("refs/heads/" + target); err != nil {
			return nil, aborted("sync", firstLine(err.Error()), "", nil, err)
		}
	}
	if in, _ := e.Repo.IsAncestor(head, targetHead); in {
		return nil, aborted("merge", "the target already contains the head", "", nil,
			core.M("AR-E0971", "{feature}", f.ID, "{n}", "1", "{conditions}", target+" already contains "+gitx.ShortOid(head)+"; there is nothing to merge"))
	}
	// The trial merge in the target's working tree.
	if _, err := place.Run("merge", "--no-ff", "--no-commit", "--quiet", "--no-edit", "refs/heads/"+fs.Branch); err != nil {
		files := unmerged(place)
		_, _ = place.Run("merge", "--abort")
		if len(files) == 0 {
			return nil, aborted("conflict", firstLine(err.Error()), "", nil, gitx.Wrap(err))
		}
		return nil, aborted("conflict", "conflicts in "+strings.Join(files, ", "), "", files,
			core.M("AR-E0972", "{feature}", f.ID, "{target}", target, "{branch}", fs.Branch, "{files}", strings.Join(files, ", ")).With("files", files))
	}
	// The merge profile on the merged tree (the feature profile when the merge profile is empty).
	profile := "merge"
	if list, _ := e.Cfg.ProfileGates("merge"); len(list) == 0 {
		profile = "feature"
		res.Warnings = append(res.Warnings, "gate_profiles.merge is empty: the feature profile ran on the merged tree")
	}
	res.Profile = profile
	rec, verr := e.verifyIn(place, VerifyOptions{Profile: profile, Feature: f.ID, Progress: progress})
	if rec == nil {
		_, _ = place.Run("merge", "--abort")
		return nil, aborted("gates", firstLine(errText(verr)), "", nil, verr)
	}
	res.Run = rec.ID
	if verr != nil {
		_, _ = place.Run("merge", "--abort")
		failed := strings.Join(rec.Failed(), ", ")
		return nil, aborted("gates", "the "+profile+" profile failed: "+failed, rec.ID, nil,
			core.M("AR-E0973", "{feature}", f.ID, "{target}", target, "{branch}", fs.Branch, "{failed}", failed, "{run}", rec.ID,
				"{dir}", path.Join(brand.VaultDir, rec.Dir)).With("run", rec.ID))
	}
	// Nothing may have moved while the gates ran, and a stop set meanwhile is honoured before the commit.
	if err := e.loadState(); err != nil {
		_, _ = place.Run("merge", "--abort")
		return nil, aborted("commit", firstLine(err.Error()), rec.ID, nil, err)
	}
	if e.State.Stop != nil {
		_, _ = place.Run("merge", "--abort")
		return nil, aborted("commit", "work was stopped", rec.ID, nil, e.StopError())
	}
	if now, _, _ := e.Repo.RevParse("refs/heads/" + fs.Branch); now != head {
		_, _ = place.Run("merge", "--abort")
		return nil, aborted("commit", "the branch moved during the merge", rec.ID, nil,
			core.M("AR-E0971", "{feature}", f.ID, "{n}", "1", "{conditions}", fs.Branch+" moved to "+gitx.ShortOid(now)+" while the merge ran; its review and approval no longer cover it"))
	}
	msg := e.mergeMessage(s, f, target, res)
	manifest, evidence, err := e.evidenceManifest(f.ID, fs.Branch, head, target, rec.ID, res.Review, res.Approval)
	if err != nil {
		_, _ = place.Run("merge", "--abort")
		return nil, aborted("commit", "the evidence records could not be read: "+firstLine(err.Error()), rec.ID, nil, err)
	}
	signer, err := e.evidenceSigner()
	if err != nil {
		_, _ = place.Run("merge", "--abort")
		return nil, aborted("commit", "the evidence key cannot be used", rec.ID, nil, err)
	}
	msg += EvidenceTrailer + ": " + evidence + "\n"
	res.Evidence = evidence
	res.Message = msg
	tok, err := e.newToken("merge "+f.ID, "refs/heads/"+target, targetHead, "")
	if err != nil {
		_, _ = place.Run("merge", "--abort")
		return nil, aborted("commit", firstLine(err.Error()), rec.ID, nil, err)
	}
	committer := place
	committer.Extra = append(append([]string{}, place.Extra...), "AGENTREADY_TOKEN="+tok.ID)
	_, cerr := committer.RunBytes([]byte(msg), "commit", "--quiet", "--no-edit", "-F", "-")
	_ = e.consumeToken(tok)
	if cerr != nil {
		_, _ = place.Run("merge", "--abort")
		return nil, aborted("commit", firstLine(cerr.Error()), rec.ID, nil, core.M("AR-E0971", "{feature}", f.ID, "{n}", "1",
			"{conditions}", "the merge commit was refused: "+firstLine(gitx.Wrap(cerr).Error())))
	}
	platform.Fault("merge.committed")
	commit, _, err := e.Repo.RevParse("refs/heads/" + target)
	if err != nil {
		return nil, err
	}
	res.Commit = commit
	if w := e.writeEvidenceNote(commit, evidence, manifest, signer); w != "" {
		res.Warnings = append(res.Warnings, w)
	}
	if out, err := e.Repo.Run("rev-list", "--parents", "-n", "1", commit); err == nil {
		if parts := strings.Fields(out); len(parts) > 1 {
			res.Parents = parts[1:]
		}
	}
	tree, _ := e.Repo.TreeOf(commit)
	// Post-merge verification: the run on the merged tree verifies the commit when the trees are equal; otherwise
	// the profile runs again on the committed target. A red target is never reset or reverted.
	res.PostRun, res.PostResult = rec.ID, rec.Result
	if tree != rec.Tree {
		post, perr := e.verifyIn(place, VerifyOptions{Profile: profile, Feature: f.ID, Progress: progress})
		switch {
		case post != nil:
			res.PostRun, res.PostResult = post.ID, post.Result
		default:
			res.PostRun, res.PostResult = "", "error"
			res.Warnings = append(res.Warnings, "the post-merge verification could not run: "+firstLine(errText(perr)))
		}
	}
	if switched && e.Cfg.Git.Merge.AfterMerge != "archive" {
		if _, err := e.Work.Run("switch", "--quiet", orig); err != nil {
			res.Warnings = append(res.Warnings, "could not switch back to "+orig+": "+firstLine(err.Error()))
		}
		switched = false
	}
	err = e.MutateDuringStop("merge", func(tx *Tx) error {
		subj := map[string]string{"feature": f.ID, "run": rec.ID}
		if res.Approval != "" {
			subj["approval"] = res.Approval
		}
		if res.Review != "" {
			subj["review"] = res.Review
		}
		if err := tx.Emit(eventlog.Event{Type: "merge.completed", Subject: subj, Data: map[string]any{
			"branch": fs.Branch, "head": head, "target": target, "commit": commit, "parents": res.Parents, "tree": tree,
			"post_run": res.PostRun, "post_result": res.PostResult, "evidence": evidence}}); err != nil {
			return err
		}
		if err := e.V.WriteJSON(rec.Dir+"/evidence.json", manifest); err != nil {
			return err
		}
		if l := res.Lazy; l != nil {
			if err := tx.Emit(eventlog.Event{Type: "lazy.decided", Subject: map[string]string{"feature": f.ID, "approval": l.Mandate},
				Data: map[string]any{"tier": l.Tier, "decision": l.Decision, "reasons": orEmpty(l.Reasons), "why": orEmpty(l.Why), "head": head,
					"target": target}}); err != nil {
				return err
			}
		}
		if r, err := e.readApproval(res.Approval); res.Approval != "" && err == nil {
			key, _, kerr := approval.LoadKey(e.approvalRoots(), false)
			if kerr != nil {
				return kerr
			}
			if err := e.consumeRequest(tx, key, r, "merge "+gitx.ShortOid(commit)); err != nil {
				return err
			}
		}
		if fs.VerifyRun != "" {
			if run, err := e.VerifyRun(fs.VerifyRun); err == nil && run.Head == head {
				if err := e.consumeWaivers(tx, run.Waived, "merge "+f.ID); err != nil {
					return err
				}
			}
		}
		if res.PostResult != "pass" {
			esc, err := e.V.Allocate(core.KindESC)
			if err != nil {
				return err
			}
			res.Escalation = esc
			cause := target + " is red after the merge of " + f.ID + " (" + orDash(res.PostRun) + ")"
			if err := tx.Emit(eventlog.Event{Type: "escalation.opened", Subject: map[string]string{"escalation": esc, "feature": f.ID},
				Data: map[string]any{"cause": cause, "kind": "red_target", "detail": redTargetProcedure(target)}}); err != nil {
				return err
			}
		}
		tx.Commit("merge " + f.ID + " into " + target + ": " + gitx.ShortOid(commit))
		return nil
	})
	if err != nil {
		return nil, err
	}
	if e.Cfg.Git.Push == "auto" && e.Repo.HasRemote(e.Cfg.Git.Remote) {
		if err := e.pushBranch(target, f.ID, "merge"); err != nil {
			res.Warnings = append(res.Warnings, "the push of "+target+" failed: "+firstLine(err.Error())+"; run 'agentready push "+target+"' later")
		} else {
			res.Pushed = append(res.Pushed, target)
		}
	}
	if e.Cfg.Git.Merge.AfterMerge == "archive" {
		archived, req, warn := e.archiveBranch(f.ID, fs.Branch, head, commit)
		res.Archived, res.DeleteRequest = archived, req
		if warn != "" {
			res.Warnings = append(res.Warnings, warn)
		}
	}
	return res, e.WriteProgress()
}

// mergeEligible refuses a merge whose prerequisites are unmet: the review and the approval with exit 5 (a human
// decision is missing or no longer covers the head), the rest with exit 1. The trial merge (F6) is the merge itself.
func (e *Engine) mergeEligible(feature string) error {
	v, err := e.FeatureStatus(feature)
	if err != nil {
		return err
	}
	var human, other []string
	for _, p := range v.Prerequisites {
		if p.Pass || p.ID == "F6" {
			continue
		}
		cond := p.ID + " " + p.Text + ": " + strings.Join(p.Detail, "; ")
		if p.ID == "F3" || p.ID == "F4" {
			human = append(human, cond)
		} else {
			other = append(other, cond)
		}
	}
	all := append(append([]string{}, human...), other...)
	switch {
	case len(human) > 0:
		return core.M("AR-E0970", "{feature}", feature, "{n}", strconv.Itoa(len(all)), "{conditions}", strings.Join(all, "; ")).With("conditions", all)
	case len(other) > 0:
		return core.M("AR-E0971", "{feature}", feature, "{n}", strconv.Itoa(len(all)), "{conditions}", strings.Join(all, "; ")).With("conditions", all)
	}
	return nil
}

// latestMergeApproval returns the newest merge approval of a feature, or "".
func (e *Engine) latestMergeApproval(feature string) string {
	id := ""
	for _, k := range sortedKeys(e.State.Approvals) {
		if a := e.State.Approvals[k]; a.Kind == approval.KindMerge && a.Feature == feature {
			id = k
		}
	}
	return id
}

// passedReview returns the latest submitted, not stale review round of a feature, or "".
func (e *Engine) passedReview(feature string) string {
	rs := e.reviewsOf(review.KindFeature, feature)
	for i := len(rs) - 1; i >= 0; i-- {
		if rs[i].Status != "stale" {
			return rs[i].ID
		}
	}
	return ""
}

// mergeMessage is the merge commit message: identifiers only unless privacy.public_titles is true.
func (e *Engine) mergeMessage(s *items.Set, f *items.Feature, target string, res *MergeResult) string {
	var b strings.Builder
	b.WriteString("Merge " + f.ID + " into " + target)
	if e.Cfg.Privacy.PublicTitles && f.Title != "" {
		b.WriteString(": " + f.Title)
	}
	b.WriteString("\n\n")
	tasks := e.featureTasks(s, f.ID)
	if e.Cfg.Privacy.PublicTitles {
		for _, t := range tasks {
			if it := s.Tasks[t]; it != nil {
				b.WriteString("- " + t + " " + it.Title + "\n")
			}
		}
		if len(tasks) > 0 {
			b.WriteString("\n")
		}
	}
	b.WriteString("AgentReady-Feature: " + f.ID + "\n")
	if len(tasks) > 0 && !e.Cfg.Privacy.PublicTitles {
		b.WriteString("AgentReady-Tasks: " + strings.Join(tasks, ", ") + "\n")
	}
	if res.Review != "" {
		b.WriteString("AgentReady-Review: " + res.Review + "\n")
	}
	if res.Approval != "" {
		b.WriteString("AgentReady-Approval: " + res.Approval + "\n")
	}
	if r, err := e.reviewByID(res.Review); err == nil && r.Reviewer != "" {
		b.WriteString("Reviewed-by: " + r.Reviewer + "\n")
	}
	if rec, err := e.readApproval(res.Approval); res.Approval != "" && err == nil && rec.Decision != nil {
		by := rec.Decision.By
		if rec.Decision.Channel != "" && rec.Decision.Channel != by {
			by += " (" + rec.Decision.Channel + ")"
		}
		b.WriteString("Approved-by: " + by + "\n")
	}
	return b.String()
}

// redTargetProcedure is the fix-feature procedure printed when the target is red after a merge.
func redTargetProcedure(target string) string {
	return "the engine never resets or reverts " + target + ": plan a fix feature (branch fix/<slug>) from the red " + target +
		", make it green there, and merge it through review and approval like any feature"
}

// dirtyIn lists the changed files of another working tree, the vault left out.
func (e *Engine) dirtyIn(r gitx.Repo) ([]string, error) {
	st, err := r.Status(e.ignoreVault)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(st))
	for _, x := range st {
		out = append(out, x.Path)
	}
	return out, nil
}

// verifyIn runs Verify in another working tree.
func (e *Engine) verifyIn(r gitx.Repo, o VerifyOptions) (*VerifyRecord, error) {
	saved := e.Work
	e.Work = r
	defer func() { e.Work = saved }()
	return e.Verify(o)
}

// unmerged lists the files with conflicts of a merge in progress, each name whole (a name may hold spaces) and as
// it is written, without git's quoting.
func unmerged(r gitx.Repo) []string {
	out, err := r.Run("diff", "--name-only", "-z", "--diff-filter=U")
	if err != nil {
		return nil
	}
	var files []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" && !contains(files, f) {
			files = append(files, f)
		}
	}
	return files
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// syncBranch fast-forwards a local branch from git.remote in the working tree that has it checked out.
// Without the remote nothing happens. Divergence is refused.
func (e *Engine) syncBranch(place gitx.Repo, branch string) (bool, error) {
	remote := e.Cfg.Git.Remote
	if !e.Repo.HasRemote(remote) {
		return false, nil
	}
	if has, err := e.Repo.RemoteHasBranch(remote, branch); err != nil {
		return false, core.M("AR-E0807", "{base}", branch, "{remote}", remote, "{reason}", firstLine(err.Error()))
	} else if !has {
		return false, nil // made here and never pushed: nothing to bring in
	}
	if err := e.Repo.Fetch(remote, branch); err != nil {
		return false, core.M("AR-E0807", "{base}", branch, "{remote}", remote, "{reason}", firstLine(err.Error()))
	}
	if _, ok, _ := e.Repo.RevParse("refs/remotes/" + remote + "/" + branch); !ok {
		return false, nil
	}
	moved, err := place.FastForward(branch, "refs/remotes/"+remote+"/"+branch)
	if err != nil {
		var ge *gitx.Error
		if errors.As(err, &ge) {
			return false, core.M("AR-E0808", "{base}", branch, "{remote}", remote)
		}
		return false, err
	}
	return moved, nil
}

// archiveBranch keeps a merged feature branch as the tag archive/<branch> and files a delete-branch request for the
// branch (git.merge.after_merge: archive). Nothing is deleted until a human approves the request.
func (e *Engine) archiveBranch(feature, branch, head, commit string) (tagName, requestID, warning string) {
	tag := "refs/tags/archive/" + branch
	if have, exists, err := e.Repo.RevParse(tag); err != nil {
		return "", "", "could not read " + tag + ": " + firstLine(err.Error())
	} else if exists && have != head {
		return "", "", "the tag archive/" + branch + " already exists at another commit; " + branch + " is kept"
	} else if !exists {
		if err := e.Repo.UpdateRef(tag, head, "", "agentready: archive "+branch+" after merge"); err != nil {
			return "", "", "could not archive " + branch + ": " + firstLine(err.Error())
		}
	}
	v, err := e.FileRequest(RequestOptions{Kind: request.DeleteBranch, Name: branch,
		Reason: "git.merge.after_merge is archive: " + feature + " was merged at " + gitx.ShortOid(commit) + " and its tip is kept as archive/" + branch})
	if err != nil {
		return "archive/" + branch, "", "archived as archive/" + branch + " but the delete request could not be filed: " + firstLine(err.Error())
	}
	return "archive/" + branch, v.ID, ""
}
