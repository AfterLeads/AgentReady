//go:build !windows

package platform

import (
	"os"
	"syscall"
)

// stillAlive is signal 0: it touches nothing and reports whether the process exists.
var stillAlive = syscall.Signal(0)

// processAlive is the POSIX probe: signal 0 to the process. A process that cannot be signalled is
// not alive.
func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(stillAlive) == nil
}
