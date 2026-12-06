package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A published record is protected while its holder lives: it can be read, a second publish is
// refused, no claim can move it, and only the holder's release removes it.
func TestAPublishedLockRecordIsProtectedWhileItIsHeld(t *testing.T) {
	dir := t.TempDir()
	path, claim := filepath.Join(dir, "lock"), filepath.Join(dir, "claim")
	record, err := PublishLockRecord(path, []byte("holder"))
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "holder" {
		t.Fatalf("the record must be readable while it is held, %q %v", data, err)
	}
	if _, err := PublishLockRecord(path, []byte("second")); !os.IsExist(err) {
		t.Fatalf("a record that is already there must be reported as existing, got %v", err)
	}
	taken, held, err := ClaimLockRecord(path, claim)
	if err != nil || taken || !held {
		t.Fatalf("a record a live holder protects must not be claimable, got taken %t, held %t, %v", taken, held, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "holder" {
		t.Fatalf("the held record must be left as it is, %q %v", data, err)
	}
	if err := record.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("release must remove the record, %v", err)
	}
	if taken, held, err := ClaimLockRecord(path, claim); err != nil || taken || held {
		t.Fatalf("a released record is gone, got taken %t, held %t, %v", taken, held, err)
	}
}

// A record nobody protects — left behind by a holder that released without removing it — is
// claimed: it moves to the claim path and leaves the lock path.
func TestAnUnprotectedLockRecordIsClaimed(t *testing.T) {
	dir := t.TempDir()
	path, claim := filepath.Join(dir, "lock"), filepath.Join(dir, "claim")
	if err := os.WriteFile(path, []byte("left behind"), 0o600); err != nil {
		t.Fatal(err)
	}
	taken, held, err := ClaimLockRecord(path, claim)
	if err != nil || !taken || held {
		t.Fatalf("an unprotected record must be claimable, got taken %t, held %t, %v", taken, held, err)
	}
	if data, err := os.ReadFile(claim); err != nil || string(data) != "left behind" {
		t.Fatalf("the claim must hold the record, %q %v", data, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the lock path must be free, %v", err)
	}
}

// A claim of a record that is not there is neither taken nor held, and no error.
func TestAClaimOfAMissingRecordIsNeitherTakenNorHeld(t *testing.T) {
	dir := t.TempDir()
	taken, held, err := ClaimLockRecord(filepath.Join(dir, "lock"), filepath.Join(dir, "claim"))
	if err != nil || taken || held {
		t.Fatalf("a missing record is neither taken nor held, got taken %t, held %t, %v", taken, held, err)
	}
}

// A claim that cannot be made is reported as an error and leaves the record where it is: here the
// claim's path is taken.
func TestAClaimWhosePathIsTakenIsReported(t *testing.T) {
	dir := t.TempDir()
	path, claim := filepath.Join(dir, "lock"), filepath.Join(dir, "claim")
	if err := os.WriteFile(path, []byte("left behind"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(claim, 0o700); err != nil {
		t.Fatal(err)
	}
	taken, held, err := ClaimLockRecord(path, claim)
	if err == nil || taken || held {
		t.Fatalf("a claim whose path is taken must be reported, got taken %t, held %t, %v", taken, held, err)
	}
	if data, _ := os.ReadFile(path); string(data) != "left behind" {
		t.Fatalf("the record must be left where it is, %q", data)
	}
}

// TestLockRecordChild is the child of the next test: it publishes a record and exits without
// releasing it, as a process does that is killed. Child process only.
func TestLockRecordChild(t *testing.T) {
	path := os.Getenv("AR_LOCK_RECORD_CHILD")
	if path == "" {
		t.Skip("child process only")
	}
	if _, err := PublishLockRecord(path, []byte("child")); err != nil {
		os.Exit(3)
	}
	os.Exit(0) // never released: the protection ends with the process
}

// A holder that dies releases its record: the operating system ends the protection with the
// process, and the next taker can claim what the holder left behind.
func TestARecordWhoseHolderDiedIsClaimable(t *testing.T) {
	dir := t.TempDir()
	path, claim := filepath.Join(dir, "lock"), filepath.Join(dir, "claim")
	exe := os.Args[0]
	if runtime.GOOS == "windows" && !strings.HasSuffix(exe, ".exe") {
		exe += ".exe"
	}
	cmd := testCommand(exe, "-test.run", "^TestLockRecordChild$")
	cmd.Env = append(os.Environ(), "AR_LOCK_RECORD_CHILD="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the child must publish its record and exit: %v\n%s", err, out)
	}
	taken, held, err := ClaimLockRecord(path, claim)
	if err != nil || !taken || held {
		t.Fatalf("a record whose holder died must be claimable, got taken %t, held %t, %v", taken, held, err)
	}
	if data, err := os.ReadFile(claim); err != nil || string(data) != "child" {
		t.Fatalf("the claim must hold the record the child wrote, %q %v", data, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the lock path must be free, %v", err)
	}
}

// Release leaves a record that is not the holder's any more. Here the protection has ended — the
// holder's side is closed — and another record has taken the place of the one it published.
func TestReleaseLeavesARecordThatIsNotTheHoldersAnyMore(t *testing.T) {
	dir := t.TempDir()
	path, moved := filepath.Join(dir, "lock"), filepath.Join(dir, "moved")
	record, err := PublishLockRecord(path, []byte("mine"))
	if err != nil {
		t.Fatal(err)
	}
	if err := record.file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("another"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = record.Release()
	if data, err := os.ReadFile(path); err != nil || string(data) != "another" {
		t.Fatalf("the record that took the place must stay, %q %v", data, err)
	}
}

// Releasing a record that was released before is quiet: nothing of the holder is left.
func TestReleasingAReleasedRecordIsQuiet(t *testing.T) {
	record, err := PublishLockRecord(filepath.Join(t.TempDir(), "lock"), []byte("record"))
	if err != nil {
		t.Fatal(err)
	}
	if err := record.Release(); err != nil {
		t.Fatal(err)
	}
	if err := record.Release(); err != nil {
		t.Fatalf("releasing a released record must be quiet, got %v", err)
	}
}
