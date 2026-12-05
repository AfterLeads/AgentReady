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

	"github.com/AfterLeads/AgentReady/internal/platform"
)

// fixedClock makes segments and timestamps deterministic.
type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

// newStore prepares a vault directory inside a project repository — the nested-repository situation
// every real vault lives in — and wires the store to record the PROJECT's git position.
func newStore(t *testing.T) (*Store, string, string) {
	t.Helper()
	proj := t.TempDir()
	if out, err := platform.Run(proj, nil, "git", "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("git init project: %s", out)
	}
	root := filepath.Join(proj, ".agentready")
	if err := os.MkdirAll(filepath.Join(root, "state", "events"), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := platform.Run(root, nil, "git", "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("git init vault: %s", out)
	}
	st := &Store{Dir: root, ProjectDir: proj,
		Clock: fixedClock{time.Date(2026, 11, 29, 9, 15, 2, 123000000, time.UTC)}}
	return st, root, proj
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

func segment(root, day string) string {
	return filepath.Join(root, "state", "events", "2026", "11", day+".jsonl")
}

// AR-AC-04011: appended events carry sequence, engine timestamp, actor and a valid hash chain.
func TestAR_AC_04011_AppendCarriesSequenceTimestampAndChain(t *testing.T) {
	st, root, proj := newStore(t)
	if out, err := platform.Run(proj, nil, "git", "commit", "-q", "--allow-empty", "-m", "chore(repo): seed"); err != nil {
		t.Fatalf("seed commit: %s", out)
	}
	first, err := st.Append(sampleEvent())
	if err != nil {
		t.Fatal(err)
	}
	zeros := strings.Repeat("0", 64)
	if first.Seq != 1 || first.Prev != zeros || first.Hash == "" {
		t.Fatalf("the first event must start the chain with the 64 zeros, got %+v", first)
	}
	if first.Ts != "2026-11-29T09:15:02.123Z" {
		t.Fatalf("the engine timestamp must be UTC RFC3339 millis, got %q", first.Ts)
	}
	if first.Actor.Session != "AR-SES-0031" {
		t.Fatalf("actor must be preserved: %+v", first)
	}
	// The git position records the PROJECT, never the vault's own repository.
	if first.Git.Branch != "main" || first.Git.Head == "" {
		t.Fatalf("the git position must be the project's, got %+v", first.Git)
	}
	if out, err := platform.Run(proj, nil, "git", "commit", "-q", "--allow-empty", "-m", "chore(repo): second"); err != nil {
		t.Fatalf("second commit: %s", out)
	}
	second, err := st.Append(Event{Type: "task.step.completed", Key: "k-2"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Git.Head == first.Git.Head {
		t.Fatalf("the git position must follow the project repository: %+v", second.Git)
	}
	if second.Seq != 2 || second.Prev != first.Hash {
		t.Fatalf("the chain must link, got %+v", second)
	}
	canonical, err := canonicalJSON(second.withoutHash())
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(canonical)
	if second.Hash != "sha256:"+hex.EncodeToString(sum[:]) {
		t.Fatalf("the hash must cover the canonical form, got %q", second.Hash)
	}
	data, err := os.ReadFile(segment(root, "29"))
	if err != nil || strings.Count(string(data), "\n") != 2 {
		t.Fatalf("two events must sit in the daily segment: %v", err)
	}
}

func TestAR_AC_04141_TornTailRepairedAndChainVerified(t *testing.T) {
	st, root, _ := newStore(t)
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
	seg := segment(root, "29")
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
	// The repair is real: the file now holds three valid events — nothing merged into a lost line.
	persisted, repairedAgain, err := st.ReadAll()
	if err != nil || len(persisted) != 3 || repairedAgain {
		t.Fatalf("the repaired log must hold three events, got %d repaired=%v", len(persisted), repairedAgain)
	}
	if persisted[2].Key != "k-3" {
		t.Fatalf("the third event must be persisted intact: %+v", persisted[2])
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
	st, root, _ := newStore(t)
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
	data, _ := os.ReadFile(segment(root, "29"))
	if strings.Count(string(data), "\n") != 1 {
		t.Fatalf("a replayed key must append no event, file has %q", string(data))
	}
}

func TestLegacyTakeoverLinesAreReChainedOnTheNextWrite(t *testing.T) {
	// The takeover events written before eventlog existed carry no chain (Q-006): the next write
	// gives them their sequence, prev and hash in place, and the chain verifies end to end.
	st, root, _ := newStore(t)
	if err := os.MkdirAll(filepath.Dir(segment(root, "29")), 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := `{"v":1,"type":"lock.takeover","data":{"stolen_pid":4242}}` + "\n"
	if err := os.WriteFile(segment(root, "29"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	next, err := st.Append(Event{Type: "task.step.completed", Key: "after-legacy"})
	if err != nil {
		t.Fatal(err)
	}
	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Seq != 1 || events[1].Seq != 2 {
		t.Fatalf("the legacy line must be chained before the new event, got %+v", events)
	}
	if events[0].Hash == "" || events[0].Prev != strings.Repeat("0", 64) || events[1].Prev != events[0].Hash {
		t.Fatalf("the legacy line must carry a real chain, got %+v", events[0])
	}
	if next.Prev != events[0].Hash {
		t.Fatalf("the new event must link to the re-chained legacy line, got %+v", next)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the re-chained log must verify, %v", err)
	}
}

func TestNonIntegralNumbersAreRefused(t *testing.T) {
	st, _, _ := newStore(t)
	_, err := st.Append(Event{Type: "task.step.completed", Key: "f",
		Data: map[string]any{"ratio": 1.5}})
	if err == nil || !strings.Contains(err.Error(), "floating-point") {
		t.Fatalf("a non-integral number must be refused, got %v", err)
	}
	integral, err := st.Append(Event{Type: "task.step.completed", Key: "i",
		Data: map[string]any{"count": float64(2)}})
	if err != nil {
		t.Fatalf("an integral number is an integer, got %v", err)
	}
	if integral.Seq != 1 {
		t.Fatalf("the integral event must append, got %+v", integral)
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
	day1 := segment(root, "29")
	day2 := segment(root, "30")
	data1, err := os.ReadFile(day1)
	if err != nil || strings.Count(string(data1), "\n") != 1 {
		t.Fatalf("the first day holds exactly one event: %q %v", string(data1), err)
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
