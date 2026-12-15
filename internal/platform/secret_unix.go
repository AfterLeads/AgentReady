//go:build !windows

package platform

import (
	"fmt"
	"os"
)

// CheckPrivate verifies that a key file is readable by its owner only (mode 0600 or stricter).
func CheckPrivate(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s has mode %o; it must be readable by its owner only (chmod 600)", path, st.Mode().Perm())
	}
	return nil
}

// WritePrivate writes a key file readable by its owner only.
func WritePrivate(path string, data []byte) error {
	if err := os.MkdirAll(dirOf(path), 0o700); err != nil {
		return err
	}
	return WriteFile(path, data, 0o600)
}
