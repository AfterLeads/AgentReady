package engine

import (
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
)

// MergePreview is what 'merge --preview' shows: what the merge would bring in and whether it could run now.
// Nothing changes: no lock is taken, no gate runs and no ref moves.
type MergePreview struct {
	Feature   string             `json:"feature"`
	Branch    string             `json:"branch"`
	Head      string             `json:"head"`
	Target    string             `json:"target"`
	Commits   []string           `json:"commits"` // short id and subject, oldest first
	Files     []string           `json:"files"`
	Status    *FeatureStatusView `json:"status"`
	Profile   string             `json:"profile"` // the gate profile that would run on the merged tree
	Gates     []string           `json:"gates"`
	Message   string             `json:"message"` // the merge commit message, as far as it is known now
	Ready     bool               `json:"ready"`
	Blockers  []string           `json:"blockers"`
	Conflicts []string           `json:"conflicts"` // files that conflict with the target
}

// MergePreview reports what a merge of the feature would do, without doing any of it.
func (e *Engine) MergePreview(id string) (*MergePreview, error) {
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
	v, err := e.FeatureStatus(f.ID)
	if err != nil {
		return nil, err
	}
	p := &MergePreview{Feature: f.ID, Branch: fs.Branch, Head: v.Head, Target: target, Status: v,
		Commits: []string{}, Files: []string{}, Gates: []string{}, Blockers: []string{}, Conflicts: []string{}}
	head, ok, err := e.Repo.RevParse("refs/heads/" + fs.Branch)
	if err != nil {
		return nil, err
	}
	if ok {
		if out, err := e.Repo.Run("log", "--reverse", "--format=%h %s", "refs/heads/"+target+".."+head); err == nil {
			p.Commits = orEmpty(nonEmptyLines(out))
		}
		if files, err := e.changedSince(target, head); err == nil {
			p.Files = orEmpty(files)
		}
	}
	p.Profile = "merge"
	if list, _ := e.Cfg.ProfileGates("merge"); len(list) == 0 {
		p.Profile = "feature"
	}
	list, _ := e.Cfg.ProfileGates(p.Profile)
	p.Gates = orEmpty(list)
	for _, c := range v.Conflicts {
		if !c.Feature {
			p.Conflicts = orEmpty(c.Files)
		}
	}
	for _, pr := range v.Prerequisites {
		if !pr.Pass {
			p.Blockers = append(p.Blockers, pr.ID+" "+pr.Text+": "+strings.Join(pr.Detail, "; "))
		}
	}
	if e.Cfg.Git.Merge.Mode == "pr" {
		p.Blockers = append(p.Blockers, "git.merge.mode is pr: the merge happens through a pull request on "+e.State.DefaultBranch)
	}
	p.Ready = len(p.Blockers) == 0
	p.Message = e.mergeMessage(s, f, target, &MergeResult{Review: e.passedReview(f.ID), Approval: e.latestMergeApproval(f.ID)})
	return p, nil
}
