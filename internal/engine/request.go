package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/request"
)

// RequestOptions is what `request <kind>` files.
type RequestOptions struct {
	Kind    string
	Reason  string
	Task    string
	Paths   []string          // delete-file; scope: the patterns to add
	Name    string            // delete-branch, delete-tag
	Argv    []string          // command
	Gate    string            // waiver
	Feature string            // waiver, scope: a feature instead of a task
	Dep     DependencyOptions // dependency

	worktree *Worktree       // worktree-remove, filed by WorktreeRetire only
	protect  *ProtectionView // remote-protect, filed by RemoteProtect only
	rollback *rollbackSource // rollback, filed by RollbackPlan only
}

// FileRequest records an action request and its card. It executes nothing.
func (e *Engine) FileRequest(o RequestOptions) (*ApprovalView, error) {
	if _, internal := request.Internal[o.Kind]; internal && (o.worktree != nil || o.protect != nil || o.rollback != nil) {
		// filed by the command that owns the kind
	} else if !request.Known(o.Kind) {
		if why, ok := request.Internal[o.Kind]; ok {
			return nil, core.M("AR-E0828", "{kind}", o.Kind, "{why}", why)
		}
		if why, later := request.Later[o.Kind]; later {
			return nil, core.M("AR-E0934", "{kind}", o.Kind, "{why}", why)
		}
		return nil, core.M("AR-E0935", "{kind}", o.Kind, "{kinds}", request.KindList())
	}
	if o.Kind != request.Policy { // a human who weakened config.yaml files the policy request without a session
		if _, err := e.RequireSession("request " + o.Kind); err != nil {
			return nil, err
		}
	}
	if strings.TrimSpace(o.Reason) == "" {
		return nil, core.M("AR-E0002", "{arg}", "--reason", "{cmd}", "request "+o.Kind)
	}
	s, _ := e.LoadItems()
	q := &approval.Request{Kind: o.Kind, Reason: o.Reason}
	if o.Task != "" {
		q.Task = strings.ToUpper(o.Task)
		if s != nil {
			if t := s.Tasks[s.Resolve(o.Task)]; t != nil {
				q.Task = t.ID
			} else {
				return nil, notFound(o.Task, "task", "run 'agentready next'")
			}
		}
	} else {
		q.Task = e.leasedTask(e.SessionID())
	}
	var target string
	var err error
	switch o.Kind {
	case request.DeleteFile:
		target, err = e.fileRequest(q, o.Paths)
	case request.DeleteBranch:
		target, err = e.branchRequest(q, o.Name)
	case request.DeleteTag:
		target, err = e.tagRequest(q, o.Name)
	case request.Command:
		target, err = e.commandRequest(q, o.Argv)
	case request.Policy:
		target, err = e.policyRequest(q)
	case request.WorktreeRemove:
		target, err = e.worktreeRequest(q, o.worktree)
	case request.RemoteProtect:
		target, err = e.protectRequest(q, o.protect)
	case request.Rollback:
		target, err = e.rollbackRequest(q, o.rollback)
	case request.Waiver:
		target, err = e.waiverRequest(q, o.Gate, o.Feature)
	case request.Scope:
		target, err = e.scopeRequest(q, o.Paths, o.Feature)
	case request.Dependency:
		target, err = e.dependencyRequest(q, o.Dep)
	}
	if err != nil {
		return nil, err
	}
	kind := approval.KindRequest
	if o.Kind == request.Policy {
		kind = approval.KindPolicy
	}
	pol := e.Policy()
	r := &approval.Record{V: 1, Kind: kind, Subject: approval.Subject{Tasks: []string{}, Reviews: []string{}, Runs: []string{}}, Request: q, HumanTest: []approval.Step{}}
	if q.Task != "" {
		r.Subject.Tasks = []string{q.Task}
	}
	auto := pol.Auto && kind == approval.KindRequest // a weaker policy is always a human's decision
	mandate, why := "", ""
	if !auto && kind == approval.KindRequest {
		mandate, why = e.lazyRequest(q)
	}
	err = e.Mutate("request "+o.Kind, func(tx *Tx) error {
		key, err := e.approvalKey(true)
		if err != nil {
			return err
		}
		id, err := e.V.Allocate(core.KindRQ)
		if err != nil {
			return err
		}
		a := e.Actor()
		r.ID, r.Status, r.CreatedAt = id, approval.Pending, e.Stamp()
		r.ExpiresAt = core.FormatTime(pol.ExpiresAt(e.Now()))
		r.RequestedBy = approval.Requester{Session: a.Session, Tool: a.Tool, Model: a.Model}
		r.Summary.Sandbox = auto
		if err := tx.Emit(eventlog.Event{Type: "approval.requested", Subject: approvalSubject(r), Data: map[string]any{
			"kind": kind, "request": o.Kind, "target": target, "reason": o.Reason, "expires_at": r.ExpiresAt, "tasks": r.Subject.Tasks}}); err != nil {
			return err
		}
		if auto {
			r.Decision = &approval.Decision{By: "auto", Channel: "auto", OSUser: a.OSUser, At: e.Stamp(), Approved: true, Note: "profile sandbox"}
			r.Status = approval.Approved
			if err := e.applyDecision(tx, s, r); err != nil {
				return err
			}
		} else if mandate != "" { // Lazy mode: housekeeping a person can always undo, under the plan's mandate
			r.Decision = &approval.Decision{By: "mandate " + mandate, Channel: "mandate", OSUser: a.OSUser, At: e.Stamp(), Approved: true, Note: why}
			r.Status = approval.Approved
			if err := e.applyDecision(tx, s, r); err != nil {
				return err
			}
		}
		if err := e.writeApproval(key, r); err != nil {
			return err
		}
		tx.Commit("request " + id + " filed: " + o.Kind + " " + target)
		return nil
	})
	if err != nil {
		return nil, err
	}
	v := e.approvalView(s, r)
	switch v.Effective {
	case approval.Pending:
		v.Next = "show this card to the human and continue with other ready work; after approval run 'agentready request run " + r.ID + "'"
	case approval.Approved:
		v.Next = "agentready request run " + r.ID
	}
	return v, nil
}

