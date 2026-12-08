package vault

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/core"
)

// A vault error stands for a failure of the engine with the same exit code and the same code of
// the catalog: the command line reads both through it, and no vault failure arrives there nameless.
func TestAVaultErrorUnwrapsToTheFailureOfTheEngine(t *testing.T) {
	for _, err := range []*Error{
		{Code: 3, ID: "AR-E3002", Op: "discover the vault", Msg: "no vault found"},
		{Code: core.ExitLockHeld, ID: "AR-E7002", Op: "acquire the vault lock", Msg: "held"},
	} {
		var e *core.Error
		if !errors.As(error(err), &e) {
			t.Fatalf("%v must be found as a failure of the engine", err)
		}
		if e.Code != err.Code || e.ID != err.ID || e.Op != err.Op || e.Msg != err.Msg || e.Error() != err.Error() {
			t.Fatalf("the failure keeps the exit code, the code, the operation and the message, got %+v", e)
		}
	}
}

// A vault is known by its marker file and the repository of its own: what Create makes is one, and
// a plain folder is none.
func TestIsVaultKnowsAVaultFromAPlainFolder(t *testing.T) {
	project := t.TempDir()
	if IsVault(filepath.Join(project, VaultDirName)) {
		t.Fatal("a project without a vault has none")
	}
	if err := Create(project, hermeticGit); err != nil {
		t.Fatal(err)
	}
	if !IsVault(filepath.Join(project, VaultDirName)) || IsVault(project) {
		t.Fatal("the vault Create makes is a vault, and the folder around it is not")
	}
	// Without its repository, or without its marker, the folder is no vault any more.
	if err := os.RemoveAll(filepath.Join(project, VaultDirName, ".git")); err != nil {
		t.Fatal(err)
	}
	if IsVault(filepath.Join(project, VaultDirName)) {
		t.Fatal("a folder without a repository of its own is no vault")
	}
	if err := Create(project, hermeticGit); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(project, VaultDirName, "AGENTREADY.md")); err != nil {
		t.Fatal(err)
	}
	if IsVault(filepath.Join(project, VaultDirName)) {
		t.Fatal("a folder without the marker file is no vault")
	}
}
