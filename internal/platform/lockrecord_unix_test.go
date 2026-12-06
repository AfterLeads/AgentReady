//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly || illumos

package platform

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// answerFlock makes every attempt to take the file lock fail with err for the rest of the test.
func answerFlock(t *testing.T, err error) {
	t.Helper()
	prev := flock
	flock = func(int, int) error { return err }
	t.Cleanup(func() { flock = prev })
}

// flockBefore runs hook before every attempt to take the file lock: the hook can change what lies
// at a record's path in the very instant the lock is taken.
func flockBefore(t *testing.T, hook func()) {
	t.Helper()
	prev := flock
	flock = func(fd, how int) error {
		hook()
		return prev(fd, how)
	}
	t.Cleanup(func() { flock = prev })
}

// A taker that holds the file lock in the instant between a record's creation and its protection
// is the winner: the record is reported like one that is already there and is left to the taker.
func TestAPublishWhoseLockIsTakenMeanwhileIsReportedAsExisting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	answerFlock(t, syscall.EWOULDBLOCK)
	if _, err := PublishLockRecord(path, []byte("record")); !os.IsExist(err) {
		t.Fatalf("a record a taker holds must be reported as existing, got %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || len(data) != 0 {
		t.Fatalf("the empty record must be left to the taker, %q %v", data, err)
	}
}

// A file lock that cannot be taken for any other reason is reported, and the empty record is
// removed: nothing unprotected is left behind.
func TestAPublishWhoseLockCannotBeTakenIsReported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	answerFlock(t, errors.New("no file locks on this file system"))
	_, err := PublishLockRecord(path, []byte("record"))
	if err == nil || os.IsExist(err) {
		t.Fatalf("a file lock that cannot be taken must be reported, got %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the empty record must be removed, %v", err)
	}
}

// A file lock belongs to the file, not to its path. A taker that gets the record in the instant
// between its creation and its protection moves it aside and lets go of it again before the
// publisher takes the lock: the publisher then locks the moved file, and the path is no longer its
// own. Such a publish is reported like one that found a record there — never as a lock held.
func TestAPublishWhoseRecordIsMovedBeforeItIsProtectedIsNotHeld(t *testing.T) {
	dir := t.TempDir()
	path, claim := filepath.Join(dir, "lock"), filepath.Join(dir, "claim")
	flockBefore(t, func() {
		if err := os.Rename(path, claim); err != nil {
			t.Fatal(err)
		}
	})
	record, err := PublishLockRecord(path, []byte("record"))
	if !os.IsExist(err) {
		t.Fatalf("a record a taker moved before it was protected must be reported as existing, got %v", err)
	}
	if record != nil {
		t.Fatal("a publisher whose record was moved aside must hold nothing")
	}
	if data, err := os.ReadFile(claim); err != nil || len(data) != 0 {
		t.Fatalf("the empty record must be left to the taker, %q %v", data, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("nothing of the publisher may lie at the lock path, %v", err)
	}
}

// A file lock that cannot be tested is reported as an error, and the record stays where it is.
func TestAClaimWhoseLockCannotBeTestedIsReported(t *testing.T) {
	dir := t.TempDir()
	path, claim := filepath.Join(dir, "lock"), filepath.Join(dir, "claim")
	if err := os.WriteFile(path, []byte("left behind"), 0o600); err != nil {
		t.Fatal(err)
	}
	answerFlock(t, errors.New("no file locks on this file system"))
	taken, held, err := ClaimLockRecord(path, claim)
	if err == nil || taken || held {
		t.Fatalf("a file lock that cannot be tested must be reported, got taken %t, held %t, %v", taken, held, err)
	}
	if data, _ := os.ReadFile(path); string(data) != "left behind" {
		t.Fatalf("the record must stay where it is, %q", data)
	}
}

// A file lock belongs to the file, not to its path. A taker that opened a record just before
// another taker moved it gets the lock of the moved file: it must not move what lies at the path
// now — the next holder's record.
func TestAClaimDoesNotMoveWhatTookThePlaceOfTheRecordItLocked(t *testing.T) {
	dir := t.TempDir()
	path, moved, claim := filepath.Join(dir, "lock"), filepath.Join(dir, "moved"), filepath.Join(dir, "claim")
	if err := os.WriteFile(path, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	flockBefore(t, func() {
		// Another taker claimed the record and a new holder published its own, in that instant.
		if err := os.Rename(path, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("next holder"), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	taken, held, err := ClaimLockRecord(path, claim)
	if err != nil || taken || held {
		t.Fatalf("a record that was moved under the taker is not claimed, got taken %t, held %t, %v", taken, held, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "next holder" {
		t.Fatalf("the next holder's record must stay in place, %q %v", data, err)
	}
	if data, err := os.ReadFile(moved); err != nil || string(data) != "stale" {
		t.Fatalf("the moved record must stay where the other taker put it, %q %v", data, err)
	}
}

// While the lock is held the path can still change hands — a file lock does not stop a rename —
// and a release removes only the file this holder locked.
func TestReleaseRemovesOnlyTheFileThisHolderLocked(t *testing.T) {
	dir := t.TempDir()
	path, moved := filepath.Join(dir, "lock"), filepath.Join(dir, "moved")
	record, err := PublishLockRecord(path, []byte("mine"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("another"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := record.Release(); err != nil {
		t.Fatalf("release of a displaced record must not fail: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "another" {
		t.Fatalf("the record that took the place must stay, %q %v", data, err)
	}
	if data, err := os.ReadFile(moved); err != nil || string(data) != "mine" {
		t.Fatalf("the displaced record must stay where it was moved to, %q %v", data, err)
	}
}

// statAnswer stands in for an open file whose own description of itself is err.
type statAnswer struct{ err error }

func (s statAnswer) Stat() (fs.FileInfo, error) { return nil, s.err }

// The open file's answer comes from the file system, and a Windows drive mounted in a Linux system
// answers "no such file" for a file that was moved while it was open. That is a file which lost
// its name: not the file at the path, and no error. Any other answer is reported.
func TestSameFileOfAnOpenFileThatLostItsNameIsFalseWithoutError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	if err := os.WriteFile(path, []byte("record"), 0o600); err != nil {
		t.Fatal(err)
	}
	same, err := sameFile(statAnswer{os.ErrNotExist}, path)
	if err != nil || same {
		t.Fatalf("an open file that lost its name is not the file at the path, got %t, %v", same, err)
	}
	unexpected := errors.New("the file system cannot say")
	if _, err := sameFile(statAnswer{unexpected}, path); !errors.Is(err, unexpected) {
		t.Fatalf("any other answer of the open file must be reported, got %v", err)
	}
}

// sameFile: a path that names nothing is not the file, and no error.
func TestSameFileOfAMissingPathIsFalseWithoutError(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "record")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	same, err := sameFile(f, filepath.Join(t.TempDir(), "missing"))
	if err != nil || same {
		t.Fatalf("a missing path names not the file, got %t, %v", same, err)
	}
}
