package vault

import (
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
)

// TestAcquireWaitsWhileAnotherProcessHasTheLockFileOpen: on Windows a process that releases the lock holds the file
// open with delete access for a moment, and a scanner may open a new file without sharing it; an open meanwhile
// fails with a sharing violation. That is contention: Acquire waits and takes the lock once the file is free, as it
// does for a held lock, and never takes it while the file is there.
func TestAcquireWaitsWhileAnotherProcessHasTheLockFileOpen(t *testing.T) {
	v := newVault(t)
	path := v.Path("state", "lock")
	if err := os.WriteFile(path, []byte(`{"pid":1,"host":"elsewhere"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// Share nothing, as a deletion in progress shares nothing that Go's opens ask for.
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.DELETE, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan time.Time, 1)
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = windows.CloseHandle(h)
		released <- time.Now()
		_ = os.Remove(path)
	}()
	l, err := v.Acquire("lock", "test", 5*time.Second)
	if err != nil {
		t.Fatalf("a lock file held open for a moment is contention, not a failure: %v", err)
	}
	defer l.Release()
	if got := time.Now(); got.Before(<-released) {
		t.Fatal("the lock was taken while the file was still held")
	}
	if b, err := os.ReadFile(path); err != nil || len(b) == 0 {
		t.Fatalf("the lock file is ours now: %v", err)
	}
}

// pendingDelete marks path for deletion through a handle kept open, as a process does while it deletes the file:
// until the handle closes, Windows refuses every open of the file with a denied access.
func pendingDelete(t *testing.T, path string) windows.Handle {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	del := byte(1)
	if err := windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &del, 1); err != nil {
		_ = windows.CloseHandle(h)
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); !platform.MaybePendingDelete(err) {
		_ = windows.CloseHandle(h)
		t.Fatalf("an open of a file being deleted: %v, want a denied access", err)
	}
	return h
}

// TestAcquireWaitsWhileTheLockFileIsBeingDeleted: an open of a file another process is deleting is refused with a
// denied access until the deletion finishes. Acquire waits for it and takes the lock once the file is gone.
func TestAcquireWaitsWhileTheLockFileIsBeingDeleted(t *testing.T) {
	v := newVault(t)
	path := v.Path("state", "lock")
	if err := os.WriteFile(path, []byte(`{"pid":1,"host":"elsewhere"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := pendingDelete(t, path)
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = windows.CloseHandle(h)
	}()
	l, err := v.Acquire("lock", "test", 5*time.Second)
	if err != nil {
		t.Fatalf("a lock file being deleted is contention, not a failure: %v", err)
	}
	l.Release()
}

// TestAcquireReportsADeniedAccessThatLasts: a denied access that outlasts any deletion is the write failure it may
// be: Acquire stops with AR-E0106 after its short wait for a deletion, long before the lock wait ends.
func TestAcquireReportsADeniedAccessThatLasts(t *testing.T) {
	v := newVault(t)
	path := v.Path("state", "lock")
	if err := os.WriteFile(path, []byte(`{"pid":1,"host":"elsewhere"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := pendingDelete(t, path)
	defer func() { _ = windows.CloseHandle(h) }()
	start := time.Now()
	_, err := v.Acquire("lock", "test", 20*time.Second)
	if c := core.As(err); c == nil || c.Code != "AR-E0106" {
		t.Fatalf("a lasting denied access: %v, want AR-E0106", err)
	}
	want := pendingTries * lockRetry
	if d := time.Since(start); d < want/2 || d > want+5*time.Second {
		t.Fatalf("stopped after %v, want about %v", d, want)
	}
}

func TestBusyIsASharingOrLockViolation(t *testing.T) {
	if !platform.Busy(&os.PathError{Op: "open", Path: "x", Err: windows.ERROR_SHARING_VIOLATION}) ||
		!platform.Busy(&os.PathError{Op: "open", Path: "x", Err: windows.ERROR_LOCK_VIOLATION}) {
		t.Fatal("a sharing or lock violation is contention")
	}
	if platform.Busy(&os.PathError{Op: "open", Path: "x", Err: windows.ERROR_ACCESS_DENIED}) || platform.Busy(os.ErrExist) {
		t.Fatal("a denied access or an existing file is not")
	}
	if !platform.MaybePendingDelete(&os.PathError{Op: "open", Path: "x", Err: windows.ERROR_ACCESS_DENIED}) ||
		platform.MaybePendingDelete(os.ErrExist) {
		t.Fatal("only a denied access may be a deletion in progress")
	}
}