func (e *Engine) fileRequest(q *approval.Request, paths []string) (string, error) {
	if len(paths) == 0 {
		return "", core.M("AR-E0940", "{kind}", q.Kind, "{need}", "at least one path", "{why}", "the request names the files it deletes", "{do}", "agentready request delete-file <path>… --reason \"…\"")
	}
	var tracked, untracked []string
	for _, p := range paths {
		rel, abs, err := e.workPath(p)
		if err != nil {
			return "", err
		}
		st, err := os.Lstat(abs)
		if errors.Is(err, fs.ErrNotExist) {
			return "", core.M("AR-E0939", "{what}", rel, "{why}", "no such file in the working tree", "{do}", "check the path; a file that is already gone needs no request")
		}
		if err != nil {
			return "", core.Internal(err)
		}
		if !st.Mode().IsRegular() && st.Mode()&fs.ModeSymlink == 0 {
			return "", core.M("AR-E0938", "{path}", rel, "{why}", "it is not a regular file")
		}
		h, err := fileHash(abs)
		if err != nil {
			return "", err
		}
		isTracked, err := e.Work.Ok("--literal-pathspecs", "ls-files", "--error-unmatch", "--", rel)
		if err != nil {
			return "", err
		}
		q.Files = append(q.Files, approval.File{Path: rel, Tracked: isTracked, Hash: h})
		if isTracked {
			tracked = append(tracked, rel)
		} else {
			untracked = append(untracked, rel)
		}
	}
	var exact, effect []string
	if len(tracked) > 0 {
		exact = append(exact, "git rm -- "+request.Shell(tracked))
		effect = append(effect, "stage the deletion of "+strings.Join(tracked, ", ")+" for the next commit")
	}
	if len(untracked) > 0 {
		exact = append(exact, "move "+request.Shell(untracked)+" to state/backups/<request>/ in the vault")
		effect = append(effect, "move the untracked "+strings.Join(untracked, ", ")+" out of the working tree into the vault's backups")
	}
	q.Exact, q.Effect, q.Risk = strings.Join(exact, " ; "), strings.Join(effect, "; "), request.Risk(q.Kind, len(untracked) == 0)
	all := append(append([]string{}, tracked...), untracked...)
	return strings.Join(all, ","), nil
}

