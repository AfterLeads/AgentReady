package vault

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/AfterLeads/AgentReady/internal/platform"
)

// Discover resolves the vault of the project that contains start (AR-REQ-0108, AR-AC-01081): first
// through the git common directory — from a linked worktree it leads to the main worktree's vault —
// then by walking upward from start looking for the vault's marker. It returns the vault directory.
func Discover(start string) (string, error) {
	if v, err := vaultViaGit(start); err == nil {
		return v, nil
	}
	for dir := start; ; dir = filepath.Dir(dir) {
		if v := filepath.Join(dir, VaultDirName); isVault(v) {
			return v, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", &Error{Code: 3, ID: "AR-E3002", Op: "discover the vault",
				Msg: "no vault found: " + VaultDirName + " with AGENTREADY.md and its own repository does not exist in " + start + " or any parent"}
		}
	}
}

// vaultViaGit asks git for the common directory, whose parent is the main worktree; the vault of
// the project lives there (AR-REQ-0108).
func vaultViaGit(start string) (string, error) {
	out, err := platform.Run(start, nil, "git", "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	common := strings.TrimSpace(out)
	if common == "" {
		return "", os.ErrNotExist
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(start, common)
	}
	main := filepath.Dir(common)
	v := filepath.Join(main, VaultDirName)
	if isVault(v) {
		return v, nil
	}
	return "", os.ErrNotExist
}

// isVault reports whether dir is a vault: it exists, is its own repository and carries the
// canonical marker file AGENTREADY.md.
func isVault(dir string) bool {
	if fi, err := os.Stat(filepath.Join(dir, "AGENTREADY.md")); err != nil || fi.IsDir() {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// IsVault reports whether dir is a vault: it carries the marker file and a repository of its own.
func IsVault(dir string) bool { return isVault(dir) }
