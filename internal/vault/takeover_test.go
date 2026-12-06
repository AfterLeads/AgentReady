package vault

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/platform"
)

// holdFirstVerdict makes the first verdict on a holder wait until release is closed; every later
// verdict is the real one.
func holdFirstVerdict(t *testing.T) (held <-chan struct{}, release chan<- struct{}) {
	t.Helper()
	var mu sync.Mutex
	verdicts := 0
	heldC, releaseC := make(chan struct{}), make(chan struct{})
	prev := processAlive
	processAlive = func(pid int) bool {
		mu.Lock()
		first := verdicts == 0
		verdicts++
		mu.Unlock()
		if first {
			close(heldC)
			<-releaseC
		}
		return platform.ProcessAlive(pid)
	}
	t.Cleanup(func() { processAlive = prev })
	return heldC, releaseC
}

// judgeEveryHolderDead makes the verdict on every holder "dead", whatever the truth: the worst
// verdict a taker can be given, for as long as the test lasts.
func judgeEveryHolderDead(t *testing.T) {
	t.Helper()
	prev := processAlive
	processAlive = func(int) bool { return false }
	t.Cleanup(func() { processAlive = prev })
}

// AR-AC-05083: takers of one stale lock never displace a live holder. The verdict of the second
// taker on the stale record comes back after the first has taken the record over and holds the lock
// again. The late taker must find the lock changed or protected: it claims nothing, records no
// event, and is refused with exit 7 once its wait has passed.
func TestAR_AC_05083_ALateVerdictClaimsNoLiveLock(t *testing.T) {
	root := newVaultDirs(t)
	staleLockFile(t, root)
	held, release := holdFirstVerdict(t)

	late := make(chan error, 1)
	go func() {
		handle, err := Acquire(root, 1)
		if handle != nil {
			handle.Release()
		}
		late <- err
	}()
	<-held // the late taker is judging the stale record

	// Meanwhile the other taker judges the same record, takes it over and holds the lock.
	handle, err := Acquire(root, 2)
	if err != nil {
		t.Fatalf("the first taker must take the stale lock over: %v", err)
	}
	defer handle.Release()
	record, err := os.ReadFile(lockPath(root))
	if err != nil {
		t.Fatal(err)
	}
	events := len(eventLines(t, root))

	close(release) // the late verdict returns: stale
	err = <-late

	var vErr *Error
	if !errors.As(err, &vErr) || vErr.Code != 7 || !strings.Contains(err.Error(), "held by pid") {
		t.Fatalf("a taker whose verdict comes back late must be refused with exit 7, got %v", err)
	}
	after, err := os.ReadFile(lockPath(root))
	if err != nil || string(after) != string(record) {
		t.Fatalf("the holder's lock must be left in place, %q %v", after, err)
	}
	if n := len(eventLines(t, root)); n != events {
		t.Fatalf("no second takeover may be recorded: %d events before, %d after", events, n)
	}
}

// AR-AC-05083, from the other side: the verdict does not decide, the operating system does. Every
// holder is judged dead here, and still nobody takes the lock of a live holder: the system refuses
// the claim of a record that a holder keeps open (Windows) or keeps under its file lock (Linux and
// macOS), whatever a taker believes and however long it is stopped on the way.
func TestAR_AC_05083_AWrongVerdictTakesNoHeldLock(t *testing.T) {
	root := newVaultDirs(t)
	judgeEveryHolderDead(t)

	holder, err := Acquire(root, 1)
	if err != nil {
		t.Fatalf("the first taker must get the lock: %v", err)
	}
	defer holder.Release()
	record, err := os.ReadFile(lockPath(root))
	if err != nil {
		t.Fatal(err)
	}

	started := time.Now()
	second, err := Acquire(root, 1)
	if elapsed := time.Since(started); elapsed < 900*time.Millisecond {
		t.Fatalf("the second taker must wait out its bound; refused after %v", elapsed)
	}
	var vErr *Error
	if second != nil || !errors.As(err, &vErr) || vErr.Code != core.ExitLockHeld {
		t.Fatalf("a lock a live holder protects must never be taken, whatever the verdict says: got %v, %v", second, err)
	}
	if after, err := os.ReadFile(lockPath(root)); err != nil || string(after) != string(record) {
		t.Fatalf("the holder's lock must be left in place, %q %v", after, err)
	}
	if lines := eventLines(t, root); len(lines) != 0 {
		t.Fatalf("no takeover may be recorded, got %v", lines)
	}
}