// workPath resolves a path given on the command line to the working tree: relative path (slash form) and absolute.
func (e *Engine) workPath(p string) (string, string, error) {
	abs := p
	if !filepath.IsAbs(p) {
		abs = filepath.Join(e.Env.Cwd, p)
	}
	// Compare canonical spellings: the working directory may name the tree in Windows short names or through a
	// symbolic link while git names it in long ones. The last name stays as written, so a link is the link itself.
	abs = filepath.Join(platform.Canonical(filepath.Dir(filepath.Clean(abs))), filepath.Base(abs))
	root := platform.Canonical(e.Work.Dir)
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", core.M("AR-E0938", "{path}", p, "{why}", "it lies outside the working tree "+root)
	}
	if platform.Within(e.V.Dir, abs) {
		return "", "", core.M("AR-E0938", "{path}", p, "{why}", "it lies inside the vault, which AgentReady manages")
	}
	// Windows and macOS find .git under .GIT too, and Windows also under ".git." and ".git ".
	if first, _, _ := strings.Cut(filepath.ToSlash(rel), "/"); strings.EqualFold(strings.TrimRight(first, ". "), ".git") {
		return "", "", core.M("AR-E0938", "{path}", p, "{why}", "it lies inside .git")
	}
	return filepath.ToSlash(rel), abs, nil
}

func fileHash(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", core.Internal(err)
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// protected reports whether the policy protects a branch: listed in git.protected_branches, or the default branch
// under "auto". The protection base recorded for it (State.Protected) says from where; removing a branch from the
// list is a policy weakening that the human approves.
func (e *Engine) protected(branch string) bool {
	return branch != "" && contains(e.protectedBranches(), branch)
}

func (e *Engine) branchRequest(q *approval.Request, name string) (string, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "refs/heads/")
	if name == "" {
		return "", core.M("AR-E0940", "{kind}", q.Kind, "{need}", "a branch name", "{why}", "the request names the branch it deletes", "{do}", "agentready request delete-branch <branch> --reason \"…\"")
	}
	if err := e.deletableBranch(name); err != nil {
		return "", err
	}
	oid, ok, err := e.Work.RevParse("refs/heads/" + name)
	if err != nil {
		return "", err
	}
	if !ok || !e.refExact("refs/heads/"+name) {
		return "", core.M("AR-E0939", "{what}", "branch "+name, "{why}", "no such local branch", "{do}", "run 'git branch' to see the branches")
	}
	q.Ref, q.Oid = "refs/heads/"+name, oid
	q.Exact = "git tag archive/" + name + " " + gitx.ShortOid(oid) + " && git branch -D " + name
	q.Effect = "delete the branch " + name + " (at " + gitx.ShortOid(oid) + ") after keeping its tip as the tag archive/" + name
	q.Risk = request.Risk(q.Kind, true)
	return name, nil
}

func (e *Engine) tagRequest(q *approval.Request, name string) (string, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "refs/tags/")
	if name == "" {
		return "", core.M("AR-E0940", "{kind}", q.Kind, "{need}", "a tag name", "{why}", "the request names the tag it deletes", "{do}", "agentready request delete-tag <tag> --reason \"…\"")
	}
	obj, ok, err := e.Work.RevParse("refs/tags/" + name)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", core.M("AR-E0939", "{what}", "tag "+name, "{why}", "no such tag", "{do}", "run 'git tag' to see the tags")
	}
	target, _, err := e.Work.RevParse("refs/tags/" + name + "^{commit}")
	if err != nil {
		return "", err
	}
	msg, _ := e.Work.Run("for-each-ref", "--format=%(contents)", "refs/tags/"+name)
	q.Ref, q.Oid = "refs/tags/"+name, obj
	q.Tag = &approval.TagInfo{Name: name, Object: obj, Target: target, Message: strings.TrimSpace(msg)}
	q.Exact = "git tag -d " + name
	q.Effect = "delete the tag " + name + " (at " + gitx.ShortOid(target) + "); its name, target and message stay in this request"
	q.Risk = request.Risk(q.Kind, true)
	return name, nil
}

func (e *Engine) commandRequest(q *approval.Request, argv []string) (string, error) {
	if len(argv) == 0 {
		return "", core.M("AR-E0940", "{kind}", q.Kind, "{need}", "the command after --", "{why}", "the request records the exact argument vector that will run", "{do}", "agentready request command --reason \"…\" -- <command…>")
	}
	dir, err := filepath.Rel(platform.Canonical(e.Work.Dir), platform.Canonical(e.Env.Cwd))
	if err != nil || strings.HasPrefix(dir, "..") {
		dir = "."
	}
	q.Argv, q.Dir = append([]string{}, argv...), filepath.ToSlash(dir)
	q.Exact = request.Shell(argv)
	q.Effect = "run the command once, exactly as shown, without a shell"
	if q.Dir != "." {
		q.Effect += ", in " + q.Dir
	}
	q.Risk = request.Risk(q.Kind, false)
	return q.Exact, nil
}

