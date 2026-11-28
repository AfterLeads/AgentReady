package vault

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AfterLeads/AgentReady/internal/platform"
)

func TestErrorCarriesExitCode(t *testing.T) {
	err := &Error{Code: 7, Op: "op", Msg: "m"}
	if err.Error() != "op: m" || err.ExitCode() != 7 {
		t.Fatalf("unexpected error behaviour: %q %d", err.Error(), err.ExitCode())
	}
}

func TestStaleRules(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if stale(&LockInfo{Pid: os.Getpid(), Host: "other-host", At: now}, 30) {
		t.Fatal("a fresh foreign lock is not stale")
	}
	if !stale(&LockInfo{Pid: os.Getpid(), Host: "other-host",
		At: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)}, 30) {
		t.Fatal("an old foreign lock is stale")
	}
	if !stale(&LockInfo{Pid: os.Getpid(), Host: "other-host", At: "not-a-time"}, 30) {
		t.Fatal("an unreadable timestamp cannot be trusted as live")
	}
	if !stale(&LockInfo{Pid: deadPid(t), Host: Hostname(), At: now}, 30) {
		t.Fatal("a dead process on this host is stale")
	}
	if stale(&LockInfo{Pid: os.Getpid(), Host: Hostname(), At: now}, 30) {
		t.Fatal("this process is alive")
	}
}

func TestReleaseLeavesForeignAndMissingLocks(t *testing.T) {
	root := newVaultDirs(t)
	foreign := LockInfo{Pid: os.Getpid() + 4242, Host: Hostname(),
		At: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := platform.AtomicWrite(lockPath(root), marshalLock(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	(&LockHandle{root: root}).Release()
	if info, err := ReadLock(root); err != nil || info == nil || info.Pid != foreign.Pid {
		t.Fatalf("release must not remove a foreign lock, got %+v %v", info, err)
	}
	if err := os.Remove(lockPath(root)); err != nil {
		t.Fatal(err)
	}
	(&LockHandle{root: root}).Release() // no lock: must not panic and must not create anything
	if _, err := os.Stat(lockPath(root)); !os.IsNotExist(err) {
		t.Fatal("release without a lock must not create one")
	}
}

func TestAcquireFailsWhenStateIsNotADirectory(t *testing.T) {
	root := newVaultDirs(t)
	if err := os.RemoveAll(filepath.Join(root, "state")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "state"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(root, 1); err == nil {
		t.Fatal("a state path that cannot host the lock must fail")
	}
}

func TestTemplateReadFailure(t *testing.T) {
	if _, err := template("nonexistent.md"); err == nil {
		t.Fatal("an unknown template must be an error")
	}
}

func TestEnsureExcludeCreatesMissingFileAndRejectsBlockedPaths(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "info", "exclude")
	if err := ensureExclude(missing); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(missing)
	if n := strings.Count(string(data), "/.agentready/"); n != 1 {
		t.Fatalf("a fresh exclude must carry the entry once, got %q", string(data))
	}
	file := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ensureExclude(filepath.Join(file, "exclude")); err == nil {
		t.Fatal("a path that cannot host the exclude file must fail")
	}
}

func TestCreateFailsWhenTheStatePathIsBlocked(t *testing.T) {
	proj, _ := projectRepo(t)
	if err := platform.MkdirAllUser(filepath.Join(proj, VaultDirName)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, VaultDirName, "state"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Create(proj, nil); err == nil {
		t.Fatal("creation must fail when a canonical directory cannot be created")
	}
}

func TestCommitAllReportsGitFailures(t *testing.T) {
	empty := t.TempDir() // not a repository
	if err := CommitAll(empty, "chore(vault): x", nil); err == nil {
		t.Fatal("a vault commit outside a repository must fail")
	}
}

func TestEngineIdentityFromBrand(t *testing.T) {
	env := engineEnv()
	if len(env) != 4 {
		t.Fatalf("the engine identity sets four variables, got %v", env)
	}
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "AgentReady") || !strings.Contains(joined, "agentready@localhost") {
		t.Fatalf("the engine identity must come from internal/brand: %v", env)
	}
}

func TestDiscoverWalksUpwardWithoutGit(t *testing.T) {
	root := filepath.Join(t.TempDir(), "plain")
	vault := filepath.Join(root, "nested", "deeper", VaultDirName)
	for _, d := range []string{vault, vault + "/state", filepath.Join(root, "nested", "deeper", "sub")} {
		if err := platform.MkdirAllUser(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := platform.AtomicWrite(filepath.Join(vault, "AGENTREADY.md"), []byte("m\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := platform.Run(vault, nil, "git", "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("git init the plain vault: %s", out)
	}
	got, err := Discover(filepath.Join(root, "nested", "deeper", "sub"))
	if err != nil || got != vault {
		t.Fatalf("without git the upward walk must find the vault, got %s, %v", got, err)
	}
	// A directory named like the vault without the marker is not a vault.
	plain := filepath.Join(t.TempDir(), VaultDirName)
	if err := platform.MkdirAllUser(plain); err != nil {
		t.Fatal(err)
	}
	if _, err := Discover(plain); err == nil {
		t.Fatal("a dot directory without the marker must not be discovered")
	}
	_ = errors.Is // keep errors imported on all platforms
}
