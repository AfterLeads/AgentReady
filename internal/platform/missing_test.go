package platform

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Missing says of an error that a path is not there — a path that does not exist, and a path that
// leads through a file — alike on every platform: the systems name the second case differently,
// and a caller gets one answer. Any other failure is not that, and no error is not.
func TestMissingAnswersAlikeOnEveryPlatform(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(filepath.Join(root, "nowhere")); !Missing(err) {
		t.Fatalf("a path that does not exist is missing, got %v", err)
	}
	for _, through := range []string{filepath.Join("file", "child"), filepath.Join("file", "a", "b")} {
		if _, err := os.ReadFile(filepath.Join(root, through)); !Missing(err) {
			t.Fatalf("%s, a path that leads through a file, is missing on this platform too, got %v", through, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "file", "child")); !Missing(err) {
		t.Fatalf("the same of Stat, got %v", err)
	}
	// On systems where a path through a file reports ENOTDIR rather than ENOENT, Missing answers
	// true as well — asserted directly so the branch is covered on every platform.
	if !Missing(&os.PathError{Op: "open", Path: "file/child", Err: syscall.ENOTDIR}) {
		t.Fatalf("ENOTDIR wrapped in a PathError is missing")
	}
	folder, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = folder.Close() }()
	if _, err := folder.Read(make([]byte, 1)); err != nil && Missing(err) {
		t.Errorf("a folder that cannot be read as a file is there, got %v", err)
	}
	if Missing(nil) || Missing(errors.New("not a path")) {
		t.Errorf("no error and an error about no path are not missing")
	}
}
