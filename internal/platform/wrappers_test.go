package platform

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// TestTheFileWrappersBehaveAsTheirDocumentationSays covers the thin wrappers that the engine reaches through, so
// their coverage does not depend on which machine runs the tests.
func TestTheFileWrappersBehaveAsTheirDocumentationSays(t *testing.T) {
	dir := t.TempDir()
	deep := filepath.Join(dir, "a", "b")
	if err := MkdirAll(deep); err != nil || !IsDir(deep) {
		t.Fatalf("MkdirAll: %v", err)
	}
	f := filepath.Join(deep, "f.txt")
	if err := WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Chmod(f, 0o600); err != nil {
		t.Fatal(err)
	}
	if st, err := Stat(f); err != nil || st.Size() != 1 {
		t.Fatalf("Stat: %v %v", st, err)
	}
	if !SameFile(f, filepath.Join(dir, "a", ".", "b", "f.txt")) || SameFile(f, filepath.Join(dir, "missing")) {
		t.Fatal("SameFile")
	}
	if _, err := ReadFile(f, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte("xy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(f, 1); err == nil {
		t.Fatal("ReadFile ignored its limit")
	}
	if _, err := ReadFile(filepath.Join(dir, "missing"), 1); err == nil {
		t.Fatal("ReadFile of a missing file with a limit")
	}
	var seen []string
	if err := Walk(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			r, _ := Rel(dir, p)
			seen = append(seen, r)
		}
		return err
	}); err != nil || len(seen) != 1 || seen[0] != "a/b/f.txt" {
		t.Fatalf("Walk: %v %v", seen, err)
	}
	if ToSlash(filepath.Join("a", "b")) != "a/b" {
		t.Fatal("ToSlash")
	}
	if !Within(dir, f) || !Within(dir, dir) || Within(deep, dir) {
		t.Fatal("Within")
	}
	moved := filepath.Join(dir, "c", "d", "g.txt")
	if err := Move(f, moved); err != nil || !Exists(moved) || Exists(f) {
		t.Fatalf("Move: %v", err)
	}
	if es, err := ListDir(filepath.Join(dir, "nowhere")); err != nil || es != nil {
		t.Fatalf("ListDir of a missing directory: %v %v", es, err)
	}
	if es, err := ListDir(filepath.Join(dir, "c")); err != nil || len(es) != 1 {
		t.Fatalf("ListDir: %v %v", es, err)
	}
	if err := RemoveAll(filepath.Join(dir, "c")); err != nil || Exists(moved) {
		t.Fatalf("RemoveAll: %v", err)
	}
	if a, err := Abs("."); err != nil || !filepath.IsAbs(a) {
		t.Fatalf("Abs: %v %v", a, err)
	}
	if wd, err := Getwd(); err != nil || wd == "" {
		t.Fatalf("Getwd: %v", err)
	}
	if exe, err := Executable(); err != nil || !filepath.IsAbs(exe) {
		t.Fatalf("Executable: %v %v", exe, err)
	}
	if NullDevice() != os.DevNull || Hostname() == "" || PID() != os.Getpid() {
		t.Fatal("NullDevice, Hostname or PID")
	}
}

func TestTheEnvironmentAndProcessWrappers(t *testing.T) {
	t.Setenv("AGENTREADY_WRAPPER_TEST", "1")
	if Getenv("AGENTREADY_WRAPPER_TEST") != "1" {
		t.Fatal("Getenv")
	}
	if v, ok := LookupEnv("AGENTREADY_WRAPPER_TEST"); !ok || v != "1" {
		t.Fatal("LookupEnv")
	}
	env := Environ()
	sort.Strings(env)
	if i := sort.SearchStrings(env, "AGENTREADY_WRAPPER_TEST=1"); i == len(env) || env[i] != "AGENTREADY_WRAPPER_TEST=1" {
		t.Fatal("Environ")
	}
	if _, err := LookPath("agentready-no-such-program"); err == nil {
		t.Fatal("LookPath found a program that does not exist")
	}
	_ = StdinIsTerminal()
	_ = StdoutIsTerminal()

	n := 0
	done, err := Retry(time.Second, time.Millisecond, func() (bool, error) { n++; return n == 3, nil })
	if !done || err != nil || n != 3 {
		t.Fatalf("Retry: %v %v after %d tries", done, err, n)
	}
	if done, _ := Retry(0, time.Millisecond, func() (bool, error) { return false, nil }); done {
		t.Fatal("Retry did not time out")
	}
	stop := errors.New("stop")
	if _, err := Retry(time.Second, time.Millisecond, func() (bool, error) { return false, stop }); !errors.Is(err, stop) {
		t.Fatalf("Retry lost the error: %v", err)
	}
}
