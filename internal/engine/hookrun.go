package engine

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/hooks"
	"github.com/afterleads/agentready/internal/memory/secrets"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/request"
)

// HookDir is the directory git reads hooks from for the repository at cwd; it needs no vault, so that a chained hook
// runs even when the vault cannot be opened.
func HookDir(cwd string) (string, error) {
	out, err := gitx.Repo{Dir: cwd}.Run("rev-parse", "--path-format=absolute", "--git-path", "hooks")
	if err != nil {
		return "", gitx.Wrap(err)
	}
	return filepath.Clean(out), nil
}

// RunChained runs the hook that was there before AgentReady, with the same arguments and standard input. It returns
// the hook's exit code, or 0 when there is none.
func RunChained(cwd, name string, args []string, stdin []byte, stdout, stderr io.Writer) (int, string, error) {
	dir, err := HookDir(cwd)
	if err != nil {
		return 0, "", err
	}
	p := filepath.Join(dir, name+hooks.ChainedSuffix)
	if !platform.Exists(p) {
		return 0, "", nil
	}
	argv := append([]string{p}, args...)
	if runtime.GOOS == "windows" {
		argv = append([]string{"sh"}, argv...)
	}
	res, err := platform.Run(platform.Cmd{Args: argv, Dir: cwd, Stdin: bytes.NewReader(stdin), Stdout: stdout, Stderr: stderr})
	if err != nil {
		return 1, p, core.Internal(err)
	}
	return res.ExitCode, p, nil
}

// HookTouchesGuardedRefs is the fast pre-filter of reference-transaction: only branches and tags are ever examined.
func HookTouchesGuardedRefs(updates []hooks.RefUpdate) bool {
	for _, u := range updates {
		if strings.HasPrefix(u.Ref, "refs/heads/") || strings.HasPrefix(u.Ref, "refs/tags/") {
			return true
		}
	}
	return false
}

// tokenFor returns the valid engine token for ref, or nil.
func (e *Engine) tokenFor(ref string) *Token {
	if t := e.validToken(); t != nil && t.Ref == ref {
		return t
	}
	return nil
}

// HookPreCommit refuses a commit on a protected branch, staged vault files, secrets in the staged changes and
// deletions no approved request covers, dependency changes without a record and, in block mode, paths outside the
// scope.
func (e *Engine) HookPreCommit() error {
	branch, err := e.Work.Branch()
	if err != nil {
		return err
	}
	if branch != "" && e.protected(branch) && e.tokenFor("refs/heads/"+branch) == nil {
		return core.M("AR-E0950", "{branch}", branch)
	}
	if IsIntegration(branch) && e.tokenFor("refs/heads/"+branch) == nil {
		return core.M("AR-E0956", "{what}", "a commit on the integration branch "+branch, "{why}", "features reach "+branch+" only through 'agentready merge', after a PASS review",
			"{do}", "commit on the feature branch instead and merge it with 'agentready merge <feature>'")
	}
	out, err := e.Work.RunBytes(nil, "diff", "--cached", "--name-status", "-z", "--no-renames", "--no-ext-diff")
	if err != nil {
		return gitx.Wrap(err)
	}
	var vault, deleted, staged []string
	f := strings.Split(strings.TrimRight(string(out), "\x00"), "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		status, p := f[i], f[i+1]
		staged = append(staged, p)
		if p == brand.VaultDir || strings.HasPrefix(p, brand.VaultDir+"/") {
			vault = append(vault, p)
		}
		if strings.HasPrefix(status, "D") {
			deleted = append(deleted, p)
		}
	}
	if len(vault) > 0 {
		return core.M("AR-E0951", "{paths}", capList(vault, 3), "{vault}", brand.VaultDir)
	}
	if findings, err := e.stagedSecrets(); err != nil {
		return err
	} else if len(findings) > 0 {
		var parts []string
		for _, x := range findings {
			parts = append(parts, x.Rule+" at "+x.Where()+" ("+x.Hash+")")
		}
		return core.M("AR-E0952", "{findings}", capList(parts, 5))
	}
	if len(deleted) > 0 {
		covered := e.approvedDeletions()
		// Concluding a merge: a deletion the merged branch already made was checked when that branch committed it.
		merging, _ := e.Work.Ok("rev-parse", "-q", "--verify", "MERGE_HEAD")
		var missing []string
		for _, p := range deleted {
			if merging {
				if there, _ := e.Work.Ok("cat-file", "-e", "MERGE_HEAD:"+p); !there {
					continue
				}
			}
			if !covered[p] {
				missing = append(missing, p)
			}
		}
		if len(missing) > 0 {
			return core.M("AR-E0953", "{paths}", capList(missing, 5))
		}
	}
	if err := e.commitRules(branch); err != nil {
		return err
	}
	if err := e.commitDeps(changedPaths(f)); err != nil {
		return err
	}
	if err := e.commitChecks(branch); err != nil {
		return err
	}
	return e.commitScope(branch, staged)
}

