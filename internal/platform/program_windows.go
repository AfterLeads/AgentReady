//go:build windows

package platform

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// removeRunning renames a program that Windows does not delete because it runs, so that nothing finds it any more. Its
// file stays in the temporary folder, and the caller tells the person where: a hidden process that waits for the program
// to end and then deletes it is what malware does, and virus scanners stop it as such.
func removeRunning(path string, cause error) (string, error) {
	if !errors.Is(cause, windows.ERROR_ACCESS_DENIED) && !Busy(cause) {
		return "", cause
	}
	var id [4]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", cause
	}
	name := "agentready.exe.old-" + hex.EncodeToString(id[:]) // the install script clears up files of this name, too
	// The temporary folder can be missing, or on another drive, where a rename does not reach.
	for _, dir := range []string{os.TempDir(), filepath.Dir(path)} {
		if aside := filepath.Join(dir, name); !Exists(aside) && renameRetry(path, aside) == nil {
			return aside, nil
		}
	}
	return "", cause
}

// AdminOf is about sudo, which Windows does not have: a window run as administrator is the same person's.
func AdminOf(string, func(string) string) (name, theirHome string) { return "", "" }

var shellFoldersKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\User Shell Folders`

// PersonalFolders lists the folders that Windows shows as Desktop, Documents, Downloads, Pictures, Music and Videos. They
// can be on another drive, or in OneDrive under a name in the person's language.
func PersonalFolders() []string {
	k, err := registry.OpenKey(registry.CURRENT_USER, shellFoldersKey, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer func() { _ = k.Close() }()
	var out []string
	for _, name := range []string{"Desktop", "Personal", "{374DE290-123F-4565-9164-39C4925E467B}", "My Pictures", "My Music", "My Video"} {
		value, _, err := k.GetStringValue(name)
		if err != nil {
			continue
		}
		if value, err = registry.ExpandString(value); err == nil && filepath.IsAbs(value) {
			out = append(out, value)
		}
	}
	return out
}

// CanDelete reports whether this user may delete the file. Windows only tells by trying, so the answer is yes until then.
func CanDelete(string) bool { return true }

// readUserPath reads the user's PATH as it is stored, with its variables not filled in, and its type.
func readUserPath(access uint32) (k registry.Key, value string, kind uint32, err error) {
	k, err = registry.OpenKey(registry.CURRENT_USER, userPathKey, access)
	if err != nil {
		return 0, "", 0, err
	}
	value, kind, err = k.GetStringValue("Path")
	if err != nil {
		_ = k.Close()
		return 0, "", 0, err
	}
	return k, value, kind, nil
}

// UserPathHas reports whether the user's stored PATH names the folder. A PATH that is not stored, or not as text, does
// not.
func UserPathHas(folder string) (bool, error) {
	k, value, _, err := readUserPath(registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) || errors.Is(err, registry.ErrUnexpectedType) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = k.Close() }()
	_, dropped := DropPathEntries(value, folder, os.Getenv)
	return len(dropped) > 0, nil
}

// UserPathDrop takes the folder out of the user's stored PATH, keeps every other entry and the type of the value as
// they are, and tells the running programs, as the settings dialog of Windows does.
func UserPathDrop(folder string) error {
	k, value, kind, err := readUserPath(registry.QUERY_VALUE | registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer func() { _ = k.Close() }()
	rest, dropped := DropPathEntries(value, folder, os.Getenv)
	if len(dropped) == 0 {
		return nil
	}
	switch {
	case rest == "":
		err = k.DeleteValue("Path")
	case kind == registry.EXPAND_SZ:
		err = k.SetExpandStringValue("Path", rest)
	default:
		err = k.SetStringValue("Path", rest)
	}
	if err == nil {
		announceEnvironment()
	}
	return err
}

var sendMessageTimeout = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")

// announceEnvironment tells the running programs, above all the desktop that starts new terminals, that the user's
// variables changed. A program that does not answer within a second is passed over.
func announceEnvironment() {
	name, err := windows.UTF16PtrFromString("Environment")
	if err != nil || sendMessageTimeout.Find() != nil {
		return
	}
	const (
		broadcast     = 0xffff // HWND_BROADCAST
		settingChange = 0x001a // WM_SETTINGCHANGE
		abortIfHung   = 0x0002 // SMTO_ABORTIFHUNG
	)
	_, _, _ = sendMessageTimeout.Call(broadcast, settingChange, 0, uintptr(unsafe.Pointer(name)), abortIfHung, 1000, 0)
}
