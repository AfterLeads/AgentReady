package vault

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

// AR-AC-05083: takers of one stale lock never displace a live holder. The verdict of the second
// taker on the stale record comes back after the first has taken the record over and holds the lock
// again. The late taker must find the lock changed: it claims nothing, records no event, and is
// refused with exit 7 once its wait has passed.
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

// While another taker holds the ticket, a taker claims nothing and touches neither the lock nor the
// other one's ticket. A ticket one second old is held: only age breaks a ticket.
func TestATicketHeldByAnotherTakerIsWaitedFor(t *testing.T) {
	root := newVaultDirs(t)
	staleLockFile(t, root)
	before, err := os.ReadFile(lockPath(root))
	if err != nil {
		t.Fatal(err)
	}
	fresh := time.Now().Add(-time.Second) // half the limit: held
	if err := os.WriteFile(ticketPath(root), []byte("another"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(ticketPath(root), fresh, fresh); err != nil {
		t.Fatal(err)
	}
	holder, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := claimStale(root, holder, core.SystemRandom{})
	if outcome != claimBusy || err != nil {
		t.Fatalf("a ticket held by another taker is waited for, got %v, %v", outcome, err)
	}
	after, _ := os.ReadFile(lockPath(root))
	ticket, _ := os.ReadFile(ticketPath(root))
	if string(after) != string(before) || string(ticket) != "another" {
		t.Fatalf("neither the lock nor the other taker's ticket may be touched, %q %q", after, ticket)
	}
	if lines := eventLines(t, root); len(lines) != 0 {
		t.Fatalf("nothing was claimed, so no event may be recorded, got %v", lines)
	}
}

// A ticket held for longer than ticketStaleAfter belongs to a taker that is gone. The next taker
// removes it by its age, without asking any process, and does not take the ticket in the same
// attempt: the one after that takes it.
func TestATicketOfAGoneTakerIsRemovedByItsAge(t *testing.T) {
	root := newVaultDirs(t)
	gone := time.Now().Add(-3 * time.Second) // past the limit of two seconds
	if err := os.WriteFile(ticketPath(root), []byte("gone"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(ticketPath(root), gone, gone); err != nil {
		t.Fatal(err)
	}
	if token := takeTicket(root, core.SystemRandom{}); token != "" {
		t.Fatalf("an old ticket is removed, not replaced in the same attempt, got %q", token)
	}
	if _, err := os.Stat(ticketPath(root)); !os.IsNotExist(err) {
		t.Fatalf("the old ticket must be removed, %v", err)
	}
	token := takeTicket(root, core.SystemRandom{})
	if token == "" {
		t.Fatal("the next attempt must take the ticket")
	}
	if data, err := os.ReadFile(ticketPath(root)); err != nil || string(data) != token {
		t.Fatalf("the ticket must hold the taker's token, %q %v", data, err)
	}
	if !ticketHeld(root, token) || ticketHeld(root, "another") || ticketHeld(newVaultDirs(t), token) {
		t.Fatal("only the taker whose token the ticket holds is holding it")
	}
	releaseTicket(root)
	if ticketHeld(root, token) {
		t.Fatal("a released ticket is held by nobody")
	}
}

// A ticket left behind does not block the stale lock for good: the acquisition waits for the next
// tick and then takes the lock over.
func TestATicketLeftBehindDoesNotBlockTheTakeover(t *testing.T) {
	root := newVaultDirs(t)
	staleLockFile(t, root)
	gone := time.Now().Add(-3 * time.Second) // past the limit of two seconds
	if err := os.WriteFile(ticketPath(root), []byte("gone"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(ticketPath(root), gone, gone); err != nil {
		t.Fatal(err)
	}
	handle, err := Acquire(root, 3)
	if err != nil {
		t.Fatalf("a ticket of a gone taker must not block the takeover: %v", err)
	}
	defer handle.Release()
	if _, err := os.Stat(ticketPath(root)); !os.IsNotExist(err) {
		t.Fatalf("the ticket must be released after the takeover, %v", err)
	}
	if lines := eventLines(t, root); len(lines) != 1 {
		t.Fatalf("the takeover must record one event, got %v", lines)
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

var ticketTokenPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// A taker can be killed at its ticket, before and after the write (02 §5: a point before and after
// every durable write). Whatever the killed taker leaves behind does not block the next one.
func TestATakerKilledAtItsTicketDoesNotBlockTheNextOne(t *testing.T) {
	for _, left := range []struct {
		point  string
		ticket bool
	}{
		{"vault.lock.taking.before", false},
		{"vault.lock.taking.after", true},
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
			if after, _ := os.ReadFile(lockPath(root)); string(after) != string(before) {
				t.Fatalf("the stale lock must be left as it was, %q", after)
			}
			data, err := os.ReadFile(ticketPath(root))
			if left.ticket {
				if err != nil || !ticketTokenPattern.MatchString(string(data)) {
					t.Fatalf("a taker killed after the write must leave its ticket, %q %v", data, err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatalf("a taker killed before the write must leave no ticket, %q %v", data, err)
			}

			// The next taker succeeds: at once, or once the ticket left behind has grown old.
			handle, err := Acquire(root, 10)
			if err != nil {
				t.Fatalf("the next taker must take the stale lock over after a kill at %s: %v", left.point, err)
			}
			defer handle.Release()
			if _, err := os.Stat(ticketPath(root)); !os.IsNotExist(err) {
				t.Fatalf("no ticket may be left, %v", err)
			}
			if lines := eventLines(t, root); len(lines) != 1 {
				t.Fatalf("only the next taker's takeover may be recorded, got %v", lines)
			}
		})
	}
}

// A taker that was paused while it held the ticket, so long that the next one broke the ticket and
// took its own, claims nothing when it resumes — although the lock is still the record it judged.
func TestABrokenTicketClaimsNothing(t *testing.T) {
	root := newVaultDirs(t)
	staleLockFile(t, root)
	holder, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	token := takeTicket(root, core.SystemRandom{})
	if token == "" {
		t.Fatal("the taker must get the ticket")
	}
	if err := os.WriteFile(ticketPath(root), []byte("another"), 0o600); err != nil {
		t.Fatal(err)
	}
	if outcome := claimUnderTicket(root, holder, token); outcome != claimLost {
		t.Fatalf("a broken ticket claims nothing, got %v", outcome)
	}
	if info, err := ReadLock(root); err != nil || info == nil || *info != *holder {
		t.Fatalf("the lock must be left as it is, %+v %v", info, err)
	}
	if ticket, _ := os.ReadFile(ticketPath(root)); string(ticket) != "another" {
		t.Fatalf("the other taker's ticket must stay, %q", ticket)
	}
	if lines := eventLines(t, root); len(lines) != 0 {
		t.Fatalf("nothing was claimed, so no event may be recorded, got %v", lines)
	}
}

// A taker whose verdict came back after another had claimed the record finds a new lock under the
// ticket and leaves it alone: it is not the record the taker judged.
func TestALockThatChangedUnderTheVerdictIsLeftAlone(t *testing.T) {
	root := newVaultDirs(t)
	staleLockFile(t, root)
	holder, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	token := takeTicket(root, core.SystemRandom{})
	if token == "" {
		t.Fatal("the taker must get the ticket")
	}
	newer := LockInfo{Pid: deadPid(t), Host: Hostname(), At: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := os.WriteFile(lockPath(root), marshalLock(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	if outcome := claimUnderTicket(root, holder, token); outcome != claimLost {
		t.Fatalf("a lock that changed under the verdict is left alone, got %v", outcome)
	}
	if data, _ := os.ReadFile(lockPath(root)); string(data) != string(marshalLock(newer)) {
		t.Fatalf("the new lock must be left as it is, %q", data)
	}
	if lines := eventLines(t, root); len(lines) != 0 {
		t.Fatalf("nothing was claimed, so no event may be recorded, got %v", lines)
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
	holder, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	token := takeTicket(root, core.SystemRandom{})
	if token == "" {
		t.Fatal("the taker must get the ticket")
	}
	claim := lockPath(root) + fmt.Sprintf(".taken-%d", os.Getpid())
	if err := os.Mkdir(claim, 0o700); err != nil {
		t.Fatal(err)
	}
	if outcome := claimUnderTicket(root, holder, token); outcome != claimFailed {
		t.Fatalf("a claim whose path is taken fails, got %v", outcome)
	}
	if after, _ := os.ReadFile(lockPath(root)); string(after) != string(before) {
		t.Fatalf("the lock must be left as it was, %q", after)
	}
}

// A ticket that cannot be taken does not wait for ever: the acquisition keeps retrying until the
// wait bound has passed and is then refused with exit 7, the lock left as it was. The test blocks
// the ticket's path itself, so the refusal depends on no other taker.
func TestAStaleLockWhoseTicketCannotBeTakenIsRefused(t *testing.T) {
	root := newVaultDirs(t)
	staleLockFile(t, root)
	before, err := os.ReadFile(lockPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(ticketPath(root), 0o700); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	handle, err := Acquire(root, 1)
	if elapsed := time.Since(started); elapsed < 900*time.Millisecond {
		t.Fatalf("the ticket must be retried until the wait bound has passed; refused after %v", elapsed)
	}
	var vErr *Error
	if handle != nil || !errors.As(err, &vErr) || vErr.Code != core.ExitLockHeld {
		t.Fatalf("a stale lock whose ticket cannot be taken must be refused with exit 7, got %v, %v", handle, err)
	}
	if !strings.Contains(err.Error(), "could not be claimed") {
		t.Fatalf("the refusal must say that the lock could not be claimed, got %q", err)
	}
	if after, _ := os.ReadFile(lockPath(root)); string(after) != string(before) {
		t.Fatalf("the lock must be left as it was, %q", after)
	}
	if lines := eventLines(t, root); len(lines) != 0 {
		t.Fatalf("no takeover may be recorded, got %v", lines)
	}
}

// A claimed record whose takeover cannot be recorded is reported, and the claim is removed.
func TestAClaimedRecordWhoseTakeoverCannotBeRecordedIsReported(t *testing.T) {
	root := newVaultDirs(t)
	staleLockFile(t, root)
	holder, err := ReadLock(root)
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
	outcome, err := claimStale(root, holder, core.SystemRandom{})
	if outcome != claimFailed || err == nil {
		t.Fatalf("a takeover that cannot be recorded must be reported, got %v, %v", outcome, err)
	}
	claim := lockPath(root) + fmt.Sprintf(".taken-%d", os.Getpid())
	if _, err := os.Stat(claim); !os.IsNotExist(err) {
		t.Fatalf("the claim must be removed, %v", err)
	}
	if _, err := os.Stat(ticketPath(root)); !os.IsNotExist(err) {
		t.Fatalf("the ticket must be released, %v", err)
	}
}

// The vault's ignore list names the lock, the ticket of a takeover and its claim file, so that
// neither a ticket nor a claim left behind by a process that died shows as a change in the vault.
func TestTheVaultIgnoresTheFilesATakeoverLeavesBehind(t *testing.T) {
	data, err := template("gitignore")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"state/lock\n", "state/lock.taking\n", "state/lock.taken-*\n", "state/merge.lock\n"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("the vault's ignore list must name %q, got:\n%s", want, data)
		}
	}
}
