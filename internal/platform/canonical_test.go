package platform

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCanonicalResolvesASecondNameOfAFolder: a folder reached through a symbolic link (macOS's /var is one) has one
// canonical spelling, also for names under it that do not exist yet, and Within compares that spelling, so the
// containment checks built on it hold however the folder was written.
func TestCanonicalResolvesASecondNameOfAFolder(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	if err := os.MkdirAll(filepath.Join(target, "proj"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("this system does not let the test make a symbolic link: %v", err)
	}
	want := Canonical(filepath.Join(target, "proj"))
	if got := Canonical(filepath.Join(link, "proj")); got != want {
		t.Fatalf("linked folder: %s, want %s", got, want)
	}
	if got := Canonical(filepath.Join(link, "proj", "new", "file.txt")); got != filepath.Join(want, "new", "file.txt") {
		t.Fatalf("a name that does not exist yet: %s", got)
	}
	if !Within(filepath.Join(target, "proj"), filepath.Join(link, "proj", ".agentready", "x")) ||
		!Within(filepath.Join(link, "proj"), filepath.Join(target, "proj", "x")) {
		t.Fatal("a path written through the link lies inside the folder written without it, and the other way round")
	}
	if Within(filepath.Join(link, "proj"), filepath.Join(target, "other")) {
		t.Fatal("outside stays outside")
	}
}
