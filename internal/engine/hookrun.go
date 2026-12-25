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

// HookTouchesGuardedRefs is the fast pre-filter of reference-transaction: only branches and tags are ever examined. A
// file system that ignores case takes Refs/Heads/main for refs/heads/main, so the prefix is compared without case.
func HookTouchesGuardedRefs(updates []hooks.RefUpdate) bool {
	for _, u := range updates {
		if r := strings.ToLower(u.Ref); strings.HasPrefix(r, "refs/heads/") || strings.HasPrefix(r, "refs/tags/") {
			return true
		}
	}
	return false
}

// HookInRepo refuses to decide when git works on another repository than the one whose vault was found from the
// hook's directory: 'git --git-dir=<here> --work-tree=<elsewhere>' runs this repository's hooks in the other folder.
func (e *Engine) HookInRepo() error {
	dir := e.getenv("GIT_DIR")
	if dir == "" {
		return nil // git found the repository from this directory, as the engine did
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(e.Env.Cwd, dir)
	}
	common := dir
	if b, err := os.ReadFile(filepath.Join(dir, "commondir")); err == nil { // a linked worktree
		if common = strings.TrimSpace(string(b)); !filepath.IsAbs(common) {
			common = filepath.Join(dir, common)
		}
	}
	own, err := e.commonDir()
	if err != nil {
		return err
	}
	if common = platform.Canonical(common); common != own && !platform.SameFile(common, own) {
		return errors.New("git works on " + common + ", but this folder belongs to " + own + "; run git in the project's own folder, without --git-dir and --work-tree")
	}
	return nil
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
	if e.getenv("GIT_EDITOR") != ":" { // git sets ":" when no editor opens, and then stores comment lines too
		msg = hooks.CleanMessage(msg)
	}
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

// HookRefTx examines the prepared reference transaction: a protected branch is created or moved only with a token, or
// to a commit its remote confirms it has on that branch, and then only forward; it is never deleted; a tag is deleted
// only with a token.
func (e *Engine) HookRefTx(updates []hooks.RefUpdate) error {
	for _, u := range updates {
		if b := e.guardedBranch(u.Ref); b != "" {
			if err := e.guardMove(b, u); err != nil {
				return err
			}
			continue
		}
		if e.isTag(u.Ref) && u.Deleted() {
			if t := e.tokenFor(u.Ref); t != nil && (t.Old == "" || t.Old == u.Old || hooks.ZeroOid(u.Old)) {
				continue
			}
			if e.packing(u) {
				continue
			}
			name := u.Ref[len("refs/tags/"):]
			return core.M("AR-E0956", "{what}", "deleting the tag "+name, "{why}", "tags and archive/ tags are deleted only through an approved request",
				"{do}", "agentready request delete-tag "+name+" --reason \"…\"")
		}
	}
	return nil
}

// guardedBranch returns the protected branch that the ref names, or "". Where file names ignore case, refs/heads/Main
// is written to the file of refs/heads/main.
func (e *Engine) guardedBranch(ref string) string {
	const heads = "refs/heads/"
	if b, ok := strings.CutPrefix(ref, heads); ok && e.protected(b) {
		return b
	}
	if len(ref) <= len(heads) || !strings.EqualFold(ref[:len(heads)], heads) {
		return ""
	}
	for _, b := range e.protectedBranches() {
		if strings.EqualFold(ref[len(heads):], b) && e.ignoresCase() {
			return b
		}
	}
	return ""
}

func (e *Engine) isTag(ref string) bool {
	const tags = "refs/tags/"
	return strings.HasPrefix(ref, tags) || (len(ref) > len(tags) && strings.EqualFold(ref[:len(tags)], tags) && e.ignoresCase())
}

func (e *Engine) ignoresCase() bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return true
	}
	v, _ := e.Repo.Config("core.ignorecase")
	return v == "true"
}

