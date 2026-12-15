package gitx_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/testkit"
)

func TestVersionCompare(t *testing.T) {
	for _, c := range []struct {
		have, want string
		ok         bool
	}{{"2.43.0", "2.34.0", true}, {"2.34", "2.34.0", true}, {"2.9.1", "2.34.0", false}, {"3.0.0", "2.34.0", true}} {
		if gitx.VersionAtLeast(c.have, c.want) != c.ok {
			t.Errorf("%s >= %s", c.have, c.want)
		}
	}
	if v, err := gitx.CheckVersion(); err != nil || v == "" {
		t.Fatal(v, err)
	}
}

func TestAR_AC_09011_RepositoryStateIsDetected(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	if top, err := gitx.TopLevel(dir); err != nil || top != "" {
		t.Fatalf("not a repository: %q %v", top, err)
	}
	testkit.Git(t, dir, "init", "-q", "-b", "trunk")
	r := gitx.Repo{Dir: dir}
	if b, ok, err := r.DefaultBranch("origin"); err != nil || !ok || b != "trunk" {
		t.Fatalf("unborn: %q %v %v", b, ok, err)
	}
	if h, _ := r.Head(); h != "" {
		t.Fatal("head before the first commit")
	}
	tree, err := r.Run("mktree")
	if err != nil || tree == "" {
		t.Fatalf("empty tree %q %v", tree, err)
	}
	root, err := r.CommitTree(tree, nil, "root\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.UpdateRef("refs/heads/trunk", root, "", "test"); err != nil {
		t.Fatal(err)
	}
	if empty, err := r.TreeEmpty(root); err != nil || !empty {
		t.Fatalf("tree of the root commit: empty=%v %v", empty, err)
	}
	if err := r.UpdateRef("refs/heads/trunk", root, "", "test"); err == nil {
		t.Fatal("update-ref must refuse when the ref already exists")
	} else if !strings.Contains(gitx.Wrap(err).Error(), "git") {
		t.Fatal(err)
	}
	testkit.WriteFile(t, dir, "a.txt", "a")
	st, err := r.Status(nil)
	if err != nil || len(st) != 1 || st[0].Path != "a.txt" || st[0].XY != "??" {
		t.Fatalf("status %+v %v", st, err)
	}
	if st, _ := r.Status(func(p string) bool { return p == "a.txt" }); len(st) != 0 {
		t.Fatal("skip ignored")
	}
	testkit.Git(t, dir, "add", "a.txt")
	testkit.Git(t, dir, "commit", "-q", "-m", "a")
	head, _ := r.Head()
	if ok, _ := r.IsAncestor(root, head); !ok {
		t.Fatal("root must be an ancestor of head")
	}
	if files, _ := r.LsFiles(); len(files) != 1 || files[0] != "a.txt" {
		t.Fatalf("ls-files %v", files)
	}
	testkit.Git(t, dir, "branch", "main")
	testkit.Git(t, dir, "checkout", "-q", "--detach")
	if b, ok, _ := r.DefaultBranch("origin"); !ok || b != "main" {
		t.Fatalf("detached with main present: %q", b)
	}
	if b, _ := r.Branch(); b != "" {
		t.Fatal("detached head has no branch")
	}
	refs, _ := r.Refs("refs/heads/")
	if len(refs) != 2 {
		t.Fatalf("refs %v", refs)
	}
	if _, ok, _ := r.RevParse("refs/heads/nope"); ok {
		t.Fatal("missing ref resolved")
	}
	if v, _ := r.Config("user.name"); v != "Test User" {
		t.Fatalf("config %q", v)
	}
	if gitx.ShortOid(head) != head[:7] || gitx.ShortOid("ab") != "ab" {
		t.Fatal("short oid")
	}
	if cd, err := r.CommonDir(); err != nil || !strings.HasSuffix(cd, ".git") {
		t.Fatal(cd, err)
	}
}

func TestTreeEmptyInSHA256Repository(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	testkit.Git(t, dir, "init", "-q", "--object-format=sha256", "-b", "main")
	r := gitx.Repo{Dir: dir}
	tree, err := r.Run("mktree")
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) != 64 {
		t.Fatalf("expected a SHA-256 tree id, got %q", tree)
	}
	root, err := r.CommitTree(tree, nil, "root\n")
	if err != nil {
		t.Fatal(err)
	}
	if empty, err := r.TreeEmpty(root); err != nil || !empty {
		t.Fatalf("empty=%v %v", empty, err)
	}
}

