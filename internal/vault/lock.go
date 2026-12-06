package vault

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/platform"
)

// VaultDirName is the vault directory's name — derived from internal/brand so a rename stays a
// one-file change (AR-REQ-0117, GR-23).
var VaultDirName = brand.VaultDir()

// Error is the vault package's error with the engine exit code attached (04 §4); a live lock
// carries code 7 (AR-REQ-0508).
type Error struct {
	Code int
	Op   string
	Msg  string
}

func (e *Error) Error() string { return e.Op + ": " + e.Msg }

// ExitCode returns the engine exit code this error maps to.
func (e *Error) ExitCode() int { return e.Code }

// LockInfo is the content of the lock file: process, host and time (AR-REQ-0508, 02 §5).
type LockInfo struct {
	Pid  int    `json:"pid"`
	Host string `json:"host"`
	At   string `json:"at"`
}

func marshalLock(info LockInfo) []byte {
	data, _ := json.Marshal(info)
	return data
}

func lockPath(root string) string { return filepath.Join(root, "state", "lock") }

// processAlive is the verdict on a holder's process; a test holds its answer back.
var processAlive = platform.ProcessAlive

// ticketPath is the file a taker holds while it claims a stale lock (AR-AC-05083).
func ticketPath(root string) string { return filepath.Join(root, "state", "lock.taking") }

// ticketStaleAfter is how long a takeover ticket may be held. A taker holds it for one read and one
// rename, and neither waits for anything, so an older ticket belongs to a taker that is gone. Its
// age is read from the file and never judged through a probe: a verdict may come back late and
// would then break a ticket that is held.
const ticketStaleAfter = 2 * time.Second

// Hostname returns this machine's host name for lock contents.
func Hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return "unknown-host"
	}
	return h
}

