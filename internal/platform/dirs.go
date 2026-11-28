package platform

import (
	"os"
	"syscall"
)

// stillAlive is signal 0: it touches nothing and reports whether the process exists (POSIX; the
// Windows probe lives in proc.go).
var stillAlive = syscall.Signal(0)

// MkdirAllUser creates dir and its parents with user-only permissions (0700 on platforms that
// honour them; existing directories keep their mode).
func MkdirAllUser(dir string) error {
	return os.MkdirAll(dir, 0o700)
}
