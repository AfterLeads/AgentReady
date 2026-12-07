package platform

import "os"

// MkdirAllUser creates dir and its parents with user-only permissions (0700 on platforms that
// honour them; existing directories keep their mode).
func MkdirAllUser(dir string) error {
	return os.MkdirAll(dir, 0o700)
}
