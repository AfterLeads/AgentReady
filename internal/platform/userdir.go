package platform

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// HomeEnv overrides the user directory.
const HomeEnv = "AGENTREADY_HOME"

// PinnedHomeEnv is the user directory the hook shims fix. It comes before HomeEnv, which anyone can set for one git
// command. A directory that cannot be read here (another user's, in a shared folder) is passed over.
const PinnedHomeEnv = "AGENTREADY_PIN_HOME"

// UserDir returns the per-user directory for keys and user settings:
// %LOCALAPPDATA%\agentready, $XDG_DATA_HOME/agentready, ~/.local/share/agentready or
// ~/Library/Application Support/agentready; AGENTREADY_HOME overrides it.
func UserDir() (string, error) {
	if v := os.Getenv(PinnedHomeEnv); v != "" {
		if _, err := os.ReadDir(v); err == nil {
			return filepath.Abs(v)
		}
	}
	if v := os.Getenv(HomeEnv); v != "" {
		return filepath.Abs(v)
	}
	switch runtime.GOOS {
	case "windows":
		if v := os.Getenv("LOCALAPPDATA"); v != "" {
			return filepath.Join(v, "agentready"), nil
		}
	case "darwin":
		h, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(h, "Library", "Application Support", "agentready"), nil
	default:
		if v := os.Getenv("XDG_DATA_HOME"); v != "" {
			return filepath.Join(v, "agentready"), nil
		}
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("cannot determine the home directory; set " + HomeEnv)
	}
	return filepath.Join(h, ".local", "share", "agentready"), nil
}

// UserDirIn is where the per-user directory of somebody else is, by their home directory.
func UserDirIn(home string) string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "agentready")
	}
	return filepath.Join(home, ".local", "share", "agentready")
}

// UserName returns the operating-system user name, or "unknown".
func UserName() string {
	for _, k := range []string{"USER", "USERNAME", "LOGNAME"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return "unknown"
}
