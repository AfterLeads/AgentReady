package gitx

import (
	"bytes"
	"runtime"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/platform"
)

// engineIdentity makes git attribute a commit to the engine, whatever the user configured.
var engineIdentity = []string{
	"GIT_AUTHOR_NAME=" + brand.EngineName, "GIT_AUTHOR_EMAIL=" + brand.EngineEmail,
	"GIT_COMMITTER_NAME=" + brand.EngineName, "GIT_COMMITTER_EMAIL=" + brand.EngineEmail,
}

// HasRemote reports whether a remote of that name is configured.
func (r Repo) HasRemote(name string) bool {
	if name == "" {
		return false
	}
	out, err := r.Run("remote")
	if err != nil {
		return false
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) == name {
			return true
		}
	}
	return false
}

// Fetch updates the remote-tracking ref of one branch, whatever it was before: it shows what the remote has.
func (r Repo) Fetch(remote, branch string) error {
	_, err := r.Run("fetch", "--quiet", "--no-tags", remote, "+refs/heads/"+branch+":refs/remotes/"+remote+"/"+branch)
	return Wrap(err)
}

// RemoteHasBranch reports whether the remote has the branch. A branch made here and never pushed, like a phase's
// integration branch, is not there yet.
func (r Repo) RemoteHasBranch(remote, branch string) (bool, error) {
	out, err := r.Run("ls-remote", "--heads", remote, "refs/heads/"+branch)
	if err != nil {
		return false, Wrap(err)
	}
	return strings.TrimSpace(out) != "", nil
}

// FastForward moves a local branch to target when that is a fast-forward. When the branch is checked out in this
// working tree the merge runs there (--ff-only), otherwise only the ref moves. It reports whether anything moved and
// refuses a diverged branch.
func (r Repo) FastForward(branch, target string) (bool, error) {
	cur, ok, err := r.RevParse("refs/heads/" + branch)
	if err != nil || !ok {
		return false, err
	}
	tgt, ok, err := r.RevParse(target)
	if err != nil || !ok || tgt == cur {
		return false, err
	}
	if anc, err := r.IsAncestor(tgt, cur); err != nil || anc {
		return false, err // the local branch is ahead or equal: nothing to bring in
	}
	if anc, err := r.IsAncestor(cur, tgt); err != nil {
		return false, err
	} else if !anc {
		return false, &Error{Args: []string{"merge", "--ff-only", target}, Code: 1, Stderr: branch + " and " + target + " have diverged"}
	}
	if here, _ := r.Branch(); here == branch {
		_, err = r.Run("merge", "--ff-only", "--quiet", target)
		return err == nil, Wrap(err)
	}
	return true, r.UpdateRef("refs/heads/"+branch, tgt, cur, "agentready: fast-forward "+branch)
}

// SwitchNew creates branch at start and checks it out.
func (r Repo) SwitchNew(branch, start string) error {
	_, err := r.Run("switch", "--quiet", "--no-track", "-c", branch, start)
	return Wrap(err)
}

// WorktreeAdd creates branch at start in a new linked working tree at path.
func (r Repo) WorktreeAdd(path, branch, start string) error {
	_, err := r.Run("worktree", "add", "--quiet", "--no-track", "-b", branch, path, start)
	return Wrap(err)
}

// WorktreeAddDetached checks commit out, detached, in a new linked working tree at path (an empty or missing
// directory).
func (r Repo) WorktreeAddDetached(path, commit string) error {
	_, err := r.Run("worktree", "add", "--quiet", "--detach", path, commit)
	return Wrap(err)
}

// WorktreeDiscard removes the linked working tree at path, with any change in it, and prunes its record.
func (r Repo) WorktreeDiscard(path string) error {
	_, err := r.Run("worktree", "remove", "--force", path)
	if _, perr := r.Run("worktree", "prune"); err == nil {
		err = perr
	}
	return Wrap(err)
}

// CheckRefName reports whether a branch name is valid for git. --branch alone would also accept a name such as
// "@{-1}", which it expands to the branch checked out before; the name is checked as written under refs/heads/ too.
func (r Repo) CheckRefName(branch string) bool {
	if ok, err := r.Ok("check-ref-format", "--branch", branch); err != nil || !ok {
		return false
	}
	ok, err := r.Ok("check-ref-format", "refs/heads/"+branch)
	return err == nil && ok
}

