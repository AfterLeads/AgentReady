package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/eventlog"
	"github.com/AfterLeads/AgentReady/internal/state"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

var noon = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

// newVault prepares a project with its vault, as init makes it, and a clock that stands still.
func newVault(t *testing.T) (Vault, *fixedClock) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	project := filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := vault.Create(project, nil); err != nil {
		t.Fatal(err)
	}
	clock := &fixedClock{t: noon}
	return Vault{Dir: filepath.Join(project, vault.VaultDirName), ProjectDir: project, Clock: clock}, clock
}

// readRecord reads the record file of a session.
func readRecord(t *testing.T, v Vault, id string) state.Session {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(v.Dir, "state", "sessions", id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var s state.Session
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("the record of %s is one session: %v", id, err)
	}
	return s
}

// readActive reads whom the worktree's pointer names: empty for none.
func readActive(t *testing.T, v Vault, worktree string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(v.Dir, "state", "sessions", "active", worktree+".json"))
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	var pointer struct {
		Session string `json:"session"`
	}
	if err := json.Unmarshal(raw, &pointer); err != nil {
		t.Fatal(err)
	}
	return pointer.Session
}

// logEvents returns the events of the vault's log.
func logEvents(t *testing.T, v Vault) []eventlog.Event {
	t.Helper()
	events, _, err := eventlog.Store{Dir: v.Dir}.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return events
}

// codeOf returns the exit code and the stable code a failure carries.
func codeOf(t *testing.T, err error, exit int, id string) {
	t.Helper()
	var e *core.Error
	if !errors.As(err, &e) {
		t.Fatalf("the failure is a failure of the engine, got %v", err)
	}
	if e.Code != exit || e.ID != id {
		t.Fatalf("exit %d with code %s, got %d %s: %v", exit, id, e.Code, e.ID, err)
	}
}

// A session starts with what it is given and what the host says: the event, the record and the
// worktree's pointer all carry tool, model, role and host, and the session is the live session of
// its worktree (AR-REQ-0406).
func TestAStartedSessionIsRecordedInTheLogTheRecordAndTheWorktree(t *testing.T) {
	v, clock := newVault(t)
	clock.t = noon.Add(time.Minute)
	s, err := Start(v, MainWorktree, "opencode", "model-x", "implementer")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s.ID, "AR-SES-") || s.Tool != "opencode" || s.Model != "model-x" || s.Role != "implementer" ||
		s.Host != vault.Hostname() || s.Worktree != MainWorktree || s.Started != "2026-12-08T12:01:00.000Z" || s.Ended != "" {
		t.Fatalf("the session carries what it was started with, got %+v", s)
	}
	events := logEvents(t, v)
	if len(events) != 1 || events[0].Type != "session.started" || events[0].Key != "session.started:"+s.ID {
		t.Fatalf("one event starts the session, got %+v", events)
	}
	actor := events[0].Actor
	if actor.Session != s.ID || actor.Tool != "opencode" || actor.Model != "model-x" || actor.Role != "implementer" || actor.OsUser == "" {
		t.Fatalf("the event's actor is the session, got %+v", actor)
	}
	if events[0].Subject["session"] != s.ID || events[0].Data["host"] != s.Host || events[0].Data["worktree"] != MainWorktree {
		t.Fatalf("the event names the session, its host and its worktree, got %v %v", events[0].Subject, events[0].Data)
	}
	if record := readRecord(t, v, s.ID); record != s {
		t.Fatalf("the record file holds the session, got %+v", record)
	}
	if live := readActive(t, v, MainWorktree); live != s.ID {
		t.Fatalf("the worktree's pointer names the session, got %q", live)
	}
	live, ok, err := Active(v, MainWorktree)
	if err != nil || !ok || live.ID != s.ID {
		t.Fatalf("the session is the live session of the worktree, got %+v %v %v", live, ok, err)
	}
	who, err := Actor(v, s.ID)
	if err != nil || who != actor {
		t.Fatalf("the actor of the session is what every event in between carries, got %+v %v", who, err)
	}
}

