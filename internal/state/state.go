package state

import (
	"encoding/json"
	"os"
	"path/filepath"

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

// Snapshot is the persisted projection: the chain head it covers plus the reduced data (03 §6).
type Snapshot struct {
	V        int            `json:"v"`
	LastSeq  int64          `json:"last_seq"`
	LastHash string         `json:"last_hash"`
	Data     map[string]any `json:"data"`
}

func snapshotPath(dir string) string { return filepath.Join(dir, "state", "state.json") }

// DefaultReducers folds the event types defined so far (03 §5.2): the vault events. Unknown types
// are counted, never guessed (02 §5).
func DefaultReducers() map[string]Reducer {
	return map[string]Reducer{
		"vault.initialised": func(data map[string]any, e eventlog.Event) {
			data["initialised"] = true
		},
		"lock.takeover": func(data map[string]any, e eventlog.Event) {
			n := 0
			if v, ok := data["takeovers"].(int64); ok {
				n = int(v)
			} else if v, ok := data["takeovers"].(float64); ok {
				n = int(v)
			}
			data["takeovers"] = int64(n + 1)
			data["last_takeover"] = map[string]any{
				"stolen_pid": e.Data["stolen_pid"],
				"at":         e.Ts,
			}
		},
	}
}

// New builds the projection machinery for one vault with the given reducers.
func New(dir string, reducers map[string]Reducer) *State {
	return &State{Dir: dir, Reducers: reducers}
}

// Load returns the snapshot for the log's current state: the persisted snapshot is replayed forward
// when it is behind the log and rebuilt from scratch when it is missing or ahead (AR-REQ-0506).
func (s *State) Load(store *eventlog.Store) (Snapshot, error) {
	events, _, err := store.ReadAll()
	if err != nil {
		return Snapshot{}, err
	}
	persisted, err := readSnapshot(s.Dir)
	if err != nil {
		return Snapshot{}, err
	}
	switch {
	case persisted == nil || persisted.LastSeq > int64(len(events)):
		// missing or ahead of the log: rebuild from scratch
		fresh := s.reduceAll(events)
		if err := Save(s.Dir, &fresh); err != nil {
			return Snapshot{}, err
		}
		return fresh, nil
	default:
		// behind or exact: replay the tail beyond the persisted sequence
		snap := *persisted
		if snap.Data == nil {
			snap.Data = map[string]any{}
		}
		s.applyTail(&snap, events[persisted.LastSeq:])
		if snap.LastSeq != persisted.LastSeq {
			if err := Save(s.Dir, &snap); err != nil {
				return Snapshot{}, err
			}
		}
		return snap, nil
	}
}

// Rebuild reconstructs the snapshot from the log alone and persists it (`state rebuild`,
// AR-REQ-0506).
func (s *State) Rebuild(store *eventlog.Store) (Snapshot, error) {
	events, _, err := store.ReadAll()
	if err != nil {
		return Snapshot{}, err
	}
	fresh := s.reduceAll(events)
	if err := Save(s.Dir, &fresh); err != nil {
		return Snapshot{}, err
	}
	return fresh, nil
}

func (s *State) reduceAll(events []eventlog.Event) Snapshot {
	snap := Snapshot{V: 1, Data: map[string]any{"takeovers": int64(0), "unknown_events": int64(0)}}
	s.applyTail(&snap, events)
	return snap
}

func (s *State) applyTail(snap *Snapshot, events []eventlog.Event) {
	for _, e := range events {
		reducer, known := s.Reducers[e.Type]
		if !known {
			bump(snap.Data, "unknown_events")
			snap.LastSeq = e.Seq
			snap.LastHash = e.Hash
			continue
		}
		reducer(snap.Data, e)
		snap.LastSeq = e.Seq
		snap.LastHash = e.Hash
	}
}

func bump(data map[string]any, key string) {
	var n int64
	if v, ok := data[key].(int64); ok {
		n = v
	} else if v, ok := data[key].(float64); ok {
		n = int64(v)
	}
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

func readSnapshot(dir string) (*Snapshot, error) {
	data, err := os.ReadFile(snapshotPath(dir))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var snap Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		// an unreadable snapshot is rebuilt, never trusted
		return nil, nil
	}
	snap.Data = normaliseNumbers(snap.Data).(map[string]any)
	return &snap, nil
}

// normaliseNumbers converts integral float64 values (a JSON round trip) into int64 recursively —
// numbers are integers or strings, never floating-point (03 §5).
func normaliseNumbers(v any) any {
	switch value := v.(type) {
	case float64:
		if value == float64(int64(value)) {
			return int64(value)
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