// commitChecks runs checks.pre_commit over the staged files. A finding outside the baseline and the active
// exceptions blocks the commit; a commit the engine makes itself, holding a token for its branch, is exempt.
func (e *Engine) commitChecks(branch string) error {
	if len(e.Cfg.Checks.PreCommit) == 0 || (branch != "" && e.tokenFor("refs/heads/"+branch) != nil) {
		return nil
	}
	run, err := e.Check(e.Cfg.Checks.PreCommit, true)
	if err != nil {
		return err
	}
	if n := len(run.Report.Sorted.New); n > 0 {
		var parts []string
		for _, f := range run.Report.Sorted.New {
			parts = append(parts, f.String())
		}
		return core.M("AR-E0968", "{n}", strconv.Itoa(n), "{findings}", capList(parts, 5), "{checks}", strings.Join(run.Report.Checks, ", "))
	}
	return nil
}

// commitRules applies git.commit's identity, signing and size rules to the commit being made. A commit the engine
// makes itself, holding a token for its branch, is exempt; so is the size of a merge commit, whose changes were
// checked on their own branch.
func (e *Engine) commitRules(branch string) error {
	c := e.Cfg.Git.Commit
	if branch != "" && e.tokenFor("refs/heads/"+branch) != nil {
		return nil
	}
	if len(c.Identity.Allowed) > 0 {
		vars := [][2]string{{"author", "GIT_AUTHOR_IDENT"}}
		if c.Identity.Committer {
			vars = append(vars, [2]string{"committer", "GIT_COMMITTER_IDENT"})
		}
		for _, v := range vars {
			name, email, err := e.Work.Ident(v[1])
			if err != nil {
				return gitx.Wrap(err)
			}
			if !hooks.IdentityAllowed(c.Identity.Allowed, name, email) {
				return core.M("AR-E0964", "{who}", v[0], "{ident}", name+" <"+email+">", "{allowed}", strings.Join(c.Identity.Allowed, ", "))
			}
		}
	}
	if c.Signing != "" && c.Signing != "off" {
		get := func(k string) string { v, _ := e.Work.Config(k); return v }
		if p := hooks.SigningProblem(c.Signing, get("commit.gpgsign"), get("gpg.format"), get("user.signingkey")); p != "" {
			return core.M("AR-E0966", "{want}", c.Signing, "{problem}", p)
		}
	}
	if c.Atomic.MaxFiles == 0 && c.Atomic.MaxLines == 0 {
		return nil
	}
	if merging, _ := e.Work.Ok("rev-parse", "-q", "--verify", "MERGE_HEAD"); merging {
		return nil
	}
	out, err := e.Work.RunBytes(nil, "diff", "--cached", "--numstat", "-z", "--no-renames", "--no-ext-diff")
	if err != nil {
		return gitx.Wrap(err)
	}
	if bad := hooks.CheckSize(c.Atomic, hooks.ParseNumstat(out)); len(bad) > 0 {
		return core.M("AR-E0965", "{problems}", strings.Join(bad, "; "))
	}
	return nil
}

