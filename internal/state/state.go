package state

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"

	"github.com/AfterLeads/AgentReady/internal/eventlog"
	"github.com/AfterLeads/AgentReady/internal/platform"
)

// State is the projection machinery of one vault: the reducers over the event log and the snapshot
// in state/state.json (ADR-005: log + snapshot, replays and rebuilds).
type State struct {
	Dir      string
	Reducers map[string]Reducer
}

// Reducer folds one event into the snapshot's data map. Reducers are pure and deterministic: the
// snapshot is a pure function of the log (AR-AC-05061).
type Reducer func(data map[string]any, e eventlog.Event)

// Snapshot is the persisted projection (03 §6): how many events of the log it covers, the hash of
// the last of them, and the reduced data. The chain numbers the events in log order, so the count
// is the sequence of the last event covered once that event is chained; a line that is not chained
// yet is counted all the same and shows no hash.
type Snapshot struct {
	V        int            `json:"v"`
	LastSeq  int64          `json:"last_seq"`
	LastHash string         `json:"last_hash"`
	Data     map[string]any `json:"data"`
}

func snapshotPath(dir string) string {
	return filepath.Join(dir, "state", "state.json")
}

// DefaultReducers folds the event types defined so far (03 §5.2): the vault events and the
// session events. Unknown types are counted, never guessed (02 §5).
func DefaultReducers() map[string]Reducer {
	return map[string]Reducer{
		// The vault is initialised in a mode on a default branch (04 §3.1). The event is written
		// once: what it says stands, and a later init keeps it.
		"vault.initialised": func(data map[string]any, e eventlog.Event) {
			data["initialised"] = true
			data["initialisation"] = map[string]any{
				"mode": text(e.Data["mode"]), "default_branch": text(e.Data["default_branch"]), "at": e.Ts,
			}
		},
		// A step of init that was completed, with its time. Each step is written once: the log
		// keeps the first time it completed.
		"init.step.completed": func(data map[string]any, e eventlog.Event) {
			table(data, "init_steps")[text(e.Data["step"])] = e.Ts
		},
		"lock.takeover": func(data map[string]any, e eventlog.Event) {
			bump(data, "takeovers")
			data["last_takeover"] = map[string]any{
				"stolen_pid": e.Data["stolen_pid"],
				"at":         e.Ts,
			}
		},
		// A session is recorded with what its start says of it — tool, model and role from the
		// actor, host, worktree and start from the data — and is the live session of its worktree
		// from then on. The log is folded as it is: a later start in the same worktree makes that
		// session the live one; the engine refuses such a start before it is written.
		"session.started": func(data map[string]any, e eventlog.Event) {
			id := text(e.Subject["session"])
			table(data, "sessions")[id] = map[string]any{
				"tool": e.Actor.Tool, "model": e.Actor.Model, "role": e.Actor.Role,
				"host": e.Data["host"], "worktree": e.Data["worktree"], "started": e.Ts,
			}
			table(data, "active_sessions")[text(e.Data["worktree"])] = id
		},
		// The end closes the session with its time and its note, and clears the worktree's live
		// pointer only when this session is still the live one — an out-of-order end for an
		// earlier session never removes a newer live session. An end without a note leaves none.
		// A session the log never started is closed all the same, with nothing else known of it.
		"session.ended": func(data map[string]any, e eventlog.Event) {
			id := text(e.Subject["session"])
			sessions := table(data, "sessions")
			record, ok := sessions[id].(map[string]any)
			if !ok {
				record = map[string]any{}
				sessions[id] = record
			}
			record["ended"] = e.Ts
			if note := text(e.Data["note"]); note != "" {
				record["note"] = note
			}
			wt := text(record["worktree"])
			active := table(data, "active_sessions")
			if text(active[wt]) == id {
				delete(active, wt)
			}
		},
	}
}

// table returns the object at data[key], created when it is missing or holds none.
func table(data map[string]any, key string) map[string]any {
	object, ok := data[key].(map[string]any)
	if !ok {
		object = map[string]any{}
		data[key] = object
	}
	return object
}

// text reads a value as text; anything that is no text is nothing.
func text(value any) string {
	s, _ := value.(string)
	return s
}

// New builds the projection machinery for one vault with the given reducers.
func New(dir string, reducers map[string]Reducer) *State {
	return &State{Dir: dir, Reducers: reducers}
}

// Read returns the snapshot for the log's current state strictly in memory (02 §5): it loads the
// persisted snapshot when it covers the log and replays any tail in memory, or reduces the whole
// log in memory when the persisted snapshot is missing, invalid or ahead. It never writes to disk
// and is safe for lock-free read-only commands.
func (s *State) Read(store *eventlog.Store) (Snapshot, error) {
	events, _, err := store.ReadAll()
	if err != nil {
		return Snapshot{}, err
	}
	persisted, err := readSnapshot(s.Dir)
	if err != nil {
		return Snapshot{}, err
	}
	if !covers(persisted, events) {
		return s.reduceAll(events), nil
	}
	snap := *persisted
	s.applyTail(&snap, events[persisted.LastSeq:])
	return snap, nil
}

