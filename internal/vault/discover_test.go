package vault

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/platform"
)

// handBuiltVault lays out the minimum a discovery needs: a nested repository with the canonical
// marker files inside a real git repository. That repository carries an identity of its own and
// the fixture's git calls hide the developer's settings, so that a commit in it needs nothing from
// whoever runs the suite (AR-AC-00082).
func handBuiltVault(t *testing.T) string {
	t.Helper()
	proj := t.TempDir()
	if out, err := platform.Run(proj, hermeticGit, "git", "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("git init: %s", out)
	}
	ownIdentity(t, proj)
	v := filepath.Join(proj, VaultDirName)
	for _, d := range []string{"state", "state/events"} {
		if err := platform.MkdirAllUser(filepath.Join(v, d)); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"AGENTREADY.md", "config.yaml"} {
		if err := platform.AtomicWrite(filepath.Join(v, f), []byte("marker\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := platform.Run(v, hermeticGit, "git", "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("git init vault: %s", out)
	}
	return proj
}

// AR-AC-01081: from a linked worktree and from a nested subdirectory the engine resolves the vault
// of the main worktree. The vault is judged as a directory, not as a spelling: where the temporary
// directory lies behind a symbolic link (macOS: /var is /private/var), git records the main
// worktree under its real path, and that is the path the engine returns.
func TestAR_AC_01081_DiscoveryFromWorktreeAndSubdirectory(t *testing.T) {
	proj := handBuiltVault(t)
	vault := filepath.Join(proj, VaultDirName)

	// From a nested subdirectory of the main worktree.
	sub := filepath.Join(proj, "deep", "nested", "dir")
	if err := platform.MkdirAllUser(sub); err != nil {
		t.Fatal(err)
	}
	got, err := Discover(sub)
	if err != nil || !sameDir(got, vault) {
		t.Fatalf("from a subdirectory expected %s, got %s, %v", vault, got, err)
	}

	// From a linked worktree the engine resolves the main worktree's vault.
	if out, err := platform.Run(proj, hermeticGit, "git", "commit", "-q", "--allow-empty", "-m", "seed"); err != nil {
		t.Fatalf("seed commit: %s", out)
	}
	wt := filepath.Join(t.TempDir(), "linked")
	if out, err := platform.Run(proj, hermeticGit, "git", "worktree", "add", wt, "-b", "linked"); err != nil {
		t.Fatalf("worktree add: %s", out)
	}
	got, err = Discover(wt)
	if err != nil || !sameDir(got, vault) {
		t.Fatalf("from a linked worktree expected %s, got %s, %v", vault, got, err)
	}

	// Outside a repository there is nothing to resolve.
	got, err = Discover(t.TempDir())
	if err == nil || got != "" {
		t.Fatalf("outside a repository discovery must fail, got %s, %v", got, err)
	}
}

// sameDir reports whether two paths name the same directory, whatever the spelling: a symbolic
// link or a junction in the path, and on Windows the case of the letters, do not matter. The
// directory's own identity is compared; the paths are not resolved, because Windows does not let a
// path be resolved through a junction in its middle.
func sameDir(a, b string) bool {
	fa, err := os.Stat(a)
	if err != nil || !fa.IsDir() {
		return false
	}
	fb, err := os.Stat(b)
	return err == nil && fb.IsDir() && os.SameFile(fa, fb)
}

// assertLinkToSameDir checks what sameDir says of a link to the parent of the real directory: the
// path through the link and the real path are one directory, and another directory is another.
func assertLinkToSameDir(t *testing.T, link, real, other string) {
	t.Helper()
	through := filepath.Join(link, "vault")
	if !sameDir(through, real) {
		t.Fatalf("%s and %s must be the same directory", through, real)
	}
	if sameDir(through, other) {
		t.Fatalf("%s and %s are two directories", through, other)
	}
}

// linkedDirs lays out a real directory with a subdirectory and a second, different directory.
func linkedDirs(t *testing.T) (real, other, root string) {
	t.Helper()
	root = t.TempDir()
	real = filepath.Join(root, "real", "vault")
	other = filepath.Join(root, "other")
	for _, d := range []string{real, other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return real, other, root
}

// A path behind a symbolic link and the real path are the same directory; two directories are not.
// The test skips where the host withholds the right to make a link.
func TestSameDirSeesThroughASymbolicLink(t *testing.T) {
	real, other, root := linkedDirs(t)
	link := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Join(root, "real"), link); err != nil {
		t.Skipf("this host does not allow symbolic links: %v", err)
	}
	assertLinkToSameDir(t, link, real, other)
}

// The same through a junction, which is the link an unprivileged Windows host can make.
func TestSameDirSeesThroughAJunction(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junctions exist on Windows only")
	}
	real, other, root := linkedDirs(t)
	link := filepath.Join(root, "link")
	if out, err := platform.Run(root, nil, "cmd", "/c", "mklink", "/J", link, filepath.Join(root, "real")); err != nil {
		t.Skipf("this host does not allow junctions: %s %v", out, err)
	}
	assertLinkToSameDir(t, link, real, other)
}