func (e *Engine) policyRequest(q *approval.Request) (string, error) {
	cur := config.PolicyOf(e.Cfg)
	approved, err := e.approvedPolicy()
	if err != nil {
		return "", err
	}
	var w []string
	if approved != nil {
		w = config.Weakenings(*approved, cur)
	}
	if len(w) == 0 {
		return "", core.M("AR-E0937")
	}
	q.Policy, q.Weakens = cur.Hash(), w
	q.Exact = "adopt the policy of the current config.yaml (" + shortPolicy(q.Policy) + "), which changes:"
	q.Effect = "make the current config.yaml the approved policy, although it is weaker"
	q.Risk = request.Risk(q.Kind, false)
	return q.Policy, nil
}

func shortPolicy(h string) string {
	if len(h) > len("sha256:")+12 {
		return h[:len("sha256:")+12]
	}
	return h
}

// --- carrying out -----------------------------------------------------------------------------------------------------

// RequestRunResult is what `request run` did.
type RequestRunResult struct {
	ID      string     `json:"id"`
	Kind    string     `json:"kind"`
	Outcome string     `json:"outcome"`
	Status  string     `json:"status"`
	Run     *RunRecord `json:"run,omitempty"`
	Next    string     `json:"next,omitempty"`
}

// RequestRun carries out an approved request once.
func (e *Engine) RequestRun(id string, stdin io.Reader, stdout, stderr io.Writer) (*RequestRunResult, error) {
	id = strings.ToUpper(id)
	if _, err := e.RequireSession("request run"); err != nil {
		return nil, err
	}
	var r *approval.Record
	res := &RequestRunResult{ID: id}
	err := e.Mutate("request run", func(tx *Tx) error {
		var err error
		r, err = e.runnable(id)
		if err != nil {
			return err
		}
		res.Kind = r.Request.Kind
		key, err := e.approvalKey(false)
		if err != nil {
			return err
		}
		switch r.Request.Kind {
		case request.DeleteFile:
			err = e.runDeleteFile(tx, r)
		case request.DeleteBranch, request.DeleteTag:
			err = e.runDeleteRef(tx, r)
		case request.Command:
			err = e.markRan(tx, r, "started "+r.Request.Exact, true)
		case request.WorktreeRemove:
			err = e.runWorktreeRemove(tx, r)
		case request.RemoteProtect:
			err = e.runRemoteProtect(tx, r)
		case request.Rollback:
			err = e.runRollback(tx, r)
		default:
			return core.M("AR-E0932", "{request}", id, "{status}", r.Status, "{why}", "a "+r.Request.Kind+" request takes effect by itself after approval", "{do}", "nothing to run")
		}
		if err != nil {
			return err
		}
		res.Outcome, res.Status = r.Request.Outcome, r.Status
		tx.Commit("request " + id + " run: " + r.Request.Outcome)
		return e.writeApproval(key, r)
	})
	if err != nil {
		return nil, err
	}
	if r.Request.Kind == request.Command {
		rec, err := e.runCommandAt(r.Request.Task, r.Request.Argv, filepath.Join(e.Work.Dir, filepath.FromSlash(r.Request.Dir)), stdin, stdout, stderr)
		if err != nil {
			return res, err
		}
		res.Run = rec
	}
	if r.Request.Kind == request.Rollback {
		res.Next = "commit the staged revert with the task trailer, then verify, review and merge it like any change"
	}
	if res.Status == approval.Approved && r.Request.Kind == request.DeleteFile {
		res.Next = "commit the deletion with the task trailer; the commit uses up " + id
	}
	return res, nil
}

