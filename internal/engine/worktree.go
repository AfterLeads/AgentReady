package engine

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/request"
	"github.com/afterleads/agentready/internal/state"
)

// Worktree is one working tree of the product repository as `worktree list` shows it.
type Worktree struct {
	Path     string   `json:"path"`
	Name     string   `json:"name"` // the name sessions and leases record
	Main     bool     `json:"main"`
	Branch   string   `json:"branch,omitempty"`
	Head     string   `json:"head,omitempty"`
	Feature  string   `json:"feature,omitempty"`
	Dirty    int      `json:"dirty"`            // changed or untracked files
	Merged   bool     `json:"merged"`           // the head is contained in the feature's target
	Target   string   `json:"target,omitempty"` // the branch Merged is measured against
	Sessions []string `json:"sessions"`         // live sessions working there
	Leases   []string `json:"leases"`           // tasks leased there
	Missing  bool     `json:"missing,omitempty"`
}

// WorktreeAdded is the result of worktree add.
type WorktreeAdded struct {
	Feature  string `json:"feature"`
	Branch   string `json:"branch"`
	Worktree string `json:"worktree"`
	Started  bool   `json:"started"` // the feature was started by this command
	Already  bool   `json:"already"`
}

// WorktreeRetired is the result of worktree retire.
type WorktreeRetired struct {
	Worktree string        `json:"worktree"`
	Feature  string        `json:"feature,omitempty"`
	Branch   string        `json:"branch,omitempty"`
	Removed  bool          `json:"removed"`
	Request  *ApprovalView `json:"request,omitempty"`
}

// sameDir reports whether two paths name the same directory, following symbolic links.
func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

// gitWorktrees parses `git worktree list --porcelain`.
func (e *Engine) gitWorktrees() ([]Worktree, error) {
	out, err := e.Repo.Run("worktree", "list", "--porcelain")
	if err != nil {
		return nil, gitx.Wrap(err)
	}
	var list []Worktree
	for _, block := range strings.Split(strings.TrimSpace(out), "\n\n") {
		var w Worktree
		for _, l := range strings.Split(block, "\n") {
			switch {
			case strings.HasPrefix(l, "worktree "):
				w.Path = strings.TrimPrefix(l, "worktree ")
			case strings.HasPrefix(l, "HEAD "):
				w.Head = strings.TrimPrefix(l, "HEAD ")
			case strings.HasPrefix(l, "branch "):
				w.Branch = strings.TrimPrefix(strings.TrimPrefix(l, "branch "), "refs/heads/")
			case l == "prunable" || strings.HasPrefix(l, "prunable "):
				w.Missing = true
			}
		}
		if w.Path != "" {
			list = append(list, w)
		}
	}
	return list, nil
}

// worktreeFeature finds the feature that owns a branch or a recorded worktree path.
func (e *Engine) worktreeFeature(path, branch string) (string, *state.Feature) {
	for _, id := range sortedKeys(e.State.Features) {
		fs := e.State.Features[id]
		if fs.Worktree != "" && sameDir(fs.Worktree, path) {
			return id, fs
		}
	}
	for _, id := range sortedKeys(e.State.Features) {
		if fs := e.State.Features[id]; branch != "" && fs.Branch == branch {
			return id, fs
		}
	}
	return "", nil
}

// describe fills in what the engine knows about a worktree: feature, dirt, merge state, sessions and leases.
func (e *Engine) describe(w *Worktree) {
	w.Main = sameDir(w.Path, e.V.Root)
	w.Name = "main"
	if !w.Main {
		w.Name = filepath.Base(w.Path)
	}
	w.Sessions, w.Leases = []string{}, []string{}
	id, fs := e.worktreeFeature(w.Path, w.Branch)
	w.Feature = id
	if !w.Missing {
		r := gitx.Repo{Dir: w.Path}
		if st, err := r.Status(e.ignoreVault); err == nil {
			w.Dirty = len(st)
		}
	}
	w.Target = e.defaultBase()
	if fs != nil {
		w.Target = e.targetOf(fs)
	}
	if w.Head != "" && w.Branch != w.Target {
		if tip, ok, _ := e.Repo.RevParse("refs/heads/" + w.Target); ok {
			w.Merged, _ = e.Repo.IsAncestor(w.Head, tip)
		}
	}
	if fs != nil && fs.Status == "integrated" && fs.Branch == w.Branch {
		if tip, ok, _ := e.Repo.RevParse("refs/heads/" + w.Branch); ok && tip == w.Head {
			w.Merged = true
		}
	}
	for _, sid := range sortedKeys(e.State.Sessions) {
		s := e.State.Sessions[sid]
		if s.Ended == "" && s.Worktree == w.Name && SessionLeaseLive(e, s) {
			w.Sessions = append(w.Sessions, sid)
		}
	}
	now := e.Now()
	for _, tid := range sortedTaskIDs(e.State.Tasks) {
		t := e.State.Tasks[tid]
		if t.Lease == nil || t.Lease.Worktree != w.Name || t.Work != "active" {
			continue
		}
		if exp, err := core.ParseTime(t.Lease.Expires); err == nil && exp.After(now) {
			w.Leases = append(w.Leases, tid)
		}
	}
}

