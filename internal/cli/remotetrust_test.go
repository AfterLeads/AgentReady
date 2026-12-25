package cli_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/hooks"
	"github.com/afterleads/agentready/internal/testkit"
)

// trustProject is a repository whose origin is a bare repository beside it, set up with the hooks.
type trustProject struct {
	r         *testkit.Runner
	dir, bare string
}

func newTrustProject(t *testing.T) *trustProject { return newTrustProjectWith(t, func(string) {}) }

// newTrustProjectWith changes the repository before AgentReady is set up in it.
func newTrustProjectWith(t *testing.T, before func(dir string)) *trustProject {
	t.Helper()
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	bare := bareCopy(t, dir)
	testkit.Git(t, dir, "remote", "add", "origin", bare)
	testkit.Git(t, dir, "fetch", "-q", "origin")
	testkit.Git(t, dir, "branch", "-q", "--set-upstream-to=origin/main", "main")
	before(dir)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init")
	return &trustProject{r: r, dir: dir, bare: bare}
}

// bareCopy is a new bare repository that holds main as dir has it.
func bareCopy(t *testing.T, dir string) string {
	t.Helper()
	bare := filepath.Join(t.TempDir(), "remote.git")
	testkit.Git(t, filepath.Dir(bare), "init", "-q", "--bare", "-b", "main", bare)
	testkit.Git(t, dir, "-c", "core.hooksPath="+os.DevNull, "push", "-q", bare, "main")
	return bare
}

// evil makes a commit on a feature branch that stands on main and that nobody reviewed. The branch stays; main is
// checked out again.
func (p *trustProject) evil(t *testing.T) string {
	t.Helper()
	testkit.Git(t, p.dir, "switch", "-q", "-c", "feat/evil")
	testkit.WriteFile(t, p.dir, "evil.txt", "nobody reviewed this\n")
	testkit.Git(t, p.dir, "add", "-A")
	testkit.Git(t, p.dir, "commit", "-q", "-m", "feat: evil")
	oid := testkit.Git(t, p.dir, "rev-parse", "HEAD")
	testkit.Git(t, p.dir, "switch", "-q", "main")
	return oid
}

// evilRemote is a remote whose main holds the unreviewed commit.
func (p *trustProject) evilRemote(t *testing.T) string {
	t.Helper()
	other := bareCopy(t, p.dir)
	testkit.Git(t, p.dir, "-c", "core.hooksPath="+os.DevNull, "push", "-q", other, "feat/evil:main")
	return other
}

func (p *trustProject) main(t *testing.T) string { return testkit.Git(t, p.dir, "rev-parse", "main") }

// refused runs git, expects a refusal with the code, and main where it was.
func (p *trustProject) refused(t *testing.T, code string, args ...string) string {
	t.Helper()
	before := p.main(t)
	n, out := gitTry(t, p.dir, args...)
	if n == 0 || !strings.Contains(out, code) {
		t.Errorf("git %v: exit %d, want a refusal with %s\n%s", args, n, code, out)
	}
	if after := p.main(t); after != before {
		t.Fatalf("git %v moved main from %s to %s", args, before, after)
	}
	return out
}

// moves runs git and expects main at the commit afterwards.
func (p *trustProject) moves(t *testing.T, to string, args ...string) {
	t.Helper()
	if n, out := gitTry(t, p.dir, args...); n != 0 {
		t.Fatalf("git %v: exit %d\n%s", args, n, out)
	}
	if got := p.main(t); got != to {
		t.Fatalf("git %v: main is at %s, want %s", args, got, to)
	}
}

// bypass moves main to the commit without the hooks.
func (p *trustProject) bypass(t *testing.T, oid string) {
	t.Helper()
	testkit.Git(t, p.dir, "-c", "core.hooksPath="+os.DevNull, "merge", "-q", "--ff-only", oid)
}

func hasEscalation(t *testing.T, r *testkit.Runner) (int, []string, map[string]any) {
	t.Helper()
	code, d := resumeReport(t, r, "--check")
	return code, strList(d["escalations"]), d
}

// --- what must keep working -------------------------------------------------------------------------------------------

