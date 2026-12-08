package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/eventlog"
	"github.com/AfterLeads/AgentReady/internal/platform"
	"github.com/AfterLeads/AgentReady/internal/session"
	"github.com/AfterLeads/AgentReady/internal/state"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

// startLine is a session start that does its work.
var startLine = []string{"session", "start", "--tool", "opencode", "--model", "model-x", "--role", "implementer"}

func init() {
	successLines["session.start"] = success{args: startLine}
	successLines["session.end"] = success{args: []string{"session", "end"}, prepare: prepareWithSession}
	successLines["session.list"] = success{args: []string{"session", "list"}}
	successLines["session.show"] = success{args: []string{"session", "show", "AR-SES-0001"}, prepare: prepareWithSession}
	jsonCases["session.start"] = []jsonCase{
		{args: startLine, ok: true},
		{args: []string{"session", "start", "--tool", "opencode"}, ok: false},
		{args: startLine, prepare: prepareWithSession, ok: false},
	}
	jsonCases["session.end"] = []jsonCase{
		{args: []string{"session", "end"}, ok: true, prepare: prepareWithSession},
		{args: []string{"session", "end"}, ok: false},
	}
	jsonCases["session.list"] = []jsonCase{
		{args: []string{"session", "list"}, ok: true},
		{args: []string{"session", "list", "extra"}, ok: false},
	}
	jsonCases["session.show"] = []jsonCase{
		{args: []string{"session", "show", "AR-SES-0001"}, ok: true, prepare: prepareWithSession},
		{args: []string{"session", "show", "AR-SES-0042"}, ok: false},
	}
}

// markCommand is a command of the test tree that records something of its own in the worklog the
// way a command does while a session is live: under the vault lock, in the name of the session
// that acts, with one commit of the vault after it. The engine has no command of its own yet that
// writes an event between the start and the end of a session; the first that does is built this
// way, and the table tests hold it to the rest.
var markCommand = &Command{
	Path: []string{"mark"}, Purpose: "Record a mark in the worklog.", Help: "It records.", Data: pingData{},
	StateChanging: true, Examples: []Example{{Args: "mark one", What: "a mark"}},
	Run: func(ctx *Context) error {
		name, err := ctx.OneArgument("mark")
		if err != nil {
			return err
		}
		v, err := ctx.open()
		if err != nil {
			return err
		}
		if err := session.Change(v.sessions, func(_ state.Snapshot, store *eventlog.Store) error {
			_, err := v.record(store, eventlog.Event{Type: "test.mark", Key: "test.mark:" + name, Data: map[string]any{"mark": name}})
			return err
		}); err != nil {
			return err
		}
		ctx.Changed(name)
		return ctx.Output(pingData{Answer: "marked"}, say("marked"))
	},
}

var markTree = append(append([]*Command{}, tree...), markCommand)

// logOf returns the events of a vault's worklog.
func logOf(t *testing.T, vaultDir string) []eventlog.Event {
	t.Helper()
	events, _, err := (eventlog.Store{Dir: vaultDir}).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return events
}

// recordOf reads the record file of a session.
func recordOf(t *testing.T, vaultDir, id string) state.Session {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(vaultDir, "state", "sessions", id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var s state.Session
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("the record of %s is one session: %v", id, err)
	}
	return s
}

// vaultCommits returns the commits of the vault's own repository, newest first: message, author
// and committer.
func vaultCommits(t *testing.T, vaultDir string) []string {
	t.Helper()
	out, err := platform.Run(vaultDir, nil, "git", "log", "--format=%s|%an <%ae>|%cn <%ce>")
	if err != nil {
		t.Fatalf("the commits of the vault: %s", out)
	}
	var commits []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line != "" {
			commits = append(commits, line)
		}
	}
	return commits
}

