// Package platform is the only package that touches the operating system: files, processes, terminals and user
// directories. Every write is atomic.
package platform

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Normalise converts text to the stored form: UTF-8 without a byte-order mark, LF line endings, a final newline.
// Empty input stays empty.
func Normalise(b []byte) []byte {
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	if bytes.IndexByte(b, '\r') >= 0 {
		b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
		b = bytes.ReplaceAll(b, []byte("\r"), []byte("\n"))
	}
	if len(b) > 0 && b[len(b)-1] != '\n' {
		b = append(b, '\n')
	}
	return b
}

// WriteFile writes data to path atomically: a temporary file in the same directory, fsync, rename. A failure never
// leaves a partial file and never removes an existing file. Parent directories are created.
func WriteFile(path string, data []byte, perm fs.FileMode) error {
	Fault("write.before")
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, perm); err != nil {
		return err
	}
	Fault("write.mid")
	if err := renameRetry(name, path); err != nil {
		return err
	}
	ok = true
	syncDir(dir)
	Fault("write.after")
	return nil
}

// WriteText normalises text and writes it atomically with mode 0644.
func WriteText(path string, text []byte) error { return WriteFile(path, Normalise(text), 0o644) }

// renameRetry renames, retrying on Windows where a reader may hold the target open for a moment.
func renameRetry(from, to string) error {
	var err error
	delay := 10 * time.Millisecond
	for i := 0; i < 8; i++ {
		if err = os.Rename(from, to); err == nil || runtime.GOOS != "windows" {
			return err
		}
		time.Sleep(delay)
		delay *= 2
	}
	return err
}

func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// AppendSync appends data to path and fsyncs it. It is used only by the event log, which owns its own torn-line
// repair; every other write goes through WriteFile.
func AppendSync(path string, data []byte) error {
	Fault("append.before")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	Fault("append.after")
	return f.Close()
}

// TruncateTo shortens a file to size bytes (torn-line repair of the event log).
func TruncateTo(path string, size int64) error { return os.Truncate(path, size) }

// CreateExclusive creates path only if it does not exist (lock files). It returns fs.ErrExist when it does.
func CreateExclusive(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// Remove removes one engine-owned file (locks, tokens, temporary files). User files are never removed: they are
// moved to a backup with Move. On Windows a removal is refused while another process has the file open for a moment
// (Busy), so it is tried again for up to about a second.
func Remove(path string) error {
	var err error
	delay := 10 * time.Millisecond
	for i := 0; i < 8; i++ {
		err = os.Remove(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if !Busy(err) {
			return err
		}
		time.Sleep(delay)
		delay *= 2
	}
	return err
}

// RemoveAll removes an engine-owned directory tree (temporary test or cache directories only).
func RemoveAll(path string) error { return os.RemoveAll(path) }

// Move renames a file or directory, creating the destination's parent.
func Move(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return renameRetry(from, to)
}

// MkdirAll creates a directory and its parents.
func MkdirAll(path string) error { return os.MkdirAll(path, 0o755) }

// ReadFile reads a whole file, refusing files larger than limit bytes (0 = no limit).
func ReadFile(path string, limit int64) ([]byte, error) {
	if limit > 0 {
		st, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if st.Size() > limit {
			return nil, fmt.Errorf("%s is %d bytes, larger than the limit of %d", path, st.Size(), limit)
		}
	}
	return os.ReadFile(path)
}

// Exists reports whether path exists.
func Exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// IsDir reports whether path is a directory.
func IsDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// IsFile reports whether path is a regular file itself, not a link to one.
func IsFile(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular()
}

// IsLink reports whether path is a symbolic link.
func IsLink(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode()&fs.ModeSymlink != 0
}

// Chmod changes a file's mode.
func Chmod(path string, mode fs.FileMode) error { return os.Chmod(path, mode) }

// ToSlash converts an OS path to the stored, forward-slash form.
func ToSlash(p string) string { return filepath.ToSlash(p) }

// Rel returns target relative to base in stored form.
func Rel(base, target string) (string, error) {
	r, err := filepath.Rel(base, target)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(r), nil
}

// Within reports whether target lies inside base (or equals it). Both are compared in their canonical form, so a
// folder spelled two ways (a Windows short name, a symbolic link such as macOS's /var) is still the same folder.
func Within(base, target string) bool {
	r, err := filepath.Rel(Canonical(base), Canonical(target))
	if err != nil {
		return false
	}
	return r == "." || (r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)))
}

