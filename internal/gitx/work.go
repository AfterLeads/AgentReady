package gitx

import (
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

// Fetch updates the remote-tracking ref of one branch.
func (r Repo) Fetch(remote, branch string) error {
	_, err := r.Run("fetch", "--quiet", "--no-tags", remote, "refs/heads/"+branch+":refs/remotes/"+remote+"/"+branch)
	return Wrap(err)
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

// CheckRefName reports whether a branch name is valid for git.
func (r Repo) CheckRefName(branch string) bool {
	ok, err := r.Ok("check-ref-format", "--branch", branch)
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