// runnable returns the approved, sealed, not yet carried out request.
func (e *Engine) runnable(id string) (*approval.Record, error) {
	a := e.State.Approvals[id]
	if a == nil || (a.Kind != approval.KindRequest && a.Kind != approval.KindPolicy) {
		return nil, notFound(id, "request", "run 'agentready request list'")
	}
	r, err := e.readApproval(id)
	if err != nil {
		return nil, err
	}
	if !e.sealed(r) || r.Request == nil {
		return nil, core.M("AR-E0928", "{approval}", id)
	}
	switch {
	case a.Status == approval.Pending:
		return nil, core.M("AR-E0931", "{request}", id)
	case a.Status == approval.Approved && a.Ran != "":
		return nil, core.M("AR-E0932", "{request}", id, "{status}", "already carried out", "{why}", "it ran at "+a.Ran+"; an approved request runs once",
			"{do}", "commit the staged deletion; the commit uses the request up")
	case a.Status != approval.Approved:
		why := "only an approved request runs, and only once"
		if a.Reason != "" {
			why = a.Reason
		}
		return nil, core.M("AR-E0932", "{request}", id, "{status}", a.Status, "{why}", why, "{do}", "file a new request if it is still needed")
	}
	if r.Decision == nil || !r.Decision.Approved {
		return nil, core.M("AR-E0928", "{approval}", id)
	}
	return r, nil
}

func (e *Engine) markRan(tx *Tx, r *approval.Record, outcome string, consume bool) error {
	head, _ := e.Work.Head()
	r.Request.RanAt, r.Request.RanHead, r.Request.Outcome = e.Stamp(), head, outcome
	subj := approvalSubject(r)
	if err := tx.Emit(eventlog.Event{Type: "request.ran", Subject: subj, Data: map[string]any{"request": r.Request.Kind, "outcome": outcome}}); err != nil {
		return err
	}
	if !consume {
		return nil
	}
	now := e.Stamp()
	r.Status, r.ConsumedAt = approval.Consumed, &now
	return tx.Emit(eventlog.Event{Type: "approval.consumed", Subject: subj, Data: map[string]any{"by": "request run"}})
}

// consumeRequest records that a carried-out request was used up and reseals its record.
func (e *Engine) consumeRequest(tx *Tx, key []byte, r *approval.Record, by string) error {
	if err := tx.Emit(eventlog.Event{Type: "approval.consumed", Subject: approvalSubject(r), Data: map[string]any{"by": by}}); err != nil {
		return err
	}
	now := e.Stamp()
	r.Status, r.ConsumedAt = approval.Consumed, &now
	return e.writeApproval(key, r)
}

func (e *Engine) runDeleteFile(tx *Tx, r *approval.Record) error {
	// Check everything before changing anything.
	for _, f := range r.Request.Files {
		abs := filepath.Join(e.Work.Dir, filepath.FromSlash(f.Path))
		h, err := fileHash(abs)
		if err != nil {
			return core.M("AR-E0933", "{request}", r.ID, "{why}", f.Path+" is gone or unreadable")
		}
		if h != f.Hash {
			return core.M("AR-E0933", "{request}", r.ID, "{why}", f.Path+" changed since the request")
		}
		if tracked, _ := e.Work.Ok("--literal-pathspecs", "ls-files", "--error-unmatch", "--", f.Path); tracked != f.Tracked {
			return core.M("AR-E0933", "{request}", r.ID, "{why}", f.Path+" is no longer "+map[bool]string{true: "tracked", false: "untracked"}[f.Tracked])
		}
	}
	var staged, moved []string
	for i, f := range r.Request.Files {
		if f.Tracked {
			if _, err := e.Work.Run("--literal-pathspecs", "rm", "-q", "--", f.Path); err != nil {
				return err
			}
			staged = append(staged, f.Path)
			continue
		}
		rel := "state/backups/" + r.ID + "/" + f.Path
		dst := e.V.Path(filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return core.Internal(err)
		}
		src := filepath.Join(e.Work.Dir, filepath.FromSlash(f.Path))
		if err := moveFile(src, dst); err != nil {
			return err
		}
		r.Request.Files[i].Backup = rel
		moved = append(moved, f.Path)
	}
	var parts []string
	if len(staged) > 0 {
		parts = append(parts, "staged the deletion of "+strings.Join(staged, ", "))
	}
	if len(moved) > 0 {
		parts = append(parts, "moved "+strings.Join(moved, ", ")+" to state/backups/"+r.ID+"/")
	}
	return e.markRan(tx, r, strings.Join(parts, "; "), len(staged) == 0)
}

// moveFile renames, or copies and removes across file systems.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return core.Internal(err)
	}
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		return core.Internal(err)
	}
	return core.Internal(os.Remove(src))
}

// Token is a one-time permission for a ref update the engine makes itself.
type Token struct {
	ID       string `json:"id"`
	Purpose  string `json:"purpose"`
	Ref      string `json:"ref"`
	Old      string `json:"old"`
	New      string `json:"new"`
	Expires  string `json:"expires"`
	Consumed string `json:"consumed,omitempty"`
	MAC      string `json:"mac"`
}

