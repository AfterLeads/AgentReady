//go:build !windows

package platform

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// AdminOf names the person whose AgentReady a run with administrator rights would miss or spoil: the owner of the home
// folder when root works in somebody else's, or the person who typed sudo, with their home folder. It is empty in an
// ordinary run and when root works for root.
func AdminOf(home string, getenv func(string) string) (name, theirHome string) {
	if os.Geteuid() != 0 {
		return "", ""
	}
	if st, err := os.Stat(home); err == nil {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok && sys.Uid != 0 {
			return ownerName(sys.Uid), home
		}
	}
	for _, k := range []string{"SUDO_USER", "DOAS_USER"} {
		if u, err := user.Lookup(getenv(k)); err == nil && u.Uid != "0" {
			return u.Username, u.HomeDir
		}
	}
	return "", ""
}

func ownerName(uid uint32) string {
	id := strconv.FormatUint(uint64(uid), 10)
	if u, err := user.LookupId(id); err == nil {
		return u.Username
	}
	return "user " + id
}

// PersonalFolders is about Windows, where Desktop, Documents and the like can be anywhere and in any language.
func PersonalFolders() []string { return nil }

// CanDelete reports whether this user may delete the file: that is a right on its folder.
func CanDelete(path string) bool {
	return unix.Access(filepath.Dir(path), unix.W_OK|unix.X_OK) == nil
}

// removeRunning has nothing to add here: a running program can be deleted like any file.
func removeRunning(_ string, err error) (string, error) { return "", err }

// UserPathHas reports whether the user's stored PATH names the folder.
func UserPathHas(string) (bool, error) { return false, ErrNoUserPath }

// UserPathDrop takes the folder out of the user's stored PATH.
func UserPathDrop(string) error { return ErrNoUserPath }
