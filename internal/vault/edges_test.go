package vault

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/core"
)

func code(err error) string {
	if e := core.As(err); e != nil {
		return e.Code
	}
	return ""
}

// ownGit drops the variables that a git hook sets: run from one, plain git commands would work on the repository of the
// person who runs the tests and not on the test's.
func ownGit(t *testing.T) {
	t.Helper()
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY"} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
}

// repoVault is a vault with its own repository and one commit.
func repoVault(t *testing.T) *Vault {
	t.Helper()
	v := newVault(t)
	if err := v.InitRepo(); err != nil {
		t.Fatal(err)
	}
	if err := v.InitRepo(); err != nil { // a second call finds the repository
		t.Fatal(err)
	}
	if err := v.Write("state/VERSION", []byte("1\n")); err != nil {
		t.Fatal(err)
	}
	if ok, err := v.Commit("first"); err != nil || !ok {
		t.Fatalf("first commit: %v %v", ok, err)
	}
	return v
}

func TestPathsAndLocation(t *testing.T) {
	v := newVault(t)
	if got := v.Rel(v.Path("state", "VERSION")); got != "state/VERSION" {
		t.Fatalf("Rel: %q", got)
	}
	root, dir, err := Locate(t.TempDir(), filepath.Join(v.Root, "elsewhere"))
	if err != nil || dir != filepath.Join(v.Root, "elsewhere") || root != v.Root {
		t.Fatalf("explicit: %q %q %v", root, dir, err)
	}
	ownGit(t)
	plain := t.TempDir()
	if root, dir, err := Locate(plain, ""); err != nil || root != "" || dir != "" {
		t.Fatalf("outside a repository: %q %q %v", root, dir, err)
	}
	if _, err := Open(plain, "", core.SystemClock{}); code(err) != "AR-E0101" {
		t.Fatalf("no vault: %v", err)
	}
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if _, err := Open(repo, "", core.SystemClock{}); code(err) != "AR-E0101" {
		t.Fatalf("a repository without a vault: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".agentready", "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(filepath.Join(repo), "", core.SystemClock{}); code(err) != "AR-E0102" {
		t.Fatalf("a vault without a version: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".agentready", "state", "VERSION"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Open(repo, "", core.SystemClock{})
	if err != nil || got.Dir != filepath.Join(got.Root, ".agentready") {
		t.Fatalf("open: %+v %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".agentready", "state", "VERSION"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(repo, "", core.SystemClock{}); code(err) != "AR-E0102" {
		t.Fatalf("a version that is no number: %v", err)
	}
}

func TestVersionEdges(t *testing.T) {
	v := newVault(t)
	_ = v.Write("state/VERSION", []byte("not a number\n"))
	if _, err := v.Version(); code(err) != "AR-E0102" {
		t.Fatalf("garbage version: %v", err)
	}
	_ = v.Write("state/VERSION", []byte("0\n"))
	if err := v.CheckVersion(); code(err) != "AR-E0102" {
		t.Fatalf("version 0: %v", err)
	}
	if FormatVersion > 1 {
		_ = v.Write("state/VERSION", []byte("1\n"))
		if err := v.CheckVersion(); code(err) != "AR-E0104" {
			t.Fatalf("older vault: %v", err)
		}
	}
	if err := os.Remove(v.Path("state", "VERSION")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(v.Path("state", "VERSION"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Version(); err == nil {
		t.Fatal("an unreadable VERSION is an error")
	}
}

func TestWritesAndReads(t *testing.T) {
	v := newVault(t)
	// A file where a folder is needed makes every write fail with AR-E0106.
	if err := os.WriteFile(v.Path("blocked"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := v.Write("blocked/a.txt", []byte("x")); code(err) != "AR-E0106" {
		t.Fatalf("Write: %v", err)
	}
	if err := v.AppendJSONL("blocked/a.jsonl", map[string]int{"a": 1}); code(err) != "AR-E0106" {
		t.Fatalf("AppendJSONL mkdir: %v", err)
	}
	if err := os.Mkdir(v.Path("state", "dir.jsonl"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := v.AppendJSONL("state/dir.jsonl", 1); code(err) != "AR-E0106" {
		t.Fatalf("AppendJSONL onto a folder: %v", err)
	}
	if err := v.WriteJSON("state/x.json", make(chan int)); code(err) != "AR-E9999" && err == nil {
		t.Fatal("a value JSON cannot hold is refused")
	}
	if err := v.AppendJSONL("state/x.jsonl", make(chan int)); err == nil {
		t.Fatal("a value JSON cannot hold is refused")
	}
	for i := range 2 {
		if err := v.AppendJSONL("state/log.jsonl", map[string]int{"n": i}); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(v.Path("state", "log.jsonl"))
	if string(b) != "{\"n\":0}\n{\"n\":1}\n" {
		t.Fatalf("appended: %q", b)
	}
	var m map[string]int
	if ok, err := v.ReadJSON("state/missing.json", &m); ok || err != nil {
		t.Fatalf("missing: %v %v", ok, err)
	}
	_ = v.Write("state/bad.json", []byte("{"))
	if _, err := v.ReadJSON("state/bad.json", &m); code(err) != "AR-E0102" {
		t.Fatalf("bad JSON: %v", err)
	}
	if _, err := v.ReadJSON("state/dir.jsonl", &m); err == nil {
		t.Fatal("reading a folder is an error")
	}
	_ = v.Write("state/counters.json", []byte("["))
	if _, err := v.LoadCounters(); err == nil {
		t.Fatal("broken counters")
	}
	if _, err := v.Allocate(core.KindTASK); err == nil {
		t.Fatal("allocate on broken counters")
	}
	if err := v.Reserve([]string{"AR-TASK-0001"}); err == nil {
		t.Fatal("reserve on broken counters")
	}
	_ = v.Write("state/counters.json", []byte(`{"TASK": 5}`))
	if err := v.Reserve([]string{"AR-TASK-0002"}); err != nil { // below the counter: nothing to write
		t.Fatal(err)
	}
	if _, ok := v.ReadLock("nolock"); ok {
		t.Fatal("no lock file, no holder")
	}
}

func TestRepositoryHistory(t *testing.T) {
	v := repoVault(t)
	if ok, err := v.Commit("nothing changed"); ok || err != nil {
		t.Fatalf("an empty commit: %v %v", ok, err)
	}
	refused := errors.New("refused")
	v.Guard = func(diff []byte) error {
		if strings.Contains(string(diff), "secret") {
			return refused
		}
		return nil
	}
	_ = v.Write("notes.md", []byte("a secret\n"))
	if ok, err := v.Commit("guarded"); ok || !errors.Is(err, refused) {
		t.Fatalf("guard: %v %v", ok, err)
	}
	if dirty, err := v.Uncommitted(); err != nil || len(dirty) == 0 {
		t.Fatalf("the refused change stays in the working files: %v %v", dirty, err)
	}
	_ = v.Write("notes.md", []byte("plain\n"))
	if ok, err := v.Commit("second"); !ok || err != nil {
		t.Fatalf("second: %v %v", ok, err)
	}
	if err := v.Tag("r1", ""); err != nil {
		t.Fatal(err)
	}
	if err := v.Tag("r1", "again"); err != nil { // the same head: nothing to do
		t.Fatal(err)
	}
	_ = v.Write("notes.md", []byte("third\n"))
	_, _ = v.Commit("third")
	if err := v.Tag("r1", "moved"); err == nil {
		t.Fatal("an existing tag is never moved")
	}
	tags, err := v.Tags()
	if err != nil || len(tags) != 1 || tags[0].Name != "r1" || tags[0].Message != "r1" {
		t.Fatalf("tags: %+v %v", tags, err)
	}
	log, err := v.Log(2)
	if err != nil || len(log) != 2 || log[0].Subject != "third" {
		t.Fatalf("log: %+v %v", log, err)
	}
	if all, _ := v.Log(0); len(all) != 3 {
		t.Fatalf("whole log: %d", len(all))
	}
	if b, ok, err := v.Show("r1", "notes.md"); err != nil || !ok || string(b) != "plain\n" {
		t.Fatalf("show: %q %v %v", b, ok, err)
	}
	if _, ok, err := v.Show("r1", "nope.md"); ok || err != nil {
		t.Fatalf("show missing: %v %v", ok, err)
	}
	if d, err := v.Diff("r1", "", "notes.md"); err != nil || !strings.Contains(d, "+third") {
		t.Fatalf("diff: %q %v", d, err)
	}
	bundle := filepath.Join(t.TempDir(), "vault.bundle")
	if err := v.Bundle(bundle); err != nil {
		t.Fatal(err)
	}
	if err := VerifyBundle(bundle, v.Dir); err != nil {
		t.Fatal(err)
	}
	if err := VerifyBundle(bundle+".missing", v.Dir); code(err) != "AR-E0119" {
		t.Fatalf("missing bundle: %v", err)
	}
	junk := filepath.Join(t.TempDir(), "junk.bundle")
	_ = os.WriteFile(junk, []byte("not a bundle"), 0o644)
	if err := VerifyBundle(junk, v.Dir); code(err) != "AR-E0114" {
		t.Fatalf("junk bundle: %v", err)
	}
	if err := v.Bundle(filepath.Join(v.Root, "no-such-dir", "x.bundle")); err == nil {
		t.Fatal("a bundle into a missing folder fails")
	}
}

func TestEmptyRepository(t *testing.T) {
	v := newVault(t)
	if err := v.InitRepo(); err != nil {
		t.Fatal(err)
	}
	if err := v.Tag("r0", ""); err != nil {
		t.Fatalf("no head, nothing to tag: %v", err)
	}
	if log, err := v.Log(0); err != nil || len(log) != 0 {
		t.Fatalf("empty log: %v %v", log, err)
	}
	if tags, err := v.Tags(); err != nil || len(tags) != 0 {
		t.Fatalf("no tags: %v %v", tags, err)
	}
}

// A vault repository that git cannot read is reported by the calls that write to it, compare in it or copy it; none of
// them says that it did its work.
func TestABrokenRepositoryIsReported(t *testing.T) {
	v := repoVault(t)
	if err := v.Tag("r1", ""); err != nil {
		t.Fatal(err)
	}
	_ = v.Write("notes.md", []byte("changed\n"))
	if err := os.RemoveAll(v.Path(".git", "objects")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(v.Path(".git", "objects"), 0o755); err != nil {
		t.Fatal(err)
	}
	if ok, err := v.Commit("second"); ok || err == nil {
		t.Errorf("Commit: %v %v", ok, err)
	}
	if d, err := v.Diff("r1", "HEAD"); err == nil {
		t.Errorf("Diff: %q", d)
	}
	if err := v.Bundle(filepath.Join(t.TempDir(), "x.bundle")); err == nil {
		t.Error("Bundle")
	}
	if err := os.WriteFile(v.Path(".git", "config"), []byte("[broken\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if tags, err := v.Tags(); err == nil {
		t.Errorf("Tags with a broken configuration: %v", tags)
	}
	if ok, err := v.Commit("third"); ok || err == nil {
		t.Errorf("Commit with a broken configuration: %v %v", ok, err)
	}
	if _, ok, err := v.Show("r1", "notes.md"); ok {
		t.Errorf("Show with a broken configuration: %v", err)
	}
}
