package eventlog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
)

func newLog(t *testing.T) (Log, *core.FixedClock) {
	clock := &core.FixedClock{T: time.Date(2026, 11, 11, 9, 0, 0, 0, time.UTC)}
	return Log{Dir: filepath.Join(t.TempDir(), "events"), Clock: clock}, clock
}

func TestCanonicalSortsKeysAndRefusesFloats(t *testing.T) {
	b, err := Canonical(map[string]any{"b": 1, "a": map[string]any{"z": "<&>", "y": []any{2, 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `{"a":{"y":[2,1],"z":"<&>"},"b":1}`; got != want {
		t.Fatalf("canonical = %s, want %s", got, want)
	}
	if _, err := Canonical(map[string]any{"x": 1.5}); err == nil {
		t.Fatal("a floating-point number was accepted")
	}
}

func TestAR_AC_04011_AppendedEventsCarrySequenceTimeActorAndAValidChain(t *testing.T) {
	l, clock := newLog(t)
	if _, err := l.Append(Event{Type: "vault.initialised", Data: map[string]any{"mode": "new"}}); err != nil {
		t.Fatal(err)
	}
	clock.Advance(24 * time.Hour)
	evs, err := l.Append(Event{Type: "session.started", Actor: Actor{Role: "implementer", Session: "AR-SES-0001"}, TS: "1999-01-01T00:00:00.000Z", Subject: map[string]string{"session": "AR-SES-0001"}}, Event{Type: "session.ended", Subject: map[string]string{"session": "AR-SES-0001"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(evs[0].TS, "2026-11-12T09:00:00") || evs[0].Actor.Role != "implementer" || evs[0].Actor.Session != "AR-SES-0001" {
		t.Fatalf("the engine sets the time and keeps the actor: %+v", evs[0])
	}
	if evs[0].Seq != 2 || evs[1].Seq != 3 || evs[1].Prev != evs[0].Hash {
		t.Fatalf("chain broken: %+v", evs)
	}
	all, err := l.All()
	if err != nil || len(all) != 3 {
		t.Fatalf("all = %d events, %v", len(all), err)
	}
	if all[0].Prev != Genesis || all[1].Prev != all[0].Hash {
		t.Fatal("the first event must start from the genesis hash and the chain must cross files")
	}
	v, err := l.Verify()
	if err != nil || len(v.Problems) != 0 || v.Events != 3 || v.Files != 2 {
		t.Fatalf("verify = %+v, %v", v, err)
	}
}

func TestAppendKeepsOrderWhenTheClockStepsBack(t *testing.T) {
	l, clock := newLog(t)
	clock.Advance(24 * time.Hour)
	if _, err := l.Append(Event{Type: "vault.initialised", Data: map[string]any{"mode": "new"}}); err != nil {
		t.Fatal(err)
	}
	clock.Advance(-24 * time.Hour) // another writer, or a corrected clock, is a day behind
	if _, err := l.Append(Event{Type: "session.started", Subject: map[string]string{"session": "AR-SES-0001"}}); err != nil {
		t.Fatal(err)
	}
	all, err := l.All()
	if err != nil || len(all) != 2 || all[0].Seq != 1 || all[1].Seq != 2 {
		t.Fatalf("all = %+v, %v", all, err)
	}
	v, err := l.Verify()
	if err != nil || len(v.Problems) != 0 || v.Files != 1 {
		t.Fatalf("verify = %+v, %v", v, err)
	}
}

func TestVerifyDetectsATamperedEvent(t *testing.T) {
	l, _ := newLog(t)
	if _, err := l.Append(Event{Type: "a", Data: map[string]any{"n": "1"}}, Event{Type: "b"}); err != nil {
		t.Fatal(err)
	}
	files, _ := l.files()
	b, _ := os.ReadFile(files[0])
	tampered := strings.Replace(string(b), `"n":"1"`, `"n":"2"`, 1)
	if err := os.WriteFile(files[0], []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}
	v, err := l.Verify()
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Problems) == 0 || !strings.Contains(v.Problems[0].Reason, "hash") {
		t.Fatalf("tampering not detected: %+v", v)
	}
}

func TestHashIgnoresOnlyTheTopLevelHashField(t *testing.T) {
	e := Event{V: 1, Seq: 1, Type: "x", Data: map[string]any{"a": 1, "hash": ""}, Prev: Genesis}
	h1, _ := ComputeHash(e)
	e.Data["hash"] = "other"
	h2, _ := ComputeHash(e)
	if h1 == h2 {
		t.Fatal("a nested field named hash must be part of the hash")
	}
}

func TestAR_AC_04141_ATornFinalLineIsToleratedAndRepaired(t *testing.T) {
	l, _ := newLog(t)
	if _, err := l.Append(Event{Type: "a"}); err != nil {
		t.Fatal(err)
	}
	files, _ := l.files()
	f, _ := os.OpenFile(files[0], os.O_APPEND|os.O_WRONLY, 0o644)
	_, _ = f.WriteString(`{"v":1,"seq":2,"ty`)
	_ = f.Close()
	v, _ := l.Verify()
	if len(v.Problems) != 1 || !strings.Contains(v.Problems[0].Reason, "incomplete") {
		t.Fatalf("torn tail not reported: %+v", v)
	}
	removed, err := l.RepairTornTail()
	if err != nil || removed == "" {
		t.Fatalf("repair: %q, %v", removed, err)
	}
	if v, _ := l.Verify(); len(v.Problems) != 0 {
		t.Fatalf("still broken: %+v", v)
	}
	if evs, err := l.Append(Event{Type: "b"}); err != nil || evs[0].Seq != 2 {
		t.Fatalf("append after repair: %+v %v", evs, err)
	}
}

func TestLastAndEachFromReadOnlyTheTail(t *testing.T) {
	l, clock := newLog(t)
	for day := 0; day < 3; day++ {
		for i := 0; i < 4; i++ {
			if _, err := l.Append(Event{Type: "x"}); err != nil {
				t.Fatal(err)
			}
		}
		clock.T = clock.T.Add(24 * time.Hour)
	}
	last, err := l.Last(6)
	if err != nil || len(last) != 6 || last[0].Seq != 7 || last[5].Seq != 12 {
		t.Fatalf("last 6: %v %v", err, last)
	}
	if all, _ := l.Last(100); len(all) != 12 || all[0].Seq != 1 {
		t.Fatalf("more than there are: %d", len(all))
	}
	var seen []int64
	if err := l.EachFrom(6, func(e Event) error { seen = append(seen, e.Seq); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 8 || seen[0] != 5 || seen[len(seen)-1] != 12 {
		t.Fatalf("from 6, the file holding it onwards: %v", seen)
	}
	// An interrupted last line is left out.
	files, _ := l.files()
	f, _ := os.OpenFile(files[len(files)-1], os.O_APPEND|os.O_WRONLY, 0o644)
	_, _ = f.WriteString(`{"seq":13,"ty`)
	_ = f.Close()
	if last, err := l.Last(1); err != nil || last[0].Seq != 12 {
		t.Fatalf("torn tail: %v %v", err, last)
	}
}