// changedPaths are the staged paths that are added or modified, from 'git diff --cached --name-status -z'.
func changedPaths(f []string) []string {
	var out []string
	for i := 0; i+1 < len(f); i += 2 {
		if !strings.HasPrefix(f[i], "D") {
			out = append(out, f[i+1])
		}
	}
	return out
}

// commitScope refuses, in block mode, a commit that stages paths outside the active scope: the same scope and the
// same rule as the guard's GR-SCOPE, so a write the guard refused cannot arrive through a commit instead.
// Concluding a merge is not checked: the merged branch was checked when it committed.
func (e *Engine) commitScope(branch string, staged []string) error {
	if e.Cfg.Scope.Enforcement != "block" || len(staged) == 0 {
		return nil
	}
	if merging, _ := e.Work.Ok("rev-parse", "-q", "--verify", "MERGE_HEAD"); merging {
		return nil
	}
	set, err := e.LoadItems()
	if err != nil || set == nil {
		return err
	}
	scope := e.activeScope(set, branch)
	if out := outOfScope(scope, staged); len(out) > 0 {
		feature := e.featureOfBranch(branch)
		return core.M("AR-E0961", "{paths}", capList(out, 5), "{feature}", orDash(feature), "{scope}", strings.Join(scope, ", "))
	}
	return nil
}

func capList(items []string, max int) string {
	if len(items) <= max {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:max], ", ") + " and " + strconv.Itoa(len(items)-max) + " more"
}

// stagedSecrets scans the lines the commit adds.
func (e *Engine) stagedSecrets() ([]secrets.Finding, error) {
	diff, err := e.Work.RunBytes(nil, "diff", "--cached", "-U0", "--no-color", "--no-ext-diff", "--no-renames", "--diff-filter=ACMR", "--src-prefix=a/", "--dst-prefix=b/")
	if err != nil {
		return nil, gitx.Wrap(err)
	}
	allow, err := e.secretsAllowlist()
	if err != nil {
		return nil, err
	}
	var out []secrets.Finding
	for _, x := range secrets.ScanDiff(diff, nil) {
		if !allow.Allows(x) {
			out = append(out, x)
		}
	}
	return out, nil
}

// secretsAllowlist reads kit/overrides/secrets-allow.yaml; adding an entry is a policy change.
func (e *Engine) secretsAllowlist() (secrets.Allowlist, error) {
	b, err := os.ReadFile(e.V.Path("kit", "overrides", "secrets-allow.yaml"))
	if errors.Is(err, fs.ErrNotExist) {
		return secrets.Allowlist{}, nil
	}
	if err != nil {
		return secrets.Allowlist{}, core.Internal(err) // unreadable: fail closed rather than scan without the list
	}
	a, perr := secrets.ParseAllowlist(b)
	if perr != nil {
		return a, core.M("AR-E0201", "{problem}", "kit/overrides/secrets-allow.yaml: "+perr.Error(), "{where}", "fix the allowlist: a list 'allow' of {path, rule, hash}")
	}
	return a, nil
}

// approvedDeletions are the paths of approved, sealed, unexpired delete-file requests.
func (e *Engine) approvedDeletions() map[string]bool {
	out := map[string]bool{}
	for _, id := range sortedKeys(e.State.Approvals) {
		a := e.State.Approvals[id]
		if a.Request != request.DeleteFile || a.Status != approval.Approved {
			continue
		}
		r, err := e.readApproval(id)
		if err != nil || r.Request == nil || !e.sealed(r) || (r.Request.RanAt == "" && approval.IsExpired(r, e.Now())) {
			continue
		}
		for _, f := range r.Request.Files {
			out[f.Path] = true
		}
	}
	return out
}

