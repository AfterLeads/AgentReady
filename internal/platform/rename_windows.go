//go:build windows

package platform

import (
	"errors"
	"os"
	"strings"
	"time"
)

// renameAttempts is how many times the atomic write tries its rename on Windows: MoveFileEx fails
// with a sharing violation while the target is open.
const renameAttempts = 10

// renameDurable replaces path with tmpName; a rename blocked by an open handle is retried.
func renameDurable(tmpName, path string) error {
	for attempt := 0; ; attempt++ {
		err := os.Rename(tmpName, path)
		if err == nil {
			return nil
		}
		if attempt+1 >= renameAttempts || !isSharingViolation(err) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// isSharingViolation reports whether err is the Windows error of a rename or a removal blocked by
// an open handle.
func isSharingViolation(err error) bool {
	if err == nil {
		return false
	}
	var pe *os.LinkError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "sharing violation") || strings.Contains(msg, "being used by another process")
}
