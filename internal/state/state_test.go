package state

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AfterLeads/AgentReady/internal/eventlog"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

var day = time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)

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

// takeoverLine is the line the vault lock wrote before it gave its takeover events a key (Q-009;
// internal/vault/lock.go): no seq, no prev, no hash.
func takeoverLine(pid int, at time.Time) string {
	return fmt.Sprintf(`{"v":1,"ts":%q,"type":"lock.takeover","data":{"stolen_pid":%d,"stolen_host":%q,"taken_at":%q}}`,
		at.Format(time.RFC3339Nano), pid, "host-a", at.Format(time.RFC3339Nano))
}

// takeoverFile writes the lock's file where the lock puts it (Q-006): inside the day directory.
func takeoverFile(t *testing.T, root string, lines ...string) string {
	t.Helper()
	name := filepath.Join(root, "state", "events", "2026", "11", "29", "2026-11-29.jsonl")
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

func logEvents(t *testing.T, st *eventlog.Store) []eventlog.Event {
	t.Helper()
	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return events
}

// readFile returns a file as text, failing the test when it cannot be read.
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func takeovers(snap Snapshot) int64 {
	n, _ := snap.Data["takeovers"].(int64)
	return n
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
	if takeovers(first) != 3 {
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

	// A snapshot behind the log — the state after the first event, hash included — catches up.
	behind := first
	behind.LastSeq = 1
	behind.LastHash = logEvents(t, st)[0].Hash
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
	st, s, root := newFixture(t)
	snap, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if snap.LastSeq != 0 || snap.LastHash != "" || takeovers(snap) != 0 {
		t.Fatalf("an empty log yields the zero snapshot, got %+v", snap)
	}
	// A snapshot of no event whose data an empty log cannot have yielded is rebuilt as well: an
	// empty log does not make that data true.
	stale := Snapshot{V: 1, Data: map[string]any{"takeovers": int64(7), "unknown_events": int64(0)}}
	if err := Save(root, &stale); err != nil {
		t.Fatal(err)
	}
	repaired, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if repaired.LastSeq != 0 || repaired.LastHash != "" || takeovers(repaired) != 0 {
		t.Fatalf("data no empty log yields must not survive a load, got %+v", repaired)
	}
}

func TestSnapshotCarriesTheChainHead(t *testing.T) {
	st, s, root := newFixture(t)
	seed(t, st, "t1")
	snap, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	events := logEvents(t, st)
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

// A snapshot is the log's state at its own head only if it is one the projection can have written
// and its last hash is the hash of the event at its last sequence. One that says otherwise —
// however it got there — is rebuilt, never replayed on top of (AR-REQ-0506): replaying on top of
// its data would keep whatever that data says.
func TestAnIncoherentSnapshotIsRebuiltFromTheLog(t *testing.T) {
	st, s, root := newFixture(t)
	seed(t, st, "t1", "t2", "t3")
	events := logEvents(t, st)
	second, third := events[1].Hash, events[2].Hash
	three := map[string]any{"takeovers": int64(3), "unknown_events": int64(0)}
	seven := map[string]any{"takeovers": int64(7), "unknown_events": int64(0)}

	for name, mixed := range map[string]Snapshot{
		"the hash of a later event": {V: 1, LastSeq: 1, LastHash: third, Data: three},
		"a negative sequence":       {V: 1, LastSeq: -1, LastHash: third, Data: three},
		"another version":           {V: 2, LastSeq: 3, LastHash: third, Data: three},
		"a hash under no event":     {V: 1, LastSeq: 0, LastHash: third, Data: seven},
		"data no empty log yields":  {V: 1, LastSeq: 0, LastHash: "", Data: seven},
		"no data at all":            {V: 1, LastSeq: 2, LastHash: second},
		"data without the counters": {V: 1, LastSeq: 2, LastHash: second,
			Data: map[string]any{"initialised": true}},
	} {
		if err := Save(root, &mixed); err != nil {
			t.Fatal(err)
		}
		repaired, err := s.Load(st)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if repaired.V != 1 || repaired.LastSeq != 3 || repaired.LastHash != third {
			t.Fatalf("%s: the snapshot must be rebuilt to the log's head, got %+v", name, repaired)
		}
		if takeovers(repaired) != 3 {
			t.Fatalf("%s: the log must not be replayed on top of the snapshot, got %v takeovers", name, repaired.Data["takeovers"])
		}
	}
}

// The event a snapshot stopped at can change: a line the log holds without its chain — a takeover
// line between its move and the write that chains it — receives that chain later. The snapshot's
// last hash then is no longer the hash of that event, and the snapshot is rebuilt instead of
// trusted. Until then the line is folded once, however often the log is loaded.
func TestASnapshotWhoseHeadChangedIsRebuilt(t *testing.T) {
	st, s, root := newFixture(t)
	seed(t, st, "t1")
	// A line the log holds unchained, at its end.
	segment := filepath.Join(root, "state", "events", "2026", "11", "29.jsonl")
	f, err := os.OpenFile(segment, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(takeoverLine(5151, day) + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	before, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if before.LastSeq != 2 || before.LastHash != "" || takeovers(before) != 2 {
		t.Fatalf("the unchained line is folded as the second event, got %+v", before)
	}
	again, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, before) {
		t.Fatalf("a line without a sequence must not make the next load replay the log:\n%+v\n%+v", again, before)
	}

	// The next write chains the line: the head the snapshot stopped at is another event now.
	seed(t, st, "t3")
	after, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	events := logEvents(t, st)
	if after.LastSeq != 3 || after.LastHash != events[2].Hash || takeovers(after) != 3 {
		t.Fatalf("the snapshot must be rebuilt to the re-chained head, got %+v", after)
	}
	persisted, err := readSnapshot(root)
	if err != nil {
		t.Fatal(err)
	}
	if persisted == nil || persisted.LastHash != events[2].Hash {
		t.Fatalf("the rebuilt snapshot must be persisted, got %+v", persisted)
	}
}

// The takeover file the vault lock writes (Q-006) joins the log on the next write. Until then it
// is not part of the log; from then on its events are counted once, on every load — never again
// on top of what the snapshot already folded.
func TestATakeoverFileIsCountedExactlyOnceAcrossLoads(t *testing.T) {
	st, s, _ := newFixture(t)
	takeoverFile(t, st.Dir, takeoverLine(4242, day), takeoverLine(5151, day.Add(time.Second)))

	before, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if before.LastSeq != 0 || takeovers(before) != 0 {
		t.Fatalf("a pending takeover file is not part of the log yet, got %+v", before)
	}
	seed(t, st, "t1") // the next write moves the file in, chains its lines and appends
	after, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if after.LastSeq != 3 || takeovers(after) != 3 {
		t.Fatalf("the two moved lines and the new event must be folded, got %+v", after)
	}
	again, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, after) {
		t.Fatalf("the moved lines must be counted once across loads:\n%+v\n%+v", again, after)
	}
	// The numbers of a moved event are integers in the snapshot: straight after the rebuild and
	// after the reload, one type either way.
	for _, snap := range []Snapshot{after, again} {
		last, _ := snap.Data["last_takeover"].(map[string]any)
		if pid, ok := last["stolen_pid"].(int64); !ok || pid != 4242 {
			t.Fatalf("a moved number must be an integer in the snapshot, got %v (%T)", last["stolen_pid"], last["stolen_pid"])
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
	if rebuilt.LastSeq != 2 || takeovers(rebuilt) != 2 {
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
	// A number read as written becomes an integer when it fits, and stays as written when it does
	// not — it is never turned into a value that cannot hold it.
	if got := normaliseNumbers(map[string]any{"pid": json.Number("4242"), "huge": json.Number("9223372036854775808")}); !reflect.DeepEqual(
		got, map[string]any{"pid": int64(4242), "huge": json.Number("9223372036854775808")}) {
		t.Fatalf("unexpected normalisation of written numbers: %+v", got)
	}
	// A list is normalised as deeply as a map.
	if got := normaliseNumbers(map[string]any{"pids": []any{json.Number("7"), 1.5}}); !reflect.DeepEqual(
		got, map[string]any{"pids": []any{int64(7), 1.5}}) {
		t.Fatalf("unexpected normalisation of a list: %+v", got)
	}
}

// An integer keeps every digit across a snapshot reload (03 §5: no floating-point values;
// AR-AC-05061: the snapshot is what reducing the log yields). Read through a float64, 2^53+1 loses
// its last digit and an integer beyond int64 comes back as a floating-point value. The second load
// finds the snapshot at the log's head and replays nothing: it must hold exactly what was saved,
// and a rebuild from the log must not differ from it.
func TestAnIntegerKeepsEveryDigitAcrossASnapshotReload(t *testing.T) {
	st, _, root := newFixture(t)
	reducers := map[string]Reducer{"size.recorded": func(data map[string]any, e eventlog.Event) {
		data["offset"], data["huge"] = e.Data["offset"], e.Data["huge"]
	}}
	if _, err := st.Append(eventlog.Event{Type: "size.recorded", Key: "s1", Data: map[string]any{
		"offset": int64(1<<53 + 1), "huge": json.Number("9223372036854775808")}}); err != nil {
		t.Fatal(err)
	}
	first, err := New(root, reducers).Load(st)
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := New(root, reducers).Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reloaded, first) {
		t.Fatalf("a reloaded snapshot must be the one that was saved:\n%+v\n%+v", reloaded, first)
	}
	rebuilt, err := New(root, reducers).Rebuild(st)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rebuilt, first) {
		t.Fatalf("a reload must yield what reducing the log yields:\n%+v\n%+v", rebuilt, first)
	}
	if got := reloaded.Data["offset"]; got != int64(1<<53+1) {
		t.Fatalf("the integer must keep every digit, got %v (%T)", got, got)
	}
	if got := reloaded.Data["huge"]; got != json.Number("9223372036854775808") {
		t.Fatalf("an integer beyond int64 must stay as written, got %v (%T)", got, got)
	}
}

// The snapshot file must be exactly one JSON document. A second value or stray bytes behind it
// make it unreadable: it is rebuilt from the log, never trusted in part.
func TestASnapshotFileWithBytesBehindItIsRebuilt(t *testing.T) {
	st, s, root := newFixture(t)
	seed(t, st, "t1")
	if _, err := s.Load(st); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "state", "state.json")
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, behind := range map[string][]byte{
		"a second value": []byte(`{"v":1}`),
		"stray bytes":    []byte("garbage"),
	} {
		if err := os.WriteFile(path, append(append([]byte{}, saved...), behind...), 0o600); err != nil {
			t.Fatal(err)
		}
		repaired, err := s.Load(st)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if repaired.LastSeq != 1 || takeovers(repaired) != 1 {
			t.Fatalf("%s: the snapshot must be rebuilt from the log, got %+v", name, repaired)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != string(saved) {
			t.Fatalf("%s: the rebuilt snapshot must be saved whole, got %q %v", name, data, err)
		}
	}
}

// Read replays the log strictly in memory (02 §5): when state.json is missing, behind the log or
// invalid, Read returns the exact current snapshot without creating or modifying state.json.
func TestReadComputesCurrentStateWithoutWritingSnapshot(t *testing.T) {
	st, s, root := newFixture(t)
	path := filepath.Join(root, "state", "state.json")
	seed(t, st, "t1")
	// Missing state.json: Read computes seq 1 and does not create the file.
	snap, err := s.Read(st)
	if err != nil || snap.LastSeq != 1 || takeovers(snap) != 1 {
		t.Fatalf("Read with missing snapshot: got %+v %v", snap, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("Read must not create missing state.json, stat err=%v", err)
	}
	// Behind the log: persist at seq 1, append seq 2, Read replays in memory and leaves file at seq 1.
	if _, err := s.Load(st); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	seed(t, st, "t2")
	snap, err = s.Read(st)
	if err != nil || snap.LastSeq != 2 || takeovers(snap) != 2 {
		t.Fatalf("Read behind log: got %+v %v", snap, err)
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
		t.Fatalf("Read must not modify state.json when behind the log: got %q vs %q", after, before)
	}
	// Invalid state.json (e.g. missing v:1): Read reduces in memory and leaves file untouched.
	legacy := []byte("{\"last_seq\":0,\"last_hash\":\"\"}\n")
	if err := os.WriteFile(path, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err = s.Read(st)
	if err != nil || snap.LastSeq != 2 || takeovers(snap) != 2 {
		t.Fatalf("Read with invalid snapshot: got %+v %v", snap, err)
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(legacy) {
		t.Fatalf("Read must not overwrite invalid state.json: got %q", after)
	}
}

// The line the vault lock really writes carries a key of its own (Q-009), and the log moves it
// under that key: the takeover the lock records is in the log exactly once, as the event with the
// lock's key, and the projection counts it.
func TestATakeoverTheLockRecordsIsInTheLogUnderItsKey(t *testing.T) {
	root := filepath.Join(t.TempDir(), "proj", vault.VaultDirName)
	if err := os.MkdirAll(filepath.Join(root, "state", "events"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A lock that names a process which has already exited.
	exited := exec.Command("true")
	if runtime.GOOS == "windows" {
		exited = exec.Command("cmd", "/c", "exit")
	}
	if err := exited.Run(); err != nil {
		t.Fatal(err)
	}
	stale := vault.LockInfo{Pid: exited.Process.Pid, Host: vault.Hostname(),
		At: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)}
	staleBytes, err := json.Marshal(stale)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "state", "lock"), staleBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	handle, err := vault.Acquire(root, 1)
	if err != nil {
		t.Fatalf("the stale lock must be taken over: %v", err)
	}
	handle.Release()

	// The lock left one line where it always did, and the line carries a key of the lock's shape.
	files, err := filepath.Glob(filepath.Join(root, "state", "events", "*", "*", "*", "*.jsonl"))
	if err != nil || len(files) != 1 {
		t.Fatalf("the takeover must leave one file of its own, got %v %v", files, err)
	}
	lines := strings.Split(strings.TrimSpace(readFile(t, files[0])), "\n")
	if len(lines) != 1 {
		t.Fatalf("the lock's file must hold the one takeover line, got %v", lines)
	}
	var written struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &written); err != nil {
		t.Fatalf("the line must be one JSON object: %v", err)
	}
	if !lockTakeoverKey.MatchString(written.Key) {
		t.Fatalf("the lock's line must carry a key of its own, got %q", written.Key)
	}

	// The next write moves the line into the log under the key the lock gave it.
	store := &eventlog.Store{Dir: root, ProjectDir: root, Clock: fixedClock{day}}
	s := New(root, DefaultReducers())
	if before, err := s.Load(store); err != nil || takeovers(before) != 0 {
		t.Fatalf("the lock's file is not part of the log until the next write, got %+v %v", before, err)
	}
	if _, err := store.Append(eventlog.Event{Type: "task.step.completed", Key: "after"}); err != nil {
		t.Fatal(err)
	}
	events := logEvents(t, store)
	if len(events) != 2 || events[0].Type != "lock.takeover" || events[0].Key != written.Key || events[1].Key != "after" {
		t.Fatalf("the takeover must be in the log once, under its own key, got %+v", events)
	}
	if err := store.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
	after, err := s.Load(store)
	if err != nil {
		t.Fatal(err)
	}
	if takeovers(after) != 1 {
		t.Fatalf("the projection must count the takeover once, got %+v", after)
	}
}

var lockTakeoverKey = regexp.MustCompile(`^lock\.takeover:[0-9a-f]{32}$`)
