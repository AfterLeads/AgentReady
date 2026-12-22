//go:build !windows

package platform

// Busy reports whether err says that another process has the file open for a moment in a way that keeps this one
// out. Only Windows refuses an open or a removal that way; elsewhere it is always false.
func Busy(error) bool { return false }

// MaybePendingDelete reports whether err may be an open of a file that another process is deleting. Only Windows
// refuses such an open; elsewhere it is always false.
func MaybePendingDelete(error) bool { return false }