// Canonical returns p as a clean absolute path in the one spelling the file system gives it: symbolic links and
// junctions resolved and, on Windows, short 8.3 names (C:\Users\RUNNER~1) expanded to the long ones, each name in
// its stored case. The same folder reaches AgentReady spelled differently: the process's working directory or
// %TEMP% in short names, git's paths in long ones; macOS's /var is a link to /private/var. Comparing canonical forms
// keeps containment checks exact. Names that do not exist yet are kept as written under their nearest existing
// parent, which is resolved.
func Canonical(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	// A Windows network share (\\server\share) is kept as written: resolving it would reach the network, and a guard
	// decision must not wait on a server that may not answer.
	if strings.HasPrefix(filepath.VolumeName(abs), `\\`) {
		return abs
	}
	rest := ""
	for dir := abs; ; {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return abs
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
}

// Abs returns an absolute, clean path.
func Abs(p string) (string, error) { return filepath.Abs(p) }

// Executable returns the absolute path of the running binary with symlinks resolved.
func Executable() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p, nil
}

// Getwd returns the working directory.
func Getwd() (string, error) { return os.Getwd() }

// Getenv reads an environment variable.
func Getenv(k string) string { return os.Getenv(k) }

// LookupEnv reads an environment variable and whether it is set.
func LookupEnv(k string) (string, bool) { return os.LookupEnv(k) }

// SameFile reports whether two paths name the same file; a path that cannot be read is never the same.
func SameFile(a, b string) bool {
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}

// Environ returns the process environment.
func Environ() []string { return os.Environ() }

var hostname = os.Hostname

// NameHost makes Hostname answer name until restore is called. It is for tests, which else would run with another name
// on every machine and could fail on one of them only.
func NameHost(name string) (restore func()) {
	old := hostname
	hostname = func() (string, error) { return name, nil }
	return func() { hostname = old }
}

// Hostname returns the host name, or "unknown".
func Hostname() string {
	h, err := hostname()
	if err != nil {
		return "unknown"
	}
	return h
}

// PID returns the process identifier.
func PID() int { return os.Getpid() }

// ListDir returns the names of the entries of dir, sorted; a missing directory yields nothing.
func ListDir(dir string) ([]fs.DirEntry, error) {
	es, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return es, err
}

// Walk walks a tree in lexical order.
func Walk(root string, fn fs.WalkDirFunc) error { return filepath.WalkDir(root, fn) }

// Stat returns file information.
func Stat(p string) (fs.FileInfo, error) { return os.Stat(p) }

// NullDevice is the operating system's null device, used to disable hooks for engine commits.
func NullDevice() string { return os.DevNull }

func dirOf(p string) string { return filepath.Dir(p) }

// ReadZip calls fn for every regular file in the zip archive at path, in archive order, stopping at fn's first error.
// Each entry is read whole, refusing entries larger than limit bytes (0 = no limit).
func ReadZip(path string, limit int64, fn func(name string, data []byte) error) error {
	r, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if limit > 0 && f.UncompressedSize64 > uint64(limit) {
			return fmt.Errorf("%s in %s is %d bytes, larger than the limit of %d", f.Name, path, f.UncompressedSize64, limit)
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return err
		}
		if err := fn(f.Name, b); err != nil {
			return err
		}
	}
	return nil
}
