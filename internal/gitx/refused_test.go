package gitx_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/testkit"
)

func TestWindowsRefusesTheNamesGitForWindowsRefuses(t *testing.T) {
	for p, want := range map[string]bool{
		"src/aux.txt": true, "AUX": true, "docs/Com1.md": true, "lpt9": true, "nul.tar.gz": true, "conout$": true,
		"notes./a": true, "a /b": true, "a:b.txt": true, "a?b": true, "tab\tname": true,
		"src/auxiliary.go": false, "com10.txt": false, "console/a.go": false, "ok/name.go": false, ".github/x.yml": false,
	} {
		if got := gitx.WindowsRefuses(p); got != want {
			t.Errorf("%q: %v, want %v", p, got, want)
		}
	}
}

// TestWorkTreeLeavesOutNamesGitRefuses: a working-tree snapshot leaves out an untracked file git would refuse to
// index, instead of failing as a whole, and names it literally, so that a name with pattern characters leaves out
// nothing else.
func TestWorkTreeLeavesOutNamesGitRefuses(t *testing.T) {
	testkit.Isolate(t)
	defer gitx.SetRefusesName(func(p string) bool { return gitx.WindowsRefuses(p) || p == "src/[ab].txt" })()
	dir := t.TempDir()
	testkit.Git(t, dir, "init", "-q", "-b", "main")
	testkit.WriteFile(t, dir, "tracked.txt", "one\n")
	testkit.Git(t, dir, "add", "-A")
	testkit.Git(t, dir, "commit", "-q", "-m", "chore: start")
	testkit.WriteFile(t, dir, "src/aux.txt", "device name\n")
	testkit.WriteFile(t, dir, "src/[ab].txt", "pattern characters\n")
	testkit.WriteFile(t, dir, "src/a.txt", "new\n")
	testkit.WriteFile(t, dir, "tracked.txt", "two\n")
	_, tree, err := gitx.Repo{Dir: dir}.WorkTree(filepath.Join(t.TempDir(), "index"), []string{".agentready"})
	if err != nil {
		t.Fatal(err)
	}
	files := testkit.Git(t, dir, "ls-tree", "-r", "--name-only", tree)
	if strings.Contains(files, "aux.txt") || strings.Contains(files, "[ab]") || !strings.Contains(files, "src/a.txt") ||
		testkit.Git(t, dir, "show", tree+":tracked.txt") != "two" {
		t.Fatalf("snapshot: %s", files)
	}
}