// A claim of a lock a live holder protects is refused by the operating system and reported as
// held: the record stays where it is and nothing is recorded.
func TestAClaimOfAHeldLockIsRefusedByTheSystem(t *testing.T) {
	root := newVaultDirs(t)
	holder, err := Acquire(root, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	record, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := claimStale(root, record, core.SystemRandom{})
	if outcome != claimHeld || err != nil {
		t.Fatalf("a held lock must be reported as held, got %v, %v", outcome, err)
	}
	if info, err := ReadLock(root); err != nil || info == nil || *info != *record {
		t.Fatalf("the held record must be left as it is, %+v %v", info, err)
	}
	if lines := eventLines(t, root); len(lines) != 0 {
		t.Fatalf("nothing was claimed, so no event may be recorded, got %v", lines)
	}
}

// A record that changed under the verdict is left alone: it is not the one the taker judged.
func TestARecordThatChangedUnderTheVerdictIsLeftAlone(t *testing.T) {
	root := newVaultDirs(t)
	staleLockFile(t, root)
	judged, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	newer := LockInfo{Pid: deadPid(t), Host: Hostname(), At: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := os.WriteFile(lockPath(root), marshalLock(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	outcome, err := claimStale(root, judged, core.SystemRandom{})
	if outcome != claimChanged || err != nil {
		t.Fatalf("a record that changed under the verdict is left alone, got %v, %v", outcome, err)
	}
	if data, _ := os.ReadFile(lockPath(root)); string(data) != string(marshalLock(newer)) {
		t.Fatalf("the new record must be left as it is, %q", data)
	}
	if lines := eventLines(t, root); len(lines) != 0 {
		t.Fatalf("nothing was claimed, so no event may be recorded, got %v", lines)
	}
}

// changeLockUnderEveryVerdict replaces the lock record with another stale one whenever a verdict is
// asked for, so that every verdict is void: the record it judged is gone before it is claimed.
func changeLockUnderEveryVerdict(t *testing.T, root string) {
	t.Helper()
	prev := processAlive
	base := deadPid(t)
	records := 0
	processAlive = func(int) bool {
		records++
		next := LockInfo{Pid: base + records, Host: Hostname(), At: time.Now().UTC().Format(time.RFC3339Nano)}
		if err := os.WriteFile(lockPath(root), marshalLock(next), 0o600); err != nil {
			t.Fatal(err)
		}
		return false
	}
	t.Cleanup(func() { processAlive = prev })
}

// A verdict that is void every time — the record changes under each one — makes the taker wait no
// longer than the bound: like any taker of a live lock it is refused with exit 7 after it, and the
// refusal names the holder found last.
func TestATakerWhoseVerdictIsVoidEveryTimeIsRefusedAtTheBound(t *testing.T) {
	root := newVaultDirs(t)
	staleLockFile(t, root)
	changeLockUnderEveryVerdict(t, root)

	started := time.Now()
	handle, err := Acquire(root, 1)
	if elapsed := time.Since(started); elapsed < 900*time.Millisecond {
		t.Fatalf("a taker whose verdict is void every time must wait out its bound; refused after %v", elapsed)
	}
	var vErr *Error
	if handle != nil || !errors.As(err, &vErr) || vErr.Code != core.ExitLockHeld || !strings.Contains(err.Error(), "held by pid") {
		t.Fatalf("a taker whose verdict is void every time must be refused with exit 7 after the bound, got %v, %v", handle, err)
	}
	if lines := eventLines(t, root); len(lines) != 0 {
		t.Fatalf("no takeover may be recorded, got %v", lines)
	}
}

// A claim whose path is taken fails and leaves the lock as it is.
func TestAClaimWhosePathIsTakenFails(t *testing.T) {
	root := newVaultDirs(t)
	staleLockFile(t, root)
	before, err := os.ReadFile(lockPath(root))
	if err != nil {
		t.Fatal(err)
	}
	judged, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(claimPath(root), 0o700); err != nil {
		t.Fatal(err)
	}
	outcome, err := claimStale(root, judged, core.SystemRandom{})
	if outcome != claimFailed || err != nil {
		t.Fatalf("a claim whose path is taken fails, got %v, %v", outcome, err)
	}
	if after, _ := os.ReadFile(lockPath(root)); string(after) != string(before) {
		t.Fatalf("the lock must be left as it was, %q", after)
	}
}

// A claimed record whose takeover cannot be recorded is reported, and the claim is removed.
func TestAClaimedRecordWhoseTakeoverCannotBeRecordedIsReported(t *testing.T) {
	root := newVaultDirs(t)
	staleLockFile(t, root)
	judged, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	events := filepath.Join(root, "state", "events")
	if err := os.Remove(events); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(events, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	outcome, err := claimStale(root, judged, core.SystemRandom{})
	if outcome != claimFailed || err == nil {
		t.Fatalf("a takeover that cannot be recorded must be reported, got %v, %v", outcome, err)
	}
	if _, err := os.Stat(claimPath(root)); !os.IsNotExist(err) {
		t.Fatalf("the claim must be removed, %v", err)
	}
}

// TestTakeoverFaultChild is the child of the kill test: one taker of a stale lock, killed at the
// fault point the environment names. It runs only as a child process.
func TestTakeoverFaultChild(t *testing.T) {
	if os.Getenv("AR_TAKEOVER_FAULT_TEST") != "1" {
		t.Skip("child process only")
	}
	handle, err := Acquire(os.Getenv("AR_TAKEOVER_FAULT_ROOT"), 10)
	if err != nil {
		fmt.Fprintln(os.Stderr, "acquire:", err)
		os.Exit(3)
	}
	handle.Release()
	os.Exit(0)
}

// runTakeoverChild runs one taker of the stale lock in root as a child process and lets it die at
// the fault point.
func runTakeoverChild(t *testing.T, root, point string) error {
	t.Helper()
	exe := os.Args[0]
	if runtime.GOOS == "windows" && !strings.HasSuffix(exe, ".exe") {
		exe += ".exe"
	}
	cmd := exec.Command(exe, "-test.run", "^TestTakeoverFaultChild$")
	cmd.Env = append(os.Environ(), "AR_TAKEOVER_FAULT_TEST=1", "AR_TAKEOVER_FAULT_ROOT="+root,
		platform.FaultEnv+"="+point)
	return cmd.Run()
}

// A taker can be killed at its claim, before and after the record is moved aside (02 §5: a fault
// point before and after every durable write, and the claim moves the record). Whatever the killed
// taker left behind does not block the next one.
func TestATakerKilledAtItsClaimDoesNotBlockTheNextOne(t *testing.T) {
	for _, left := range []struct {
		point   string
		claimed bool
	}{
		{"vault.lock.claim.before", false},
		{"vault.lock.claim.after", true},
	} {
		t.Run(left.point, func(t *testing.T) {
			root := newVaultDirs(t)
			staleLockFile(t, root)
			before, err := os.ReadFile(lockPath(root))
			if err != nil {
				t.Fatal(err)
			}
			err = runTakeoverChild(t, root, left.point)
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 9 {
				t.Fatalf("the taker must die at %s (exit 9), got %v", left.point, err)
			}
			_, statErr := os.Stat(lockPath(root))
			if left.claimed {
				// The record was moved aside and its takeover not recorded: the claim is left.
				if !os.IsNotExist(statErr) {
					t.Fatalf("a taker killed after its claim must have left the lock path free, %v", statErr)
				}
				claims, _ := filepath.Glob(filepath.Join(root, "state", "lock.taken-*"))
				if len(claims) != 1 {
					t.Fatalf("the killed taker's claim must be left where it is, got %v", claims)
				}
				if data, _ := os.ReadFile(claims[0]); string(data) != string(before) {
					t.Fatalf("the claim must hold the displaced record, %q", data)
				}
			} else if after, _ := os.ReadFile(lockPath(root)); string(after) != string(before) {
				t.Fatalf("a taker killed before its claim must leave the lock as it was, %q", after)
			}

			// The next taker succeeds: by a takeover, or by a plain create.
			handle, err := Acquire(root, 10)
			if err != nil {
				t.Fatalf("the next taker must get the lock after a kill at %s: %v", left.point, err)
			}
			defer handle.Release()
			want := 1
			if left.claimed {
				want = 0
			}
			if lines := eventLines(t, root); len(lines) != want {
				t.Fatalf("%d takeovers must be recorded after a kill at %s, got %v", want, left.point, lines)
			}
		})
	}
}

// The vault's ignore list names the lock and the claim file a takeover leaves behind when its
// process dies in between, so that neither shows as a change in the vault.
func TestTheVaultIgnoresTheClaimFileOfATakeover(t *testing.T) {
	data, err := template("gitignore")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"state/lock\n", "state/lock.taken-*\n", "state/merge.lock\n"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("the vault's ignore list must name %q, got:\n%s", want, data)
		}
	}
}
