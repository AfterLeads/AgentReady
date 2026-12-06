//go:build windows

package platform

import "os"

// publishLockRecord creates the record exclusively and keeps it open. In Windows a file that is
// open cannot be deleted or renamed by any other handle, in this process or in another, until
// every handle is closed: the record is protected from the moment it exists, and the system ends
// the protection when the holder releases or dies.
func publishLockRecord(path string, data []byte) (*LockRecord, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, err
	}
	return &LockRecord{file: f, path: path, data: data}, nil
}

// release closes the record, which ends its protection, and then removes it — unless the path no
// longer holds the record this holder published. Between the two a taker may have moved the record
// aside and a new holder may have published a record that reads alike: the system then refuses the
// removal, because that record is open, and nothing of this holder is left either way.
func (r *LockRecord) release() error {
	_ = r.file.Close()
	data, err := os.ReadFile(r.path)
	if os.IsNotExist(err) {
		return nil // already gone
	}
	if err != nil {
		return err
	}
	if string(data) != string(r.data) {
		return nil // the path holds another's record: it is not ours to remove
	}
	err = os.Remove(r.path)
	if os.IsNotExist(err) || isSharingViolation(err) {
		return nil // gone meanwhile, or taken over and protected by a new holder
	}
	return err
}

// claimLockRecord renames the record aside. A record that a live holder keeps open refuses the
// rename; a record left behind, by a holder that died or released, does not.
func claimLockRecord(path, claim string) (taken, held bool, err error) {
	err = os.Rename(path, claim)
	switch {
	case err == nil:
		return true, false, nil
	case os.IsNotExist(err):
		return false, false, nil
	case isSharingViolation(err):
		return false, true, nil
	}
	return false, false, err
}
