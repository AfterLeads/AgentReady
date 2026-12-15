package gitx_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/testkit"
)

// The top level and common directory are remembered between calls, and the answers still follow the file system:
// a directory that becomes a repository of its own, or a repository that goes away, is seen at the next call.
func TestRememberedLocationsFollowTheFileSystem(t *testing.T) {
	testkit.Isolate(t)
	top := t.TempDir()
	testkit.Git(t, top, "init", "-q", "-b", "main")
	sub := filepath.Join(top, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	var runs atomic.Int32
	stop := platform.ObserveCommands(func([]string) { runs.Add(1) })
	defer stop()
	same := func(got, want string) bool {
		g, err1 := os.Stat(filepath.FromSlash(got))
		w, err2 := os.Stat(want)
		return err1 == nil && err2 == nil && os.SameFile(g, w)
	}
	topLevel := func(dir, want string) {
		t.Helper()
		got, err := gitx.TopLevel(dir)
		if err != nil || (want == "" && got != "") || (want != "" && !same(got, want)) {
			t.Fatalf("TopLevel(%s) = %q %v, want %q", dir, got, err, want)
		}
	}

	topLevel(sub, top)
	before := runs.Load()
	topLevel(sub, top)
	common1, err := gitx.Repo{Dir: top}.CommonDir()
	if err != nil {
		t.Fatal(err)
	}
	afterFirst := runs.Load()
	if _, err := (gitx.Repo{Dir: top}).CommonDir(); err != nil {
		t.Fatal(err)
	}
	if runs.Load() != before+1 || afterFirst != before+1 {
		t.Fatalf("remembered answers still ran git: %d runs, want 1", runs.Load()-before)
	}
	if !same(common1, filepath.Join(top, ".git")) {
		t.Fatalf("common dir %q", common1)
	}

	testkit.Git(t, filepath.Join(top, "a"), "init", "-q", "-b", "main")
	topLevel(sub, filepath.Join(top, "a"))
	if err := os.RemoveAll(filepath.Join(top, "a", ".git")); err != nil {
		t.Fatal(err)
	}
	topLevel(sub, top)

	// A linked worktree in place of the main .git changes the common directory.
	other := t.TempDir()
	testkit.Git(t, other, "init", "-q", "-b", "main")
	testkit.Git(t, other, "commit", "-q", "--allow-empty", "-m", "root")
	if err := os.RemoveAll(filepath.Join(top, ".git")); err != nil {
		t.Fatal(err)
	}
	topLevel(sub, "")
	if err := os.RemoveAll(top); err != nil {
		t.Fatal(err)
	}
	testkit.Git(t, other, "worktree", "add", "-q", "-b", "side", top)
	common2, err := gitx.Repo{Dir: top}.CommonDir()
	if err != nil || !same(common2, filepath.Join(other, ".git")) || strings.EqualFold(common1, common2) {
		t.Fatalf("common dir after the move: %q %v", common2, err)
	}
}

// Position gives the same answers as Branch, Head and Status asked one by one.
func TestPositionAgreesWithItsParts(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	testkit.Git(t, dir, "init", "-q", "-b", "trunk")
	r := gitx.Repo{Dir: dir}
	check := func(when string) {
		t.Helper()
		pos, err := r.Position(nil)
		if err != nil {
			t.Fatal(when, err)
		}
		branch, _ := r.Branch()
		head, _ := r.Head()
		st, _ := r.Status(nil)
		if pos.Branch != branch || pos.Head != head || len(pos.Changes) != len(st) {
			t.Fatalf("%s: position %+v, parts %q %q %+v", when, pos, branch, head, st)
		}
		for i := range st {
			if pos.Changes[i] != st[i] {
				t.Fatalf("%s: entry %d is %+v, status says %+v", when, i, pos.Changes[i], st[i])
			}
		}
	}
	check("unborn")
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a b.txt", "one\ntwo\nthree\nfour\n")
	write("keep.txt", "k\n")
	check("untracked with a space")
	testkit.Git(t, dir, "add", "-A")
	testkit.Git(t, dir, "commit", "-q", "-m", "root")
	check("clean")
	testkit.Git(t, dir, "mv", "a b.txt", "moved.txt")
	write("keep.txt", "k2\n")
	write("new.txt", "n\n")
	check("renamed, changed and new")
	testkit.Git(t, dir, "commit", "-q", "-am", "next")
	testkit.Git(t, dir, "checkout", "-q", "--detach")
	check("detached")
	testkit.Git(t, dir, "checkout", "-q", "-b", "(detached)")
	check("a branch named like a detached head")
	pos, _ := r.Position(func(p string) bool { return p == "new.txt" })
	if len(pos.Changes) != 0 {
		t.Fatalf("skipped path still listed: %+v", pos.Changes)
	}
}