// HookCommitMsg enforces git.commit and, on a feature branch, the task trailer. Merge
// commits and engine commits are exempt.
func (e *Engine) HookCommitMsg(file string) error {
	if file == "" {
		return core.M("AR-E0940", "{kind}", "hook commit-msg", "{need}", "the message file", "{why}", "git passes it as the first argument", "{do}", "let git call the hook")
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(e.Work.Dir, file)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return core.Internal(err)
	}
	if ok, _ := e.Work.Ok("rev-parse", "-q", "--verify", "MERGE_HEAD"); ok {
		return nil
	}
	branch, err := e.Work.Branch()
	if err != nil {
		return err
	}
	if branch != "" && e.tokenFor("refs/heads/"+branch) != nil {
		return nil
	}
	msg := string(b)
	trailer := e.Cfg.Git.Commit.Trailer
	if trailer == "" {
		trailer = "Refs"
	}
	bad := hooks.CheckMessage(e.Cfg.Git.Commit, msg)
	if e.Cfg.Git.Commit.Atomic.MatchTypes && e.Cfg.Git.Commit.Style != "regex" {
		names, err := e.Work.RunBytes(nil, "diff", "--cached", "--name-only", "-z", "--no-renames", "--no-ext-diff")
		if err != nil {
			return gitx.Wrap(err)
		}
		var paths []string
		for _, p := range strings.Split(string(names), "\x00") {
			if p != "" {
				paths = append(paths, p)
			}
		}
		bad = append(bad, hooks.CheckTypeMatches(msg, paths)...)
	}
	if len(bad) > 0 {
		return core.M("AR-E0954", "{problems}", strings.Join(bad, "; "), "{trailer}", trailer)
	}
	fid := e.featureOfBranch(branch)
	if fid == "" {
		return nil
	}
	values := hooks.Trailer(msg, trailer)
	if len(values) == 0 {
		return core.M("AR-E0955", "{branch}", branch, "{feature}", fid, "{trailer}", trailer, "{why}", "the message has no '"+trailer+":' trailer")
	}
	s, err := e.LoadItems()
	if err != nil {
		return err
	}
	var named []string
	for _, v := range values {
		id := s.Resolve(v)
		if id == "" {
			id = v
		}
		named = append(named, id)
		if t := e.State.Tasks[id]; t != nil && t.Feature == fid && (t.Work == "active" || t.Work == "done") {
			return nil
		}
	}
	return core.M("AR-E0955", "{branch}", branch, "{feature}", fid, "{trailer}", trailer,
		"{why}", "the trailer names "+strings.Join(named, ", ")+", which is not a task of "+fid+" in progress or done")
}

// featureOfBranch returns the feature whose branch this is, or "".
func (e *Engine) featureOfBranch(branch string) string {
	if branch == "" {
		return ""
	}
	for _, id := range sortedKeys(e.State.Features) {
		if f := e.State.Features[id]; f.Branch == branch && f.Status != "integrated" {
			return id
		}
	}
	return ""
}

// HookPreMergeCommit refuses a merge commit on a protected branch without a merge token.
func (e *Engine) HookPreMergeCommit() error {
	branch, err := e.Work.Branch()
	if err != nil {
		return err
	}
	if branch != "" && e.protected(branch) && e.tokenFor("refs/heads/"+branch) == nil {
		return core.M("AR-E0956", "{what}", "a merge commit on the protected branch "+branch, "{why}", "features reach "+branch+" only through 'agentready merge', after review and approval",
			"{do}", "abort it (git merge --abort) and run 'agentready merge <feature>'")
	}
	if IsIntegration(branch) && e.tokenFor("refs/heads/"+branch) == nil {
		return core.M("AR-E0956", "{what}", "a merge commit on the integration branch "+branch, "{why}", "features reach "+branch+" only through 'agentready merge', after a PASS review",
			"{do}", "abort it (git merge --abort) and run 'agentready merge <feature>'")
	}
	return nil
}