// WorkTree writes the tree of the working tree — tracked and untracked, non-ignored files — with a temporary index,
// so that the user's index is untouched, and returns the head and that tree. exclude lists pathspecs left out (the
// vault). The temporary index file is removed afterwards.
func (r Repo) WorkTree(indexFile string, exclude []string) (head, tree string, err error) {
	defer func() { _ = platform.Remove(indexFile) }()
	tmp := Repo{Dir: r.Dir, Extra: append(append([]string{}, r.Extra...), "GIT_INDEX_FILE="+indexFile)}
	if head, err = r.Head(); err != nil {
		return "", "", err
	}
	if head != "" {
		_, err = tmp.Run("read-tree", head)
	} else {
		_, err = tmp.Run("read-tree", "--empty")
	}
	if err != nil {
		return "", "", Wrap(err)
	}
	args := []string{"-c", "core.autocrlf=false", "add", "-A", "--", "."}
	refused, err := r.refusedUntracked()
	if err != nil {
		return "", "", err
	}
	for _, p := range refused {
		args = append(args, ":(exclude,literal)"+p)
	}
	for _, x := range exclude {
		// git refuses an exclude pathspec that names an ignored path ("The following paths are ignored"); an ignored
		// path is left out by add -A anyway.
		if _, err := r.Run("check-ignore", "-q", "--", x); err == nil {
			continue
		}
		args = append(args, ":(exclude)"+x)
	}
	if _, err := tmp.Run(args...); err != nil {
		return "", "", Wrap(err)
	}
	tree, err = tmp.Run("write-tree")
	return head, tree, Wrap(err)
}

// refusesName reports whether git on this system refuses to put a path in an index. Git for Windows refuses names
// Windows cannot hold (core.protectNTFS, on by default there), and 'add -A' then fails as a whole; elsewhere git
// takes any name.
var refusesName = func() func(string) bool {
	if runtime.GOOS == "windows" {
		return windowsRefuses
	}
	return func(string) bool { return false }
}()

// refusedUntracked lists the untracked, non-ignored files git would refuse to index here, so that a snapshot of the
// working tree leaves them out instead of failing; the repository checks still read and report them.
func (r Repo) refusedUntracked() ([]string, error) {
	out, err := r.RunBytes(nil, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, Wrap(err)
	}
	var refused []string
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) > 0 && refusesName(string(p)) {
			refused = append(refused, string(p))
		}
	}
	return refused, nil
}

// windowsRefuses follows git for Windows' rule for a valid path: no part may be a device name (with or without an
// extension), end in a dot or a space, or hold a character Windows does not allow.
func windowsRefuses(path string) bool {
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." {
			continue
		}
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") ||
			strings.ContainsAny(part, `<>:"|?*\`) || strings.IndexFunc(part, func(c rune) bool { return c < 32 }) >= 0 {
			return true
		}
		base := strings.ToLower(part)
		if i := strings.IndexByte(base, '.'); i >= 0 {
			base = base[:i]
		}
		if windowsDevices[strings.TrimRight(base, " ")] {
			return true
		}
	}
	return false
}

var windowsDevices = func() map[string]bool {
	m := map[string]bool{"con": true, "prn": true, "aux": true, "nul": true, "conin$": true, "conout$": true}
	for i := 1; i <= 9; i++ {
		m["com"+strconv.Itoa(i)], m["lpt"+strconv.Itoa(i)] = true, true
	}
	return m
}()

// TreeOf returns the tree of a commit.
func (r Repo) TreeOf(rev string) (string, error) {
	out, err := r.Run("rev-parse", "--verify", "--quiet", rev+"^{tree}")
	return out, Wrap(err)
}

// WIPSnapshot commits the working tree (WorkTree) on top of the head into ref, with the engine identity, so that the
// user's index, working tree and branch are untouched.
func (r Repo) WIPSnapshot(indexFile, ref, message string, exclude []string) (string, error) {
	head, tree, err := r.WorkTree(indexFile, exclude)
	if err != nil {
		return "", err
	}
	ct := []string{"-c", "commit.gpgsign=false", "commit-tree", tree}
	if head != "" {
		ct = append(ct, "-p", head)
	}
	id := Repo{Dir: r.Dir, Extra: append(append([]string{}, r.Extra...), engineIdentity...)}
	out, err := id.RunBytes([]byte(message), ct...)
	if err != nil {
		return "", Wrap(err)
	}
	commit := strings.TrimSpace(string(out))
	if err := r.UpdateRef(ref, commit, "", "agentready: checkpoint"); err != nil {
		return "", err
	}
	return commit, nil
}

// HashObject returns the blob id a file would have, without writing it.
func (r Repo) HashObject(path string) (string, error) {
	out, err := r.Run("hash-object", "--", path)
	return out, Wrap(err)
}

// AddNote writes message as the note of commit under ref, replacing an earlier one, with the engine identity.
func (r Repo) AddNote(ref, commit, message string) error {
	id := Repo{Dir: r.Dir, Extra: append(append([]string{}, r.Extra...), engineIdentity...)}
	_, err := id.RunBytes([]byte(message), "notes", "--ref="+ref, "add", "-f", "-F", "-", commit)
	return Wrap(err)
}
