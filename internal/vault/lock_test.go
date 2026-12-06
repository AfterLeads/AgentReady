package vault

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

// Release removes the record this handle published and ends its protection: the lock is free at
// once. That a displaced record is never removed by it is the platform's to decide and to test.
func TestReleaseFreesTheLockAtOnce(t *testing.T) {
	root := newVaultDirs(t)
	handle, err := Acquire(root, 1)
	if err != nil {
		t.Fatal(err)
	}
	handle.Release()
	if _, err := os.Stat(lockPath(root)); !os.IsNotExist(err) {
		t.Fatalf("release must remove the lock record, %v", err)
	}
	again, err := Acquire(root, 1)
	if err != nil {
		t.Fatalf("a released lock must be free at once: %v", err)
	}
	again.Release()
	if _, err := os.Stat(lockPath(root)); !os.IsNotExist(err) {
		t.Fatalf("release must remove the lock record, %v", err)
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

// fixedRandom stands in for the system's randomness in a test: the same byte every time, so a
// key made from it can be told from anything else in the line.
type fixedRandom struct{ fill byte }

func (r fixedRandom) Bytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = r.fill
	}
	return b
}

// takeoverEvent is the lock.takeover line as the lock writes it, read back.
type takeoverEvent struct {
	V    int    `json:"v"`
	Ts   string `json:"ts"`
	Type string `json:"type"`
	Data struct {
		StolenPid  int    `json:"stolen_pid"`
		StolenHost string `json:"stolen_host"`
		TakenAt    string `json:"taken_at"`
	} `json:"data"`
	Key string `json:"key"`
}

var takeoverKeyPattern = regexp.MustCompile(`^lock\.takeover:[0-9a-f]{32}$`)

// takeOver writes a lock that names a dead process and takes it over, as the engine does.
func takeOver(t *testing.T, root string, acquire func(string, int) (*LockHandle, error)) {
	t.Helper()
	stale := LockInfo{Pid: deadPid(t), Host: Hostname(),
		At: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)}
	if err := platform.AtomicWrite(lockPath(root), marshalLock(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	handle, err := acquire(root, 1)
	if err != nil {
		t.Fatalf("the stale lock must be taken over: %v", err)
	}
	handle.Release()
}

// A takeover line carries a key of its own (Q-009): the log moves the line under it, so two
// takeovers alike in every other field stay two events. The key is the event's name over 128
// random bits from the injected source - nothing derived from the takeover's fields. The line
// stays what it was otherwise: no seq, no prev, no hash; the log gives the event its chain.
func TestATakeoverLineCarriesAKeyOfItsOwn(t *testing.T) {
	root := newVaultDirs(t)
	takeOver(t, root, func(root string, wait int) (*LockHandle, error) {
		return AcquireWith(root, wait, fixedRandom{fill: 0x2a})
	})
	lines := eventLines(t, root)
	if len(lines) != 1 {
		t.Fatalf("one takeover must record one line, got %v", lines)
	}
	var event takeoverEvent
	if err := json.Unmarshal([]byte(lines[0]), &event); err != nil {
		t.Fatalf("the line must be one JSON object: %v", err)
	}
	if want := "lock.takeover:" + strings.Repeat("2a", 16); event.Key != want {
		t.Fatalf("the key must come from the injected source, got %q", event.Key)
	}
	if event.V != 1 || event.Type != "lock.takeover" || event.Ts == "" ||
		event.Data.StolenPid == 0 || event.Data.StolenHost != Hostname() || event.Data.TakenAt == "" {
		t.Fatalf("the line must carry the takeover as before, got %+v", event)
	}
	for _, chain := range []string{`"seq"`, `"prev"`, `"hash"`} {
		if strings.Contains(lines[0], chain) {
			t.Fatalf("the lock gives its line no %s: the log does\n%s", chain, lines[0])
		}
	}
}

// With the system's own source every takeover gets a key of that shape, and no two share one.
func TestTakeoverKeysFromTheSystemSourceAreUnique(t *testing.T) {
	root := newVaultDirs(t)
	for i := 0; i < 3; i++ {
		takeOver(t, root, Acquire)
	}
	keys := map[string]bool{}
	for _, line := range eventLines(t, root) {
		var event takeoverEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("the line must be one JSON object: %v (%s)", err, line)
		}
		if !takeoverKeyPattern.MatchString(event.Key) {
			t.Fatalf("the key must be the event's name over 128 bits in hexadecimal, got %q", event.Key)
		}
		if keys[event.Key] {
			t.Fatalf("two takeovers carry the same key %q", event.Key)
		}
		keys[event.Key] = true
	}
	if len(keys) != 3 {
		t.Fatalf("three takeovers must record three keyed lines, got %d: %v", len(keys), eventLines(t, root))
	}
}

// No source given is the system's own: the takeover still gets a key of the usual shape.
func TestATakeoverWithoutAnInjectedSourceUsesTheSystemOne(t *testing.T) {
	root := newVaultDirs(t)
	takeOver(t, root, func(root string, wait int) (*LockHandle, error) {
		return AcquireWith(root, wait, nil)
	})
	var event takeoverEvent
	if err := json.Unmarshal([]byte(eventLines(t, root)[0]), &event); err != nil {
		t.Fatalf("the line must be one JSON object: %v", err)
	}
	if !takeoverKeyPattern.MatchString(event.Key) {
		t.Fatalf("the key must come from the system's source, got %q", event.Key)
	}
}
