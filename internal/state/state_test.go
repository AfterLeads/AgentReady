package state

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
)

func TestAR_AC_05061_RebuildEqualsIncrementalStateAndABehindSnapshotCatchesUp(t *testing.T) {
	l := eventlog.Log{Dir: filepath.Join(t.TempDir(), "events"), Clock: &core.FixedClock{T: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}}
	s := New()
	evs := []eventlog.Event{
		{Type: "vault.initialised", Data: map[string]any{"mode": "new", "default_branch": "main"}},
		{Type: "protection.started", Subject: map[string]string{"branch": "main"}, Data: map[string]any{"base": "abc"}},
		{Type: "session.started", Subject: map[string]string{"session": "AR-SES-0001"}, Data: map[string]any{"tool": "t", "model": "m", "role": "implementer", "worktree": "main"}},
		{Type: "stop.set", Data: map[string]any{"reason": "danger"}},
		{Type: "stop.cleared"},
		{Type: "future.event.type"},
		{Type: "session.ended", Subject: map[string]string{"session": "AR-SES-0001"}},
	}
	for _, e := range evs {
		w, err := l.Append(e)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Apply(w[0]); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Rebuild(l)
	if err != nil {
		t.Fatal(err)
	}
	if r.LastSeq != 7 || s.LastHash != r.LastHash || r.Mode != "new" || r.Protected["main"] != "abc" || r.Stop != nil {
		t.Fatalf("rebuild differs: %+v", r)
	}
	if r.Sessions["AR-SES-0001"].Ended == "" || len(r.LiveSessions()) != 0 {
		t.Fatal("session not ended")
	}
	// CatchUp from a partial snapshot.
	partial := New()
	n := 0
	_ = l.Each(func(e eventlog.Event) error {
		if n < 3 {
			_ = partial.Apply(e)
		}
		n++
		return nil
	})
	if ok, err := partial.CatchUp(l); !ok || err != nil || partial.LastSeq != 7 {
		t.Fatalf("catch up: %v %v %d", ok, err, partial.LastSeq)
	}
	// A snapshot from another log does not match.
	alien := New()
	alien.LastSeq, alien.LastHash = 2, "sha256:other"
	if ok, _ := alien.CatchUp(l); ok {
		t.Fatal("a foreign snapshot must not catch up")
	}
}

func TestApplyRefusesAGap(t *testing.T) {
	s := New()
	if err := s.Apply(eventlog.Event{Seq: 2, Type: "x"}); err == nil {
		t.Fatal("gap accepted")
	}
}

func TestEveryReducedEventTypeIsDocumented(t *testing.T) {
	documented := map[string]bool{}
	for _, d := range eventlog.Documented() {
		documented[d] = true
	}
	for _, typ := range EventTypes() {
		if !documented[typ] {
			t.Errorf("event type %s has a reducer but no documentation (eventlog.Document)", typ)
		}
	}
}

// TestANewSealNeedsANewRunOfTheHiddenTests: a run of a feature's hidden sealed tests counts only for the tests sealed
// before it; sealing again, which may add a hidden test, asks for a new run at the head.
func TestANewSealNeedsANewRunOfTheHiddenTests(t *testing.T) {
	s := New()
	s.Features["AR-FEAT-0001"] = &Feature{}
	subj := map[string]string{"feature": "AR-FEAT-0001"}
	for i, e := range []eventlog.Event{
		{Type: "tests.sealed.ran", Subject: subj, Data: map[string]any{"head": "abc", "hidden": 1, "passed": true}},
		{Type: "tests.sealed", Subject: subj, Data: map[string]any{"files": 2, "hidden": 2, "paths": []any{"b_test.go"}}},
	} {
		e.Seq = int64(i + 1)
		if err := s.Apply(e); err != nil {
			t.Fatal(err)
		}
		if i == 0 && (s.Features["AR-FEAT-0001"].SealedRun == nil || !s.Features["AR-FEAT-0001"].SealedRun.Passed) {
			t.Fatal("the run was not recorded")
		}
	}
	if r := s.Features["AR-FEAT-0001"].SealedRun; r != nil {
		t.Fatalf("a run from before the new seal still counts: %+v", r)
	}
}