// tokenTTL bounds a token's life (at most 120 seconds).
const tokenTTL = 120 * time.Second

// tokenClock is the wall clock. A token is checked by the git hook in another process, which has no simulated
// clock, so the engine that issues it and the hook that checks it must both read real time.
var tokenClock core.Clock = core.SystemClock{}

func (e *Engine) newToken(purpose, ref, old, new string) (*Token, error) {
	b := make([]byte, 12)
	if _, err := e.Env.Random.Read(b); err != nil {
		return nil, core.Internal(err)
	}
	key, err := e.approvalKey(true)
	if err != nil {
		return nil, err
	}
	t := &Token{ID: hex.EncodeToString(b), Purpose: purpose, Ref: ref, Old: old, New: new, Expires: core.FormatTime(tokenClock.Now().Add(tokenTTL))}
	t.MAC = tokenMAC(key, t)
	return t, e.V.WriteJSON("state/tokens/"+t.ID+".json", t)
}

func (e *Engine) consumeToken(t *Token) error {
	t.Consumed = e.Stamp()
	return e.V.WriteJSON("state/tokens/"+t.ID+".json", t)
}

func (e *Engine) runDeleteRef(tx *Tx, r *approval.Record) error {
	q := r.Request
	cur, ok, err := e.Work.RevParse(q.Ref)
	if err != nil {
		return err
	}
	if !ok {
		return core.M("AR-E0933", "{request}", r.ID, "{why}", q.Ref+" no longer exists")
	}
	if cur != q.Oid {
		return core.M("AR-E0933", "{request}", r.ID, "{why}", q.Ref+" moved from "+gitx.ShortOid(q.Oid)+" to "+gitx.ShortOid(cur)+" since the request")
	}
	var outcome string
	if q.Kind == request.DeleteBranch {
		name := strings.TrimPrefix(q.Ref, "refs/heads/")
		if err := e.deletableBranch(name); err != nil {
			return err
		}
		if !e.refExact(q.Ref) {
			return core.M("AR-E0933", "{request}", r.ID, "{why}", q.Ref+" no longer exists under that exact name")
		}
		if wt := e.checkedOutIn(q.Ref); wt != "" {
			return core.M("AR-E0933", "{request}", r.ID, "{why}", name+" is checked out in "+wt+"; switch that worktree to another branch first")
		}
		archive := "refs/tags/archive/" + name
		have, exists, err := e.Work.RevParse(archive)
		if err != nil {
			return err
		}
		switch {
		case exists && have != q.Oid:
			return core.M("AR-E0933", "{request}", r.ID, "{why}", "the tag archive/"+name+" already exists at another commit ("+gitx.ShortOid(have)+")")
		case !exists:
			if err := e.Work.UpdateRef(archive, q.Oid, "", "agentready: archive "+name+" ("+r.ID+")"); err != nil {
				return err
			}
		}
		outcome = "archived " + name + " as archive/" + name + " and deleted the branch"
	} else {
		outcome = "deleted the tag " + q.Tag.Name + " (target " + gitx.ShortOid(q.Tag.Target) + " kept in " + r.ID + ")"
	}
	tok, err := e.newToken(r.Kind+" "+q.Kind, q.Ref, q.Oid, "")
	if err != nil {
		return err
	}
	repo := e.Work
	repo.Extra = append(append([]string{}, repo.Extra...), "AGENTREADY_TOKEN="+tok.ID)
	if _, err := repo.Run("update-ref", "-m", "agentready: "+r.ID, "-d", q.Ref, q.Oid); err != nil {
		return gitx.Wrap(err)
	}
	if err := e.consumeToken(tok); err != nil {
		return err
	}
	return e.markRan(tx, r, outcome, true)
}

// deletableBranch refuses to delete a protected branch, and a name that differs from a protected branch only in the
// case of its letters: on Windows and macOS git keeps a branch as a file, so refs/heads/MAIN is refs/heads/main.
func (e *Engine) deletableBranch(name string) error {
	if e.protected(name) {
		return core.M("AR-E0936", "{branch}", name)
	}
	for _, b := range e.protectedBranches() {
		if strings.EqualFold(b, name) {
			return core.M("AR-E0936", "{branch}", name+" (the protected branch "+b+" spelt with other capitals)")
		}
	}
	return nil
}

