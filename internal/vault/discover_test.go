package vault

import (
	"path/filepath"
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
// of the main worktree.
func TestAR_AC_01081_DiscoveryFromWorktreeAndSubdirectory(t *testing.T) {
	proj := handBuiltVault(t)
	vault := filepath.Join(proj, VaultDirName)

	// From a nested subdirectory of the main worktree.
	sub := filepath.Join(proj, "deep", "nested", "dir")
	if err := platform.MkdirAllUser(sub); err != nil {
		t.Fatal(err)
	}
	got, err := Discover(sub)
	if err != nil || got != vault {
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
	if err != nil || got != vault {
		t.Fatalf("from a linked worktree expected %s, got %s, %v", vault, got, err)
	}

	// Outside a repository there is nothing to resolve.
	got, err = Discover(t.TempDir())
	if err == nil || got != "" {
		t.Fatalf("outside a repository discovery must fail, got %s, %v", got, err)
	}
}