// A session is the actor of every event a command writes while it is live (AR-REQ-0406): a
// command that names no session writes in the name of the one live in the worktree, a command that
// names one writes in its name, and with nothing live and nothing named nobody acts. The commands
// run through the dispatcher; the events in between are written by a command of the test tree
// through the engine's own path.
func TestASessionIsTheActorOfEveryEventACommandWritesWhileItIsLive(t *testing.T) {
	code, out, errText, p := inProject(t, "session", "start", "--tool", "opencode", "--model", "model-x", "--role", "reviewer")
	if code != 0 || !strings.Contains(out, "AR-SES-0001") || errText != "" {
		t.Fatalf("session start does its work, got %d %q %q", code, out, errText)
	}
	if code, out, errText := newHarness().runTree(markTree, "mark", "first"); code != 0 || out != "marked\n" || errText != "" {
		t.Fatalf("a command that names no session does its work, got %d %q %q", code, out, errText)
	}
	if code, out, errText := newHarness().runTree(markTree, "--session", "AR-SES-0001", "mark", "second"); code != 0 || out != "marked\n" || errText != "" {
		t.Fatalf("a command that names the session does its work, got %d %q %q", code, out, errText)
	}
	if code, out, errText := newHarness().run("session", "end", "--note", "the work is done"); code != 0 || !strings.Contains(out, "AR-SES-0001 ended") || errText != "" {
		t.Fatalf("session end does its work, got %d %q %q", code, out, errText)
	}
	// With the session ended, a command that names none writes in the name of nobody, and one
	// that names the ended session writes in its name still.
	if code, _, errText := newHarness().runTree(markTree, "mark", "third"); code != 0 || errText != "" {
		t.Fatalf("a mark after the end does its work, got %d %q", code, errText)
	}
	if code, _, errText := newHarness().runTree(markTree, "--session", "AR-SES-0001", "mark", "fourth"); code != 0 || errText != "" {
		t.Fatalf("a mark in the name of the ended session does its work, got %d %q", code, errText)
	}
	events := logOf(t, p.vault)
	if len(events) != 6 {
		t.Fatalf("a start, two marks, the end and two marks: six events, got %+v", events)
	}
	started, first, second, ended, third, fourth := events[0], events[1], events[2], events[3], events[4], events[5]
	actor := eventlog.Actor{Role: "reviewer", Session: "AR-SES-0001", Tool: "opencode", Model: "model-x", OsUser: first.Actor.OsUser}
	for _, e := range []eventlog.Event{started, first, second, ended} {
		if e.Actor != actor {
			t.Errorf("%s is written in the name of the session, got %+v", e.Type, e.Actor)
		}
	}
	if started.Type != "session.started" || started.Data["host"] != vault.Hostname() {
		t.Errorf("the start records the host it started on, got %+v %v", started.Actor, started.Data)
	}
	if ended.Type != "session.ended" || ended.Data["note"] != "the work is done" {
		t.Errorf("the end records the note, got %+v %v", ended.Actor, ended.Data)
	}
	if third.Actor != (eventlog.Actor{}) || fourth.Actor != actor {
		t.Errorf("nobody acts for an ended session unless it is named, got %+v and %+v", third.Actor, fourth.Actor)
	}
	if record := recordOf(t, p.vault, "AR-SES-0001"); record.Role != "reviewer" || record.Host != vault.Hostname() ||
		record.Started == "" || record.Ended == "" || record.Note != "the work is done" {
		t.Errorf("the record of the session carries what it was started with, when it started and ended, and the note, got %+v", record)
	}
}

// AR-AC-01141: every state-changing command produces exactly one commit in the vault repository
// with a generated message, in the identity of the engine; a read-only command produces none. The
// table walks every command of the engine with the line that does its work, so a new command is
// held to the same.
func TestAR_AC_01141_EveryStateChangingCommandMakesExactlyOneVaultCommit(t *testing.T) {
	for _, cmd := range Commands() {
		line, listed := successLines[cmd.Name()]
		if !listed || len(line.args) == 0 {
			t.Errorf("the test has no command line that does the work of %s", cmd.Name())
			continue
		}
		dir := t.TempDir()
		p := line.prepared(t, dir)
		// The vault the command works on: the prepared one, or the one of the folder — a command
		// may be the one that makes it, and then there is nothing to count before.
		v := p.vault
		if v == "" {
			v = filepath.Join(dir, vault.VaultDirName)
		}
		before := 0
		if vault.IsVault(v) {
			before = len(vaultCommits(t, v))
		}
		t.Chdir(dir)
		code, _, errText := newHarness().run(line.args...)
		commits := vaultCommits(t, v)
		if code != 0 || len(commits) == 0 {
			t.Errorf("%q must do its work, got %d: %s", strings.Join(line.args, " "), code, errText)
			continue
		}
		want := 0
		if cmd.StateChanging {
			want = 1
		}
		if len(commits)-before != want {
			t.Errorf("%s: a command that %s the vault makes %d commit, got %d", cmd.Name(),
				map[bool]string{true: "changes", false: "only reads"}[cmd.StateChanging], want, len(commits)-before)
		}
		if want != 1 {
			continue
		}
		message, rest, _ := strings.Cut(commits[0], "|")
		author, committer, _ := strings.Cut(rest, "|")
		if prefix := "chore(vault): " + cmd.Name() + " "; !strings.HasPrefix(message, prefix) || len(message) == len(prefix) {
			t.Errorf("%s: the commit of the vault has a generated message, got %q", cmd.Name(), message)
		}
		if identity := brand.DisplayName() + " <" + brand.Email() + ">"; author != identity || committer != identity {
			t.Errorf("%s: author and committer are the identity of the engine, got %q / %q", cmd.Name(), author, committer)
		}
	}
}

