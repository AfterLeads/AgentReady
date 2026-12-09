package state

import (
	"testing"

	"github.com/AfterLeads/AgentReady/internal/eventlog"
)

// started appends a session event as the session package writes it.
func started(t *testing.T, st *eventlog.Store, id, worktree, tool, role string) {
	t.Helper()
	_, err := st.Append(eventlog.Event{
		Type: "session.started", Key: "session.started:" + id,
		Actor:   eventlog.Actor{Role: role, Session: id, Tool: tool, Model: "model-1"},
		Subject: map[string]any{"session": id},
		Data:    map[string]any{"host": "host-a", "worktree": worktree, "started": "2026-11-29T09:15:02.000Z"},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func ended(t *testing.T, st *eventlog.Store, id, note string) {
	t.Helper()
	_, err := st.Append(eventlog.Event{
		Type: "session.ended", Key: "session.ended:" + id,
		Actor:   eventlog.Actor{Role: "implementer", Session: id},
		Subject: map[string]any{"session": id},
		Data:    map[string]any{"ended": "2026-11-29T10:00:00.000Z", "note": note},
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The session events fold into the snapshot (03 §6): every session by its identifier with what
// it records — tool, model, role, host, worktree, start and end — and the live session of each
// worktree, of which the log knows at most one at a time.
func TestSessionEventsFoldIntoSessionsAndTheLiveSessionOfAWorktree(t *testing.T) {
	st, s, root := newFixture(t)
	started(t, st, "AR-SES-0001", "main", "opencode", "implementer")
	snap, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	sessions := Sessions(snap)
	one, ok := sessions["AR-SES-0001"]
	if !ok || one.ID != "AR-SES-0001" || one.Tool != "opencode" || one.Model != "model-1" || one.Role != "implementer" ||
		one.Host != "host-a" || one.Worktree != "main" || one.Started != "2026-11-29T09:15:02.000Z" || one.Ended != "" || one.Note != "" {
		t.Fatalf("the started event records the session with all it carries, got %+v (found %v)", one, ok)
	}
	if live := ActiveSession(snap, "main"); live != "AR-SES-0001" {
		t.Fatalf("the session is the live session of its worktree, got %q", live)
	}
	if live := ActiveSession(snap, "other"); live != "" {
		t.Fatalf("a worktree without a session has none live, got %q", live)
	}
	// Ended: the session carries its end and its note, and its worktree has no live session.
	started(t, st, "AR-SES-0002", "feature-x", "opencode", "reviewer")
	ended(t, st, "AR-SES-0001", "the work is committed")
	snap, err = s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	sessions = Sessions(snap)
	if sessions["AR-SES-0001"].Ended != "2026-11-29T09:15:02.000Z" || sessions["AR-SES-0001"].Note != "the work is committed" {
		t.Fatalf("the ended event closes the session and keeps the note, got %+v", sessions["AR-SES-0001"])
	}
	if live := ActiveSession(snap, "main"); live != "" {
		t.Fatalf("an ended session is no live session of its worktree, got %q", live)
	}
	if live := ActiveSession(snap, "feature-x"); live != "AR-SES-0002" {
		t.Fatalf("the session of another worktree stays live, got %q", live)
	}
	// An end without a note leaves none, and a session the log never started is folded as it is:
	// closed, with nothing else known of it.
	ended(t, st, "AR-SES-0002", "")
	ended(t, st, "AR-SES-0009", "")
	snap, err = s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	sessions = Sessions(snap)
	if sessions["AR-SES-0002"].Note != "" || sessions["AR-SES-0002"].Ended == "" {
		t.Fatalf("an end without a note leaves no note and closes the session, got %+v", sessions["AR-SES-0002"])
	}
	if sessions["AR-SES-0009"].Ended == "" || sessions["AR-SES-0009"].Tool != "" {
		t.Fatalf("a session the log never started is closed with nothing else known, got %+v", sessions["AR-SES-0009"])
	}
	// What the log yields by a forward replay is what a rebuild from the log yields.
	fresh, err := s.Rebuild(st)
	if err != nil {
		t.Fatal(err)
	}
	if len(Sessions(fresh)) != 3 || ActiveSession(fresh, "feature-x") != "" {
		t.Fatalf("the rebuild folds the same sessions, got %+v", fresh.Data)
	}
	// A later start in a worktree whose earlier session never ended makes the later one the live
	// session: the log is folded as it is. The engine refuses such a start beforehand.
	started(t, st, "AR-SES-0003", "main", "opencode", "explorer")
	snap, err = New(root, DefaultReducers()).Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if live := ActiveSession(snap, "main"); live != "AR-SES-0003" {
		t.Fatalf("the latest session started in a worktree is the live one, got %q", live)
	}
	// An out-of-order end for an earlier session never clears a newer live session in that worktree.
	started(t, st, "AR-SES-0004", "main", "opencode", "reviewer")
	ended(t, st, "AR-SES-0003", "late end")
	snap, err = New(root, DefaultReducers()).Read(st)
	if err != nil {
		t.Fatal(err)
	}
	if live := ActiveSession(snap, "main"); live != "AR-SES-0004" {
		t.Fatalf("ending an earlier session must not clear the newer live session, got %q", live)
	}
	// An empty snapshot has no sessions and none live.
	st, s, _ = newFixture(t)
	snap, err = s.Load(st)
	if err != nil || len(Sessions(snap)) != 0 || ActiveSession(snap, "main") != "" {
		t.Fatalf("no event, no session: %v %+v", err, snap.Data)
	}
}

// A snapshot that a later version wrote, or a hand, holds sessions in forms the queries read
// without failing: a record that is not an object is a session with nothing known of it.
func TestSessionQueriesReadASnapshotAsItIs(t *testing.T) {
	snap := Snapshot{Data: map[string]any{
		"sessions":        map[string]any{"AR-SES-0001": map[string]any{"tool": "opencode", "started": 7}, "AR-SES-0002": "not a record"},
		"active_sessions": map[string]any{"main": "AR-SES-0001", "odd": 42},
	}}
	sessions := Sessions(snap)
	if sessions["AR-SES-0001"].Tool != "opencode" || sessions["AR-SES-0001"].Started != "" {
		t.Fatalf("a field of another type is read as nothing, got %+v", sessions["AR-SES-0001"])
	}
	if sessions["AR-SES-0002"].Tool != "" || sessions["AR-SES-0002"].Ended != "" || sessions["AR-SES-0002"].ID != "AR-SES-0002" {
		t.Fatalf("a record that is no object is a session with nothing known, got %+v", sessions["AR-SES-0002"])
	}
	if ActiveSession(snap, "main") != "AR-SES-0001" || ActiveSession(snap, "odd") != "" {
		t.Fatal("the live session is read where it is a name")
	}
}