func TestAR_AC_04051_WIPSnapshotLeavesIndexTreeAndBranchUntouched(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	testkit.Git(t, dir, "init", "-q", "-b", "main")
	testkit.WriteFile(t, dir, "tracked.txt", "one\n")
	testkit.WriteFile(t, dir, ".gitignore", ".agentready/\nignored.log\n")
	testkit.Git(t, dir, "add", "-A")
	testkit.Git(t, dir, "commit", "-q", "-m", "chore: start")
	// The snapshot must not depend on a configured identity.
	testkit.Git(t, dir, "config", "--global", "--unset", "user.name")
	testkit.Git(t, dir, "config", "--global", "--unset", "user.email")
	testkit.WriteFile(t, dir, "tracked.txt", "two\n")
	testkit.WriteFile(t, dir, "staged.txt", "staged\n")
	testkit.Git(t, dir, "add", "staged.txt")
	testkit.WriteFile(t, dir, "untracked.txt", "new\n")
	testkit.WriteFile(t, dir, "ignored.log", "noise\n")
	testkit.WriteFile(t, dir, ".agentready/state.json", "{}\n")
	before := snapshotState(t, dir)
	r := gitx.Repo{Dir: dir}
	commit, err := r.WIPSnapshot(filepath.Join(t.TempDir(), "index"), "refs/agentready/wip/test/1", "agentready: checkpoint", []string{".agentready"})
	if err != nil {
		t.Fatal(err)
	}
	if after := snapshotState(t, dir); after != before {
		t.Fatalf("the user's index, tree or branch changed:\nbefore %s\nafter  %s", before, after)
	}
	files := testkit.Git(t, dir, "ls-tree", "-r", "--name-only", commit)
	for _, want := range []string{"tracked.txt", "staged.txt", "untracked.txt"} {
		if !strings.Contains(files, want) {
			t.Fatalf("snapshot misses %s: %s", want, files)
		}
	}
	if strings.Contains(files, "ignored.log") || strings.Contains(files, ".agentready") {
		t.Fatalf("ignored files and the vault stay out: %s", files)
	}
	if got := testkit.Git(t, dir, "show", commit+":tracked.txt"); got != "two" {
		t.Fatalf("snapshot holds the working tree: %q", got)
	}
	if ref := testkit.Git(t, dir, "rev-parse", "refs/agentready/wip/test/1"); ref != commit {
		t.Fatalf("ref %s, commit %s", ref, commit)
	}
	if who := testkit.Git(t, dir, "log", "-1", "--format=%an <%ae>|%cn <%ce>", commit); !strings.Contains(who, brand.EngineName) || strings.Contains(who, "Test User") {
		t.Fatalf("engine identity: %s", who)
	}
}

// snapshotState is the index, working tree and branch of a repository, for byte comparison.
func snapshotState(t *testing.T, dir string) string {
	t.Helper()
	idx, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(idx)
	return hex.EncodeToString(sum[:]) + " " + testkit.Git(t, dir, "status", "--porcelain=v2", "--branch", "--untracked-files=all", "--ignored") +
		" " + testkit.Git(t, dir, "rev-parse", "HEAD") + " " + testkit.Git(t, dir, "symbolic-ref", "HEAD")
}

// A git hook in a linked worktree exports GIT_DIR and an absolute GIT_INDEX_FILE. A git command the engine runs in
// another repository, or in another worktree, must not use them; one in the hook's own worktree keeps them, so that a
// pre-commit hook still sees the index of 'git commit -a'.
func TestHookVariablesStayWithTheirWorktree(t *testing.T) {
	testkit.Isolate(t)
	main := t.TempDir()
	testkit.Git(t, main, "init", "-q", "-b", "main")
	testkit.Git(t, main, "commit", "-q", "--allow-empty", "-m", "root")
	other := t.TempDir()
	testkit.Git(t, other, "init", "-q", "-b", "main")
	wt := filepath.Join(t.TempDir(), "wt")
	testkit.Git(t, main, "worktree", "add", "-q", "-b", "side", wt)
	gitDir := strings.TrimSpace(testkit.Git(t, wt, "rev-parse", "--path-format=absolute", "--git-dir"))
	t.Setenv("GIT_DIR", gitDir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(gitDir, "index"))
	for name, c := range map[string]struct {
		dir, want string
	}{"another repository": {other, "main"}, "the main worktree": {main, "main"}, "the hook's worktree": {wt, "side"}} {
		got, err := gitx.Repo{Dir: c.dir}.Branch()
		if err != nil || got != c.want {
			t.Errorf("%s: branch %q %v, want %q", name, got, err, c.want)
		}
	}
	// The other repository's index stays its own.
	if err := os.WriteFile(filepath.Join(other, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (gitx.Repo{Dir: other}).Run("add", "a.txt"); err != nil {
		t.Fatal(err)
	}
	if out, _ := (gitx.Repo{Dir: wt}).Run("diff", "--cached", "--name-only"); out != "" {
		t.Fatalf("the worktree's index was written: %q", out)
	}
}

func TestAR_AC_09012_TheDefaultBranchIsResolvedInTheDocumentedOrder(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	testkit.Git(t, dir, "init", "-q", "-b", "work")
	testkit.WriteFile(t, dir, "a.txt", "a")
	testkit.Git(t, dir, "add", "a.txt")
	testkit.Git(t, dir, "commit", "-q", "-m", "a")
	r := gitx.Repo{Dir: dir}
	want := func(step, branch string) {
		t.Helper()
		if b, ok, err := r.DefaultBranch("origin"); err != nil || !ok || b != branch {
			t.Fatalf("%s: %q %v %v, want %q", step, b, ok, err, branch)
		}
	}
	want("only the checked-out branch", "work")
	testkit.Git(t, dir, "branch", "master")
	want("master before the checked-out branch", "master")
	testkit.Git(t, dir, "branch", "main")
	want("main before master", "main")
	testkit.Git(t, dir, "config", "init.defaultBranch", "trunk")
	want("init.defaultBranch is skipped while that branch does not exist", "main")
	testkit.Git(t, dir, "branch", "trunk")
	want("init.defaultBranch once it exists", "trunk")
	head := strings.TrimSpace(testkit.Git(t, dir, "rev-parse", "HEAD"))
	testkit.Git(t, dir, "update-ref", "refs/remotes/origin/release", head)
	testkit.Git(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/release")
	want("the remote head first", "release")
	// A detached head with none of the named branches cannot be resolved.
	testkit.Git(t, dir, "symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	testkit.Git(t, dir, "checkout", "-q", "--detach")
	for _, b := range []string{"work", "master", "main", "trunk"} {
		testkit.Git(t, dir, "branch", "-q", "-D", b)
	}
	if b, ok, err := r.DefaultBranch("origin"); err != nil || ok {
		t.Fatalf("detached with no candidate: %q %v %v", b, ok, err)
	}
}
