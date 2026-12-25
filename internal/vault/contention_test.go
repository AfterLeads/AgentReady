package vault

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/afterleads/agentready/internal/core"
)

// Windows refuses a file that another process is closing or deleting, for a moment; no other system does. These two
// stand in for its two refusals, so that what Acquire makes of them is checked everywhere, and not only on Windows
// (lock_windows_test.go provokes the real ones). The waits run on synctest's clock, which moves only while the test
// sleeps: they take no time, and a busy machine cannot make one end early.
var (
	errBusy   = errors.New("the file is being used by another process")
	errDenied = errors.New("access is denied")
)

// lockFiles replaces what Acquire asks of the lock file until the test ends. create and read get the number of the
// call, from 1, and return the refusal to give, or nil to let the real call through.
func lockFiles(t *testing.T, create, read func(call int) error) (creates *int) {
	t.Helper()
	oldCreate, oldRead, oldBusy, oldVanishing := createLock, readLock, lockBusy, lockVanishing
	t.Cleanup(func() { createLock, readLock, lockBusy, lockVanishing = oldCreate, oldRead, oldBusy, oldVanishing })
	c, r := 0, 0
	createLock = func(path string, data []byte) error {
		c++
		if err := create(c); err != nil {
			return err
		}
		return oldCreate(path, data)
	}
	readLock = func(path string) ([]byte, error) {
		r++
		if err := read(r); err != nil {
			return nil, err
		}
		return oldRead(path)
	}
	lockBusy = func(err error) bool { return errors.Is(err, errBusy) }
	lockVanishing = func(err error) bool { return errors.Is(err, errDenied) }
	return &c
}

// bubble runs a subtest on synctest's clock.
func bubble(t *testing.T, name string, test func(*testing.T)) {
	t.Helper()
	t.Run(name, func(t *testing.T) { synctest.Test(t, test) })
}

func never(int) error { return nil }

func until(n int, err error) func(int) error {
	return func(call int) error {
		if call < n {
			return err
		}
		return nil
	}
}

func holdLock(t *testing.T, v *Vault, command string) {
	t.Helper()
	host, _ := os.Hostname()
	b, _ := json.Marshal(LockInfo{PID: os.Getpid(), Host: host, At: "2026-01-01T00:00:00.000Z", Command: command})
	if err := os.WriteFile(v.Path("state", "lock"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAcquireWaitsForALockFileThatIsBusyForAMoment(t *testing.T) {
	for name, refusal := range map[string]error{"in use": errBusy, "being deleted": errDenied} {
		bubble(t, "opened while "+name, func(t *testing.T) {
			v := newVault(t)
			creates := lockFiles(t, until(3, refusal), never)
			l, err := v.Acquire("lock", "test", time.Minute)
			if err != nil {
				t.Fatalf("a refusal that passes is contention, not a failure: %v", err)
			}
			defer l.Release()
			if *creates != 3 {
				t.Fatalf("the lock was taken at try %d, want the first one that was not refused", *creates)
			}
			if got, held := v.ReadLock("lock"); !held || got.Command != "test" {
				t.Fatalf("the lock file names its holder: %+v %v", got, held)
			}
		})
		bubble(t, "read while "+name, func(t *testing.T) {
			v := newVault(t)
			holdLock(t, v, "someone else")
			// The holder's file cannot be read twice; before the third read its owner releases it.
			lockFiles(t, never, func(call int) error {
				if call == 3 {
					_ = os.Remove(v.Path("state", "lock"))
				}
				return until(3, refusal)(call)
			})
			l, err := v.Acquire("lock", "test", time.Minute)
			if err != nil {
				t.Fatalf("a holder that cannot be read for a moment is contention, not a failure: %v", err)
			}
			l.Release()
		})
	}
}

// A denied access that no deletion explains is the write failure it is: Acquire says so after its short wait, long
// before the lock wait ends, and names the refusal and not a holder it never read.
func TestAcquireReportsARefusalThatLasts(t *testing.T) {
	synctest.Test(t, acquireReportsARefusalThatLasts)
}

func acquireReportsARefusalThatLasts(t *testing.T) {
	v := newVault(t)
	creates := lockFiles(t, func(int) error { return errDenied }, never)
	_, err := v.Acquire("lock", "test", time.Minute)
	if code(err) != "AR-E0106" || !strings.Contains(core.As(err).Error(), errDenied.Error()) {
		t.Fatalf("a lasting denied access: %v, want AR-E0106 with the reason", err)
	}
	if *creates != pendingTries {
		t.Fatalf("gave up after %d tries, want %d", *creates, pendingTries)
	}
}

func TestAcquireThatEndsWhileRefusedNamesTheRefusal(t *testing.T) {
	synctest.Test(t, acquireThatEndsWhileRefusedNamesTheRefusal)
}

func acquireThatEndsWhileRefusedNamesTheRefusal(t *testing.T) {
	v := newVault(t)
	lockFiles(t, func(int) error { return errDenied }, never)
	if _, err := v.Acquire("lock", "test", 2*lockRetry); code(err) != "AR-E0106" {
		t.Fatalf("the wait ended while the file was refused: %v, want AR-E0106", err)
	}
}

// A refusal that ended does not count: what keeps the lock now is its holder.
func TestAcquireThatEndsWhileHeldNamesTheHolder(t *testing.T) {
	synctest.Test(t, acquireThatEndsWhileHeldNamesTheHolder)
}

func acquireThatEndsWhileHeldNamesTheHolder(t *testing.T) {
	v := newVault(t)
	holdLock(t, v, "someone else")
	lockFiles(t, until(2, errDenied), never)
	if _, err := v.Acquire("lock", "test", 3*lockRetry); code(err) != "AR-E0105" || !strings.Contains(core.As(err).Error(), "someone else") {
		t.Fatalf("a held lock: %v, want AR-E0105 with the holder", err)
	}
}

func TestAcquireReportsALockFileItCannotUse(t *testing.T) {
	v := newVault(t)
	if err := os.Mkdir(v.Path("state", "lock"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Acquire("lock", "test", time.Minute); code(err) != "AR-E0106" {
		t.Fatalf("a folder where the lock file belongs: %v, want AR-E0106", err)
	}
	if err := os.WriteFile(v.Path("blocked"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Acquire("../blocked/lock", "test", time.Minute); code(err) != "AR-E0106" {
		t.Fatalf("a file where the lock's folder belongs: %v, want AR-E0106", err)
	}
}
