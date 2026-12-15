package vault

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
)

func newVault(t *testing.T) *Vault {
	dir := t.TempDir()
	v := &Vault{Root: dir, Dir: filepath.Join(dir, ".agentready"), Clock: core.SystemClock{}}
	if err := os.MkdirAll(v.Path("state"), 0o755); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestAR_AC_05081_ADeadHoldersLockIsTakenOverAndALiveOneIsAConflict(t *testing.T) {
	v := newVault(t)
	l, err := v.Acquire("lock", "test", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Acquire("lock", "second", 200*time.Millisecond); err == nil {
		t.Fatal("a second holder got the lock")
	} else if e := core.As(err); e.Code != "AR-E0105" || e.Category.ExitCode() != 7 {
		t.Fatalf("got %v", err)
	}
	l.Release()
	// A lock left by a process that no longer runs on this host is taken over.
	host, _ := os.Hostname()
	stale, _ := json.Marshal(LockInfo{PID: 999999, Host: host, At: "2026-01-01T00:00:00.000Z", Command: "crashed"})
	if err := os.WriteFile(v.Path("state", "lock"), stale, 0o644); err != nil {
		t.Fatal(err)
	}
	l, err = v.Acquire("lock", "test", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if l.TakeOver == nil || l.TakeOver.Command != "crashed" {
		t.Fatalf("takeover not reported: %+v", l.TakeOver)
	}
	l.Release()
}

func TestCountersAllocateAndReserve(t *testing.T) {
	v := newVault(t)
	a, err := v.Allocate(core.KindTASK)
	if err != nil || a != "AR-TASK-0001" {
		t.Fatalf("%s %v", a, err)
	}
	if err := v.Reserve([]string{"AR-TASK-0042", "not-an-id"}); err != nil {
		t.Fatal(err)
	}
	b, _ := v.Allocate(core.KindTASK)
	if b != "AR-TASK-0043" {
		t.Fatalf("after reserve: %s", b)
	}
}

func TestVersionChecks(t *testing.T) {
	v := newVault(t)
	if e := core.As(v.CheckVersion()); e == nil || e.Code != "AR-E0102" {
		t.Fatal("missing VERSION must be reported")
	}
	_ = v.Write("state/VERSION", []byte("9\n"))
	if e := core.As(v.CheckVersion()); e == nil || e.Code != "AR-E0103" {
		t.Fatal("newer vault must be refused")
	}
	_ = v.Write("state/VERSION", []byte("1\n"))
	if err := v.CheckVersion(); err != nil {
		t.Fatal(err)
	}
}