// refExact reports whether git lists the ref under exactly this name. On a file system that ignores case,
// rev-parse also resolves refs/heads/Feat through the file of refs/heads/feat; the listing names the file as it is.
func (e *Engine) refExact(ref string) bool {
	refs, err := e.Work.Refs(ref)
	if err != nil {
		return false
	}
	_, ok := refs[ref]
	return ok
}

// checkedOutIn returns the worktree that has ref checked out, or "".
func (e *Engine) checkedOutIn(ref string) string {
	out, err := e.Work.Run("worktree", "list", "--porcelain")
	if err != nil {
		return ""
	}
	var wt string
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			wt = strings.TrimPrefix(line, "worktree ")
		case line == "branch "+ref:
			return wt
		}
	}
	return ""
}

// RequestCancel withdraws a pending or approved request that has not run.
func (e *Engine) RequestCancel(id, why string) (*ApprovalView, error) {
	id = strings.ToUpper(id)
	if _, err := e.RequireSession("request cancel"); err != nil {
		return nil, err
	}
	var r *approval.Record
	err := e.Mutate("request cancel", func(tx *Tx) error {
		a := e.State.Approvals[id]
		if a == nil || (a.Kind != approval.KindRequest && a.Kind != approval.KindPolicy) {
			return notFound(id, "request", "run 'agentready request list'")
		}
		if !approval.Live(a.Status) || a.Ran != "" {
			return core.M("AR-E0923", "{approval}", id, "{status}", a.Status, "{why}", "only a request that has not run can be cancelled", "{do}", "nothing to cancel")
		}
		var err error
		if r, err = e.readApproval(id); err != nil {
			return err
		}
		key, _, kerr := approval.LoadKey(e.approvalRoots(), false)
		if why == "" {
			why = "withdrawn by the agent"
		}
		tx.Commit("request " + id + " cancelled")
		return e.endApproval(tx, r, approval.Cancelled, why, key, kerr == nil)
	})
	if err != nil {
		return nil, err
	}
	s, _ := e.LoadItems()
	return e.approvalView(s, r), nil
}

// deletionCommitted reports the commit that contains a staged deletion: HEAD moved since the request ran and no
// requested tracked path exists in HEAD any more.
func (e *Engine) deletionCommitted(r *approval.Record) string {
	head, err := e.Work.Head()
	if err != nil || head == "" || head == r.Request.RanHead {
		return ""
	}
	tracked := 0
	for _, f := range r.Request.Files {
		if !f.Tracked {
			continue
		}
		tracked++
		if ok, _ := e.Work.Ok("cat-file", "-e", head+":"+f.Path); ok {
			return ""
		}
	}
	if tracked == 0 {
		return ""
	}
	return head
}

// RequestList lists the requests, newest last.
func (e *Engine) RequestList(status string) ([]*ApprovalView, error) {
	all, err := e.ApprovalList("")
	if err != nil {
		return nil, err
	}
	out := []*ApprovalView{}
	for _, v := range all {
		if v.Request == nil || (status != "" && v.Effective != status) {
			continue
		}
		out = append(out, v)
	}
	return out, nil
}

// --- the approved policy ----------------------------------------------------------------------------------------------

const policyFile = "state/policy.json"

// approvedPolicy reads the approved policy; nil before the first adoption. The file must match the hash the worklog
// recorded, so editing it changes nothing.
func (e *Engine) approvedPolicy() (*config.Policy, error) {
	if e.State.Policy == nil {
		return nil, nil
	}
	var p config.Policy
	ok, err := e.V.ReadJSON(policyFile, &p)
	if err != nil {
		return nil, err
	}
	if !ok || p.Hash() != e.State.Policy.Hash {
		return nil, core.M("AR-E0930", "{changes}", "the record of the approved policy ("+policyFile+") is missing or was changed")
	}
	return &p, nil
}