// HookRefTx examines the prepared reference transaction: a protected branch is created or moved only with a token or
// at, or by fast-forward to, its remote-tracking ref; it is never deleted; a tag is deleted only with a token.
func (e *Engine) HookRefTx(updates []hooks.RefUpdate) error {
	for _, u := range updates {
		switch {
		case strings.HasPrefix(u.Ref, "refs/heads/"):
			b := strings.TrimPrefix(u.Ref, "refs/heads/")
			if !e.protected(b) {
				continue
			}
			if u.Deleted() {
				return core.M("AR-E0956", "{what}", "deleting the protected branch "+b, "{why}", "a protected branch is never deleted",
					"{do}", "a human removes it from git.protected_branches first (a policy change) if it really must go")
			}
			if u.Old == u.New { // rewritten in place (git reset --merge, git merge --abort): nothing moves
				continue
			}
			if t := e.tokenFor(u.Ref); t != nil && (t.New == "" || t.New == u.New) && (t.Old == "" || t.Old == u.Old || u.Created()) {
				continue
			}
			ff := u.Created()
			if !ff {
				ff, _ = e.Work.IsAncestor(u.Old, u.New)
			}
			if ff && e.atRemoteTip(b, u.New) {
				continue
			}
			what := "moving the protected branch " + b
			switch {
			case u.Created():
				what = "creating the protected branch " + b
			case !ff:
				what = "rewriting the protected branch " + b + " (not a fast-forward)"
			}
			return core.M("AR-E0956", "{what}", what+" to "+gitx.ShortOid(u.New),
				"{why}", "only 'agentready merge' moves "+b+", or a fast-forward to "+e.Cfg.Git.Remote+"/"+b+"; this also stops 'git commit --no-verify', resets and force moves",
				"{do}", "undo the attempt; work on a feature branch and merge with 'agentready merge'")
		case strings.HasPrefix(u.Ref, "refs/tags/") && u.Deleted():
			if t := e.tokenFor(u.Ref); t != nil && (t.Old == "" || t.Old == u.Old || hooks.ZeroOid(u.Old)) {
				continue
			}
			name := strings.TrimPrefix(u.Ref, "refs/tags/")
			return core.M("AR-E0956", "{what}", "deleting the tag "+name, "{why}", "tags and archive/ tags are deleted only through an approved request",
				"{do}", "agentready request delete-tag "+name+" --reason \"…\"")
		}
	}
	return nil
}

// atRemoteTip reports whether oid is the tip of a remote-tracking ref of the branch.
func (e *Engine) atRemoteTip(branch, oid string) bool {
	for _, tip := range e.remoteTips(branch) {
		if tip == oid {
			return true
		}
	}
	return false
}

func (e *Engine) remoteTips(branch string) []string {
	out, err := e.Work.Run("for-each-ref", "--format=%(objectname)", "refs/remotes/*/"+branch)
	if err != nil || out == "" {
		return nil
	}
	return strings.Fields(out)
}

