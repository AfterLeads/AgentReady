package gitx

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// mergeRepo builds main and side from one base: side and main change different lines of both.txt (a clean merge),
// the same line of same.txt (a conflict), and side deletes gone.txt that main changes (a conflict).
func mergeRepo(t *testing.T) Repo {
	t.Helper()
	dir := t.TempDir()
	r := Repo{Dir: dir, Extra: []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@localhost", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@localhost"}}
	run := func(args ...string) {
		t.Helper()
		if _, err := r.Run(args...); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lines := strings.Repeat("x\n", 8)
	run("init", "-q", "-b", "main")
	write("both.txt", "first\n"+lines+"last\n")
	write("same.txt", "one\n")
	write("gone.txt", "keep\n")
	run("add", "-A")
	run("commit", "-q", "-m", "base")
	run("checkout", "-q", "-b", "side")
	write("both.txt", "FIRST\n"+lines+"last\n")
	write("same.txt", "side\n")
	run("rm", "-q", "gone.txt")
	run("commit", "-q", "-am", "side")
	run("checkout", "-q", "main")
	write("both.txt", "first\n"+lines+"LAST\n")
	write("same.txt", "main\n")
	write("gone.txt", "changed\n")
	run("commit", "-q", "-am", "main")
	return r
}

func TestTheTrialMergeOfAnOlderGitAgreesWithMergeTree(t *testing.T) {
	r := mergeRepo(t)
	want := []string{"gone.txt", "same.txt"}
	got, err := r.trialMergeByIndex("main", "side")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("by index: %v %v, want %v", got, err, want)
	}
	files, err := r.TrialMerge("main", "side")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("TrialMerge: %v", files)
	}
	if clean, err := r.trialMergeByIndex("main", "main~1"); err != nil || len(clean) != 0 {
		t.Fatalf("an ancestor merges cleanly: %v %v", clean, err)
	}
	if status, _ := r.Run("status", "--porcelain"); status != "" {
		t.Fatalf("the trial merge touched the working tree: %q", status)
	}
}

func TestATrialMergeIsCleanForAnAncestorAndRefusesUnknownCommits(t *testing.T) {
	r := mergeRepo(t)
	if files, err := r.TrialMerge("main", "main~1"); err != nil || len(files) != 0 {
		t.Fatalf("an ancestor merges cleanly: %v %v", files, err)
	}
	if _, err := r.TrialMerge("main", "no-such-branch"); err == nil {
		t.Fatal("TrialMerge accepted an unknown commit")
	}
	if _, err := r.trialMergeByIndex("main", "no-such-branch"); err == nil {
		t.Fatal("trialMergeByIndex accepted an unknown commit")
	}
	if _, err := r.mergeBlobs(t.TempDir(), "0000000000000000000000000000000000000000", "x", "y"); err == nil {
		t.Fatal("mergeBlobs read a blob that does not exist")
	}
	if has([]string{"a"}, "b") || !has([]string{"a", "b"}, "b") {
		t.Fatal("has")
	}
}

// TestATrialMergeNamesAConflictingFileAsItIsWritten: a file whose name holds non-ASCII letters and a space is named as
// it is written, not in git's quoted octal form.
func TestATrialMergeNamesAConflictingFileAsItIsWritten(t *testing.T) {
	r := mergeRepo(t)
	name := "سجل ملف.txt"
	path := filepath.Join(r.Dir, name)
	step := func(text string, args ...string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, a := range [][]string{{"add", "-A"}, append([]string{"commit", "-q", "-m"}, args...)} {
			if _, err := r.Run(a...); err != nil {
				t.Fatal(err)
			}
		}
	}
	step("base\n", "base2")
	if _, err := r.Run("checkout", "-q", "-b", "side2"); err != nil {
		t.Fatal(err)
	}
	step("side\n", "side2")
	if _, err := r.Run("checkout", "-q", "main"); err != nil {
		t.Fatal(err)
	}
	step("main\n", "main2")
	files, err := r.TrialMerge("main", "side2")
	if err != nil || !reflect.DeepEqual(files, []string{name}) {
		t.Fatalf("TrialMerge = %q %v, want [%q]", files, err, name)
	}
}
