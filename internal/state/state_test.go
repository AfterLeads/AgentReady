package state

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AfterLeads/AgentReady/internal/eventlog"
)

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

// newFixture prepares a vault-like directory with an event store and the default reducers.
func newFixture(t *testing.T) (*eventlog.Store, *State, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "proj", ".agentready")
	if err := os.MkdirAll(filepath.Join(root, "state", "events"), 0o700); err != nil {
		t.Fatal(err)
	}
	store := &eventlog.Store{Dir: root, Clock: fixedClock{time.Date(2026, 11, 29, 9, 15, 2, 0, time.UTC)}}
	return store, New(root, DefaultReducers()), root
}

func seed(t *testing.T, st *eventlog.Store, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if _, err := st.Append(eventlog.Event{Type: "lock.takeover", Key: k,
			Data: map[string]any{"stolen_pid": 4242}}); err != nil {
			t.Fatal(err)
		}
	}
}

// AR-AC-05061: deleting the snapshot and rebuilding yields an identical snapshot; a snapshot behind
// or ahead of the log is repaired on load.
func TestAR_AC_05061_RebuildIdenticalBehindAndAheadRepaired(t *testing.T) {
	st, s, root := newFixture(t)
	seed(t, st, "t1", "t2", "t3")

	first, err := s.Load(st) // writes the snapshot
	if err != nil {
		t.Fatal(err)
	}
	if first.LastSeq != 3 {
		t.Fatalf("the snapshot must sit at seq 3, got %d", first.LastSeq)
	}
	if first.Data["takeovers"] != int64(3) {
		t.Fatalf("the reducer must have counted three takeovers, got %v", first.Data["takeovers"])
	}

	// Delete the snapshot: the rebuild yields an identical snapshot.
	if err := os.Remove(filepath.Join(root, "state", "state.json")); err != nil {
		t.Fatal(err)
	}
	rebuilt, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rebuilt, first) {
		t.Fatalf("the rebuild must be identical:\n%+v\n%+v", rebuilt, first)
	}

	// A snapshot behind the log catches up.
	behind := first
	behind.LastSeq = 1
	behind.Data = map[string]any{"takeovers": int64(1), "unknown_events": int64(0)}
	if err := Save(root, &behind); err != nil {
		t.Fatal(err)
	}
	caught, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(caught, first) {
		t.Fatalf("catch-up must repair a behind snapshot")
	}

	// A snapshot ahead of the log is rebuilt from scratch.
	ahead := first
	ahead.LastSeq = 99
	if err := Save(root, &ahead); err != nil {
		t.Fatal(err)
	}
	repaired, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(repaired, first) {
		t.Fatalf("an ahead snapshot must be rebuilt")
	}
}

func TestLoadWithoutEventsYieldsTheZeroSnapshot(t *testing.T) {
	st, s, _ := newFixture(t)
	snap, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if snap.LastSeq != 0 || snap.LastHash != "" || snap.Data["takeovers"] != int64(0) {
		t.Fatalf("an empty log yields the zero snapshot, got %+v", snap)
	}
}

func TestSnapshotCarriesTheChainHead(t *testing.T) {
	st, s, root := newFixture(t)
	seed(t, st, "t1")
	snap, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if snap.LastHash != events[len(events)-1].Hash {
		t.Fatal("the snapshot must pin the log's chain head")
	}
	// The persisted JSON carries the canonical keys of 03 §6.
	data, err := os.ReadFile(filepath.Join(root, "state", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"v": 1`, `"last_seq": 1`, `"last_hash"`, `"takeovers"`} {
		if !strings.Contains(string(data), key) {
			t.Fatalf("the snapshot JSON lacks %s: %s", key, string(data))
		}
	}
}

func TestUnknownEventTypesAreIgnoredButCounted(t *testing.T) {
	st, s, _ := newFixture(t)
	if _, err := st.Append(eventlog.Event{Type: "future.feature.event", Key: "f1"}); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if snap.LastSeq != 1 {
		t.Fatalf("unknown events advance the sequence, got %d", snap.LastSeq)
	}
	if snap.Data["unknown_events"] != int64(1) {
		t.Fatalf("unknown events are counted, got %v", snap.Data["unknown_events"])
	}
}

func TestRebuildPersistsTheSameSnapshotAsLoad(t *testing.T) {
	// `state rebuild` (AR-REQ-0506): the reconstruction from the log alone persists what Load
	// computed; the function was 0% covered when the round-1 review caught it.
	st, s, root := newFixture(t)
	seed(t, st, "t1", "t2")
	if _, err := s.Load(st); err != nil {
		t.Fatal(err)
	}
	rebuilt, err := s.Rebuild(st)
	if err != nil {
		t.Fatal(err)
	}
	if rebuilt.LastSeq != 2 || rebuilt.Data["takeovers"] != int64(2) {
		t.Fatalf("the rebuild must fold the whole log, got %+v", rebuilt)
	}
	persisted, err := readSnapshot(root)
	if err != nil {
		t.Fatal(err)
	}
	if persisted == nil || persisted.LastSeq != rebuilt.LastSeq {
		t.Fatalf("the rebuild must persist its snapshot, got %+v", persisted)
	}
}

func TestInitialisedReducerAndCorruptSnapshotRebuild(t *testing.T) {
	st, s, root := newFixture(t)
	if _, err := st.Append(eventlog.Event{Type: "vault.initialised", Key: "init"}); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Data["initialised"] != true {
		t.Fatalf("the initialised reducer must set the flag, got %v", snap.Data["initialised"])
	}
	// A corrupt snapshot is rebuilt, never trusted (03 §6): garbage in state.json survives a load.
	if err := os.WriteFile(filepath.Join(root, "state", "state.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	repaired, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if repaired.LastSeq != 1 || repaired.Data["initialised"] != true {
		t.Fatalf("the corrupt snapshot must be rebuilt, got %+v", repaired)
	}
}

func TestNormaliseNumbersKeepsNonIntegralValues(t *testing.T) {
	if got := normaliseNumbers(map[string]any{"ratio": 1.5, "count": 2.0, "nested": map[string]any{"ok": 3.0}}); !reflect.DeepEqual(
		got, map[string]any{"ratio": 1.5, "count": int64(2), "nested": map[string]any{"ok": int64(3)}}) {
		t.Fatalf("unexpected normalisation: %+v", got)
	}
}