// HookPrePush refuses refs under refs/agentready/, remote deletions, non-fast-forward updates and, on a protected
// branch, first-parent commits that are not accounted for.
func (e *Engine) HookPrePush(remote string, updates []hooks.PushUpdate) error {
	for _, p := range updates {
		if strings.HasPrefix(p.RemoteRef, brand.RefPrefix) || strings.HasPrefix(p.LocalRef, brand.RefPrefix) {
			return core.M("AR-E0957", "{what}", p.RemoteRef+" is under "+brand.RefPrefix, "{why}", "those refs hold work-in-progress snapshots that stay in this clone",
				"{do}", "push your branch instead: git push "+remote+" <branch>")
		}
		if p.Deletion() {
			return core.M("AR-E0957", "{what}", "it deletes "+p.RemoteRef+" on "+remote, "{why}", "deleting a remote ref cannot be undone from here",
				"{do}", "a human deletes it in the hosting service, or with an approved request")
		}
		if !hooks.ZeroOid(p.RemoteOid) && p.RemoteOid != p.LocalOid {
			if have, _ := e.Work.Ok("cat-file", "-e", p.RemoteOid+"^{commit}"); !have {
				return core.M("AR-E0957", "{what}", p.RemoteRef+" on "+remote+" has commits this clone does not have", "{why}", "the push would replace them (not a fast-forward)",
					"{do}", "git fetch "+remote+", then integrate the remote work and push again")
			}
			if ff, _ := e.Work.IsAncestor(p.RemoteOid, p.LocalOid); !ff {
				return core.M("AR-E0957", "{what}", "it is not a fast-forward of "+p.RemoteRef, "{why}", "a force push rewrites history others may have",
					"{do}", "integrate the remote work (git pull --rebase on your own feature branch) and push without force")
			}
		}
		if !strings.HasPrefix(p.RemoteRef, "refs/heads/") {
			continue
		}
		b := strings.TrimPrefix(p.RemoteRef, "refs/heads/")
		if !e.protected(b) {
			continue
		}
		if c := e.unaccounted(b, p); c != "" {
			return core.M("AR-E0957", "{what}", "the commit "+gitx.ShortOid(c)+" on the protected branch "+b+" is not accounted for",
				"{why}", "it is no engine merge, in no remote-tracking ref of "+b+" and not within its protection base: it reached "+b+" while the hooks were not in force",
				"{do}", "a human decides: move it to a feature branch and reset "+b+", or accept it by resolving an integrity escalation")
		}
	}
	return nil
}

// unaccounted returns the first first-parent commit of the pushed range that is not accounted for, or "".
func (e *Engine) unaccounted(branch string, p hooks.PushUpdate) string {
	args := []string{"rev-list", "--first-parent", p.LocalOid}
	if !hooks.ZeroOid(p.RemoteOid) {
		args = append(args, "^"+p.RemoteOid)
	}
	if base := e.State.Protected[branch]; base != "" {
		if ok, _ := e.Work.Ok("cat-file", "-e", base+"^{commit}"); ok {
			args = append(args, "^"+base)
		}
	}
	for _, tip := range e.remoteTips(branch) {
		args = append(args, "^"+tip)
	}
	out, err := e.Work.Run(args...)
	if err != nil {
		return p.LocalOid
	}
	merges := map[string]bool{}
	for _, f := range e.State.Features {
		if f.MergeCommit != "" {
			merges[f.MergeCommit] = true
		}
	}
	for _, ph := range e.State.Phases {
		if ph.MergeCommit != "" {
			merges[ph.MergeCommit] = true
		}
	}
	list := strings.Fields(out)
	for i := len(list) - 1; i >= 0; i-- { // oldest first
		if !merges[list[i]] {
			return list[i]
		}
	}
	return ""
}

