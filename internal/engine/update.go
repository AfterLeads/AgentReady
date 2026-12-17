package engine

import (
	"errors"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/review"
)

// FeatureUpdateResult is the outcome of feature update.
type FeatureUpdateResult struct {
	Feature    string   `json:"feature"`
	Branch     string   `json:"branch"`
	Target     string   `json:"target"`
	TargetHead string   `json:"target_head"`
	Commit     string   `json:"commit,omitempty"`
	Already    bool     `json:"already_up_to_date"`
	Synced     bool     `json:"synced"`
	Stale      []string `json:"stale"` // the review rounds and approvals the update made stale
	Conflicts  []string `json:"conflicts"`
}

// FeatureUpdate merges the feature's target into its branch, never by rebase. The target is
// first fast-forwarded from the remote. A clean merge is committed; a conflict is left in progress for the agent to
// resolve. Either way the latest review round becomes stale and the approval is invalidated: the next round covers
// the merge delta.
func (e *Engine) FeatureUpdate(id string) (*FeatureUpdateResult, error) {
	if e.SessionID() != "" {
		if _, err := e.RequireSession("feature update"); err != nil {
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
	fs := e.State.Features[f.ID]
	if fs == nil || fs.Branch == "" {
		return nil, core.M("AR-E0817", "{id}", f.ID, "{n}", "1", "{conditions}", "the feature is not started: run 'agentready feature start "+f.ID+"'")
	}
	target := e.targetOf(fs)
	if fs.Status == "integrated" {
		return nil, core.M("AR-E0974", "{feature}", f.ID, "{target}", target, "{commit}", gitx.ShortOid(fs.MergeCommit), "{approval}", orDash(e.latestMergeApproval(f.ID)))
	}
	if cur, _ := e.Work.Branch(); cur != fs.Branch {
		return nil, core.M("AR-E0837", "{current}", orNone(cur), "{branch}", fs.Branch, "{cmd}", "feature update")
	}
	if ok, _ := e.Work.Ok("rev-parse", "-q", "--verify", "MERGE_HEAD"); ok {
		files := unmerged(e.Work)
		return nil, core.M("AR-E0976", "{target}", target, "{branch}", fs.Branch, "{files}", orNone(strings.Join(files, ", ")), "{feature}", f.ID).With("files", files)
	}
	if dirty, err := e.dirtyFiles(); err != nil {
		return nil, err
	} else if len(dirty) > 0 {
		return nil, core.M("AR-E0804", "{cmd}", "feature update", "{files}", strings.Join(dirty, ", ")).With("files", dirty)
	}
	res := &FeatureUpdateResult{Feature: f.ID, Branch: fs.Branch, Target: target, Stale: []string{}, Conflicts: []string{}}
	place := e.Repo
	if wt := e.checkedOutIn("refs/heads/" + target); wt != "" {
		place = gitx.Repo{Dir: wt}
	}
	moved, err := e.syncBranch(place, target)
	if err != nil {
		return nil, err
	}
	res.Synced = moved
	targetHead, ok, err := e.Repo.RevParse("refs/heads/" + target)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, notFound(target, "target branch", "create the default branch first")
	}
	res.TargetHead = targetHead
	head, err := e.Work.Head()
	if err != nil {
		return nil, err
	}
	if in, _ := e.Work.IsAncestor(targetHead, head); in {
		res.Already = true
		return res, nil
	}
	var live []string // the approvals of the feature that the new commit invalidates
	for _, aid := range sortedKeys(e.State.Approvals) {
		if a := e.State.Approvals[aid]; a.Feature == f.ID && approval.Live(a.Status) {
			live = append(live, aid)
		}
	}
	msg := "Merge " + target + " into " + fs.Branch + "\n\nAgentReady-Feature: " + f.ID + "\n"
	_, merr := e.Work.Run("merge", "--no-ff", "--quiet", "--no-edit", "-m", msg, "refs/heads/"+target)
	if merr != nil {
		res.Conflicts = orEmpty(unmerged(e.Work))
		if len(res.Conflicts) == 0 {
			if ok, _ := e.Work.Ok("rev-parse", "-q", "--verify", "MERGE_HEAD"); ok {
				_, _ = e.Work.Run("merge", "--abort")
			}
			return nil, gitx.Wrap(merr)
		}
	} else {
		res.Commit, _ = e.Work.Head()
	}
	err = e.Mutate("feature update", func(tx *Tx) error {
		if err := tx.Emit(eventlog.Event{Type: "feature.updated", Subject: map[string]string{"feature": f.ID}, Data: map[string]any{
			"branch": fs.Branch, "target": target, "target_head": targetHead, "commit": res.Commit, "before": head, "conflict": len(res.Conflicts) > 0, "files": res.Conflicts}}); err != nil {
			return err
		}
		rs := e.reviewsOf(review.KindFeature, f.ID)
		for i := len(rs) - 1; i >= 0; i-- {
			if rs[i].Status == "stale" {
				continue
			}
			if err := e.emitStale(tx, rs[i], "feature update merged "+target+" ("+gitx.ShortOid(targetHead)+") into the branch"); err != nil {
				return err
			}
			res.Stale = append(res.Stale, rs[i].ID)
			break
		}
		for _, aid := range live {
			if a := e.State.Approvals[aid]; a != nil && !approval.Live(a.Status) {
				res.Stale = addUnique(res.Stale, aid)
			}
		}
		tx.Commit("feature " + f.ID + " updated from " + target + " (" + gitx.ShortOid(targetHead) + ")")
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := e.WriteProgress(); err != nil {
		return nil, err
	}
	if len(res.Conflicts) > 0 {
		return res, core.M("AR-E0976", "{target}", target, "{branch}", fs.Branch, "{files}", strings.Join(res.Conflicts, ", "), "{feature}", f.ID).With("files", res.Conflicts)
	}
	return res, nil
}

func addUnique(list []string, x string) []string {
	if contains(list, x) {
		return list
	}
	return append(list, x)
}

// PushResult is the outcome of push.
type PushResult struct {
	Branch string `json:"branch"`
	Remote string `json:"remote"`
	Head   string `json:"head"`
}

// Push pushes a branch, by default the current one, to git.remote without force. The pre-push
// hook still decides what may reach a protected branch.
func (e *Engine) Push(branch string) (*PushResult, error) {
	if e.SessionID() != "" {
		if _, err := e.RequireSession("push"); err != nil {
			return nil, err
		}
	}
	remote := e.Cfg.Git.Remote
	if e.Cfg.Git.Push == "never" {
		return nil, core.M("AR-E0977", "{remote}", orDash(remote))
	}
	if !e.Repo.HasRemote(remote) {
		return nil, core.M("AR-E0978", "{remote}", orDash(remote))
	}
	if branch == "" {
		cur, err := e.Work.Branch()
		if err != nil {
			return nil, err
		}
		if cur == "" {
			return nil, core.M("AR-E0840", "{what}", "push", "{need}", "a branch", "{why}", "the working tree has no branch checked out", "{do}", "pass the branch: agentready push <branch>")
		}
		branch = cur
	}
	branch = strings.TrimPrefix(branch, "refs/heads/")
	head, ok, err := e.Repo.RevParse("refs/heads/" + branch)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, notFound(branch, "branch", "list the branches with 'git branch'")
	}
	if err := e.pushBranch(branch, e.featureOfBranchAny(branch), "push"); err != nil {
		return nil, err
	}
	return &PushResult{Branch: branch, Remote: remote, Head: head}, nil
}

// featureOfBranchAny returns the feature whose branch this is, merged or not, or "".
func (e *Engine) featureOfBranchAny(branch string) string {
	for _, id := range sortedKeys(e.State.Features) {
		if e.State.Features[id].Branch == branch {
			return id
		}
	}
	return ""
}

// pushBranch pushes one branch without force and records branch.pushed. A refused push is never retried with force.
func (e *Engine) pushBranch(branch, feature, after string) error {
	remote := e.Cfg.Git.Remote
	head, _, err := e.Repo.RevParse("refs/heads/" + branch)
	if err != nil {
		return err
	}
	if _, err := e.Repo.Run("push", "--quiet", remote, "refs/heads/"+branch+":refs/heads/"+branch); err != nil {
		reason := err.Error()
		var ge *gitx.Error
		if errors.As(err, &ge) {
			reason = lastLines(ge.Stderr, 3)
		}
		return core.M("AR-E0979", "{branch}", branch, "{remote}", remote, "{reason}", reason)
	}
	subj := map[string]string{}
	if feature != "" {
		subj["feature"] = feature
	}
	return e.MutateDuringStop("push", func(tx *Tx) error {
		if err := tx.Emit(eventlog.Event{Type: "branch.pushed", Subject: subj, Data: map[string]any{"branch": branch, "remote": remote, "head": head, "after": after}}); err != nil {
			return err
		}
		tx.Commit("pushed " + branch + " to " + remote + " (" + gitx.ShortOid(head) + ")")
		return nil
	})
}

// lastLines returns the last n non-empty lines of s, joined by "; ".
func lastLines(s string, n int) string {
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	if len(out) == 0 {
		return "git push failed"
	}
	return strings.Join(out, "; ")
}
