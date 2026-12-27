package platform

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// A program file on Windows cannot be deleted while it runs, only renamed. RemoveProgram therefore moves it aside.

// RemoveProgram deletes a program file. One that is in use on Windows is out of the way at once under the returned name,
// which is "" when nothing is left.
func RemoveProgram(path string) (aside string, err error) {
	err = Remove(path)
	if err == nil {
		return "", nil
	}
	return removeRunning(path, err)
}

// RemoveEmptyDir removes a folder that holds nothing; one that holds something, or is not there, is left as it is.
func RemoveEmptyDir(path string) bool {
	if !IsDir(path) || ListedNames(path) != nil {
		return false
	}
	return os.Remove(path) == nil
}

// ListedNames lists the names in a folder; nil when it is empty or cannot be read.
func ListedNames(path string) []string {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// RewriteFile replaces what a file of the person's holds, keeping its mode and, when it is a symbolic link, the link:
// startup files are often links into a folder of settings.
func RewriteFile(path string, data []byte) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	st, err := os.Stat(real)
	if err != nil {
		return err
	}
	return WriteFile(real, data, st.Mode().Perm())
}

// WalkRepos calls fn for every folder below root that holds a .git, and for the repository that a symbolic link leads to;
// it follows no link any further. A folder that cannot be read is passed over, and so are the folders that hold only
// installed packages.
func WalkRepos(root string, fn func(dir string)) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return fs.SkipDir
		}
		if !d.IsDir() {
			if d.Type()&fs.ModeSymlink != 0 && Exists(filepath.Join(p, ".git")) {
				fn(Canonical(p))
			}
			return nil
		}
		if name := d.Name(); p != root && (name == ".git" || name == "node_modules") {
			return fs.SkipDir
		}
		if Exists(filepath.Join(p, ".git")) {
			fn(p)
		}
		return nil
	})
}

// ErrNoUserPath is returned where the user's PATH is not a setting of the system but the work of startup files.
var ErrNoUserPath = errors.New("PATH is not stored by this system")

// userPathKey is the registry key, below HKEY_CURRENT_USER, that holds the user's PATH on Windows.
var userPathKey = "Environment"

// NameUserPathKey makes the UserPath functions use another registry key until restore is called. It is for tests, which
// must never change the PATH of the person who runs them.
func NameUserPathKey(name string) (restore func()) {
	old := userPathKey
	userPathKey = name
	return func() { userPathKey = old }
}

// PathEntryKey gives an entry of a Windows PATH in the one form that every spelling of a folder shares: without quotes,
// with its variables filled in, without a backslash at the end and in lower case. scripts/install.ps1 compares entries
// the same way.
func PathEntryKey(entry string, getenv func(string) string) string {
	e := strings.ReplaceAll(expandPercent(strings.Trim(strings.TrimSpace(entry), `"`), getenv), "/", `\`)
	if len(e) > 3 {
		e = strings.TrimRight(e, `\`)
	}
	return strings.ToLower(e)
}

// expandPercent fills in %NAME% as Windows does: a name without a value stays as it is written.
func expandPercent(s string, getenv func(string) string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '%')
		if i < 0 {
			break
		}
		j := strings.IndexByte(s[i+1:], '%')
		if j < 0 {
			break
		}
		name := s[i+1 : i+1+j]
		v := ""
		if name != "" {
			v = getenv(name)
		}
		if v == "" {
			b.WriteString(s[:i+1+j]) // the second % may start the next name
			s = s[i+1+j:]
			continue
		}
		b.WriteString(s[:i] + v)
		s = s[i+j+2:]
	}
	return b.String() + s
}

// DropPathEntries returns a Windows PATH without the entries that name the folder, and those entries. Every other
// character stays as it was.
func DropPathEntries(value, folder string, getenv func(string) string) (rest string, dropped []string) {
	want := PathEntryKey(folder, getenv)
	var keep []string
	for _, e := range strings.Split(value, ";") {
		if strings.TrimSpace(e) != "" && PathEntryKey(e, getenv) == want {
			dropped = append(dropped, e)
			continue
		}
		keep = append(keep, e)
	}
	return strings.Join(keep, ";"), dropped
}