// HookPostCommit links the new commit to the task its trailer names and renews that task's lease; the sweep that
// every change runs consumes the delete-file requests the commit carried out. It never
// blocks; commits the engine makes itself are recorded by the engine.
func (e *Engine) HookPostCommit() error {
	if e.getenv(InEngineEnv) != "" {
		return nil
	}
	head, err := e.Work.Head()
	if err != nil || head == "" {
		return err
	}
	branch, err := e.Work.Branch()
	if err != nil {
		return err
	}
	e.writeTraceNote(head, branch)
	e.PolicyExempt = true
	return e.MutateDuringStop("post-commit", func(t *Tx) error {
		fid := e.featureOfBranch(branch)
		if fid == "" {
			return nil
		}
		trailer := e.Cfg.Git.Commit.Trailer
		if trailer == "" {
			trailer = "Refs"
		}
		msg, err := e.Work.Run("log", "-1", "--format=%B", head)
		if err != nil {
			return gitx.Wrap(err)
		}
		subject, _ := e.Work.Run("log", "-1", "--format=%s", head)
		s, err := e.LoadItems()
		if err != nil {
			return err
		}
		done := map[string]bool{}
		for _, v := range hooks.Trailer(msg, trailer) {
			id := s.Resolve(v)
			ts := e.State.Tasks[id]
			if id == "" || done[id] || ts == nil || ts.Feature != fid {
				continue
			}
			done[id] = true
			linked := false
			for _, c := range ts.Commits {
				linked = linked || c == head
			}
			if !linked {
				files, err := e.Work.CommitFiles(head)
				if err != nil {
					return err
				}
				paths := make([]string, 0, len(files))
				for _, x := range files {
					paths = append(paths, x.Path)
				}
				if err := t.Emit(eventlog.Event{Type: "commit.linked", Subject: map[string]string{"task": id, "feature": fid},
					Data: map[string]any{"commit": head, "subject": subject, "files": paths, "how": "trailer"}}); err != nil {
					return err
				}
			}
			// Renewing never shortens a lease (a hook may run on another clock than the session).
			if ts.Lease != nil && e.leaseExpiry() > ts.Lease.Expires {
				if err := t.Emit(eventlog.Event{Type: "lease.renewed", Subject: map[string]string{"task": id},
					Data: map[string]any{"session": ts.Lease.Session, "expires": e.leaseExpiry()}}); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// RecordHookBlock writes hook.blocked, best effort: a hook never waits long for the vault lock.
func (e *Engine) RecordHookBlock(name string, cause error) {
	if e.getenv(InEngineEnv) != "" {
		return
	}
	code, what := "", cause.Error()
	if ce, ok := cause.(*core.Error); ok {
		code, what = ce.Code, ce.What
	}
	e.PolicyExempt = true
	if e.Cfg.Limits.LockWaitSeconds > 2 {
		e.Cfg.Limits.LockWaitSeconds = 2
	}
	_ = e.MutateDuringStop("hook "+name, func(t *Tx) error {
		return t.Emit(eventlog.Event{Type: "hook.blocked", Data: map[string]any{"hook": name, "code": code, "what": what}})
	})
}

func init() {
	// The commit rules are checked at every commit; doctor says ahead of time when this machine's git would fail them.
	DoctorChecks = append(DoctorChecks, func(e *Engine, _ bool) []Check {
		c := e.Cfg.Git.Commit
		var out []Check
		if len(c.Identity.Allowed) > 0 {
			name, email, err := e.Work.Ident("GIT_AUTHOR_IDENT")
			switch {
			case err != nil:
				out = append(out, Check{Name: "commit identity", Result: "warn", Detail: err.Error()})
			case !hooks.IdentityAllowed(c.Identity.Allowed, name, email):
				out = append(out, Check{Name: "commit identity", Result: "warn",
					Detail: name + " <" + email + "> is not in git.commit.identity.allowed (" + strings.Join(c.Identity.Allowed, ", ") + ")",
					Do:     "set git config user.name and user.email to an allowed identity"})
			default:
				out = append(out, Check{Name: "commit identity", Result: "ok", Detail: name + " <" + email + "> is allowed"})
			}
		}
		if c.Signing != "" && c.Signing != "off" {
			get := func(k string) string { v, _ := e.Work.Config(k); return v }
			if p := hooks.SigningProblem(c.Signing, get("commit.gpgsign"), get("gpg.format"), get("user.signingkey")); p != "" {
				out = append(out, Check{Name: "commit signing", Result: "warn", Detail: p, Do: "turn signing on: git config commit.gpgsign true"})
			} else {
				out = append(out, Check{Name: "commit signing", Result: "ok", Detail: "commits will be signed (" + c.Signing + ")"})
			}
		}
		return out
	})
}
