//go:build windows

package platform

import (
	"errors"

	"golang.org/x/sys/windows"
)

// Busy reports whether err says that another process has the file open for a moment in a way that keeps this one
// out: a sharing or lock violation. Windows gives one while a process deletes the file (the deletion holds it open
// with delete access, which Go's own opens do not share), while another reads it, or while a virus scanner or the
// search indexer looks at a new file. It is contention, not a fault: waiting and trying again is the answer.
func Busy(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

// MaybePendingDelete reports whether err is a denied access, which Windows also gives for every open of a file that
// another process is deleting until its last handle closes. It cannot tell the two apart, so a caller waits on it
// only for a short, bounded time and then treats it as the denied access it may be.
func MaybePendingDelete(err error) bool { return errors.Is(err, windows.ERROR_ACCESS_DENIED) }