// A commit of the vault that cannot be made is reported as an environment problem, and the change
// stands in the worklog: the next command that changes the vault records what waited, in the one
// commit it makes.
func TestACommitOfTheVaultThatFailsIsReportedAndTheChangeStands(t *testing.T) {
	dir := t.TempDir()
	p := prepareBrokenVault(t, dir)
	t.Chdir(dir)
	code, _, errText := newHarness().run("session", "end")
	if code != core.ExitEnvironment || !strings.Contains(errText, "could not be committed") {
		t.Fatalf("a commit that fails exits 4 and says so, got %d %q", code, errText)
	}
	if events := logOf(t, p.vault); len(events) != 2 || events[1].Type != "session.ended" {
		t.Fatalf("the end stands in the worklog, got %+v", events)
	}
	// With the repository whole again, the next change commits what waited with its own commit.
	head := filepath.Join(p.vault, ".git", "HEAD")
	if err := os.WriteFile(head, []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := len(vaultCommits(t, p.vault))
	if code, _, errText := newHarness().run(startLine...); code != 0 {
		t.Fatalf("the next start does its work, got %d %q", code, errText)
	}
	commits := vaultCommits(t, p.vault)
	if len(commits)-before != 1 || !strings.HasPrefix(commits[0], "chore(vault): session.start AR-SES-0002|") {
		t.Fatalf("the waiting change and the new one are recorded in one commit, got %q", commits)
	}
	if events := logOf(t, p.vault); len(events) != 3 || events[2].Type != "session.started" {
		t.Fatalf("the start is recorded once, got %+v", events)
	}
}

// A lock another process holds is waited for as long as the configuration says and then refused
// with exit 7; the refused command is recorded nowhere, and once the lock is let go it goes through.
func TestACommandRefusedByAHeldLockRecordsNothingAndGoesThroughOnceTheLockIsFree(t *testing.T) {
	dir := t.TempDir()
	p := prepareWithSession(t, dir)
	cutLockWait(t, p.vault)
	lock, err := vault.Acquire(p.vault, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lock.Release)
	t.Chdir(dir)
	started := time.Now()
	code, _, errText := newHarness().run("session", "end")
	if waited := time.Since(started); code != core.ExitConflict || waited < time.Second {
		t.Fatalf("a held lock is waited for and then refused with exit 7, got %d after %s: %q", code, waited, errText)
	}
	if what, _, _ := threeLines(t, errText); !strings.Contains(what, "locked by another process") {
		t.Fatalf("the refusal says the vault is locked, got %q", what)
	}
	if events := logOf(t, p.vault); len(events) != 1 {
		t.Fatalf("the refused command is recorded nowhere, got %+v", events)
	}
	lock.Release()
	if code, out, errText := newHarness().run("session", "end"); code != 0 || !strings.Contains(out, "AR-SES-0001 ended") || errText != "" {
		t.Fatalf("with the lock free the command goes through, got %d %q %q", code, out, errText)
	}
}

// The session commands refuse what is not theirs to take — each with its exit code, its code of
// the catalog and the reason —: an input that is missing or blank, a value in a form the engine
// does not read, an argument the command does not take, a second live session in a worktree, a
// session that is not in the log and a worktree with nothing to end.
func TestTheSessionCommandsRefuseWhatIsNotTheirsToTake(t *testing.T) {
	refusals := []struct {
		exit    int
		code    string
		because string // in the What of the refusal
		prepare func(t *testing.T, dir string) project
		args    []string
	}{
		{core.ExitUsage, codeMissingInput, "agentready session start needs --tool and --model and --role", nil, []string{"session", "start"}},
		{core.ExitUsage, codeMissingInput, "agentready session start needs --model and --role", nil, []string{"session", "start", "--tool", "opencode"}},
		{core.ExitUsage, codeMissingInput, "agentready session start needs --tool and --role", nil, []string{"session", "start", "--model", "m"}},
		{core.ExitUsage, codeMissingInput, "agentready session start needs --tool and --model", nil, []string{"session", "start", "--role", "  "}},
		{core.ExitUsage, codeInvalidArgument, `the role must be implementer, reviewer or explorer, not "worker"`, nil,
			[]string{"session", "start", "--tool", "opencode", "--model", "m", "--role", "worker"}},
		{core.ExitUsage, codeInvalidArgument, "session start opens a session of its own", nil,
			[]string{"--session", "AR-SES-0001", "session", "start", "--tool", "opencode", "--model", "m", "--role", "implementer"}},
		{core.ExitUsage, codeInvalidArgument, "agentready session start takes no argument", nil, []string{"session", "start", "--tool", "opencode", "--model", "m", "--role", "implementer", "extra"}},
		{core.ExitUsage, codeInvalidArgument, "agentready session end takes no argument", nil, []string{"session", "end", "extra"}},
		{core.ExitUsage, codeInvalidArgument, "agentready session list takes no argument", nil, []string{"session", "list", "extra"}},
		{core.ExitUsage, codeMissingInput, "agentready session show needs <session>", nil, []string{"session", "show"}},
		{core.ExitUsage, codeInvalidArgument, "agentready session show takes one <session>", nil, []string{"session", "show", "AR-SES-0001", "extra"}},
		{core.ExitConflict, "AR-E7001", "This worktree already has a live session: AR-SES-0001.", prepareWithSession, startLine},
		{core.ExitNotFound, "AR-E9003", "There is no session AR-SES-0042 in this vault.", nil, []string{"session", "show", "AR-SES-0042"}},
		{core.ExitNotFound, "AR-E9003", "There is no session AR-SES-0042 in this vault.", nil, []string{"--session", "AR-SES-0042", "session", "list"}},
		{core.ExitNotFound, "AR-E9004", "The worktree main has no live session to end.", nil, []string{"session", "end"}},
	}
	for _, r := range refusals {
		line := strings.Join(r.args, " ")
		code, _, errText, _ := inPrepared(t, r.prepare, r.args...)
		what, _, _ := threeLines(t, errText)
		if code != r.exit || !strings.Contains(what, r.because) {
			t.Errorf("%q must exit %d and say %q, got %d %q", line, r.exit, r.because, code, what)
		}
		_, out, _, _ := inPrepared(t, r.prepare, append([]string{"--json"}, r.args...)...)
		envelope := decodeJSON(t, out)
		failure, _ := envelope["error"].(map[string]any)
		if envelope["ok"] != false || failure == nil || failure["code"] != r.code {
			t.Errorf("%q refuses with %s in the envelope, got %s", line, r.code, out)
		}
	}
}

// What the session commands print: the start says where things are and what to read first, and
// prints only the identifier when quiet; the list and the show say what each session is; the same
// is in the envelope for a script.
func TestTheSessionCommandsSayWhatTheyDid(t *testing.T) {
	_, out, errText, p := inProject(t, "session", "start", "--tool", "claude", "--model", "sonnet", "--role", "explorer")
	for _, want := range []string{
		"AgentReady · profile guarded\n",
		"Session : AR-SES-0001 · explorer · claude · sonnet · in main · started ",
		"Vault   : " + p.vault + "\n",
		"Next    : agentready status\n",
		"Read    : .agentready/AGENTREADY.md\n",
	} {
		if !strings.Contains(out, want) || errText != "" {
			t.Errorf("session start says %q, got %q %q", want, out, errText)
		}
	}
	if strings.Count(out, "\n") != 5 {
		t.Errorf("session start prints five lines, got %q", out)
	}
	if _, quiet, errText := newHarness().run("--quiet", "session", "show", "AR-SES-0001"); quiet != "AR-SES-0001\n" || errText != "" {
		t.Errorf("quiet prints only the identifier, got %q %q", quiet, errText)
	}
	_, out, errText = newHarness().run("session", "list")
	if out != "AR-SES-0001  live     explorer · claude · sonnet · in main · started "+recordOf(t, p.vault, "AR-SES-0001").Started+"\n" || errText != "" {
		t.Errorf("session list names the live session on one line, got %q %q", out, errText)
	}
	if _, out, errText := newHarness().run("session", "end", "--note", "done here"); errText != "" || !strings.HasPrefix(out, "Session AR-SES-0001 ended at ") || !strings.HasSuffix(out, " · note: done here\n") {
		t.Errorf("session end says when and with what note, got %q %q", out, errText)
	}
	record := recordOf(t, p.vault, "AR-SES-0001")
	if _, out, errText := newHarness().run("session", "list"); errText != "" || out != "AR-SES-0001  ended    explorer · claude · sonnet · in main · started "+record.Started+" · ended "+record.Ended+" · note: done here\n" {
		t.Errorf("session list names the ended session with its end and its note, got %q %q", out, errText)
	}
	_, out, errText = newHarness().run("session", "show", "AR-SES-0001")
	for _, want := range []string{"session  : AR-SES-0001\n", "tool     : claude\n", "model    : sonnet\n", "role     : explorer\n",
		"host     : " + vault.Hostname() + "\n", "worktree : main\n", "started  : " + record.Started + "\n", "state    : ended at " + record.Ended + "\n", "note     : done here\n"} {
		if !strings.Contains(out, want) || errText != "" {
			t.Errorf("session show says %q, got %q %q", want, out, errText)
		}
	}
}
