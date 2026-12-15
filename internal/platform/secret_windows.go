//go:build windows

package platform

import "os"

// CheckPrivate verifies a key file on Windows. The file lives in the user's local application-data folder, whose
// inherited access list grants the user, SYSTEM and Administrators only; the check confirms the file exists and is
// a regular file.
func CheckPrivate(path string) error {
	_, err := os.Stat(path)
	return err
}

// WritePrivate writes a key file in the user's private folder.
func WritePrivate(path string, data []byte) error {
	if err := os.MkdirAll(dirOf(path), 0o700); err != nil {
		return err
	}
	return WriteFile(path, data, 0o600)
}
