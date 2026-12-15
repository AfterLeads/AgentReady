package vault

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
)

func TestMigrationEdges(t *testing.T) {
	bare := newVault(t)
	if _, _, err := bare.MigrateTo(2, nil, time.Now()); code(err) != "AR-E0102" {
		t.Fatalf("a vault without a format version: %v", err)
	}
	v := repoVault(t)
	failing := []Migration{{From: 1, Name: "split the state", Apply: func(*Vault) error { return errors.New("disk full") }}}
	backup, done, err := v.MigrateTo(2, failing, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	if code(err) != "AR-E0121" || len(done) != 0 || !strings.HasPrefix(backup, "backup/format-1-") || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("a failing step: %q %v %v", backup, done, err)
	}
	if n, err := v.Version(); err != nil || n != 1 {
		t.Fatalf("a failed step changed the format version: %d %v", n, err)
	}
}

func TestBundleIntoAMissingDirectoryFails(t *testing.T) {
	v := repoVault(t)
	target := filepath.Join(t.TempDir(), "no", "such", "dir", "vault.bundle")
	if err := v.Bundle(target); err == nil {
		t.Fatal("a bundle was written into a missing directory")
	}
}

func TestWritesOutsideARepositoryOrLayoutFail(t *testing.T) {
	v := newVault(t)
	if err := v.Write("state/plain", []byte("a file")); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Acquire("plain/lock", "test", 0); code(err) != "AR-E0106" {
		t.Fatalf("a lock under a regular file: %v", err)
	}
	if err := v.Write("state/counters.json", []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Allocate(core.KindTASK); err == nil {
		t.Fatal("a broken counter file was used")
	}
	outside := &Vault{Root: t.TempDir(), Dir: filepath.Join(t.TempDir(), "x"), Clock: core.SystemClock{}}
	if _, err := outside.Commit("nothing"); err == nil {
		t.Fatal("a commit outside any repository succeeded")
	}
	if err := outside.Tag("t", ""); err == nil {
		t.Fatal("a tag outside any repository succeeded")
	}
}

func TestHistoryOutsideARepositoryAndABundleWithoutTheVaultBranch(t *testing.T) {
	outside := &Vault{Root: t.TempDir(), Dir: t.TempDir(), Clock: core.SystemClock{}}
	if _, err := outside.Tags(); err == nil {
		t.Error("tags outside any repository")
	}
	if _, err := outside.Uncommitted(); err == nil {
		t.Error("status outside any repository")
	}
	v := repoVault(t)
	if _, err := v.Repo().Run("branch", "-m", "main", "other"); err != nil {
		t.Skipf("renaming the branch: %v", err)
	}
	bundle := filepath.Join(t.TempDir(), "other.bundle")
	if _, err := v.Repo().Run("bundle", "create", "-q", bundle, "--all"); err != nil {
		t.Fatal(err)
	}
	if err := VerifyBundle(bundle, v.Dir); code(err) != "AR-E0114" || !strings.Contains(err.Error(), "refs/heads/main") {
		t.Fatalf("a bundle without the vault branch: %v", err)
	}
}
