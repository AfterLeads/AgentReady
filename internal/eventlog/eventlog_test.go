package eventlog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fixedClock makes segments and timestamps deterministic.
type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "proj", ".agentready")
	if err := os.MkdirAll(filepath.Join(root, "state", "events"), 0o700); err != nil {
		t.Fatal(err)
	}
	return &Store{Dir: root, Clock: fixedClock{time.Date(2026, 11, 29, 9, 15, 2, 123000000, time.UTC)}}, root
}

func sampleEvent() Event {
	return Event{
		Type: "task.step.completed",
		Actor: Actor{Role: "implementer", Session: "AR-SES-0031", Tool: "opencode",
			Model: "m", OsUser: "owner"},
		Subject: map[string]any{"task": "AR-TASK-0143", "step": "S2"},
		Data:    map[string]any{"note": "did the thing"},
		Key:     "k-1",
	}
}

// AR-AC-04011: appended events carry sequence, engine timestamp, actor and a valid hash chain.
func TestAR_AC_04011_AppendCarriesSequenceTimestampAndChain(t *testing.T) {
	st, root := newStore(t)
	first, err := st.Append(sampleEvent())
	if err != nil {
		t.Fatal(err)
	}
	if first.Seq != 1 || first.Prev != "" || first.Hash == "" {
		t.Fatalf("the first event must start the chain, got %+v", first)
	}
	if first.Ts != "2026-11-29T09:15:02.123Z" {
		t.Fatalf("the engine timestamp must be UTC RFC3339 millis, got %q", first.Ts)
	}
	if first.Actor.Session != "AR-SES-0031" || first.Git.Worktree == "" {
		t.Fatalf("actor and git position must be filled: %+v", first)
	}
	second, err := st.Append(Event{Type: "task.step.completed", Key: "k-2"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Seq != 2 || second.Prev != first.Hash {
		t.Fatalf("the chain must link, got %+v", second)
	}
	// The hash is the SHA-256 over the canonical form of the event without the hash field.
	canonical, err := canonicalJSON(second.withoutHash())
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(canonical)
	if second.Hash != "sha256:"+hex.EncodeToString(sum[:]) {
		t.Fatalf("the hash must cover the canonical form, got %q", second.Hash)
	}
	// The events land in the daily segment for the clock's day.
	seg := filepath.Join(root, "state", "events", "2026", "11", "29", "2026-11-29.jsonl")
	data, err := os.ReadFile(seg)
	if err != nil || strings.Count(string(data), "\n") != 2 {
		t.Fatalf("two events must sit in the daily segment %s: %v", seg, err)
	}
}

func TestAR_AC_04141_TornTailRepairedAndChainVerified(t *testing.T) {
	st, root := newStore(t)
	if _, err := st.Append(sampleEvent()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "k-2"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("a fresh chain must verify, %v", err)
	}
	// A torn final line is tolerated by the reader and repaired on the next write.
	seg := filepath.Join(root, "state", "events", "2026", "11", "29", "2026-11-29.jsonl")
	f, _ := os.OpenFile(seg, os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = f.WriteString(`{"v":1,"seq":3,"ts":"torn`) // no newline, no valid JSON
	_ = f.Close()
	events, repaired, err := st.ReadAll()
	if err != nil || len(events) != 2 || !repaired {
		t.Fatalf("the torn tail must be tolerated and reported, got %d events repaired=%v %v", len(events), repaired, err)
	}
	third, err := st.Append(Event{Type: "task.step.completed", Key: "k-3"})
	if err != nil {
		t.Fatal(err)
	}
	if third.Seq != 3 || third.Prev == "" {
		t.Fatalf("the write must repair the tail and continue the chain, got %+v", third)
	}
	if err = st.Verify(); err != nil {
		t.Fatalf("the repaired chain must verify, %v", err)
	}
	// A corrupted middle line breaks the chain: Verify reports it.
	data, _ := os.ReadFile(seg)
	lines := strings.SplitN(string(data), "\n", 3)
	var broken map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &broken); err != nil {
		t.Fatal(err)
	}
	broken["seq"] = 99
	cb, err := json.Marshal(broken)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(seg, []byte(string(cb)+"\n"+lines[1]+"\n"+lines[2]), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = st.Verify(); err == nil {
		t.Fatal("a broken chain must not verify")
	}
}

func TestAR_AC_04131_ReplayedKeyReturnsOriginalWithoutAppending(t *testing.T) {
	st, root := newStore(t)
	first, err := st.Append(sampleEvent())
	if err != nil {
		t.Fatal(err)
	}
	again, err := st.Append(sampleEvent()) // same idempotency key
	if err != nil {
		t.Fatal(err)
	}
	if again.Seq != first.Seq || again.Hash != first.Hash {
		t.Fatalf("a replayed key must return the original event, got %+v vs %+v", again, first)
	}
	seg := filepath.Join(root, "state", "events", "2026", "11", "29", "2026-11-29.jsonl")
	data, _ := os.ReadFile(seg)
	if strings.Count(string(data), "\n") != 1 {
		t.Fatalf("a replayed key must append no event, file has %q", string(data))
	}
}

func TestSegmentsSplitByDayAndTheChainContinues(t *testing.T) {
	root := filepath.Join(t.TempDir(), "proj", ".agentready")
	if err := os.MkdirAll(filepath.Join(root, "state", "events"), 0o700); err != nil {
		t.Fatal(err)
	}
	st := &Store{Dir: root, Clock: fixedClock{time.Date(2026, 11, 29, 23, 59, 59, 0, time.UTC)}}
	if _, err := st.Append(Event{Type: "session.started", Key: "d1"}); err != nil {
		t.Fatal(err)
	}
	st.Clock = fixedClock{time.Date(2026, 11, 30, 0, 0, 1, 0, time.UTC)}
	second, err := st.Append(Event{Type: "session.started", Key: "d2"})
	if err != nil {
		t.Fatal(err)
	}
	day1 := filepath.Join(root, "state", "events", "2026", "11", "29", "2026-11-29.jsonl")
	day2 := filepath.Join(root, "state", "events", "2026", "11", "30", "2026-11-30.jsonl")
	if _, err := os.Stat(day1); err != nil {
		t.Fatal(err)
	}
	data2, err := os.ReadFile(day2)
	if err != nil || strings.Count(string(data2), "\n") != 1 {
		t.Fatalf("the second day holds exactly one event: %q %v", string(data2), err)
	}
	if err := (&Store{Dir: root, Clock: fixedClock{time.Now()}}).Verify(); err != nil {
		t.Fatalf("the chain continues across segments, %v", err)
	}
	_ = second
}
