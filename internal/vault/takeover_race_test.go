package vault

import (
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"
)

// Several writers that find the same dead holder's lock at once must not all take it over: one gets the lock, the
// others wait for it like for any held lock.
func TestAStaleLockIsTakenOverByOneWriterOnly(t *testing.T) {
	host, _ := os.Hostname()
	stale, _ := json.Marshal(LockInfo{PID: 999999, Host: host, At: "2026-01-01T00:00:00.000Z", Command: "crashed"})
	for round := 0; round < 30; round++ {
		v := newVault(t)
		if err := os.WriteFile(v.Path("state", "lock"), stale, 0o644); err != nil {
			t.Fatal(err)
		}
		const writers = 8
		var wg sync.WaitGroup
		var mu sync.Mutex
		var held []*Lock
		start := make(chan struct{})
		for i := 0; i < writers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				l, err := v.Acquire("lock", "test", 300*time.Millisecond)
				if err == nil {
					mu.Lock()
					held = append(held, l)
					mu.Unlock()
				}
			}()
		}
		close(start)
		wg.Wait()
		if len(held) != 1 {
			t.Fatalf("round %d: %d writers hold the lock at once, want 1", round, len(held))
		}
		held[0].Release()
	}
}

// A stale lock is removed only while it still names the dead holder: a lock another process took since stays.
func TestRemoveStaleLockKeepsALockTakenSince(t *testing.T) {
	v := newVault(t)
	host, _ := os.Hostname()
	stale := LockInfo{PID: 999999, Host: host, At: "2026-01-01T00:00:00.000Z", Command: "merge"}
	fresh := LockInfo{PID: os.Getpid(), Host: host, At: "2026-01-01T00:05:00.000Z", Command: "merge"}
	write := func(l LockInfo) {
		b, _ := json.Marshal(l)
		if err := os.WriteFile(v.Path("state", "merge.lock"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(fresh)
	if err := v.RemoveStaleLock("merge.lock", stale); err != nil {
		t.Fatal(err)
	}
	if got, held := v.ReadLock("merge.lock"); !held || got != fresh {
		t.Fatalf("the lock taken since was removed: %+v %v", got, held)
	}
	write(stale)
	if err := v.RemoveStaleLock("merge.lock", stale); err != nil {
		t.Fatal(err)
	}
	if _, held := v.ReadLock("merge.lock"); held {
		t.Fatal("the dead holder's lock stays")
	}
}