// One worktree, one live session: a second start is refused with exit 7 and names the holder,
// and nothing of it is recorded (04 §3.2). Another worktree may start its own.
func TestAWorktreeHasOneLiveSession(t *testing.T) {
	v, _ := newVault(t)
	first, err := Start(v, MainWorktree, "opencode", "model-x", "implementer")
	if err != nil {
		t.Fatal(err)
	}
	_, err = Start(v, MainWorktree, "claude", "model-y", "reviewer")
	codeOf(t, err, core.ExitConflict, codeLiveSession)
	var e *core.Error
	errors.As(err, &e)
	if e.Details["session"] != first.ID || !strings.Contains(e.Msg, first.ID) {
		t.Fatalf("the refusal names the live session, got %v %q", e.Details, e.Msg)
	}
	if events := logEvents(t, v); len(events) != 1 {
		t.Fatalf("the refused start is recorded nowhere, got %+v", events)
	}
	second, err := Start(v, "feature-x", "claude", "model-y", "reviewer")
	if err != nil || second.ID == first.ID || readActive(t, v, "feature-x") != second.ID {
		t.Fatalf("another worktree starts its own session, got %+v %v", second, err)
	}
}

// The end closes the session: the event, the record and the worktree's pointer say so, with the
// note. An end that comes again returns what was recorded and appends nothing; a session that was
// never started, or a worktree without a live session, is not found.
func TestTheEndClosesTheSessionAndIsRecordedOnce(t *testing.T) {
	v, clock := newVault(t)
	s, err := Start(v, MainWorktree, "opencode", "model-x", "implementer")
	if err != nil {
		t.Fatal(err)
	}
	clock.t = noon.Add(10 * time.Minute)
	ended, changed, err := End(v, MainWorktree, "", "the work is committed")
	if err != nil || !changed {
		t.Fatalf("first end closes the session and reports changed, got %v %v", changed, err)
	}
	if ended.ID != s.ID || ended.Ended != "2026-12-08T12:10:00.000Z" || ended.Note != "the work is committed" || ended.Tool != s.Tool {
		t.Fatalf("the end returns the session as it is now, got %+v", ended)
	}
	events := logEvents(t, v)
	if len(events) != 2 {
		t.Fatalf("a start and an end: two events, got %+v", events)
	}
	started, end := events[0], events[1]
	if end.Type != "session.ended" || end.Key != "session.ended:"+s.ID || end.Ts != "2026-12-08T12:10:00.000Z" ||
		end.Subject["session"] != s.ID || end.Data["note"] != "the work is committed" {
		t.Fatalf("one event ends the session, with the time and the note, got %+v %v", end, end.Data)
	}
	// The end is written in the name of the session, with what it was started with.
	if end.Actor != started.Actor || end.Actor.Role != "implementer" || end.Actor.Tool != "opencode" || end.Actor.Model != "model-x" || end.Actor.OsUser == "" {
		t.Fatalf("the end names the session and its role, tool and model, got %+v", end.Actor)
	}
	if record := readRecord(t, v, s.ID); record != ended {
		t.Fatalf("the record holds the closed session, got %+v", record)
	}
	if live := readActive(t, v, MainWorktree); live != "" {
		t.Fatalf("the worktree has no live session any more, got %q", live)
	}
	if _, ok, err := Active(v, MainWorktree); ok || err != nil {
		t.Fatalf("no live session in the worktree, got %v %v", ok, err)
	}
	// Again: the clock stands elsewhere, and still the recorded end comes back with changed=false;
	// nothing is appended.
	clock.t = noon.Add(11 * time.Minute)
	again, changed, err := End(v, MainWorktree, s.ID, "a note that is not recorded")
	if err != nil || changed || again != ended {
		t.Fatalf("an end that comes again returns the recorded end with changed=false, got %+v %v %v", again, changed, err)
	}
	if events := logEvents(t, v); len(events) != 2 {
		t.Fatalf("the second end appends nothing, got %+v", events)
	}
	if _, _, err := End(v, MainWorktree, "", ""); err == nil {
		t.Fatal("a worktree without a live session has nothing to end")
	} else {
		codeOf(t, err, core.ExitNotFound, codeNothingToEnd)
	}
	_, _, err = End(v, MainWorktree, "AR-SES-0042", "")
	codeOf(t, err, core.ExitNotFound, codeNoSession)
	// The ended session can act no more: the actor of a session is asked of the log, and of a
	// session that is not there the answer is that it is not there.
	_, err = Actor(v, "AR-SES-0042")
	codeOf(t, err, core.ExitNotFound, codeNoSession)
	// A new session may start in the worktree, and the counter went on.
	next, err := Start(v, MainWorktree, "opencode", "model-x", "implementer")
	if err != nil || next.ID == s.ID {
		t.Fatalf("the worktree takes a new session, got %+v %v", next, err)
	}
	// Re-ending the earlier already-ended session while next is live must be a no-op: changed=false,
	// no event appended, and active/main.json still points to next.
	replay, changed, err := End(v, MainWorktree, s.ID, "stale replay")
	if err != nil || changed || replay != ended {
		t.Fatalf("replaying end on an older session must be a no-op, got %+v %v %v", replay, changed, err)
	}
	if live := readActive(t, v, MainWorktree); live != next.ID {
		t.Fatalf("active pointer must still name %s, got %q", next.ID, live)
	}
	if active, ok, err := Active(v, MainWorktree); err != nil || !ok || active.ID != next.ID {
		t.Fatalf("live session must remain %s, got %+v %v %v", next.ID, active, ok, err)
	}
}

