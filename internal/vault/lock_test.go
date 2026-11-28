package vault

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AfterLeads/AgentReady/internal/platform"
)

// newVaultDirs prepares the state directories a vault lock needs; git is not involved here.
func newVaultDirs(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "proj", VaultDirName)
	if err := platform.MkdirAllUser(filepath.Join(root, "state", "events")); err != nil {
		t.Fatal(err)
	}
	return root
}

// deadPid returns the process id of a child that has already exited.
func deadPid(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", "exit")
	}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// eventLines returns every appended event line of the vault, oldest first.
func eventLines(t *testing.T, root string) []string {
	t.Helper()
	var lines []string
	eventsDir := filepath.Join(root, "state", "events")
	_ = filepath.WalkDir(eventsDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
			data, _ := os.ReadFile(p)
			lines = append(lines, strings.Split(strings.TrimSpace(string(data)), "\n")...)
		}
		return nil
	})
	return lines
}

func TestAcquireSurvivesAnUnreadableLock(t *testing.T) {
	// A corrupt lock (the engine killed between create and write) must yield exit 7 after the
	// bounded wait — never a panic, and never a dereference of an unreadable holder.
	root := newVaultDirs(t)
	if err := os.WriteFile(lockPath(root), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err := Acquire(root, 1)
	var lockErr *Error
	if err == nil || !errors.As(err, &lockErr) || lockErr.ExitCode() != 7 {
		t.Fatalf("an unreadable lock must be refused with exit 7, got %v", err)
	}
	if time.Since(start) < 900*time.Millisecond {
		t.Fatalf("the bounded wait must actually wait, waited %v", time.Since(start))
	}
	// The unreadable lock stays: nothing was guessed, and no false takeover was recorded.
	data, _ := os.ReadFile(lockPath(root))
	if string(data) != "not json" {
		t.Fatalf("the corrupt lock must be left untouched, got %q", string(data))
	}
}

// The release regression test: a lock that names this pid on ANOTHER host must survive a Release —
// deleting it would break mutual exclusion after a foreign takeover with a coincidental pid.
func TestReleaseNeverDeletesAnotherHostsLock(t *testing.T) {
	root := newVaultDirs(t)
	foreign := LockInfo{Pid: os.Getpid(), Host: "other-host",
		At: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := platform.AtomicWrite(lockPath(root), marshalLock(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	(&LockHandle{root: root}).Release()
	if info, err := ReadLock(root); err != nil || info == nil || info.Host != "other-host" {
		t.Fatalf("release must not delete another host's lock, got %+v %v", info, err)
	}
}

// A second takeover on the same day APPENDS: the first event must survive (the round-3 review
// caught a replace-over that silently lost it).
func TestSecondTakeoverSameDayAppends(t *testing.T) {
	root := newVaultDirs(t)
	for i := 0; i < 2; i++ {
		stale := LockInfo{Pid: deadPid(t), Host: Hostname(),
			At: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)}
		if err := platform.AtomicWrite(lockPath(root), marshalLock(stale), 0o600); err != nil {
			t.Fatal(err)
		}
		handle, err := Acquire(root, 1)
		if err != nil {
			t.Fatalf("takeover %d: %v", i+1, err)
		}
		handle.Release()
	}
	takeovers := 0
	for _, line := range eventLines(t, root) {
		if strings.Contains(line, "lock.takeover") {
			takeovers++
		}
	}
	if takeovers != 2 {
		t.Fatalf("two same-day takeovers must record two events, got %d: %v", takeovers, eventLines(t, root))
	}
}

// AR-AC-05081: a lock held by a dead process is taken over with an event; a live lock causes exit 7
// after the bounded wait.
func TestAR_AC_05081_StaleLockTakenOverLiveLockExitsSeven(t *testing.T) {
	root := newVaultDirs(t)

	// Stale: the lock names a process that no longer exists on this host.
	stale := LockInfo{Pid: deadPid(t), Host: Hostname(),
		At: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)}
	if err := platform.AtomicWrite(lockPath(root), marshalLock(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	before := eventLines(t, root)
	handle, err := Acquire(root, 1)
	if err != nil {
		t.Fatalf("a stale lock must be taken over, got %v", err)
	}
	after := eventLines(t, root)
	if len(after) != len(before)+1 || !strings.Contains(after[len(after)-1], "lock.takeover") {
		t.Fatalf("the takeover must append one lock.takeover event, got %v", after)
	}
	info, err := ReadLock(root)
	if err != nil || info.Pid != os.Getpid() {
		t.Fatalf("the lock must now name this process, got %+v %v", info, err)
	}
	handle.Release()
	if _, err := os.Stat(lockPath(root)); !os.IsNotExist(err) {
		t.Fatal("release must remove the lock file")
	}

	// Live: the lock names a different, running process — nobody may take it over. The ping trick
	// waits without a console (timeout.exe refuses one under go test).
	sleeper := exec.Command("cmd", "/c", "ping", "-n", "11", "127.0.0.1", ">", "NUL")
	if runtime.GOOS != "windows" {
		sleeper = exec.Command("sleep", "10")
	}
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = sleeper.Process.Kill()
		_, _ = sleeper.Process.Wait()
	})
	liveInfo := LockInfo{Pid: sleeper.Process.Pid, Host: Hostname(),
		At: time.Now().UTC().Format(time.RFC3339Nano)}
	if !platform.ProcessAlive(liveInfo.Pid) {
		t.Skipf("the sleeping child %d is not visible to the liveness probe", liveInfo.Pid)
	}
	if err := platform.AtomicWrite(lockPath(root), marshalLock(liveInfo), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = Acquire(root, 1)
	elapsed := time.Since(start)
	var lockErr *Error
	if err == nil || !errors.As(err, &lockErr) || lockErr.ExitCode() != 7 {
		t.Fatalf("a live lock must fail with exit code 7, got %v", err)
	}
	if elapsed < 900*time.Millisecond {
		t.Fatalf("the bounded wait must actually wait, waited %v", elapsed)
	}
}
