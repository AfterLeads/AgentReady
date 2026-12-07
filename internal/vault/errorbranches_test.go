package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/platform"
)

// staleLockFile writes the lock of a process that has exited on this host.
func staleLockFile(t *testing.T, root string) {
	t.Helper()
	stale := LockInfo{Pid: deadPid(t), Host: Hostname(), At: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := os.WriteFile(lockPath(root), marshalLock(stale), 0o600); err != nil {
		t.Fatal(err)
	}
}

// AR-AC-00084: a stale lock cannot be claimed while its claim path is taken; once the wait bound has
// passed the acquisition is refused with exit 7 and the lock is left as it was. The test takes the
// claim path itself, so the refusal does not depend on another taker arriving at the same moment.
func TestAR_AC_00084_AStaleLockWhoseClaimPathIsTakenIsRefused(t *testing.T) {
	root := newVaultDirs(t)
	staleLockFile(t, root)
	before, err := os.ReadFile(lockPath(root))
	if err != nil {
		t.Fatal(err)
	}
	claim := lockPath(root) + fmt.Sprintf(".taken-%d", os.Getpid())
	if err := os.Mkdir(claim, 0o700); err != nil {
		t.Fatal(err)
	}

	// One second of wait: the blocked claim is retried until the bound has passed. The refusal must
	// not come before the bound — one that gives up at the first failed claim has not waited.
	started := time.Now()
	handle, err := Acquire(root, 1)
	if elapsed := time.Since(started); elapsed < 900*time.Millisecond {
		t.Fatalf("the claim must be retried until the wait bound has passed; refused after %v", elapsed)
	}
	var vErr *Error
	if handle != nil || !errors.As(err, &vErr) || vErr.Code != core.ExitLockHeld {
		t.Fatalf("a stale lock that cannot be claimed must be refused with exit 7, got %v, %v", handle, err)
	}
	if !strings.Contains(err.Error(), "could not be claimed") {
		t.Fatalf("the refusal must say that the lock could not be claimed, got %q", err)
	}
	after, err := os.ReadFile(lockPath(root))
	if err != nil || string(after) != string(before) {
		t.Fatalf("the lock must be left as it was, %q %v", after, err)
	}
	if fi, err := os.Stat(claim); err != nil || !fi.IsDir() {
		t.Fatalf("the claim path must be left as it was, %v", err)
	}
}

// A lock path that is a directory cannot be read as a lock and is reported, not treated as absent.
func TestReadLockFailsWhenTheLockPathIsADirectory(t *testing.T) {
	root := newVaultDirs(t)
	if err := os.Mkdir(lockPath(root), 0o700); err != nil {
		t.Fatal(err)
	}
	info, err := ReadLock(root)
	if err == nil || info != nil {
		t.Fatalf("a directory at the lock path must be reported, got %v, %v", info, err)
	}
}

// In a repository without a vault discovery finds nothing through git and walks up from there.
func TestDiscoverInARepositoryWithoutAVaultWalksUpwardAndFails(t *testing.T) {
	proj := t.TempDir()
	if out, err := platform.Run(proj, hermeticGit, "git", "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("git init: %s", out)
	}
	sub := filepath.Join(proj, "a", "b")
	if err := platform.MkdirAllUser(sub); err != nil {
		t.Fatal(err)
	}
	got, err := Discover(sub)
	var vErr *Error
	if got != "" || !errors.As(err, &vErr) || vErr.Code != 3 {
		t.Fatalf("a repository without a vault must end in exit 3, got %q, %v", got, err)
	}
}

// A vault without a lock file has no holder and no error.
func TestReadLockOfAnUnlockedVaultIsNil(t *testing.T) {
	info, err := ReadLock(newVaultDirs(t))
	if err != nil || info != nil {
		t.Fatalf("without a lock file there is no holder, got %v, %v", info, err)
	}
}

// A takeover whose event cannot be recorded is reported: the day directory cannot be created, or
// the day's file cannot be read.
func TestATakeoverEventThatCannotBeRecordedIsReported(t *testing.T) {
	holder := &LockInfo{Pid: 4242, Host: "other-host", At: time.Now().UTC().Format(time.RFC3339Nano)}

	blocked := newVaultDirs(t)
	events := filepath.Join(blocked, "state", "events")
	if err := os.Remove(events); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(events, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := appendTakeoverEvent(blocked, holder, core.SystemRandom{}); err == nil {
		t.Fatal("a day directory that cannot be created must be reported")
	}

	unreadable := newVaultDirs(t)
	now := time.Now().UTC()
	day := filepath.Join(unreadable, "state", "events", now.Format("2006"), now.Format("01"), now.Format("02"))
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(day, now.Format("2006-01-02")+".jsonl"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := appendTakeoverEvent(unreadable, holder, core.SystemRandom{}); err == nil {
		t.Fatal("a day file that cannot be read must be reported")
	}
}

// Every group of the canonical layout reports a directory it cannot create.
func TestCreateReportsEveryBlockedDirectoryGroup(t *testing.T) {
	for _, blocked := range []string{
		filepath.Join("state", "events"),
		filepath.Join("memory", "components"),
		filepath.Join("specs", "requirements"),
		filepath.Join("records", "reviews"),
		filepath.Join("kit", "skills"),
	} {
		t.Run(blocked, func(t *testing.T) {
			proj := t.TempDir()
			file := filepath.Join(proj, VaultDirName, blocked)
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("not a directory"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := Create(proj, nil); err == nil {
				t.Fatalf("a file where %s must be a directory must fail the creation", blocked)
			}
		})
	}
}

// The exclude entry follows after a blank line, also after a file without a final newline.
func TestEnsureExcludeAppendsAfterAFileWithoutAFinalNewline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "exclude")
	if err := os.WriteFile(path, []byte("/vendor/"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ensureExclude(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "/vendor/\n\n/"+VaultDirName+"/\n" {
		t.Fatalf("the entry must follow after a blank line, got %q, %v", data, err)
	}
}
