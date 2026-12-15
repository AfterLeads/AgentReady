package engine

import (
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/request"
)

// RollbackView is the revert procedure of a merged feature and the request filed for it.
type RollbackView struct {
	Feature   string        `json:"feature"`
	Target    string        `json:"target"`
	Commit    string        `json:"commit"`    // the merge commit that brought the feature into its target
	Mainline  int           `json:"mainline"`  // the parent kept by the revert: 1, the target before the merge
	Files     []string      `json:"files"`     // the files the revert changes
	Later     []string      `json:"later"`     // commits on the target after the merge that touch the same files
	Procedure []string      `json:"procedure"` // the exact steps, in order
	Request   *ApprovalView `json:"request,omitempty"`
}

// rollbackSource is what a rollback request carries to request run.
type rollbackSource struct {
	feature, target, commit string
	files                   []string
}

// RollbackPlan prints the revert procedure for the merge commit of a merged feature and files a rollback request. It
// never rewrites history: the revert is a new commit on a feature branch that takes the normal flow.
func (e *Engine) RollbackPlan(id, reason string) (*RollbackView, error) {
	if _, err := e.RequireSession("rollback plan"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(reason) == "" {
		return nil, core.M("AR-E0002", "{arg}", "--reason", "{cmd}", "rollback plan")
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	f := s.Features[s.Resolve(id)]
	if f == nil {
		return nil, notFound(id, "feature", "run 'agentready plan show'")
	}
	fs := e.State.Features[f.ID]
	if fs == nil || fs.MergeCommit == "" {
		return nil, core.M("AR-E0860", "{feature}", f.ID)
	}
	commit, target := fs.MergeCommit, e.targetOf(fs)
	if _, ok, err := e.Work.RevParse(commit + "^{commit}"); err != nil {
		return nil, err
	} else if !ok {
		return nil, notFound(gitx.ShortOid(commit), "merge commit", "fetch the target branch "+target)
	}
	files, err := e.Work.ChangedFiles(commit+"^1", commit)
	if err != nil {
		return nil, err
	}
	v := &RollbackView{Feature: f.ID, Target: target, Commit: commit, Mainline: 1, Files: files, Later: []string{}}
	if tip, ok, _ := e.Work.RevParse("refs/heads/" + target); ok && tip != commit && len(files) > 0 {
		args := append([]string{"log", "--format=%H", commit + ".." + tip, "--"}, files...)
		if out, err := e.Work.Run(args...); err == nil {
			for _, l := range strings.Fields(out) {
				v.Later = append(v.Later, gitx.ShortOid(l))
			}
		}
	}
	short := gitx.ShortOid(commit)
	v.Procedure = []string{
		"start a feature branch from " + target + " for the rollback (a fix feature in the plan, or 'agentready feature start <feature>')",
		"after approval, 'agentready request run <request>' runs: git revert -m 1 --no-commit " + short,
		"commit the staged revert with the task trailer: git commit -m \"revert: " + f.ID + "\" -m \"Refs: <task>\"",
		"verify, review and approve the rollback feature, then 'agentready merge' it into " + target + " with --no-ff",
		"history is not rewritten: " + short + " stays in " + target + " and the revert is a new commit after it",
	}
	if len(v.Later) > 0 {
		v.Procedure = append(v.Procedure, "later commits on "+target+" touch the same files ("+strings.Join(v.Later, ", ")+"): expect conflicts, which 'request run' reports without staging anything")
	}
	view, err := e.FileRequest(RequestOptions{Kind: request.Rollback, Reason: reason,
		rollback: &rollbackSource{feature: f.ID, target: target, commit: commit, files: files}})
	if err != nil {
		return nil, err
	}
	v.Request = view
	for i, p := range v.Procedure {
		v.Procedure[i] = strings.ReplaceAll(p, "<request>", view.ID)
	}
	return v, nil
}

func (e *Engine) rollbackRequest(q *approval.Request, src *rollbackSource) (string, error) {
	if src == nil {
		return "", core.M("AR-E0828", "{kind}", q.Kind, "{why}", request.Internal[q.Kind])
	}
	q.Ref, q.Oid = "refs/heads/"+src.target, src.commit
	q.Argv = []string{"revert", "-m", "1", "--no-commit", src.commit}
	q.Exact = "git " + request.Shell(q.Argv)
	q.Effect = "stage the revert of " + gitx.ShortOid(src.commit) + " (the merge of " + src.feature + " into " + src.target +
		") on the current feature branch, changing " + plural(len(src.files), "file") + "; the agent commits it and the rollback takes the normal flow"
	q.Risk = request.Risk(q.Kind, false)
	return src.feature + "@" + gitx.ShortOid(src.commit), nil
}

// runRollback stages the approved revert on the current feature branch. The merge commit must be in the branch's
// history and the tree clean; a conflict stages nothing.
func (e *Engine) runRollback(tx *Tx, r *approval.Record) error {
	q := r.Request
	branch, err := e.Work.Branch()
	if err != nil || branch == "" {
		return core.M("AR-E0861", "{branch}", "a detached HEAD", "{why}", "the revert is committed on a branch", "{commit}", gitx.ShortOid(q.Oid), "{request}", r.ID)
	}
	if e.protected(branch) || IsIntegration(branch) {
		return core.M("AR-E0861", "{branch}", branch, "{why}", branch+" is protected: it changes only through a merge", "{commit}", gitx.ShortOid(q.Oid), "{request}", r.ID)
	}
	if ok, err := e.Work.IsAncestor(q.Oid, "HEAD"); err != nil {
		return err
	} else if !ok {
		return core.M("AR-E0861", "{branch}", branch, "{why}", branch+" does not contain the merge commit "+gitx.ShortOid(q.Oid), "{commit}", gitx.ShortOid(q.Oid), "{request}", r.ID)
	}
	if dirty, err := e.dirtyIn(e.Work); err != nil {
		return err
	} else if len(dirty) > 0 {
		return core.M("AR-E0804", "{cmd}", "request run "+r.ID, "{files}", strings.Join(dirty, ", ")).With("files", dirty)
	}
	if _, err := e.Work.Run(q.Argv...); err != nil {
		conflicts, _ := e.Work.Run("diff", "--name-only", "--diff-filter=U")
		_, _ = e.Work.Run("revert", "--abort")
		files := strings.Fields(conflicts)
		if len(files) == 0 {
			files = []string{firstLine(err.Error())}
		}
		return core.M("AR-E0862", "{commit}", gitx.ShortOid(q.Oid), "{branch}", branch, "{files}", strings.Join(files, ", ")).With("files", files)
	}
	return e.markRan(tx, r, "staged the revert of "+gitx.ShortOid(q.Oid)+" on "+branch+"; commit it with the task trailer", true)
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return itoa(n) + " " + word + "s"
}
