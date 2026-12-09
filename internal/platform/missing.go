package platform

import (
	"errors"
	"io/fs"
	"syscall"
)

// Missing reports whether an error says that a path is not there: the path does not exist, or a
// folder on the way to it is no folder. The systems name the second case differently — Windows as
// a path that does not exist, the others as "not a directory" — so a caller gets one answer.
func Missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