func TestAPullMovesAProtectedBranchWithOneQuestion(t *testing.T) {
	log := filepath.Join(t.TempDir(), "connections")
	p := newTrustProjectWith(t, func(dir string) {
		serve := script(t, filepath.Join(filepath.Dir(log), "upload-pack"), "echo connected >> '"+filepath.ToSlash(log)+"'\nexec git-upload-pack \"$@\"")
		testkit.Git(t, dir, "config", "remote.origin.uploadpack", serve)
	})
	seen := 0
	connections := func() int {
		n := strings.Count(readOr(t, log), "connected") - seen
		seen += n
		return n
	}
	connections()
	p.moves(t, remoteCommit(t, p.bare, "a.txt", "a\n"), "pull", "-q")
	if n := connections(); n != 2 { // the fetch and the question
		t.Fatalf("a pull connected %d times, want 2", n)
	}
	p.moves(t, remoteCommit(t, p.bare, "b.txt", "b\n"), "pull", "-q", "--rebase")
	if n := connections(); n != 2 {
		t.Fatalf("a pull --rebase connected %d times, want 2", n)
	}
	testkit.Git(t, p.dir, "pull", "-q") // nothing new
	testkit.Git(t, p.dir, "branch", "topic")
	remoteCommit(t, p.bare, "c.txt", "c\n")
	testkit.Git(t, p.dir, "fetch", "-q", "origin")
	if n := connections(); n != 2 {
		t.Fatalf("two fetches that move no protected branch connected %d times", n)
	}
	if code, esc, d := hasEscalation(t, p.r); code != 0 || len(esc) != 0 {
		t.Fatalf("pulled history is reported: %d %v", code, d["checks"])
	}
	if n := connections(); n != 0 {
		t.Fatalf("the check asked %d times for a remembered tip", n)
	}
}

func TestAFetchThenAFastForwardMovesAProtectedBranch(t *testing.T) {
	p := newTrustProject(t)
	remoteCommit(t, p.bare, "a.txt", "a\n")
	tip := remoteCommit(t, p.bare, "b.txt", "b\n")
	testkit.Git(t, p.dir, "fetch", "-q", "origin")
	mid := testkit.Git(t, p.dir, "rev-parse", "origin/main~1")
	p.moves(t, mid, "merge", "-q", "--ff-only", "origin/main~1") // behind the remote's tip
	p.moves(t, tip, "merge", "-q", "--ff-only", "origin/main")
	// Backwards is no fast-forward, even though the remote has the commit and git passes no old value.
	p.refused(t, "AR-E0956", "update-ref", "refs/heads/main", mid)
	p.refused(t, "AR-E0956", "reset", "-q", "--hard", mid)
}

func TestTheFirstCheckoutAndASecondWorktreeFollowTheRemote(t *testing.T) {
	testkit.Isolate(t)
	src := testkit.ExistingProject(t)
	bare := bareCopy(t, src)
	testkit.Git(t, src, "push", "-q", bare, "main:dev")
	dir := filepath.Join(t.TempDir(), "clone")
	testkit.Git(t, src, "clone", "-q", "-b", "dev", bare, dir)
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	testkit.Git(t, dir, "checkout", "-q", "main") // creates main from origin/main
	p := &trustProject{r: r, dir: dir, bare: bare}
	testkit.Git(t, dir, "switch", "-q", "dev")
	wt := filepath.Join(t.TempDir(), "second")
	testkit.Git(t, dir, "worktree", "add", "-q", wt, "main")
	tip := remoteCommit(t, bare, "a.txt", "a\n")
	if n, out := gitTry(t, wt, "pull", "-q"); n != 0 {
		t.Fatalf("a pull in a second worktree: %d %s", n, out)
	}
	if p.main(t) != tip {
		t.Fatal("main did not move")
	}
}