// checkPolicy compares the policy of config.yaml with the approved one at every state-changing command:
// equal passes, stricter becomes the approved policy, weaker passes only with an approved policy request for exactly
// this configuration.
func (e *Engine) checkPolicy(tx *Tx) error {
	cfg := e.Cfg
	if e.policyNext != nil {
		cfg = *e.policyNext
	}
	cur := config.PolicyOf(cfg)
	h := cur.Hash()
	if e.State.Policy != nil && e.State.Policy.Hash == h {
		return nil
	}
	adopt := func(typ string, data map[string]any) error {
		if err := e.V.WriteJSON(policyFile, cur); err != nil {
			return err
		}
		data["hash"] = h
		if err := tx.Emit(eventlog.Event{Type: typ, Data: data}); err != nil {
			return err
		}
		// A branch that the accepted policy protects for the first time is protected from its current tip on.
		_, err := e.recordBases(tx, false)
		return err
	}
	if e.State.Policy == nil {
		return adopt("policy.adopted", map[string]any{"by": "adopted"})
	}
	old, err := e.approvedPolicy()
	if err != nil {
		return err
	}
	w := config.Weakenings(*old, cur)
	if len(w) == 0 {
		return adopt("policy.tightened", map[string]any{"by": "tightened", "from": e.State.Policy.Hash})
	}
	if r := e.approvedRequestFor(h); r != nil {
		key, kerr := e.approvalKey(false)
		if kerr != nil {
			return kerr
		}
		if err := adopt("policy.approved", map[string]any{"by": r.ID, "from": e.State.Policy.Hash, "weakens": w}); err != nil {
			return err
		}
		r.Request.Outcome = "adopted as the approved policy"
		return e.consumeRequest(tx, key, r, "the policy was adopted")
	}
	return core.M("AR-E0930", "{changes}", strings.Join(w, "; ")).With("weakens", w)
}

// approvedRequestFor is the policy request for the policy with a hash that a person approved and that no change has
// adopted yet, nil when there is none.
func (e *Engine) approvedRequestFor(hash string) *approval.Record {
	for _, id := range sortedKeys(e.State.Approvals) {
		a := e.State.Approvals[id]
		if a.Kind != approval.KindPolicy || a.Status != approval.Approved {
			continue
		}
		r, err := e.readApproval(id)
		if err == nil && e.sealed(r) && r.Request != nil && r.Request.Policy == hash && r.Decision != nil && r.Decision.Approved {
			return r
		}
	}
	return nil
}

// adoptApproved makes a policy that a person has approved the project's policy at once, instead of with the next change.
func (e *Engine) adoptApproved() error {
	h := config.PolicyOf(e.Cfg).Hash()
	if e.DryRun || e.State.Policy == nil || e.State.Policy.Hash == h || e.approvedRequestFor(h) == nil {
		return nil
	}
	return e.Mutate("config adopt", func(*Tx) error { return nil })
}

// PolicyStatus is the approved policy and how the current configuration compares with it.
type PolicyStatus struct {
	Approved string   `json:"approved"`
	Current  string   `json:"current"`
	By       string   `json:"by"`
	At       string   `json:"at"`
	Weakens  []string `json:"weakens"`
}

// PolicyState reports the approved policy against config.yaml, for doctor and status.
func (e *Engine) PolicyState() (*PolicyStatus, error) {
	cur := config.PolicyOf(e.Cfg)
	ps := &PolicyStatus{Current: cur.Hash(), Weakens: []string{}}
	if e.State.Policy == nil {
		return ps, nil
	}
	ps.Approved, ps.By, ps.At = e.State.Policy.Hash, e.State.Policy.By, e.State.Policy.At
	old, err := e.approvedPolicy()
	if err != nil {
		return ps, err
	}
	if w := config.Weakenings(*old, cur); w != nil {
		ps.Weakens = w
	}
	return ps, nil
}

func init() {
	DoctorChecks = append(DoctorChecks, func(e *Engine, _ bool) []Check {
		ps, err := e.PolicyState()
		switch {
		case err != nil:
			return []Check{{Name: "policy", Result: "fail", Detail: core.As(err).Error(), Do: "restore state/policy.json from the vault history ('git -C <vault> log -- state/policy.json')"}}
		case ps.Approved == "":
			return []Check{{Name: "policy", Result: "ok", Detail: "no approved policy yet; the next changing command adopts config.yaml"}}
		case len(ps.Weakens) > 0:
			return []Check{{Name: "policy", Result: "fail", Detail: "config.yaml is weaker than the approved policy: " + strings.Join(ps.Weakens, "; "),
				Do: "undo the change, or file 'agentready request policy --reason …' for the human to approve"}}
		case ps.Approved != ps.Current:
			return []Check{{Name: "policy", Result: "ok", Detail: "config.yaml is stricter than the approved policy; the next changing command adopts it"}}
		}
		return []Check{{Name: "policy", Result: "ok", Detail: "config.yaml matches the approved policy (" + strconv.Quote(shortPolicy(ps.Approved)) + ")"}}
	})
}