// ReadLock returns the current lock holder, or nil when no lock exists.
func ReadLock(root string) (*LockInfo, error) {
	data, err := os.ReadFile(lockPath(root))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var info LockInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// Acquire takes the vault lock (02 §5): exclusive-create of state/lock. A stale lock — a dead
// process on this host, or a foreign-host lock older than the wait bound — is taken over with a
// lock.takeover event; a live lock is waited for up to waitSeconds and then refused with exit 7.
func Acquire(root string, waitSeconds int) (*LockHandle, error) {
	return AcquireWith(root, waitSeconds, core.SystemRandom{})
}

// AcquireWith is Acquire with the source of the takeover key's randomness injected (02 §3: tests
// inject fakes); none given, the system's own is used.
func AcquireWith(root string, waitSeconds int, random core.Random) (*LockHandle, error) {
	if random == nil {
		random = core.SystemRandom{}
	}
	deadline := time.Now().Add(time.Duration(waitSeconds) * time.Second)
	ours := LockInfo{Pid: os.Getpid(), Host: Hostname(), At: time.Now().UTC().Format(time.RFC3339Nano)}
	for {
		// 1. The happy path: the exclusive create. It is a durable write and carries its own fault
		// point (02 §5); the clock and error-type sequencing defaults are recorded in Q-006.
		platform.Fault("vault.lock.create", "before")
		f, err := os.OpenFile(lockPath(root), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			if _, err = f.Write(marshalLock(ours)); err != nil {
				_ = f.Close()
				return nil, err
			}
			if err = f.Close(); err != nil {
				return nil, err
			}
			platform.Fault("vault.lock.create", "after")
			return &LockHandle{root: root}, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
		// 2. The lock exists: stale or live?
		holder, err := ReadLock(root)
		if err != nil || holder == nil {
			// unreadable or vanished between the attempts: retry on the next tick
		} else if stale(holder, waitSeconds) {
			// 3. Stale: claim the record that was judged, and nothing else. The verdict on it took
			// time, and in that time another taker may have claimed it and hold a new lock: a late
			// verdict must never remove a live lock. claimStale waits for its turn with a ticket,
			// renames only the record it was given aside, records the event and removes the claim;
			// the taker then races the exclusive create (fault point: vault.lock.create). A rename
			// that hits a recreated or open file sends us back to the wait.
			outcome, err := claimStale(root, holder, random)
			if err != nil {
				return nil, err // the takeover could not be recorded
			}
			switch outcome {
			case claimTaken:
				continue // race the exclusive create (fault point: vault.lock.create)
			case claimLost:
				// The verdict is void: the lock changed under it, or the ticket was broken under
				// this taker. The next tick judges the holder it finds then.
			default:
				// The claim failed, or another taker holds the ticket: wait for the next tick and
				// refuse once the bound has passed.
				if time.Now().After(deadline) {
					return nil, &Error{Code: core.ExitLockHeld, Op: "acquire the vault lock",
						Msg: fmt.Sprintf("the stale lock could not be claimed (waited %d s)", waitSeconds)}
				}
			}
			time.Sleep(250 * time.Millisecond)
			continue
		}
		// 4. Live: wait out the bound, then refuse with exit 7. An unreadable holder (corrupt or
		// vanishing lock) must never be dereferenced — the refusal names the fact instead.
		if time.Now().After(deadline) {
			if holder == nil {
				return nil, &Error{Code: 7, Op: "acquire the vault lock",
					Msg: fmt.Sprintf("the lock file could not be read (waited %d s)", waitSeconds)}
			}
			return nil, &Error{Code: 7, Op: "acquire the vault lock",
				Msg: fmt.Sprintf("held by pid %d on %s since %s (waited %d s)", holder.Pid, holder.Host, holder.At, waitSeconds)}
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// claimOutcome is what a taker found when it set out to claim the stale record it had judged.
type claimOutcome int

const (
	claimBusy   claimOutcome = iota // another taker holds the ticket
	claimLost                       // the lock changed under the verdict, or the ticket was broken under this taker
	claimFailed                     // the record is there but could not be claimed, or its takeover not recorded
	claimTaken                      // the record was claimed and its takeover recorded
)

// claimStale claims the stale record holder, and nothing else. The verdict on the record took time,
// and in that time another taker may have claimed the record and hold a new lock: a late verdict
// must never remove a live lock. So the taker first takes the takeover ticket, which serialises the
// claims: while it is held no other taker touches the lock, and no new holder can appear, because a
// new lock is created only where a claim made room. Holding the ticket, the taker looks at the lock
// once more and renames it aside only if it is still the record that was judged and the ticket is
// still its own — a ticket held for longer than ticketStaleAfter is broken by the next taker, and a
// taker that resumes after such a pause must not claim what it finds. The ticket is given back as
// soon as the record is claimed or left: the takeover event is written without it.
func claimStale(root string, holder *LockInfo, random core.Random) (claimOutcome, error) {
	token := takeTicket(root, random)
	if token == "" {
		return claimBusy, nil // another taker holds the ticket
	}
	outcome := claimUnderTicket(root, holder, token)
	if ticketHeld(root, token) {
		releaseTicket(root) // only its own: a ticket taken by another in the meantime stays
	}
	if outcome != claimTaken {
		return outcome, nil
	}
	claim := lockPath(root) + fmt.Sprintf(".taken-%d", os.Getpid())
	if err := appendTakeoverEvent(root, holder, random); err != nil {
		_ = os.Remove(claim)
		return claimFailed, err
	}
	if err := os.Remove(claim); err != nil && !os.IsNotExist(err) {
		// best effort: the claim file is ours and closed; a leftover cannot block anyone
		_ = os.Remove(claim)
	}
	return claimTaken, nil
}

// claimUnderTicket claims the record holder while the taker holds the ticket token: it renames the
// lock aside only if it is still the record that was judged and the ticket still the taker's own.
func claimUnderTicket(root string, holder *LockInfo, token string) claimOutcome {
	current, err := ReadLock(root)
	if err != nil || current == nil || *current != *holder {
		return claimLost // the lock changed under the verdict: it is not this taker's to take
	}
	if !ticketHeld(root, token) {
		return claimLost // this taker was paused and its ticket broken: another is at work
	}
	claim := lockPath(root) + fmt.Sprintf(".taken-%d", os.Getpid())
	if err := os.Rename(lockPath(root), claim); err != nil {
		return claimFailed // a recreated or open file sends the taker back to the wait
	}
	return claimTaken
}

// takeTicket takes the takeover ticket and returns the token written into it; empty means another
// taker holds it. A ticket older than ticketStaleAfter is removed first: its taker is gone, and the
// next attempt of this taker takes the ticket.
func takeTicket(root string, random core.Random) string {
	path := ticketPath(root)
	// The ticket is a durable write and carries its own fault point (02 §5), as the lock does.
	platform.Fault("vault.lock.taking", "before")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		token := hex.EncodeToString(random.Bytes(16))
		if _, err := f.WriteString(token); err != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return ""
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(path)
			return ""
		}
		platform.Fault("vault.lock.taking", "after")
		return token
	}
	if !os.IsExist(err) {
		return ""
	}
	if fi, err := os.Stat(path); err == nil && time.Since(fi.ModTime()) > ticketStaleAfter {
		_ = os.Remove(path)
	}
	return ""
}

// ticketHeld reports whether the takeover ticket is still the one this taker took.
func ticketHeld(root, token string) bool {
	data, err := os.ReadFile(ticketPath(root))
	return err == nil && string(data) == token
}

func releaseTicket(root string) { _ = os.Remove(ticketPath(root)) }

// stale reports whether the holder is dead on this host, or foreign and older than the wait bound
// (02 §5: "dead process on the same host, or older than the configured maximum on another host";
// the configured maximum is the lock wait bound until config delivers a dedicated key).
func stale(holder *LockInfo, waitSeconds int) bool {
	if holder.Host == Hostname() {
		return !processAlive(holder.Pid)
	}
	at, err := time.Parse(time.RFC3339Nano, holder.At)
	if err != nil {
		return true // an unreadable timestamp cannot be trusted as live
	}
	return time.Since(at) > time.Duration(waitSeconds)*time.Second
}

// appendTakeoverEvent records the lock.takeover event (03 §5.1 envelope; the eventlog feature owns
// seq, prev and hash and repairs them — the sequencing default is recorded in Q-006). The event is
// APPENDED to the day's file: a second takeover on the same day must not lose the first event. Two
// takeovers in the same instant rename the same file — the loser re-reads (keeping the winner's
// line) and retries, so events accumulate and no takeover aborts on its record.
//
// The line carries an idempotency key of its own (Q-009): the log moves it under that key, so two
// takeovers alike in every other field stay two events. One takeover keeps one key through every
// retry of the write.
func appendTakeoverEvent(root string, holder *LockInfo, random core.Random) error {
	now := time.Now().UTC()
	day := filepath.Join(root, "state", "events", now.Format("2006"), now.Format("01"), now.Format("02"))
	if err := platform.MkdirAllUser(day); err != nil {
		return err
	}
	event := fmt.Sprintf(`{"v":1,"ts":%q,"type":"lock.takeover","data":{"stolen_pid":%d,"stolen_host":%q,"taken_at":%q},"key":%q}`+"\n",
		now.Format(time.RFC3339Nano), holder.Pid, holder.Host, now.Format(time.RFC3339Nano), takeoverKey(random))
	name := filepath.Join(day, now.Format("2006-01-02")+".jsonl")
	var lastErr error
	for attempt := 0; attempt < 10; attempt++ {
		data, err := os.ReadFile(name)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err = platform.AtomicWritePoint("vault.lock.takeover.event", name,
			platform.NormaliseText(append(data, []byte(event)...)), 0o600); err == nil {
			return nil
		}
		lastErr = err
		time.Sleep(20 * time.Millisecond)
	}
	return lastErr
}

// takeoverKey is the idempotency key of one takeover: the event's name over 128 random bits in
// hexadecimal. Nothing derives it from the takeover's own fields — two takeovers can be alike in
// every one of them — so only the source can tell it from another key.
func takeoverKey(random core.Random) string {
	return "lock.takeover:" + hex.EncodeToString(random.Bytes(16))
}

// LockHandle owns an acquired lock; Release removes the lock file.
type LockHandle struct {
	root string
}

// Release removes the lock file if it still names this process on this host (a foreign takeover with
// a coincidental pid must never delete another host's live lock).
func (h *LockHandle) Release() {
	info, err := ReadLock(h.root)
	if err != nil || info == nil || info.Pid != os.Getpid() || info.Host != Hostname() {
		return // the lock was taken over or already released
	}
	_ = os.Remove(lockPath(h.root))
}