// WorktreeList lists every working tree of the repository with its feature, uncommitted files, whether its work
// is merged, and the live sessions and leases in it.
func (e *Engine) WorktreeList() ([]Worktree, error) {
	list, err := e.gitWorktrees()
	if err != nil {
		return nil, err
	}
	for i := range list {
		e.describe(&list[i])
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Main && !list[j].Main })
	return list, nil
}

// WorktreeAdd gives a feature its own worktree: an unstarted feature is started there, a started one gets a worktree
// for its existing branch. The worktree shares the vault, the worklog and the lock with every other.
func (e *Engine) WorktreeAdd(id string) (*WorktreeAdded, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	f := s.Features[s.Resolve(id)]
	if f == nil {
		return nil, notFound(id, "feature", "run 'agentready plan show <plan>'")
	}
	fs := e.State.Features[f.ID]
	if fs == nil || fs.StartedAt == "" {
		res, err := e.FeatureStart(f.ID, true)
		if err != nil {
			return nil, err
		}
		return &WorktreeAdded{Feature: res.Feature, Branch: res.Branch, Worktree: res.Worktree, Started: true}, nil
	}
	if fs.Status == "integrated" {
		return nil, core.M("AR-E0825", "{path}", fs.Branch, "{why}", f.ID+" is already merged", "{do}", "work on it again through a new feature")
	}
	list, err := e.gitWorktrees()
	if err != nil {
		return nil, err
	}
	for _, w := range list {
		if w.Branch != fs.Branch {
			continue
		}
		if fs.Worktree != "" && sameDir(w.Path, fs.Worktree) {
			return &WorktreeAdded{Feature: f.ID, Branch: fs.Branch, Worktree: fs.Worktree, Already: true}, nil
		}
		do := "switch that worktree to another branch ('git switch " + e.defaultBase() + "'), then run 'agentready worktree add " + f.ID + "' again"
		return nil, core.M("AR-E0826", "{branch}", fs.Branch, "{where}", w.Path, "{do}", do)
	}
	path := e.worktreePath(fs.Branch)
	err = e.Mutate("worktree add", func(t *Tx) error {
		if _, err := e.Repo.Run("worktree", "add", "--quiet", path, fs.Branch); err != nil {
			return gitx.Wrap(err)
		}
		if err := t.Emit(eventlog.Event{Type: "worktree.added", Subject: map[string]string{"feature": f.ID},
			Data: map[string]any{"path": path, "branch": fs.Branch}}); err != nil {
			return err
		}
		t.Commit("worktree for " + f.ID + " at " + path)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &WorktreeAdded{Feature: f.ID, Branch: fs.Branch, Worktree: path}, nil
}

// findWorktree resolves a feature identifier, a branch or a path to one linked worktree.
func (e *Engine) findWorktree(arg string) (*Worktree, error) {
	list, err := e.WorktreeList()
	if err != nil {
		return nil, err
	}
	var feature string
	if s, err := e.LoadItems(); err == nil {
		if f := s.Features[s.Resolve(arg)]; f != nil {
			feature = f.ID
		}
	}
	abs := arg
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(e.Env.Cwd, arg)
	}
	for i := range list {
		w := &list[i]
		if (feature != "" && w.Feature == feature) || w.Branch == arg || sameDir(w.Path, abs) {
			return w, nil
		}
	}
	return nil, core.M("AR-E0827", "{what}", arg)
}

// retireRefusal names what keeps a worktree from being removed, or "".
func (e *Engine) retireRefusal(w *Worktree) (why, do string) {
	switch {
	case w.Main:
		return "it is the main working tree, which holds the vault", "retire a linked worktree instead"
	case w.Missing:
		return "git lists it as missing on disk", "run 'git worktree prune'"
	case w.Dirty > 0:
		return strconv.Itoa(w.Dirty) + " changed or untracked files in it are not committed", "commit or remove them there first; retire never discards work"
	case !w.Merged:
		return "its head " + gitx.ShortOid(w.Head) + " is not merged into " + w.Target, "merge the feature first ('agentready merge " + orNone(w.Feature) + "'); retire never removes unmerged work"
	case len(w.Sessions) > 0:
		return "the session " + strings.Join(w.Sessions, ", ") + " is working in it", "end that session first ('agentready session end')"
	case len(w.Leases) > 0:
		return "the task " + strings.Join(w.Leases, ", ") + " is leased there", "finish or release the task first"
	}
	return "", ""
}

// WorktreeRetire removes a linked worktree whose work is committed and merged. With worktrees.cleanup: request the
// removal becomes a worktree-remove request that a human approves and `request run` carries out. The branch stays.
func (e *Engine) WorktreeRetire(arg, reason string) (*WorktreeRetired, error) {
	w, err := e.findWorktree(arg)
	if err != nil {
		return nil, err
	}
	if why, do := e.retireRefusal(w); why != "" {
		return nil, core.M("AR-E0825", "{path}", w.Path, "{why}", why, "{do}", do)
	}
	res := &WorktreeRetired{Worktree: w.Path, Feature: w.Feature, Branch: w.Branch}
	if e.Cfg.Worktrees.Cleanup == "request" {
		if strings.TrimSpace(reason) == "" {
			reason = "the work in " + w.Path + " is merged into " + w.Target
		}
		v, err := e.FileRequest(RequestOptions{Kind: request.WorktreeRemove, Reason: reason, worktree: w})
		if err != nil {
			return nil, err
		}
		res.Request = v
		return res, nil
	}
	err = e.Mutate("worktree retire", func(t *Tx) error {
		if err := e.removeWorktree(t, w, "after-merge"); err != nil {
			return err
		}
		t.Commit("worktree " + w.Path + " retired")
		return nil
	})
	if err != nil {
		return nil, err
	}
	res.Removed = true
	return res, nil
}

// removeWorktree runs `git worktree remove` (never --force) and records it.
func (e *Engine) removeWorktree(t *Tx, w *Worktree, how string) error {
	path := w.Path // the path as recorded, so that the state forgets the feature's worktree
	if fs := e.State.Features[w.Feature]; fs != nil && sameDir(fs.Worktree, w.Path) {
		path = fs.Worktree
	}
	if _, err := e.Repo.Run("worktree", "remove", w.Path); err != nil {
		return gitx.Wrap(err)
	}
	subj := map[string]string{}
	if w.Feature != "" {
		subj["feature"] = w.Feature
	}
	return t.Emit(eventlog.Event{Type: "worktree.retired", Subject: subj,
		Data: map[string]any{"path": path, "branch": w.Branch, "head": w.Head, "how": how}})
}

// worktreeRequest describes a worktree-remove request.
func (e *Engine) worktreeRequest(q *approval.Request, w *Worktree) (string, error) {
	if w == nil {
		return "", core.M("AR-E0828", "{kind}", q.Kind, "{why}", request.Internal[q.Kind])
	}
	q.Worktree, q.Oid = w.Path, w.Head
	if w.Branch != "" {
		q.Ref = "refs/heads/" + w.Branch
	}
	q.Exact = "git worktree remove " + request.Shell([]string{w.Path})
	q.Effect = "remove the worktree " + w.Path + " (its work is committed and merged into " + w.Target + "); the branch " + orNone(w.Branch) + " stays"
	q.Risk = request.Risk(q.Kind, false)
	return w.Path, nil
}

// runWorktreeRemove carries out an approved worktree-remove request after checking that nothing changed.
func (e *Engine) runWorktreeRemove(tx *Tx, r *approval.Record) error {
	q := r.Request
	w, err := e.findWorktree(q.Worktree)
	if err != nil {
		return core.M("AR-E0933", "{request}", r.ID, "{why}", q.Worktree+" is no longer a worktree of this repository")
	}
	if w.Head != q.Oid {
		return core.M("AR-E0933", "{request}", r.ID, "{why}", "its head moved from "+gitx.ShortOid(q.Oid)+" to "+gitx.ShortOid(w.Head)+" since the request")
	}
	if why, _ := e.retireRefusal(w); why != "" {
		return core.M("AR-E0933", "{request}", r.ID, "{why}", why)
	}
	if err := e.removeWorktree(tx, w, "request "+r.ID); err != nil {
		return err
	}
	return e.markRan(tx, r, "removed the worktree "+w.Path, true)
}
