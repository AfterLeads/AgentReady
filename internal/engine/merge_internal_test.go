package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/afterleads/agentready/internal/gitx"
)

// ownGit drops the variables that a git hook sets: run from one, plain git commands would work on the repository of the
// person who runs the tests and not on the test's.
func ownGit(t *testing.T) {
	t.Helper()
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY"} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
}

// TestUnmergedNamesEachConflictWhole: a conflicting file whose name holds spaces is named once, whole, not as its
// words.
func TestUnmergedNamesEachConflictWhole(t *testing.T) {
	ownGit(t)
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "init.defaultBranch=main"}, args...)...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil && args[0] != "merge" {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(dir, "my notes.txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("base\n")
	git("add", "-A")
	git("commit", "-qm", "base")
	git("switch", "-qc", "other")
	write("other\n")
	git("commit", "-qam", "other")
	git("switch", "-q", "main")
	write("main\n")
	git("commit", "-qam", "main")
	git("merge", "--no-ff", "--no-commit", "other")
	if got := unmerged(gitx.Repo{Dir: dir}); !slices.Equal(got, []string{"my notes.txt"}) {
		t.Fatalf("unmerged = %q", got)
	}
}

// TestChangedSinceNamesFilesAsTheyAreWritten: the files a feature changes, for overlaps and the merge preview, carry
// their names as written, a name with Arabic letters and a space included.
func TestChangedSinceNamesFilesAsTheyAreWritten(t *testing.T) {
	ownGit(t)
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@localhost"}, args...)...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "root")
	git("switch", "-q", "-c", "feat")
	name := "تقرير ملف.md"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "feat")
	e := &Engine{Repo: gitx.Repo{Dir: dir}}
	files, err := e.changedSince("main", "refs/heads/feat")
	if err != nil || !slices.Equal(files, []string{name}) {
		t.Fatalf("changedSince = %q %v, want [%q]", files, err, name)
	}
}