// guardMove decides one update of the protected branch b.
func (e *Engine) guardMove(b string, u hooks.RefUpdate) error {
	if u.Deleted() {
		if e.packing(u) {
			return nil
		}
		return core.M("AR-E0956", "{what}", "deleting the protected branch "+b, "{why}", "a protected branch is never deleted",
			"{do}", "a human removes it from git.protected_branches first (a policy change) if it really must go")
	}
	// Where the branch is now: git passes a zero old value when the caller named none, which is no creation.
	cur, here, err := e.Work.RevParse("refs/heads/" + b)
	if err != nil {
		return err
	}
	if u.Old == u.New || (here && cur == u.New) { // rewritten in place (git reset --merge, git pack-refs): nothing moves
		return nil
	}
	if t := e.tokenFor("refs/heads/" + b); t != nil && (t.New == "" || t.New == u.New) && (t.Old == "" || t.Old == u.Old || u.Created()) {
		return nil
	}
	what := "moving the protected branch " + b
	forward := true
	if !here {
		what = "creating the protected branch " + b
	} else if forward, _ = e.Work.Genuine().IsAncestor(cur, u.New); !forward {
		what = "rewriting the protected branch " + b + " (not a fast-forward)"
	}
	why, do := "only 'agentready merge' moves "+b+", or a fast-forward to what "+e.Cfg.Git.Remote+" has; this also stops 'git commit --no-verify', resets and force moves",
		"undo the attempt; work on a feature branch and merge with 'agentready merge'"
	if forward {
		ok, d := e.vouched(b, u.New, false)
		switch {
		case ok:
			return nil
		case d != nil && d.Err != nil:
			return d.Err
		case d != nil:
			why = d.Text
			do = "run 'git fetch " + d.Remote + "' to put " + d.Remote + "/" + b + " right, and find out where the commit came from; work on a feature branch and merge with 'agentready merge'"
		}
	}
	return core.M("AR-E0956", "{what}", what+" to "+gitx.ShortOid(u.New), "{why}", why, "{do}", do)
}

// packing reports whether the deletion is git moving the ref from its own file into packed-refs ('git gc'): the ref
// then has the same value there, and packed-refs is not locked, which it is while a packed ref is deleted.
func (e *Engine) packing(u hooks.RefUpdate) bool {
	common, err := e.commonDir()
	if err != nil || hooks.ZeroOid(u.Old) || platform.Exists(filepath.Join(common, "packed-refs.lock")) {
		return false
	}
	b, err := os.ReadFile(filepath.Join(common, "packed-refs"))
	return err == nil && strings.Contains("\n"+strings.ReplaceAll(string(b), "\r\n", "\n"), "\n"+u.Old+" "+u.Ref+"\n")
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
			if ff, _ := e.Work.Genuine().IsAncestor(p.RemoteOid, p.LocalOid); !ff {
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
		if c, d := e.unaccounted(b, p, false); c != "" {
			if d != nil && d.Err != nil {
				return d.Err
			}
			why := "it is no engine merge, on no trusted remote's " + b + " and not within its protection base: it reached " + b + " while the hooks were not in force"
			if d != nil {
				why += "; " + d.Text
			}
			return core.M("AR-E0957", "{what}", "the commit "+gitx.ShortOid(c)+" on the protected branch "+b+" is not accounted for", "{why}", why,
				"{do}", "a human decides: move it to a feature branch and reset "+b+", or accept it by resolving an integrity escalation")
		}
	}
	return nil
}

// unaccounted returns the first first-parent commit of the pushed range that is not accounted for, or "", and why no
// remote vouches for it (nil when no tracking ref even hints at one). Commits are accounted for by the value the
// remote itself reports in a push, by the protection base, as engine merges, and by tips a trusted remote confirmed;
// a remote is asked when its tracking ref holds the commit and nothing else accounts for it. fetch is passed on to
// vouched.
func (e *Engine) unaccounted(branch string, p hooks.PushUpdate, fetch bool) (string, *doubt) {
	for i := 0; ; i++ {
		c := e.unexplained(branch, p)
		if c == "" {
			return "", nil
		}
		confirmed := false
		var first *doubt
		for _, remote := range e.hints(branch, c) {
			d := e.vouches(remote, branch, c, fetch)
			if confirmed = d == nil; confirmed {
				break // its tip explains this commit; a later one may be another remote's
			}
			if first == nil {
				first = d
			}
		}
		if !confirmed || i == maxRemoteTips {
			return c, first
		}
	}
}

// unexplained walks the first parents of the pushed commit and returns the oldest one that neither the remote's own
// value, the protection base, an engine merge nor a remembered tip explains, or "".
func (e *Engine) unexplained(branch string, p hooks.PushUpdate) string {
	args := []string{"rev-list", "--first-parent", "--ignore-missing", p.LocalOid}
	if !hooks.ZeroOid(p.RemoteOid) {
		args = append(args, "^"+p.RemoteOid)
	}
	if base := e.State.Protected[branch]; base != "" {
		args = append(args, "^"+base)
	}
	for _, tip := range e.remoteTips(branch) {
		args = append(args, "^"+tip)
	}
	if !e.hasCommit(p.LocalOid) {
		return p.LocalOid
	}
	out, err := e.Work.Genuine().Run(args...)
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
	e.lockSeconds = min(e.Cfg.Limits.LockWaitSeconds, 2)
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