func TestAForkFollowsUpstreamOnceAPersonTrustsIt(t *testing.T) {
	p := newTrustProject(t)
	upstream := bareCopy(t, p.dir)
	testkit.Git(t, p.dir, "remote", "add", "upstream", upstream)
	tip := remoteCommit(t, upstream, "a.txt", "a\n")
	testkit.Git(t, p.dir, "fetch", "-q", "upstream")
	if out := p.refused(t, "AR-E1020", "merge", "-q", "--ff-only", "upstream/main"); !strings.Contains(out, "agentready remote trust upstream") || !strings.Contains(out, "it was added since") {
		t.Fatalf("the refusal says how to go on:\n%s", out)
	}
	agent := &testkit.Runner{Dir: p.dir, Env: map[string]string{"AGENTREADY_AGENT": "1"}}
	if res := agent.RunHuman("remote", "trust", "upstream"); res.Code != 5 {
		t.Fatalf("an agent trusted a remote: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	res := p.r.RunHuman("remote", "trust", "upstream")
	if res.Code != 0 || !strings.Contains(res.Stderr, upstream) || !strings.Contains(res.Stderr, "not trusted yet") || !strings.Contains(res.Stdout, "upstream answers; its main is at "+tip[:7]) {
		t.Fatalf("remote trust: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	p.moves(t, tip, "merge", "-q", "--ff-only", "upstream/main")
	if n, out := gitTry(t, p.dir, "push", "-q", "origin", "main"); n != 0 {
		t.Fatalf("upstream's history goes to the fork: %d %s", n, out)
	}
	if ev := lastEvent(t, p.r, "remote.trusted"); ev["subject"].(map[string]any)["remote"] != "upstream" || ev["data"].(map[string]any)["by"] != "human" {
		t.Fatalf("remote.trusted: %v", ev)
	}
}

func TestAConfirmedTipNeedsNoNetworkAndAnUnreachableRemoteIsExplained(t *testing.T) {
	p := newTrustProject(t)
	first := p.main(t)
	tip := remoteCommit(t, p.bare, "a.txt", "a\n")
	p.moves(t, tip, "pull", "-q")
	next := remoteCommit(t, p.bare, "b.txt", "b\n")
	testkit.Git(t, p.dir, "fetch", "-q", "origin")
	away := p.bare + ".away"
	if err := os.Rename(p.bare, away); err != nil { // the remote can no longer be reached
		t.Fatal(err)
	}
	testkit.Git(t, p.dir, "-c", "core.hooksPath="+os.DevNull, "update-ref", "refs/heads/main", first)
	p.moves(t, tip, "update-ref", "refs/heads/main", tip) // confirmed before
	out := p.refused(t, "AR-E1021", "update-ref", "refs/heads/main", next)
	if !strings.Contains(out, "origin could not be asked") || !strings.Contains(out, "docs/limits.md") {
		t.Fatalf("the refusal says how to go on:\n%s", out)
	}
	// History that only the unreachable remote could confirm is no violation, but nothing builds on it either.
	testkit.Git(t, p.dir, "-c", "core.hooksPath="+os.DevNull, "update-ref", "refs/heads/main", next)
	if code, esc, d := hasEscalation(t, p.r); code == 0 || len(esc) != 0 || mustCheck(t, d, "C13", "fail") == nil {
		t.Fatalf("an unconfirmed tip: %d %v %v", code, esc, d["checks"])
	}
	if err := os.Rename(away, p.bare); err != nil {
		t.Fatal(err)
	}
	if code, esc, d := hasEscalation(t, p.r); code != 0 || len(esc) != 0 {
		t.Fatalf("the remote answers again: %d %v %v", code, esc, d["checks"])
	}
}

// A remote is asked from another folder than the project's; its address as a file:// address or a relative path still
// names it.
func TestALocalRemoteIsAskedUnderEveryAddress(t *testing.T) {
	for name, address := range map[string]func(dir, bare string) string{
		"a file address": func(_, bare string) string { return "file:///" + strings.TrimPrefix(filepath.ToSlash(bare), "/") },
		"a relative path": func(dir, bare string) string {
			rel, err := filepath.Rel(dir, bare)
			if err != nil {
				t.Fatal(err)
			}
			return filepath.ToSlash(rel)
		},
	} {
		t.Run(name, func(t *testing.T) {
			bare := ""
			p := newTrustProjectWith(t, func(dir string) {
				bare = testkit.Git(t, dir, "remote", "get-url", "origin")
				testkit.Git(t, dir, "remote", "set-url", "origin", address(testkit.Git(t, dir, "rev-parse", "--show-toplevel"), bare))
			})
			p.moves(t, remoteCommit(t, bare, "a.txt", "a\n"), "pull", "-q")
		})
	}
}

func TestARemoteThatMovedOnAsksForAnotherPull(t *testing.T) {
	p := newTrustProject(t)
	remoteCommit(t, p.bare, "a.txt", "a\n")
	testkit.Git(t, p.dir, "fetch", "-q", "origin")
	tip := remoteCommit(t, p.bare, "b.txt", "b\n") // after the fetch
	p.refused(t, "AR-E1022", "merge", "-q", "--ff-only", "origin/main")
	p.moves(t, tip, "pull", "-q")
}

func TestAProjectWithoutARecordTrustsItsRemotesOnce(t *testing.T) {
	p := newTrustProject(t)
	rec := filepath.Join(os.Getenv("AGENTREADY_HOME"), "remotes")
	// As an older version left it: no record, no event, shims without pins.
	forget := func() {
		if err := os.RemoveAll(rec); err != nil {
			t.Fatal(err)
		}
		dropEvents(t, p.dir, "remote.trusted")
	}
	forget()
	unpinShims(t, p.dir)
	tip := remoteCommit(t, p.bare, "a.txt", "a\n")
	p.moves(t, tip, "pull", "-q")
	if eventCount(t, p.r, "remote.trusted") != 1 {
		t.Fatal("the first use records the remotes")
	}
	p.r.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer")
	forget()
	unpinShims(t, p.dir)
	p.r.Must(t, "new", "plan", "--mode", "new", "--title", "Next", "--goal", "Any changing command")
	if b := readOr(t, filepath.Join(gitHooksDir(t, p.dir), "pre-push")); !strings.Contains(b, "AGENTREADY_PIN_HOME='"+filepath.ToSlash(os.Getenv("AGENTREADY_HOME"))+"'") {
		t.Fatalf("the first change after an update pins the shims:\n%s", b)
	}
	for n, s := range hookStates(t, p.r) {
		if s != "ok" {
			t.Fatalf("%s is %s after its shim was pinned", n, s)
		}
	}
	// With the event kept, a missing record is no first use: another machine, or someone deleted it.
	if err := os.RemoveAll(rec); err != nil {
		t.Fatal(err)
	}
	next := remoteCommit(t, p.bare, "b.txt", "b\n")
	testkit.Git(t, p.dir, "fetch", "-q", "origin")
	if out := p.refused(t, "AR-E1020", "merge", "-q", "--ff-only", "origin/main"); !strings.Contains(out, "on this machine") {
		t.Fatal(out)
	}
	trustRemote(t, p.dir, "origin", p.r.Clock)
	p.moves(t, next, "merge", "-q", "--ff-only", "origin/main")
}

func TestAMovedProjectKeepsItsTrustedRemotes(t *testing.T) {
	p := newTrustProject(t)
	p.moves(t, remoteCommit(t, p.bare, "a.txt", "a\n"), "pull", "-q")
	to := filepath.Join(t.TempDir(), "renamed")
	if err := os.Rename(p.dir, to); err != nil {
		t.Skipf("the folder cannot be renamed here: %v", err)
	}
	p.dir, p.r.Dir = to, to
	p.moves(t, remoteCommit(t, p.bare, "b.txt", "b\n"), "pull", "-q")
	if code, esc, d := hasEscalation(t, p.r); code != 0 || len(esc) != 0 {
		t.Fatalf("after the move: %d %v", code, d["checks"])
	}
}

func TestKeyRotationKeepsTheTrustedRemotes(t *testing.T) {
	p := newTrustProject(t)
	p.moves(t, remoteCommit(t, p.bare, "a.txt", "a\n"), "pull", "-q")
	if res := p.r.RunHuman("key", "rotate"); res.Code != 0 {
		t.Fatalf("key rotate: %d %s", res.Code, res.Stderr)
	}
	away := p.bare + ".away"
	if err := os.Rename(p.bare, away); err != nil {
		t.Fatal(err)
	}
	if code, _, d := hasEscalation(t, p.r); code != 0 {
		t.Fatalf("the confirmed tip lost its seal: %v", d["checks"])
	}
	if err := os.Rename(away, p.bare); err != nil {
		t.Fatal(err)
	}
	p.moves(t, remoteCommit(t, p.bare, "b.txt", "b\n"), "pull", "-q")
}

func TestGitCanPackAProtectedBranch(t *testing.T) {
	p := newTrustProject(t)
	testkit.Git(t, p.dir, "tag", "v1")
	testkit.Git(t, p.dir, "pack-refs", "--all")
	testkit.Git(t, p.dir, "gc", "-q")
	p.main(t)
	for _, args := range [][]string{{"update-ref", "-d", "refs/heads/main", p.main(t)}, {"update-ref", "-d", "refs/heads/main"}, {"tag", "-d", "v1"}} {
		p.refused(t, "AR-E0956", args...)
	}
}

func TestDoctorAndHooksStatusShowTheRemotes(t *testing.T) {
	p := newTrustProject(t)
	if out := p.r.Must(t, "hooks", "status").Stdout; !strings.Contains(out, "origin  "+p.bare+"  (trusted)") {
		t.Fatalf("hooks status:\n%s", out)
	}
	if out := p.r.Run("doctor").Stdout; !strings.Contains(out, "remote origin") || strings.Contains(out, "protected branch main") {
		t.Fatalf("doctor:\n%s", out)
	}
	oid := p.evil(t)
	testkit.Git(t, p.dir, "update-ref", "refs/remotes/origin/main", oid)
	p.bypass(t, oid)
	testkit.Git(t, p.dir, "remote", "set-url", "origin", "https://user:"+"hunter2hunter2@example.invalid/x.git?token=abc")
	out := p.r.Run("doctor").Stdout
	if !strings.Contains(out, "protected branch main") || !strings.Contains(out, "agentready remote trust origin") || strings.Contains(out, "hunter2") || strings.Contains(out, "abc") {
		t.Fatalf("doctor after the attack:\n%s", out)
	}
}

func TestNoCredentialIsRecorded(t *testing.T) {
	p := newTrustProject(t)
	secret := "hunter2" + "hunter2"
	testkit.Git(t, p.dir, "remote", "add", "work", "https://user:"+secret+"@example.invalid/x.git?token="+secret)
	testkit.Git(t, p.dir, "config", "remote.work.proxy", "http://me:"+secret+"@proxy.invalid:8080")
	testkit.Git(t, p.dir, "config", "http.sslVerify", "false")
	testkit.Git(t, p.dir, "config", "http.https://me:"+secret+"@example.invalid/.sslCAInfo", "/tmp/ca.pem")
	testkit.Git(t, p.dir, "config", "http.extraHeader", "Authorization: Basic "+secret)
	res := p.r.RunHuman("remote", "trust", "work")
	if res.Code != 0 || strings.Contains(res.Stdout+res.Stderr, secret) {
		t.Fatalf("remote trust: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	for _, root := range []string{os.Getenv("AGENTREADY_HOME"), filepath.Join(p.dir, ".agentready")} {
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.Contains(readOr(t, path), secret) {
				t.Errorf("%s holds the password", path)
			}
			return nil
		})
	}
}

// dropEvents rewrites the worklog without the events of a type, with a correct chain, as someone who can write the
// vault could; the snapshot is rebuilt from it.
func dropEvents(t *testing.T, dir, typ string) {
	t.Helper()
	log := eventlog.Log{Dir: filepath.Join(dir, ".agentready", "state", "events")}
	all, err := log.All()
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	prev, seq := eventlog.Genesis, int64(0)
	for _, ev := range all {
		if ev.Type == typ {
			continue
		}
		seq++
		ev.Seq, ev.Prev = seq, prev
		if ev.Hash, err = eventlog.ComputeHash(ev); err != nil {
			t.Fatal(err)
		}
		line, err := eventlog.Canonical(ev)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(append(line, '\n'))
		prev = ev.Hash
	}
	files, _ := filepath.Glob(filepath.Join(log.Dir, "*", "*", "*.jsonl"))
	for i, f := range files {
		text := ""
		if i == 0 {
			text = b.String()
		}
		if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(dir, ".agentready", "state", "state.json")); err != nil {
		t.Fatal(err)
	}
}

// unpinShims writes the shims as a version before the pins did, with their hashes in the manifest.
func unpinShims(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, ".agentready", "state", "hooks.json")
	var m map[string]any
	if err := json.Unmarshal([]byte(readOr(t, path)), &m); err != nil {
		t.Fatal(err)
	}
	for name, h := range m["hooks"].(map[string]any) {
		p := filepath.Join(gitHooksDir(t, dir), name)
		old := []byte(hooks.Shim(hooks.ShimEngine([]byte(readOr(t, p))), name, hooks.Pins{}))
		if err := os.WriteFile(p, old, 0o755); err != nil {
			t.Fatal(err)
		}
		h.(map[string]any)["hash"] = fmt.Sprintf("sha256:%x", sha256.Sum256(old))
	}
	b, _ := json.Marshal(m)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}
