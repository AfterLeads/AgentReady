package platform

import "os"

// A lock record is a file that says who holds a lock. PublishLockRecord protects the record while
// its holder lives: no other process can claim or remove it until the holder releases it or dies.
// The operating system keeps that promise, and it keeps it without a time limit. How it is kept is
// chosen when the binary is built (AR-AC-00083): lockrecord_windows.go keeps the record open — a
// file that is open cannot be renamed or deleted — and lockrecord_unix.go holds a file lock on the
// record, which ends when the process does.
//
// Data is written into a record only once it is protected, and a claim succeeds only when no live
// holder protects the record: the operating system itself tells a record that is held from one that
// a dead or released holder left behind. So nothing a taker believes about a record — a verdict
// that came back late or is wrong, a pause on the way — moves a lock a live holder holds.

// LockRecord is a published lock record together with the protection its holder keeps.
type LockRecord struct {
	file *os.File
	path string
	data []byte
}

// PublishLockRecord creates the record at path exclusively, writes data into it and protects it. A
// record that is already there — held, or left behind — is reported with an error for which
// os.IsExist is true.
func PublishLockRecord(path string, data []byte) (*LockRecord, error) {
	return publishLockRecord(path, data)
}

// Release removes the record and ends its protection. A record that is no longer the one this
// holder published — displaced by another — is left in place: it is not ours to remove. Releasing
// a record that was released before does nothing.
func (r *LockRecord) Release() error {
	return r.release()
}

// ClaimLockRecord moves the record at path to claim when no live holder protects the record. taken
// reports that the record was moved, held that a live holder protects it, and neither that there is
// nothing to move: the record is gone, or the path holds another record than the one the claim
// locked. An error means the record is there and could not be moved.
func ClaimLockRecord(path, claim string) (taken, held bool, err error) {
	return claimLockRecord(path, claim)
}