// Load returns the snapshot for the log's current state (AR-REQ-0506). The persisted snapshot is
// replayed forward when it is behind the log. It is rebuilt from scratch when it is missing or
// ahead of the log, when it no longer covers the log at its head — the event it stopped at has
// changed since, as when a line that was not chained yet received its chain — and when it is not
// a snapshot the projection can have written. Either way the result is what reducing the whole
// log yields (AR-AC-05061).
func (s *State) Load(store *eventlog.Store) (Snapshot, error) {
	events, _, err := store.ReadAll()
	if err != nil {
		return Snapshot{}, err
	}
	persisted, err := readSnapshot(s.Dir)
	if err != nil {
		return Snapshot{}, err
	}
	if !covers(persisted, events) {
		return s.rebuild(events)
	}
	// behind or exact: replay the tail beyond the events already folded
	snap := *persisted
	s.applyTail(&snap, events[persisted.LastSeq:])
	if snap.LastSeq != persisted.LastSeq {
		if err := Save(s.Dir, &snap); err != nil {
			return Snapshot{}, err
		}
	}
	return snap, nil
}

// Rebuild reconstructs the snapshot from the log alone and persists it (`state rebuild`,
// AR-REQ-0506).
func (s *State) Rebuild(store *eventlog.Store) (Snapshot, error) {
	events, _, err := store.ReadAll()
	if err != nil {
		return Snapshot{}, err
	}
	return s.rebuild(events)
}

// rebuild reduces the whole log and persists the result.
func (s *State) rebuild(events []eventlog.Event) (Snapshot, error) {
	fresh := s.reduceAll(events)
	if err := Save(s.Dir, &fresh); err != nil {
		return Snapshot{}, err
	}
	return fresh, nil
}

func (s *State) reduceAll(events []eventlog.Event) Snapshot {
	snap := Snapshot{V: 1, Data: initialData()}
	s.applyTail(&snap, events)
	return snap
}

// initialData is the data of a snapshot that folded no event: the projection's own counters.
func initialData() map[string]any {
	return map[string]any{"takeovers": int64(0), "unknown_events": int64(0)}
}

// covers reports whether a snapshot is the log's state at its own head: it is of this version,
// its last sequence is a position in the log, its last hash is the hash of the event at that
// position — none at all for a snapshot that covers no event — and its data is one the projection
// can have written: a snapshot of no event holds exactly what an empty log yields, any other still
// carries the projection's own counters. What reducers folded beyond that cannot be checked short
// of folding the log again: there the snapshot is trusted.
func covers(snap *Snapshot, events []eventlog.Event) bool {
	if snap == nil || snap.V != 1 || snap.LastSeq < 0 || snap.LastSeq > int64(len(events)) {
		return false
	}
	if snap.LastSeq == 0 {
		return snap.LastHash == "" && reflect.DeepEqual(snap.Data, initialData())
	}
	if events[snap.LastSeq-1].Hash != snap.LastHash {
		return false
	}
	_, takeovers := snap.Data["takeovers"].(int64)
	_, unknown := snap.Data["unknown_events"].(int64)
	return takeovers && unknown
}

// applyTail folds events onto the snapshot. The last sequence counts the events folded — the
// chain numbers them in log order — so a line at the end that is not chained yet, and carries no
// sequence of its own, cannot send the count back.
func (s *State) applyTail(snap *Snapshot, events []eventlog.Event) {
	for _, e := range events {
		if reducer, known := s.Reducers[e.Type]; known {
			reducer(snap.Data, e)
		} else {
			bump(snap.Data, "unknown_events")
		}
		snap.LastSeq++
		snap.LastHash = e.Hash
	}
	snap.Data = integerData(snap.Data)
}

// bump counts one more of key. The counters are the projection's own: always integers.
func bump(data map[string]any, key string) {
	n, _ := data[key].(int64)
	data[key] = int64(n + 1)
}

// Save writes the snapshot atomically under its own fault point (only state writes the snapshot,
// 02 §3).
func Save(dir string, snap *Snapshot) error {
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	return platform.AtomicWritePoint("state.snapshot", snapshotPath(dir), append(data, '\n'), 0o600)
}

// readSnapshot reads the persisted snapshot; none is nil. Its numbers are read as written
// (json.Number), as the log's are: through a float64 an integer above 2^53 loses its last digit,
// and the snapshot would no longer be what reducing the log yields. A file that is not exactly one
// JSON document, or does not fit, makes no snapshot: it is rebuilt, never trusted.
func readSnapshot(dir string) (*Snapshot, error) {
	data, err := os.ReadFile(snapshotPath(dir))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var snap Snapshot
	if !json.Valid(data) {
		return nil, nil // an unreadable snapshot is rebuilt, never trusted
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&snap); err != nil {
		return nil, nil // one that does not fit is rebuilt as well
	}
	snap.Data = integerData(snap.Data)
	return &snap, nil
}

// integerData returns the data with every number an int64. The numbers of an event and of a
// reloaded snapshot are read as they were written (json.Number); a reducer may put a float64 in.
// The snapshot must carry one type either way, and the JSON round trip must never leave a
// floating-point value behind (03 §5).
func integerData(data map[string]any) map[string]any {
	if out, ok := normaliseNumbers(data).(map[string]any); ok {
		return out
	}
	return data
}

// normaliseNumbers converts numbers to int64 recursively — integers or strings, never
// floating-point values (03 §5). An integer too large for int64 stays as written.
func normaliseNumbers(v any) any {
	switch value := v.(type) {
	case float64:
		if value == float64(int64(value)) {
			return int64(value)
		}
		return value
	case json.Number:
		if n, err := strconv.ParseInt(string(value), 10, 64); err == nil {
			return n
		}
		return value
	case map[string]any:
		out := map[string]any{}
		for k, item := range value {
			out[k] = normaliseNumbers(item)
		}
		return out
	case []any:
		for i, item := range value {
			value[i] = normaliseNumbers(item)
		}
		return value
	}
	return v
}
