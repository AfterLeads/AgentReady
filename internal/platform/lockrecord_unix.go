//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly || illumos

package platform

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// flock takes the file lock; a test replaces it to answer as it needs (02 §3: tests inject fakes).
var flock = syscall.Flock

// publishLockRecord creates the record exclusively and takes a file lock on it before anything is
// written into it. The lock is exclusive and lives as long as this open description of the file:
// the kernel lets go of it when the holder releases or dies, and a second open of the same file —
// in this process or in another — is refused. Between the two calls the record lies there
// unprotected, and a taker may get it in that instant: one that still holds the lock is the winner,
// and one that has already moved the record aside has won just the same. Either way the record is
// reported like any record that is already there and nothing is held.
func publishLockRecord(path string, data []byte) (*LockRecord, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fs.ErrExist
		}
		_ = os.Remove(path)
		return nil, err
	}
	// The lock belongs to the file, not to the path: the path must still name the file just locked.
	same, err := sameFile(f, path)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !same {
		_ = f.Close()
		return nil, fs.ErrExist
	}
	if _, err := f.Write(data); err != nil {
		_ = os.Remove(path)
		_ = f.Close()
		return nil, err
	}
	return &LockRecord{file: f, path: path, data: data}, nil
}

// release removes the record while the lock is still held, so that no taker can claim it on the
// way, and then lets go of the lock. The record is removed only if the path still names the file
// this holder locked; a record released before has nothing left to remove.
func (r *LockRecord) release() error {
	same, err := sameFile(r.file, r.path)
	if err != nil || !same {
		_ = r.file.Close()
		if errors.Is(err, os.ErrClosed) {
			return nil // released before: nothing of this holder is left
		}
		return err // in particular nil when the path holds another's record
	}
	err = os.Remove(r.path)
	if cerr := r.file.Close(); err == nil {
		err = cerr
	}
	return err
}

// claimLockRecord takes the file lock of the record when no live holder holds it, makes sure that
// the path still names the file it locked — a file lock belongs to the file, not to its path, and
// a taker that opened the record just before another moved it must not move what lies there now —
// and then renames the record aside.
func claimLockRecord(path, claim string) (taken, held bool, err error) {
	f, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		if os.IsNotExist(err) {
			return false, false, nil
		}
		return false, false, err
	}
	defer func() { _ = f.Close() }()
	err = flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	switch {
	case err == nil:
	case errors.Is(err, syscall.EWOULDBLOCK):
		return false, true, nil
	default:
		return false, false, err
	}
	same, err := sameFile(f, path)
	if err != nil || !same {
		return false, false, err // moved by another taker, or gone: not this taker's to take
	}
	if err := os.Rename(path, claim); err != nil {
		return false, false, err
	}
	return true, false, nil
}

// openFile is what sameFile asks of the file it checks: the file's own description of itself.
type openFile interface {
	Stat() (fs.FileInfo, error)
}

// sameFile reports whether path still names the file f has open: false and no error when the path
// names something else or nothing, and when the open file has lost its name — it was moved or
// removed while open. A file system can answer the latter with "no such file" (a Windows drive
// mounted in a Linux system does); any other answer of the file system is reported.
func sameFile(f openFile, path string) (bool, error) {
	opened, err := f.Stat()
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	named, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(opened, named), nil
}
