//go:build !windows

package platform

import "os"

// renameDurable replaces path with tmpName. A rename blocked by an open handle is a Windows error;
// elsewhere one attempt is the whole story.
func renameDurable(tmpName, path string) error {
	return os.Rename(tmpName, path)
}
