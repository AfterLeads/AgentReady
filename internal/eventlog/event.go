// Package eventlog is layer 1 (02 §3): the append-only, hash-chained JSONL worklog (AR-REQ-0401,
// 03 §5). One JSON object per line in state/events/YYYY/MM/DD.jsonl. Only eventlog appends events
// and only eventlog repairs them, and only mechanically: a torn final line is truncated, and the
// takeover files the vault lock wrote before this package owned the log move in on the next
// write, where their lines join the chain (Q-006). An event that already carries a hash is never
// rewritten — an integrity violation is reported by Verify and never repaired (AR-REQ-0502).
package eventlog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// Event is one worklog entry. The agent supplies type, actor, subject, data and the idempotency
// key; the engine produces seq, ts, git, prev and hash (GR-21). Numbers of an event read from the
// log come back as they were written (json.Number): an integer keeps every digit.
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

// withoutHash returns the event as a map without the hash field — the input of the hash. Numbers
// come back as written (json.Number), so an integer keeps every digit of the event.
func (e Event) withoutHash() map[string]any {
	data, err := json.Marshal(e)
	if err != nil {
		return map[string]any{}
	}
	var m map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&m); err != nil {
		return map[string]any{}
	}
	delete(m, "hash")
	return m
}

// canonicalJSON renders a map deterministically: sorted keys, no insignificant whitespace and the
// numbers as written (03 §7). An integer is exact because every number of an event is kept as its
// digits (json.Number) — never turned into a floating-point value.
func canonicalJSON(m map[string]any) ([]byte, error) {
	return json.Marshal(m)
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