// List returns the sessions newest first and Show one of them; what is not there is not found.
func TestListAndShowReadTheSessions(t *testing.T) {
	v, clock := newVault(t)
	first, err := Start(v, MainWorktree, "opencode", "model-x", "implementer")
	if err != nil {
		t.Fatal(err)
	}
	clock.t = noon.Add(time.Minute)
	second, err := Start(v, "feature-x", "claude", "model-y", "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	all, err := List(v)
	if err != nil || len(all) != 2 || all[0].ID != second.ID || all[1].ID != first.ID {
		t.Fatalf("newest first, got %+v %v", all, err)
	}
	shown, err := Show(v, first.ID)
	if err != nil || shown != first {
		t.Fatalf("show returns the session, got %+v %v", shown, err)
	}
	_, err = Show(v, "AR-SES-0042")
	codeOf(t, err, core.ExitNotFound, codeNoSession)
}

// The log is the truth and the files are caches (ADR-005): a crash between the event and the
// files, or a file that says what the log does not, changes nothing the engine answers.
func TestTheFilesAreCachesOfTheLog(t *testing.T) {
	v, _ := newVault(t)
	s, err := Start(v, MainWorktree, "opencode", "model-x", "implementer")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := End(v, MainWorktree, "", ""); err != nil {
		t.Fatal(err)
	}
	// A pointer that still names the ended session — a crash before it was cleared — makes the
	// worktree no holder of a live session.
	pointer := filepath.Join(v.Dir, "state", "sessions", "active", MainWorktree+".json")
	if err := os.WriteFile(pointer, []byte(`{"session":"`+s.ID+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := Active(v, MainWorktree); ok || err != nil {
		t.Fatalf("the log says the session ended, got %v %v", ok, err)
	}
	// A record file that is gone — a crash before it was written — is no loss: the log has it.
	if err := os.Remove(filepath.Join(v.Dir, "state", "sessions", s.ID+".json")); err != nil {
		t.Fatal(err)
	}
	shown, err := Show(v, s.ID)
	if err != nil || shown.ID != s.ID || shown.Ended == "" {
		t.Fatalf("the session is read from the log, got %+v %v", shown, err)
	}
}

// An empty vault — no event, no session — has none to show, none live and nothing to end.
func TestAnEmptyVaultHasNoSession(t *testing.T) {
	v, _ := newVault(t)
	if all, err := List(v); err != nil || len(all) != 0 {
		t.Fatalf("no session in an empty vault, got %+v %v", all, err)
	}
	if live, ok, err := Active(v, MainWorktree); ok || err != nil || live.ID != "" {
		t.Fatalf("no live session in an empty vault, got %+v %v %v", live, ok, err)
	}
}

// The session that acts is the one a command names, and otherwise the one live in the worktree
// (AR-REQ-0406): every event a command writes carries its role, its session, its tool and its
// model. With nothing live and nothing named nobody acts.
func TestActingIsTheNamedSessionOrTheLiveOneOfTheWorktree(t *testing.T) {
	v, _ := newVault(t)
	if actor, err := Acting(v, MainWorktree, ""); err != nil || actor != (eventlog.Actor{}) {
		t.Fatalf("nothing live, nothing named: nobody acts, got %+v %v", actor, err)
	}
	s, err := Start(v, MainWorktree, "opencode", "model-x", "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	actor, err := Acting(v, MainWorktree, "")
	if err != nil || actor.Role != "reviewer" || actor.Session != s.ID || actor.Tool != "opencode" || actor.Model != "model-x" || actor.OsUser == "" {
		t.Fatalf("the live session of the worktree acts, got %+v %v", actor, err)
	}
	if named, err := Acting(v, MainWorktree, s.ID); err != nil || named != actor {
		t.Fatalf("a session named is the same actor, got %+v %v", named, err)
	}
	if _, _, err = End(v, MainWorktree, "", ""); err != nil {
		t.Fatal(err)
	}
	if actor, err := Acting(v, MainWorktree, ""); err != nil || actor != (eventlog.Actor{}) {
		t.Fatalf("the session ended: nobody acts for the worktree, got %+v %v", actor, err)
	}
	// A session named is found in the log, ended or not; one that is not there is not found.
	if actor, err := Acting(v, MainWorktree, s.ID); err != nil || actor.Session != s.ID {
		t.Fatalf("an ended session that is named still acts, got %+v %v", actor, err)
	}
	_, err = Acting(v, MainWorktree, "AR-SES-0042")
	codeOf(t, err, core.ExitNotFound, "AR-E9003")
}

// Change is the critical section of a command that records something of its own (02 §5): the
// function appends under the vault lock, sees the state as it is, and the snapshot is written
// after it. What the function appended before it failed stands in the log, as every event does.
func TestChangeAppendsUnderTheLockAndWritesTheSnapshot(t *testing.T) {
	v, _ := newVault(t)
	s, err := Start(v, MainWorktree, "opencode", "model-x", "implementer")
	if err != nil {
		t.Fatal(err)
	}
	actor, err := Acting(v, MainWorktree, "")
	if err != nil {
		t.Fatal(err)
	}
	appendMark := func(key string) func(state.Snapshot, *eventlog.Store) error {
		return func(snap state.Snapshot, store *eventlog.Store) error {
			if live := state.ActiveSession(snap, MainWorktree); live != s.ID {
				t.Errorf("the change sees the state of the log, got the live session %q", live)
			}
			_, err := store.Append(eventlog.Event{Type: "test.mark", Key: key, Actor: actor, Subject: map[string]any{"session": s.ID}})
			return err
		}
	}
	if err := Change(v, appendMark("test.mark")); err != nil {
		t.Fatal(err)
	}
	snapshot, err := Snapshot(v)
	if err != nil || snapshot.LastSeq != 2 {
		t.Fatalf("the snapshot is written after the change, got %+v %v", snapshot, err)
	}
	// A failure of the function after its event leaves the event in the log.
	before, _ := Snapshot(v)
	err = Change(v, func(snap state.Snapshot, store *eventlog.Store) error {
		if err := appendMark("test.second")(snap, store); err != nil {
			return err
		}
		return core.Fail(core.ExitBlocked, "", "record a mark", "a rule of the test says no", nil)
	})
	codeOf(t, err, core.ExitBlocked, "")
	if events := logEvents(t, v); len(events) != 3 || events[2].Key != "test.second" {
		t.Fatalf("what was appended before the failure stands in the log, got %+v", events)
	}
	// The lock is let go after a failure, refused or not: the next change goes through.
	if err := Change(v, appendMark("test.third")); err != nil {
		t.Fatalf("the vault is not left locked, got %v", err)
	}
	if snapshot, _ := Snapshot(v); snapshot.LastSeq != before.LastSeq+2 {
		t.Fatalf("two more events are in the snapshot, got %+v", snapshot)
	}
}

// ValidRole recognises only the three documented roles; read-only operations never write
// state/state.json when it is missing or behind the log; List breaks identical-timestamp ties by
// ID descending; nil Clock falls back to the system clock; and lock/log failures propagate cleanly.
func TestRolesLockFreeReadsAndErrorPaths(t *testing.T) {
	for _, r := range []string{"implementer", "reviewer", "explorer"} {
		if !ValidRole(r) {
			t.Errorf("ValidRole(%q) must be true", r)
		}
	}
	for _, r := range []string{"", "planner", "admin"} {
		if ValidRole(r) {
			t.Errorf("ValidRole(%q) must be false", r)
		}
	}
	// Tie-breaking by ID when two sessions share the same Started timestamp.
	v, _ := newVault(t)
	first, err := Start(v, MainWorktree, "opencode", "m1", "implementer")
	if err != nil {
		t.Fatal(err)
	}
	second, err := Start(v, "feature-b", "opencode", "m1", "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	all, err := List(v)
	if err != nil || len(all) != 2 || all[0].ID != second.ID || all[1].ID != first.ID {
		t.Fatalf("same-timestamp tie breaks by ID descending, got %+v %v", all, err)
	}
	// Read-only functions never recreate a missing state/state.json.
	snapPath := filepath.Join(v.Dir, "state", "state.json")
	if err := os.Remove(snapPath); err != nil {
		t.Fatal(err)
	}
	if _, err := Snapshot(v); err != nil {
		t.Fatal(err)
	}
	if _, err := List(v); err != nil {
		t.Fatal(err)
	}
	if _, err := Show(v, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := Active(v, MainWorktree); err != nil || !ok {
		t.Fatalf("Active with missing state.json: %v %v", ok, err)
	}
	if _, err := Acting(v, MainWorktree, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(snapPath); !os.IsNotExist(err) {
		t.Fatalf("read-only session calls must not write state.json, stat err=%v", err)
	}
	// Nil Clock falls back to SystemClock.
	sys := Vault{Dir: v.Dir, ProjectDir: v.ProjectDir}
	if _, err := Start(sys, "feature-c", "opencode", "m1", "explorer"); err != nil {
		t.Fatalf("nil Clock uses system clock, got %v", err)
	}
	// Missing/corrupt config.yaml causes lock() to fail on Start, End, and Change.
	brokenCfg := Vault{Dir: filepath.Join(t.TempDir(), "no-vault"), ProjectDir: t.TempDir()}
	if _, err := Start(brokenCfg, MainWorktree, "opencode", "m1", "implementer"); err == nil {
		t.Error("Start on missing vault config must fail")
	}
	if _, _, err := End(brokenCfg, MainWorktree, "", ""); err == nil {
		t.Error("End on missing vault config must fail")
	}
	if err := Change(brokenCfg, func(state.Snapshot, *eventlog.Store) error { return nil }); err == nil {
		t.Error("Change on missing vault config must fail")
	}
	// Unreadable state/events (a regular file where a folder must be) fails every read and write.
	badLog, _ := newVault(t)
	eventsPath := filepath.Join(badLog.Dir, "state", "events")
	if err := os.RemoveAll(eventsPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(eventsPath, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Start(badLog, MainWorktree, "opencode", "m1", "implementer"); err == nil {
		t.Error("Start with unreadable events must fail")
	}
	if _, _, err := End(badLog, MainWorktree, "", ""); err == nil {
		t.Error("End with unreadable events must fail")
	}
	if _, _, err := Active(badLog, MainWorktree); err == nil {
		t.Error("Active with unreadable events must fail")
	}
	if _, err := List(badLog); err == nil {
		t.Error("List with unreadable events must fail")
	}
	if _, err := Show(badLog, "AR-SES-0001"); err == nil {
		t.Error("Show with unreadable events must fail")
	}
	if _, err := Actor(badLog, "AR-SES-0001"); err == nil {
		t.Error("Actor with unreadable events must fail")
	}
	if _, err := Acting(badLog, MainWorktree, ""); err == nil {
		t.Error("Acting with unreadable events must fail")
	}
	if err := Change(badLog, func(state.Snapshot, *eventlog.Store) error { return nil }); err == nil {
		t.Error("Change with unreadable events must fail")
	}
}
