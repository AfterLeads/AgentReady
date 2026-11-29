// Package eventlog is layer 1 (02 §3): the append-only, hash-chained JSONL worklog (AR-REQ-0401,
// 03 §5). One JSON object per line in state/events/YYYY/MM/DD.jsonl. Only eventlog appends events
// and only eventlog repairs them: legacy lines without seq/prev/hash (the takeover lines written
// before this package existed, Q-006) are re-chained on the next write, a torn final line is
// truncated, and the chain is verified end to end.
package eventlog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
)

// Event is one worklog entry. The agent supplies type, actor, subject, data and the idempotency
// key; the engine produces seq, ts, git, prev and hash (GR-21).
type Event struct {
	V       int            `json:"v"`
	Seq     int64          `json:"seq"`
	Ts      string         `json:"ts"`
	Type    string         `json:"type"`
	Actor   Actor          `json:"actor"`
	Subject map[string]any `json:"subject,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
	Git     GitPosition    `json:"git"`
	Key     string         `json:"key,omitempty"`
	Prev    string         `json:"prev,omitempty"`
	Hash    string         `json:"hash,omitempty"`
}

// Actor is who performed the transition (AR-REQ-0401).
type Actor struct {
	Role    string `json:"role"`
	Session string `json:"session"`
	Tool    string `json:"tool"`
	Model   string `json:"model"`
	OsUser  string `json:"os_user"`
}

// GitPosition is where the transition happened.
type GitPosition struct {
	Worktree string `json:"worktree"`
	Branch   string `json:"branch"`
	Head     string `json:"head"`
	Dirty    bool   `json:"dirty"`
}

// withoutHash returns the event as a map without the hash field — the input of the hash.
func (e Event) withoutHash() map[string]any {
	data, err := json.Marshal(e)
	if err != nil {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return map[string]any{}
	}
	delete(m, "hash")
	return m
}

// canonicalJSON renders a map deterministically: sorted keys, no insignificant whitespace, no
// floating-point values (03 §5).
func canonicalJSON(m map[string]any) ([]byte, error) {
	return json.Marshal(normalised(m))
}

// normalised sorts map keys recursively by re-marshalling through ordered maps.
func normalised(m map[string]any) map[string]any {
	// json.Marshal already sorts map keys deterministically; the pass normalises nested values
	// (floats that are integral become integers).
	out := map[string]any{}
	for k, v := range m {
		switch value := v.(type) {
		case map[string]any:
			out[k] = normalised(value)
		case float64:
			if value == float64(int64(value)) {
				out[k] = int64(value)
			} else {
				out[k] = value
			}
		default:
			out[k] = v
		}
	}
	_ = sort.Strings // keys are sorted by encoding/json for maps
	return out
}

// hashOf computes the sha256 chain hash of the canonical form.
func hashOf(m map[string]any) (string, error) {
	canonical, err := canonicalJSON(m)
	if err != nil {
		return "", fmt.Errorf("canonical form: %w", err)
	}
	sum := sha256.Sum256(canonical)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}
