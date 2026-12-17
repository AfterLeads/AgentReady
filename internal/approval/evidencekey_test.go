package approval_test

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/approval"
)

func TestEvidenceKeyIsWrittenOutsideTheRepositoryAndReadBack(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	t.Setenv("AGENTREADY_HOME", home)
	if _, _, err := approval.LoadEvidenceKey([]string{repo}); err == nil || !strings.Contains(err.Error(), "no evidence key yet") {
		t.Fatalf("no key yet: %v", err)
	}
	k, err := approval.NewEvidenceKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := approval.WriteEvidenceKey(k, []string{home}); err == nil || !strings.Contains(err.Error(), "inside the repository") {
		t.Fatalf("a key inside a repository is refused: %v", err)
	}
	path, err := approval.WriteEvidenceKey(k, []string{repo})
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(home, approval.EvidenceKeyFile) {
		t.Fatalf("path %s", path)
	}
	got, _, err := approval.LoadEvidenceKey([]string{repo})
	if err != nil || !got.Equal(k) {
		t.Fatalf("read back: %v", err)
	}
	if _, _, err := approval.LoadEvidenceKey([]string{home}); err == nil {
		t.Fatal("a key inside a repository is not used")
	}
	pub, _ := k.Public().(ed25519.PublicKey)
	parsed, ok := approval.ParsePublic(approval.PublicPEM(pub))
	if !ok || !parsed.Equal(pub) {
		t.Fatal("the public key round-trips")
	}
	if id := approval.KeyID(pub); !strings.HasPrefix(id, "ed25519:") || len(id) != len("ed25519:")+16 {
		t.Fatalf("key id %s", id)
	}
	if _, ok := approval.ParsePublic([]byte("not a key")); ok {
		t.Fatal("garbage is not a public key")
	}
	if err := os.WriteFile(path, []byte("-----BEGIN OTHER-----\nAAAA\n-----END OTHER-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := approval.LoadEvidenceKey([]string{repo}); err == nil || !strings.Contains(err.Error(), "not an AgentReady Ed25519 private key") {
		t.Fatalf("another file is refused: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := approval.LoadEvidenceKey([]string{repo}); err == nil {
			t.Fatal("a key readable by others is refused")
		}
	}
}

func TestKeysNeedAUserFolder(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("the user folder comes from HOME only on Linux and the other Unix systems")
	}
	t.Setenv("AGENTREADY_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "")
	repo := t.TempDir()
	if _, err := approval.EvidenceKeyPath(); err == nil {
		t.Fatal("no user folder, no evidence key path")
	}
	k, err := approval.NewEvidenceKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := approval.WriteEvidenceKey(k, []string{repo}); err == nil {
		t.Fatal("an evidence key is not written without a user folder")
	}
	if _, _, err := approval.LoadEvidenceKey([]string{repo}); err == nil {
		t.Fatal("an evidence key is not read without a user folder")
	}
	if _, err := approval.KeyPath(); err == nil {
		t.Fatal("no user folder, no approval key path")
	}
	if _, _, err := approval.LoadKey([]string{repo}, true); err == nil {
		t.Fatal("an approval key is not made without a user folder")
	}
	if err := approval.WriteKey(make([]byte, 32)); err == nil {
		t.Fatal("an approval key is not written without a user folder")
	}
}

func TestAnEvidenceKeyPathThatIsAFolderIsRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENTREADY_HOME", home)
	if err := os.Mkdir(filepath.Join(home, approval.EvidenceKeyFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := approval.LoadEvidenceKey([]string{t.TempDir()}); err == nil {
		t.Fatal("a folder is not a key")
	}
}
