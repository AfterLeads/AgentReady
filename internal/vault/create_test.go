package vault

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/platform"
)

// projectRepo prepares a real project repository (with its own .gitignore and identity) and returns
// its path plus the current content of .gitignore. The developer's git settings are hidden from
// every git call it makes, so that the repository is the same on every machine (AR-AC-00082).
func projectRepo(t *testing.T) (string, string) {
	t.Helper()
	proj := t.TempDir()
	if out, err := platform.Run(proj, hermeticGit, "git", "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("git init: %s", out)
	}
	gitignore := "# Go\n/bin/\n"
	if err := os.WriteFile(filepath.Join(proj, ".gitignore"), []byte(gitignore), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := platform.Run(proj, hermeticGit, "git", "config", "user.name", "Test Owner"); err != nil {
		t.Fatalf("git config: %s", out)
	}
	if out, err := platform.Run(proj, hermeticGit, "git", "config", "user.email", "owner@example.invalid"); err != nil {
		t.Fatalf("git config: %s", out)
	}
	if out, err := platform.Run(proj, hermeticGit, "git", "commit", "-q", "--allow-empty", "-m", "chore(repo): seed"); err != nil {
		t.Fatalf("seed commit: %s", out)
	}
	if out, err := platform.Run(proj, hermeticGit, "git", "add", ".gitignore"); err != nil {
		t.Fatalf("git add: %s", out)
	}
	if out, err := platform.Run(proj, hermeticGit, "git", "commit", "-q", "-m", "chore(repo): gitignore"); err != nil {
		t.Fatalf("gitignore commit: %s", out)
	}
	return proj, gitignore
}

// AR-AC-01011: creating the vault in a git repository yields a nested git repository at
// .agentready/, exactly one /.agentready/ line in .git/info/exclude, an unchanged .gitignore, and
// git status lists nothing under it.
func TestAR_AC_01011_CreationYieldsNestedRepositoryAndExclude(t *testing.T) {
	proj, gitignore := projectRepo(t)
	if err := Create(proj, nil); err != nil {
		t.Fatal(err)
	}
	vault := filepath.Join(proj, VaultDirName)
	if fi, err := os.Stat(filepath.Join(vault, ".git")); err != nil || !fi.IsDir() {
		t.Fatalf("the vault must be its own repository, %v", err)
	}
	exclude, err := os.ReadFile(filepath.Join(proj, ".git", "info", "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(exclude), "/"+VaultDirName+"/"); n != 1 {
		t.Fatalf("the exclude entry must appear exactly once, found %d in %q", n, string(exclude))
	}
	after, err := os.ReadFile(filepath.Join(proj, ".gitignore"))
	if err != nil || string(after) != gitignore {
		t.Fatalf(".gitignore must be unchanged: %q vs %q (%v)", string(after), gitignore, err)
	}
	if out, err := platform.Run(proj, []string{"GIT_CONFIG_GLOBAL=" + filepath.ToSlash(filepath.Join(t.TempDir(), "cfg"))}, "git", "status", "--porcelain", "--untracked-files=all"); err != nil || strings.TrimSpace(out) != "" {
		t.Fatalf("the project status must list nothing: %q (%v)", out, err)
	}
	// Creation is idempotent: a second run changes nothing and keeps the exclude entry single.
	if err := Create(proj, nil); err != nil {
		t.Fatalf("re-creation must succeed: %v", err)
	}
	exclude, _ = os.ReadFile(filepath.Join(proj, ".git", "info", "exclude"))
	if n := strings.Count(string(exclude), "/"+VaultDirName+"/"); n != 1 {
		t.Fatalf("after re-creation the exclude entry must still appear once, found %d", n)
	}
}

// AR-AC-01021: a new vault contains exactly the canonical top-level entries and nothing else.
func TestAR_AC_01021_NewVaultContainsExactlyCanonicalTopLevel(t *testing.T) {
	proj, _ := projectRepo(t)
	if err := Create(proj, nil); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(proj, VaultDirName))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, e := range entries {
		got[e.Name()] = true
	}
	delete(got, ".git") // the vault's own repository metadata, not a layout entry
	want := []string{".gitignore", "AGENTREADY.md", "config.yaml", "kit", "memory", "plans", "records", "specs", "state", "views"}
	if len(got) != len(want) {
		t.Fatalf("expected exactly %d top-level entries, got %d: %v", len(want), len(got), got)
	}
	for _, w := range want {
		if !got[w] {
			t.Fatalf("canonical entry %s is missing, got %v", w, got)
		}
	}
}

// AR-AC-01143: with no git identity configured, with commit signing enabled globally and with a
// global hooks path whose hooks fail, a vault commit still succeeds; it carries the fixed engine
// identity and no signature.
func TestAR_AC_01143_EngineCommitSurvivesHostileGitConfig(t *testing.T) {
	proj, _ := projectRepo(t)
	hooks := t.TempDir()
	if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(t.TempDir(), "gitconfig")
	cfg := "[commit]\n\tgpgsign = true\n\tgpgprogram = missing-program\n[core]\n\thooksPath = " +
		strings.ReplaceAll(filepath.ToSlash(hooks), "\\", "/") + "\n"
	if err := os.WriteFile(global, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{"GIT_CONFIG_GLOBAL=" + filepath.ToSlash(global), "GIT_CONFIG_NOSYSTEM=1"}
	if err := Create(proj, env); err != nil {
		t.Fatalf("the vault commit must not depend on the user's git configuration: %v", err)
	}
	vault := filepath.Join(proj, VaultDirName)
	out, err := platform.Run(vault, env, "git", "log", "-1", "--format=%an|%ae|%G?")
	if err != nil {
		t.Fatalf("the vault commit must exist: %s", out)
	}
	line := strings.TrimSpace(out)
	if line != brand.DisplayName()+"|"+brand.Email()+"|N" {
		t.Fatalf("the engine identity must hold and the commit must be unsigned, got %q", line)
	}
}

// AR-NFR-0009 / AR-AC-00091: vault operations work in paths with spaces and Unicode.
func TestAR_AC_00091_VaultOperationsInSpacedUnicodePaths(t *testing.T) {
	proj := filepath.Join(t.TempDir(), "my repo", "ünïcodé-☺")
	if err := platform.MkdirAllUser(proj); err != nil {
		t.Fatal(err)
	}
	if out, err := platform.Run(proj, nil, "git", "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("git init: %s", out)
	}
	if err := Create(proj, nil); err != nil {
		t.Fatal(err)
	}
	vault := filepath.Join(proj, VaultDirName)
	got, err := Discover(filepath.Join(proj, "sub", "dir"))
	if err != nil || got != vault {
		t.Fatalf("discovery must work in spaced unicode paths, got %s, %v", got, err)
	}
	handle, err := Acquire(vault, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Release()
	if err := platform.AtomicWriteText(filepath.Join(vault, "memory", "PROJECT.md"),
		[]byte("# Project\n\nFilled in a spaced unicode path.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CommitAll(vault, "chore(vault): second commit", nil); err != nil {
		t.Fatal(err)
	}
	if out, err := platform.Run(vault, nil, "git", "rev-list", "--count", "HEAD"); strings.TrimSpace(out) != "2" {
		t.Fatalf("expected two vault commits, got %q (%v)", out, err)
	}
}
