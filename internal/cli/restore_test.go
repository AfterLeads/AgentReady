package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// TestAR_AC_01357_AgentCommitsCarryATraceNote: a commit made in an agent session gets a note under
// refs/notes/agentready with the session, tool, model and task; with evidence.trace_notes off it gets none.
func TestAR_AC_01357_AgentCommitsCarryATraceNote(t *testing.T) {
	p := newDoneProject(t, "")
	testkit.WriteFile(t, p.dir, "internal/auth/trace.txt", "one\n")
	commit(t, p.dir, "feat: first traced change", p.task)
	note := strings.TrimSpace(testkit.Git(t, p.dir, "notes", "--ref=refs/notes/agentready", "show", "HEAD"))
	for _, want := range []string{"agentready trace", "session: AR-SES-", "role: implementer", "task: " + p.task, "tool: ", "model: "} {
		if !strings.Contains(note, want) {
			t.Fatalf("the note misses %q:\n%s", want, note)
		}
	}
	if strings.Contains(note, "Readable") {
		t.Fatalf("the note holds identifiers only, never titles:\n%s", note)
	}
	cfg := filepath.Join(p.dir, ".agentready", "config.yaml")
	b, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(b), "trace_notes: true", "trace_notes: false", 1)
	if text == string(b) {
		t.Fatal("config.yaml has no trace_notes line")
	}
	if err := os.WriteFile(cfg, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, p.dir, "internal/auth/trace.txt", "two\n")
	commit(t, p.dir, "feat: second change", p.task)
	head := testkit.Git(t, p.dir, "rev-parse", "HEAD")
	if all := testkit.Git(t, p.dir, "notes", "--ref=refs/notes/agentready", "list"); strings.Contains(all, head) {
		t.Fatalf("with trace_notes off the commit has no note:\n%s", all)
	}
}

// TestAR_AC_01358_RestorePutsACheckpointsFilesBackAndUndoReversesIt: checkpoint restore writes the snapshot's files,
// removes the ones it lacks, keeps a checkpoint of what it replaced, and undo puts that back; at another commit it is
// refused.
func TestAR_AC_01358_RestorePutsACheckpointsFilesBackAndUndoReversesIt(t *testing.T) {
	p := newDoneProject(t, "")
	r := p.r
	testkit.WriteFile(t, p.dir, "internal/auth/a.txt", "one\n")
	testkit.WriteFile(t, p.dir, "internal/auth/b.txt", "keep\n")
	ck, _ := data(t, r.Must(t, "checkpoint", "--note", "before the experiment", "--json"))["id"].(string)
	if !strings.HasPrefix(ck, "AR-CKP-") {
		t.Fatalf("checkpoint id %q", ck)
	}
	testkit.WriteFile(t, p.dir, "internal/auth/a.txt", "two\n")
	if err := os.Remove(filepath.Join(p.dir, "internal/auth/b.txt")); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, p.dir, "internal/auth/c.txt", "experiment\n")

	list := r.Must(t, "checkpoint", "list")
	if !strings.Contains(list.Stdout, ck) || !strings.Contains(list.Stdout, "before the experiment") {
		t.Fatalf("checkpoint list:\n%s", list.Stdout)
	}
	res := data(t, r.Must(t, "checkpoint", "restore", strings.TrimPrefix(ck, "AR-CKP-"), "--json"))
	files, _ := res["files"].([]any)
	if len(files) != 3 {
		t.Fatalf("restored files %v", files)
	}
	backup, _ := res["backup"].(string)
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(p.dir, rel))
		if err != nil {
			return "<missing>"
		}
		return string(b)
	}
	if read("internal/auth/a.txt") != "one\n" || read("internal/auth/b.txt") != "keep\n" || read("internal/auth/c.txt") != "<missing>" {
		t.Fatalf("after restore: a=%q b=%q c=%q", read("internal/auth/a.txt"), read("internal/auth/b.txt"), read("internal/auth/c.txt"))
	}
	if n := eventCount(t, r, "checkpoint.restored"); n != 1 {
		t.Fatalf("checkpoint.restored recorded %d times", n)
	}
	if !strings.Contains(r.Must(t, "checkpoint", "list").Stdout, backup) {
		t.Fatalf("the backup %s is listed", backup)
	}

	und := r.Must(t, "undo", "--list")
	if !strings.Contains(und.Stdout, "the restore of "+ck) {
		t.Fatalf("undo --list:\n%s", und.Stdout)
	}
	r.Must(t, "undo")
	if read("internal/auth/a.txt") != "two\n" || read("internal/auth/b.txt") != "<missing>" || read("internal/auth/c.txt") != "experiment\n" {
		t.Fatalf("after undo: a=%q b=%q c=%q", read("internal/auth/a.txt"), read("internal/auth/b.txt"), read("internal/auth/c.txt"))
	}

	commit(t, p.dir, "feat: keep the experiment", p.task)
	if res := r.Run("checkpoint", "restore", ck, "--json"); res.Code != 7 || errCode(t, res) != "AR-E0991" {
		t.Fatalf("restore at another commit: %d %s %s", res.Code, errCode(t, res), res.Stderr)
	}
	if res := r.Run("checkpoint", "restore", "AR-CKP-9999"); res.Code != 9 {
		t.Fatalf("unknown checkpoint: %d %s", res.Code, res.Stderr)
	}
}

// TestRestoreWritesFilesBackAsTheyWereNotAsTheRepositoryStoresThem: the snapshot holds a file as 'git add' made it,
// through its clean filter (a Git LFS pointer, for one); restore and its undo put back the file itself, through the
// smudge filter, as a checkout would.
func TestRestoreWritesFilesBackAsTheyWereNotAsTheRepositoryStoresThem(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	testkit.Git(t, dir, "config", "filter.up.clean", "tr a-z A-Z")
	testkit.Git(t, dir, "config", "filter.up.smudge", "tr A-Z a-z")
	testkit.WriteFile(t, dir, ".gitattributes", "*.dat filter=up\n")
	testkit.WriteFile(t, dir, "f.dat", "hello\n")
	testkit.Git(t, dir, "add", ".gitattributes", "f.dat")
	testkit.Git(t, dir, "commit", "-q", "-m", "chore: filtered file")
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	testkit.WriteFile(t, dir, "f.dat", "hello world\n")
	ck, _ := data(t, r.Must(t, "checkpoint", "--json"))["id"].(string)
	testkit.WriteFile(t, dir, "f.dat", "changed\n")
	r.Must(t, "checkpoint", "restore", ck)
	read := func() string {
		b, err := os.ReadFile(filepath.Join(dir, "f.dat"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got := read(); got != "hello world\n" {
		t.Fatalf("restored f.dat = %q, want the file as it was", got)
	}
	r.Must(t, "undo")
	if got := read(); got != "changed\n" {
		t.Fatalf("undone f.dat = %q, want the file as it was", got)
	}
}
