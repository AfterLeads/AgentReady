package eventlog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/platform"
)

// fixedClock makes segments and timestamps deterministic.
type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

var (
	zeros  = strings.Repeat("0", 64)
	dayOne = time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)
)

// newStore prepares a vault directory inside a project repository — the nested-repository situation
// every real vault lives in — and wires the store to record the PROJECT's git position. The project
// repository carries an identity of its own and the fixture's git calls hide the developer's
// settings, so that a commit in it needs nothing from whoever runs the suite (AR-AC-00082).
func newStore(t *testing.T) (*Store, string, string) {
	t.Helper()
	proj := t.TempDir()
	if out, err := platform.Run(proj, hermeticGit, "git", "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("git init project: %s", out)
	}
	ownIdentity(t, proj)
	root := filepath.Join(proj, ".agentready")
	if err := os.MkdirAll(filepath.Join(root, "state", "events"), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := platform.Run(root, hermeticGit, "git", "init", "-q", "-b", "main"); err != nil {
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

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// tearTail appends a partial line without its newline to a segment: what a crash between the
// write and the flush leaves behind.
func tearTail(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"v":1,"seq":9,"ts":"tor`); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// logKeys lists the idempotency keys of the log in order: what the log holds, in which order and
// how often.
func logKeys(t *testing.T, st *Store) []string {
	t.Helper()
	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		out = append(out, e.Key)
	}
	return out
}

// auditCopies lists the audit copies a takeover file left behind under its day directory.
func auditCopies(t *testing.T, file string) []string {
	t.Helper()
	copies, err := filepath.Glob(filepath.Join(filepath.Dir(file), filepath.Base(file)+".migrated*"))
	if err != nil {
		t.Fatal(err)
	}
	return copies
}

// takeoverLine is the line the vault lock wrote before it gave its takeover events a key (Q-009) —
// the format of internal/vault/lock.go (appendTakeoverEvent) until then: no seq, no prev, no hash,
// no key. A vault that holds such files still brings them to the log.
func takeoverLine(pid int, at time.Time) string {
	return fmt.Sprintf(`{"v":1,"ts":%q,"type":"lock.takeover","data":{"stolen_pid":%d,"stolen_host":%q,"taken_at":%q}}`,
		at.Format(time.RFC3339Nano), pid, "host-a", at.Format(time.RFC3339Nano))
}

// takeoverFile writes what the lock leaves in the events tree (Q-006): a day DIRECTORY holding the
// day's file, state/events/YYYY/MM/DD/YYYY-MM-DD.jsonl. It returns the file's path.
func takeoverFile(t *testing.T, root string, day time.Time, lines ...string) string {
	t.Helper()
	name := filepath.Join(root, "state", "events", day.Format("2006"), day.Format("01"),
		day.Format("02"), day.Format("2006-01-02")+".jsonl")
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, name, strings.Join(lines, "\n")+"\n")
	return name
}

// AR-AC-04011: appended events carry sequence, engine timestamp, actor and a valid hash chain.
func TestAR_AC_04011_AppendCarriesSequenceTimestampAndChain(t *testing.T) {
	st, root, proj := newStore(t)
	if out, err := platform.Run(proj, hermeticGit, "git", "commit", "-q", "--allow-empty", "-m", "chore(repo): seed"); err != nil {
		t.Fatalf("seed commit: %s", out)
	}
	first, err := st.Append(sampleEvent())
	if err != nil {
		t.Fatal(err)
	}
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
	if out, err := platform.Run(proj, hermeticGit, "git", "commit", "-q", "--allow-empty", "-m", "chore(repo): second"); err != nil {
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
	if second.Hash != sum256(canonical) {
		t.Fatalf("the hash must cover the canonical form, got %q", second.Hash)
	}
	if data := readFile(t, segment(root, "29")); strings.Count(data, "\n") != 2 {
		t.Fatalf("two events must sit in the daily segment: %q", data)
	}
}

// The hash covers every field of the event. The expected digest is computed from a canonical form
// written out here key by key, without the hash's own helpers, so that a hash leaving a field out
// — the timestamp, the git position, one actor field, the key, the prev — cannot match (03 §7).
func TestTheHashCoversEveryFieldOfTheEvent(t *testing.T) {
	st, _, _ := newStore(t)
	first, err := st.Append(sampleEvent())
	if err != nil {
		t.Fatal(err)
	}
	quoted := func(s string) string { return `"` + s + `"` }
	flag := func(b bool) string {
		if b {
			return "true"
		}
		return "false"
	}
	canonical := `{"actor":{"model":"m","os_user":"owner","role":"implementer","session":"AR-SES-0031","tool":"opencode"},` +
		`"data":{"note":"did the thing"},` +
		`"git":{"branch":` + quoted(first.Git.Branch) + `,"dirty":` + flag(first.Git.Dirty) +
		`,"head":` + quoted(first.Git.Head) + `,"worktree":"main"},` +
		`"key":"k-1","prev":"` + zeros + `","seq":1,` +
		`"subject":{"step":"S2","task":"AR-TASK-0143"},` +
		`"ts":"2026-11-29T09:15:02.123Z","type":"task.step.completed","v":1}`
	if want := sum256([]byte(canonical)); first.Hash != want {
		t.Fatalf("the hash must be the digest of the whole canonical event:\nwant %q\n got %q", want, first.Hash)
	}
}

// Large integers keep every digit. 2^53+1 has more digits than a floating-point value holds: read
// through one, the number loses its last digit and a change to that digit would not show. The
// hash covers the digits as written (03 §7).
func TestLargeIntegersKeepEveryDigitUnderTheHash(t *testing.T) {
	st, root, _ := newStore(t)
	big := int64(1<<53 + 1)
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "big",
		Data: map[string]any{"offset": big}}); err != nil {
		t.Fatal(err)
	}
	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := events[0].Data["offset"]; got != json.Number("9007199254740993") {
		t.Fatalf("the integer must come back with every digit, got %v (%T)", got, got)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("an exact integer must verify, %v", err)
	}
	path := segment(root, "29")
	data := []byte(readFile(t, path))
	if !bytes.Contains(data, []byte(`"offset":9007199254740993`)) {
		t.Fatalf("the line must hold every digit: %s", data)
	}
	// The last digit is under the hash.
	writeFile(t, path, string(bytes.Replace(data, []byte("9007199254740993"), []byte("9007199254740992"), 1)))
	if err := st.Verify(); err == nil || !strings.Contains(err.Error(), "event 1") {
		t.Fatalf("a changed digit must break the chain, got %v", err)
	}
}

// AR-AC-04141: a torn final line is tolerated and repaired on the next write; the repair is real.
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
	path := segment(root, "29")
	tearTail(t, path)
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
		t.Fatalf("the repaired log must hold three events, got %d repaired=%v %v", len(persisted), repairedAgain, err)
	}
	if persisted[2].Key != "k-3" {
		t.Fatalf("the third event must be persisted intact: %+v", persisted[2])
	}
	if err = st.Verify(); err != nil {
		t.Fatalf("the repaired chain must verify, %v", err)
	}
	// A corrupted middle line breaks the chain: Verify reports it.
	data := readFile(t, path)
	parts := strings.SplitN(data, "\n", 3)
	var broken map[string]any
	if err := json.Unmarshal([]byte(parts[0]), &broken); err != nil {
		t.Fatal(err)
	}
	broken["seq"] = 99
	edited, err := json.Marshal(broken)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(edited)+"\n"+parts[1]+"\n"+parts[2])
	if err = st.Verify(); err == nil {
		t.Fatal("a broken chain must not verify")
	}
}

// AR-REQ-0414 says the log repairs a torn final line on the next write — whichever day's segment
// it lies in. A crash at 23:59 with the next command after midnight must not leave it torn.
func TestATornTailInAnEarlierSegmentIsRepairedByTheNextWrite(t *testing.T) {
	st, root, _ := newStore(t)
	st.Clock = fixedClock{time.Date(2026, 11, 28, 23, 59, 59, 0, time.UTC)}
	if _, err := st.Append(Event{Type: "session.started", Key: "d1"}); err != nil {
		t.Fatal(err)
	}
	st.Clock = fixedClock{time.Date(2026, 11, 29, 0, 0, 1, 0, time.UTC)}
	if _, err := st.Append(Event{Type: "session.started", Key: "d2"}); err != nil {
		t.Fatal(err)
	}
	earlier := segment(root, "28")
	tearTail(t, earlier)
	if _, repaired, err := st.ReadAll(); err != nil || !repaired {
		t.Fatalf("a torn tail must be reported wherever it lies, repaired=%v %v", repaired, err)
	}
	third, err := st.Append(Event{Type: "session.started", Key: "d3"})
	if err != nil {
		t.Fatal(err)
	}
	// The earlier segment holds its one event again, complete; nothing is left to repair.
	if data := readFile(t, earlier); strings.Count(data, "\n") != 1 || !strings.Contains(data, `"key":"d1"`) {
		t.Fatalf("the earlier segment must be repaired, got %q", data)
	}
	if _, repaired, err := st.ReadAll(); err != nil || repaired {
		t.Fatalf("no torn tail may remain, repaired=%v %v", repaired, err)
	}
	// The new event lands in its own day's segment and continues the chain.
	if data := readFile(t, segment(root, "29")); strings.Count(data, "\n") != 2 {
		t.Fatalf("the day of the write holds two events, got %q", data)
	}
	if third.Seq != 3 {
		t.Fatalf("the chain continues across the repair, got %+v", third)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify across both days, %v", err)
	}
}

// AR-AC-04131: replaying a command with the same idempotency key appends no event and returns the
// original one.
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
	if data := readFile(t, segment(root, "29")); strings.Count(data, "\n") != 1 {
		t.Fatalf("a replayed key must append no event, file has %q", data)
	}
}

// The takeover lines the vault lock wrote before it gave them a key (Q-006) are re-chained on the
// next write. This is the shape the lock really wrote: a line without seq, prev or hash, inside the
// day DIRECTORY.
func TestLegacyTakeoverLinesAreReChainedOnTheNextWrite(t *testing.T) {
	st, root, _ := newStore(t)
	line := takeoverLine(4242, dayOne)
	file := takeoverFile(t, root, dayOne, line)

	// Until that write the file is not part of the log: nothing unchained is read.
	if got := logKeys(t, st); len(got) != 0 {
		t.Fatalf("a pending takeover file must not be read as log, got %v", got)
	}
	next, err := st.Append(Event{Type: "task.step.completed", Key: "after-takeover"})
	if err != nil {
		t.Fatal(err)
	}
	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Seq != 1 || events[1].Seq != 2 {
		t.Fatalf("the takeover line must be chained before the new event, got %+v", events)
	}
	moved := events[0]
	if moved.Type != "lock.takeover" || moved.Ts != dayOne.Format(time.RFC3339Nano) ||
		moved.Data["stolen_pid"] != json.Number("4242") || moved.Data["stolen_host"] != "host-a" {
		t.Fatalf("the moved line must keep what the lock wrote, got %+v", moved)
	}
	if moved.Hash == "" || moved.Prev != zeros || next.Prev != moved.Hash {
		t.Fatalf("the moved line must carry a real chain and the new event must link to it, got %+v", moved)
	}
	if !strings.HasPrefix(moved.Key, "legacy:") {
		t.Fatalf("a moved line must carry the key that makes the migration repeatable, got %q", moved.Key)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the re-chained log must verify, %v", err)
	}
	// The line lives on in the day's segment, and the file is kept for audit — renamed, so the
	// path the lock writes is free again and nothing was deleted (03 §9).
	if data := readFile(t, segment(root, "29")); strings.Count(data, "\n") != 2 ||
		!strings.Contains(data, `"type":"lock.takeover"`) {
		t.Fatalf("the day's segment must hold the moved line and the new event, got %q", data)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the takeover file must have been renamed aside, stat returned %v", err)
	}
	audit := auditCopies(t, file)
	if len(audit) != 1 {
		t.Fatalf("exactly one audit copy must remain, got %v", audit)
	}
	if kept := readFile(t, audit[0]); kept != line+"\n" {
		t.Fatalf("the audit copy must hold the file as the lock wrote it, got %q", kept)
	}
}

// A takeover of an earlier day moves into THAT day's segment, not into the day of the write: as
// long as the log holds no later day, the segments stay a diary of when things happened.
func TestATakeoverFileOfAnEarlierDayMigratesIntoThatDay(t *testing.T) {
	st, root, _ := newStore(t)
	earlier := dayOne.Add(-24 * time.Hour)
	takeoverFile(t, root, earlier, takeoverLine(4242, earlier))
	st.Clock = fixedClock{time.Date(2026, 11, 30, 0, 0, 1, 0, time.UTC)}
	if _, err := st.Append(Event{Type: "session.started", Key: "next-day"}); err != nil {
		t.Fatal(err)
	}
	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Seq != 1 || events[1].Seq != 2 || events[1].Key != "next-day" {
		t.Fatalf("the takeover line must precede the next day's event, got %+v", events)
	}
	if data := readFile(t, segment(root, "28")); strings.Count(data, "\n") != 1 ||
		!strings.Contains(data, `"type":"lock.takeover"`) {
		t.Fatalf("the takeover line must live in its own day's segment, got %q", data)
	}
	if data := readFile(t, segment(root, "30")); strings.Count(data, "\n") != 1 ||
		!strings.Contains(data, `"key":"next-day"`) {
		t.Fatalf("the next day's segment holds only its own event, got %q", data)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must run through the moved line, %v", err)
	}
}

// The chain follows the order of the files, so a line never lands before the log's end. Another
// host can write a takeover file with a clock a day behind while this one already holds chained
// events of a later day: the takeover joins the last day's segment, keeps its own timestamp, and
// the chain stays whole. The engine's own clock can be that far behind too (the pre-check's
// probe): its event joins the same end.
func TestATakeoverFileOfADayBeforeTheLogsLastDayJoinsTheEndOfTheChain(t *testing.T) {
	st, root, _ := newStore(t)
	for _, key := range []string{"a", "b"} {
		if _, err := st.Append(Event{Type: "task.step.completed", Key: key}); err != nil {
			t.Fatal(err)
		}
	}
	earlier := dayOne.Add(-24 * time.Hour) // the 28th, a day the log has passed
	takeoverFile(t, root, earlier, takeoverLine(4242, earlier))
	st.Clock = fixedClock{time.Date(2026, 11, 28, 23, 59, 0, 0, time.UTC)}
	c, err := st.Append(Event{Type: "task.step.completed", Key: "c"})
	if err != nil {
		t.Fatalf("the append must succeed: %v", err)
	}
	if c.Seq != 4 || c.Ts != "2026-11-28T23:59:00.000Z" {
		t.Fatalf("the event must continue the chain and keep its own time, got %+v", c)
	}
	if _, err := os.Stat(segment(root, "28")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("no line may land before the log's end, stat of the earlier day returned %v", err)
	}
	if data := readFile(t, segment(root, "29")); strings.Count(data, "\n") != 4 ||
		!strings.Contains(data, `"type":"lock.takeover"`) {
		t.Fatalf("the takeover line and the event must join the end of the last day's segment, got %q", data)
	}
	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := logKeys(t, st); len(got) != 4 || got[1] != "b" || got[3] != "c" {
		t.Fatalf("the takeover must be chained after the day's events and before the new one, got %v", got)
	}
	if moved := events[2]; moved.Ts != earlier.Format(time.RFC3339Nano) {
		t.Fatalf("the moved line must keep the timestamp the lock wrote, got %q", moved.Ts)
	}
	for i, e := range events {
		if e.Seq != int64(i+1) {
			t.Fatalf("the chain must number the events in order, got %+v", events)
		}
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
	// A further write is healthy too: nothing was left behind that only a human could repair.
	if next, err := st.Append(Event{Type: "task.step.completed", Key: "d"}); err != nil || next.Seq != 5 {
		t.Fatalf("the next append must continue the chain, got %+v %v", next, err)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
}

// A clock that went backwards — across midnight, to a day the log already holds — must not put a
// new event before the log's end: it joins the last day's segment with its own timestamp, and the
// next day continues as usual.
func TestAnEventOfADayBeforeTheLogsLastDayJoinsTheLastSegment(t *testing.T) {
	st, root, _ := newStore(t)
	for _, key := range []string{"a", "b"} {
		if _, err := st.Append(Event{Type: "task.step.completed", Key: key}); err != nil {
			t.Fatal(err)
		}
	}
	st.Clock = fixedClock{time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)}
	third, err := st.Append(Event{Type: "task.step.completed", Key: "c"})
	if err != nil {
		t.Fatal(err)
	}
	if third.Seq != 3 || third.Ts != "2026-11-28T10:00:00.000Z" {
		t.Fatalf("the event must continue the chain and keep its own time, got %+v", third)
	}
	if _, err := os.Stat(segment(root, "28")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("no event may land before the log's end, stat of the earlier day returned %v", err)
	}
	if data := readFile(t, segment(root, "29")); strings.Count(data, "\n") != 3 {
		t.Fatalf("the event must join the last day's segment, got %q", data)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
	st.Clock = fixedClock{time.Date(2026, 11, 30, 0, 0, 1, 0, time.UTC)}
	fourth, err := st.Append(Event{Type: "task.step.completed", Key: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if fourth.Seq != 4 || strings.Count(readFile(t, segment(root, "30")), "\n") != 1 {
		t.Fatalf("the next day must continue the chain, got %+v", fourth)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
}

// The same holds for a file a crash left claimed: when the next write finishes it, a takeover of
// a day the log has passed joins the end of the chain, not its own day.
func TestAClaimedFileOfADayBeforeTheLogsLastDayJoinsTheEndOfTheChain(t *testing.T) {
	st, root, _ := newStore(t)
	for _, key := range []string{"a", "b"} {
		if _, err := st.Append(Event{Type: "task.step.completed", Key: key}); err != nil {
			t.Fatal(err)
		}
	}
	earlier := dayOne.Add(-24 * time.Hour)
	line := takeoverLine(4242, earlier)
	file := takeoverFile(t, root, earlier, line)
	// What a kill leaves after the claim: the file under its claimed name, nothing moved yet.
	claimed, audit, err := freeNames(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file, claimed); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "c"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(segment(root, "28")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("no line may land before the log's end, stat of the earlier day returned %v", err)
	}
	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := logKeys(t, st); len(got) != 4 || got[1] != "b" || got[3] != "c" {
		t.Fatalf("the claimed file's line must join the end of the chain, got %v", got)
	}
	if moved := events[2]; moved.Ts != earlier.Format(time.RFC3339Nano) {
		t.Fatalf("the moved line must keep the timestamp the lock wrote, got %+v", moved)
	}
	for i, e := range events {
		if e.Seq != int64(i+1) {
			t.Fatalf("the chain must number the events in order, got %+v", events)
		}
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
	if _, err := os.Stat(claimed); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the claimed file must have taken its audit name, stat returned %v", err)
	}
	if _, err := os.Stat(audit); err != nil {
		t.Fatalf("the audit copy must exist: %v", err)
	}
}

// The lock writes every takeover of a day to the same path. A second file there is migrated too,
// on the next write: its line is neither lost nor a duplicate, and both audit copies are kept.
func TestASecondTakeoverFileOnTheSameDayMigratesAgainWithoutDuplicates(t *testing.T) {
	st, root, _ := newStore(t)
	file := takeoverFile(t, root, dayOne, takeoverLine(4242, dayOne))
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "first"}); err != nil {
		t.Fatal(err)
	}
	takeoverFile(t, root, dayOne, takeoverLine(5151, dayOne.Add(time.Hour)))
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "second"}); err != nil {
		t.Fatal(err)
	}
	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	got := logKeys(t, st)
	if len(got) != 4 || got[1] != "first" || got[3] != "second" ||
		!strings.HasPrefix(got[0], "legacy:") || !strings.HasPrefix(got[2], "legacy:") {
		t.Fatalf("each takeover must be in the log exactly once, in order: %v", got)
	}
	if pids := []any{events[0].Data["stolen_pid"], events[2].Data["stolen_pid"]}; pids[0] != json.Number("4242") || pids[1] != json.Number("5151") {
		t.Fatalf("the two takeovers must both be in the log, got %v", pids)
	}
	for i, e := range events {
		if e.Seq != int64(i+1) {
			t.Fatalf("the chain must number the four events in order, got %+v", events)
		}
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
	// Neither audit copy replaced the other: a name is never reused.
	if audit := auditCopies(t, file); len(audit) != 2 {
		t.Fatalf("both audit copies must remain, got %v", audit)
	}
}

// A kill between a moved line and the audit rename leaves the file claimed with one of its lines
// already in the segment. The next write finishes the migration: the line written before the kill
// is not written again, the other one is not lost (AR-REQ-0413: a partially applied command
// completes when repeated).
func TestAnInterruptedMigrationCompletesWhenRepeated(t *testing.T) {
	st, root, _ := newStore(t)
	first, second := takeoverLine(4242, dayOne), takeoverLine(5151, dayOne.Add(time.Second))
	file := takeoverFile(t, root, dayOne, first, second)
	claimed, audit, err := freeNames(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file, claimed); err != nil {
		t.Fatal(err)
	}
	// What the killed migration left behind: the first line in the day's segment, without its chain.
	var e Event
	if !decodeEvent(first, &e) {
		t.Fatal("the line must parse as one event")
	}
	e.Key = legacyKey(first, map[string]int{})
	if err := appendLine("eventlog.absorb.line", segment(root, "29"), e); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "after"}); err != nil {
		t.Fatal(err)
	}
	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := logKeys(t, st); len(got) != 3 || got[2] != "after" || got[0] == got[1] {
		t.Fatalf("the migration must complete with neither a duplicate nor a loss, got %v", got)
	}
	if pids := []any{events[0].Data["stolen_pid"], events[1].Data["stolen_pid"]}; pids[0] != json.Number("4242") || pids[1] != json.Number("5151") {
		t.Fatalf("both takeover lines must be in the log in order, got %v", pids)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the completed migration must verify, %v", err)
	}
	if _, err := os.Stat(claimed); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the claimed file must have taken its audit name, stat returned %v", err)
	}
	if _, err := os.Stat(audit); err != nil {
		t.Fatalf("the audit copy must exist: %v", err)
	}
}

// The lock appends to its file by reading it and writing it back. When it carries a line the
// migration already moved into its next file, that line is recognised by its bytes and not moved
// twice.
func TestACarriedLineIsNotMovedTwice(t *testing.T) {
	st, root, _ := newStore(t)
	early, late := takeoverLine(4242, dayOne), takeoverLine(5151, dayOne.Add(time.Second))
	takeoverFile(t, root, dayOne, early)
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "first"}); err != nil {
		t.Fatal(err)
	}
	takeoverFile(t, root, dayOne, early, late)
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "second"}); err != nil {
		t.Fatal(err)
	}
	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	// The carried line is in the log once (it was moved with the first file), the new line once.
	if got := logKeys(t, st); len(got) != 4 || got[1] != "first" || got[3] != "second" {
		t.Fatalf("the log must hold both takeovers and both events, got %v", got)
	}
	carried := 0
	for _, e := range events {
		if e.Type == "lock.takeover" && e.Data["stolen_pid"] == json.Number("4242") {
			carried++
		}
	}
	if carried != 1 {
		t.Fatalf("the carried line must be in the log exactly once, found %d times", carried)
	}
	if pids := []any{events[0].Data["stolen_pid"], events[2].Data["stolen_pid"]}; pids[0] != json.Number("4242") || pids[1] != json.Number("5151") {
		t.Fatalf("the takeovers must be in the log in order, got %v", pids)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
}

// A daily segment whose file name equals its month directory (the 11th of November, the 1st of
// January…) is a segment. It must never pass for a takeover file: moving its lines would
// duplicate every event of such a day.
func TestASegmentNamedLikeItsMonthIsASegment(t *testing.T) {
	for _, day := range []time.Time{
		time.Date(2026, 1, 1, 9, 15, 2, 0, time.UTC),
		time.Date(2026, 11, 11, 9, 15, 2, 0, time.UTC),
		time.Date(2026, 12, 12, 9, 15, 2, 0, time.UTC),
	} {
		st, root, _ := newStore(t)
		st.Clock = fixedClock{day}
		for _, key := range []string{"a", "b"} {
			if _, err := st.Append(Event{Type: "task.step.completed", Key: key}); err != nil {
				t.Fatalf("%s: append %s: %v", day.Format("2006-01-02"), key, err)
			}
		}
		if got := logKeys(t, st); !reflect.DeepEqual(got, []string{"a", "b"}) {
			t.Fatalf("%s: the day's two events and nothing else must be in the log, got %v", day.Format("2006-01-02"), got)
		}
		// No day directory came into being: nothing was mistaken for a takeover file.
		dayDir := filepath.Join(root, "state", "events", day.Format("2006"), day.Format("01"), day.Format("02"))
		if _, err := os.Stat(dayDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: the segment must not be treated as a takeover file, stat returned %v", day.Format("2006-01-02"), err)
		}
		if err := st.Verify(); err != nil {
			t.Fatalf("%s: the chain must verify, %v", day.Format("2006-01-02"), err)
		}
	}
}

// The first event of the log links to the 64 zeros (03 §7). An event whose hash covers another
// prev — consistent with itself, but not the start of the chain — does not verify.
func TestTheFirstEventMustLinkToTheZeros(t *testing.T) {
	st, root, _ := newStore(t)
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "a"}); err != nil {
		t.Fatal(err)
	}
	path := segment(root, "29")
	var first Event
	if !decodeEvent(readFile(t, path), &first) {
		t.Fatal("the line must parse as one event")
	}
	first.Prev = "sha256:" + strings.Repeat("ab", 32)
	hash, err := hashOf(first.withoutHash())
	if err != nil {
		t.Fatal(err)
	}
	first.Hash = hash // consistent with itself — and still not the start of the chain
	line, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(line)+"\n")
	if err := st.Verify(); err == nil || !strings.Contains(err.Error(), "does not link") {
		t.Fatalf("the first event must link to the 64 zeros, got %v", err)
	}
}

// The chain checks each link on its own. An event made consistent with itself — its hash covers
// its changed sequence — still does not verify: the sequence is the event's place in the log.
func TestASelfConsistentEventWithAWrongSequenceDoesNotVerify(t *testing.T) {
	st, root, _ := newStore(t)
	for _, key := range []string{"a", "b"} {
		if _, err := st.Append(Event{Type: "task.step.completed", Key: key}); err != nil {
			t.Fatal(err)
		}
	}
	path := segment(root, "29")
	parts := strings.Split(strings.TrimSuffix(readFile(t, path), "\n"), "\n")
	var second Event
	if !decodeEvent(parts[1], &second) {
		t.Fatal("the line must parse as one event")
	}
	second.Seq = 5
	hash, err := hashOf(second.withoutHash())
	if err != nil {
		t.Fatal(err)
	}
	second.Hash = hash
	line, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, parts[0]+"\n"+string(line)+"\n")
	if err := st.Verify(); err == nil || !strings.Contains(err.Error(), "event 2: seq 5") {
		t.Fatalf("the sequence must be checked against the event's place, got %v", err)
	}
}

// Two takeover lines that are the very same bytes in one file are two events: the key of a moved
// line counts the line's occurrence, so the second is not taken for the first.
func TestTwoIdenticalTakeoverLinesAreTwoEvents(t *testing.T) {
	st, root, _ := newStore(t)
	line := takeoverLine(4242, dayOne)
	takeoverFile(t, root, dayOne, line, line)
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "after"}); err != nil {
		t.Fatal(err)
	}
	if got := logKeys(t, st); len(got) != 3 || got[0] == got[1] || got[2] != "after" {
		t.Fatalf("both lines must be moved, as two events, got %v", got)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
}

// A crash leaves a file claimed half way, and the lock then writes the next takeover of the day to
// the same path. The next write finishes the claimed file first — it happened first — and every
// file keeps an audit copy of its own: the second and the third under a numbered name.
func TestAClaimedFileIsFinishedBeforeTheNextTakeoverFile(t *testing.T) {
	st, root, _ := newStore(t)
	file := takeoverFile(t, root, dayOne, takeoverLine(4242, dayOne))
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "first"}); err != nil {
		t.Fatal(err)
	}
	takeoverFile(t, root, dayOne, takeoverLine(5151, dayOne.Add(time.Hour)))
	// What the migration does before a kill interrupts it: the file is claimed, under the next
	// free number, because the first file's audit copy already holds the plain name.
	claimed, audit, err := freeNames(file)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(claimed) != "2026-11-29.jsonl.migrating.1" {
		t.Fatalf("the claimed name must carry the next free number, got %q", filepath.Base(claimed))
	}
	if err := os.Rename(file, claimed); err != nil {
		t.Fatal(err)
	}
	takeoverFile(t, root, dayOne, takeoverLine(6161, dayOne.Add(2*time.Hour)))
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "after"}); err != nil {
		t.Fatal(err)
	}

	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var pids []string
	for _, e := range events {
		if pid, ok := e.Data["stolen_pid"].(json.Number); ok {
			pids = append(pids, string(pid))
		}
	}
	if got := logKeys(t, st); len(got) != 5 || got[1] != "first" || got[4] != "after" {
		t.Fatalf("the log must hold the three takeovers and both events in order, got %v", got)
	}
	if want := []string{"4242", "5151", "6161"}; !reflect.DeepEqual(pids, want) {
		t.Fatalf("the claimed file must be finished before the newer one, got %v", pids)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
	if audit := auditCopies(t, file); len(audit) != 3 {
		t.Fatalf("every file must keep its own audit copy, got %v", audit)
	}
	if _, err := os.Stat(audit); err != nil {
		t.Fatalf("the claimed file must take the audit name of its own number: %v", err)
	}
}

// A takeover file can hold lines that are not events. They are not moved; the audit copy keeps
// them as they are.
func TestLinesThatAreNotEventsStayInTheAuditCopy(t *testing.T) {
	st, root, _ := newStore(t)
	event := takeoverLine(4242, dayOne)
	file := takeoverFile(t, root, dayOne, `{}`, `not json at all`, event)
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "after"}); err != nil {
		t.Fatal(err)
	}
	if got := logKeys(t, st); len(got) != 2 || got[1] != "after" {
		t.Fatalf("only the event line must be moved, got %v", got)
	}
	audit := auditCopies(t, file)
	if len(audit) != 1 {
		t.Fatalf("exactly one audit copy must remain, got %v", audit)
	}
	if kept := readFile(t, audit[0]); kept != "{}\nnot json at all\n"+event+"\n" {
		t.Fatalf("the audit copy must hold the file as it was, got %q", kept)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
}

// The chain pass changes one thing only: a line that was never chained receives its chain. A line
// that is not an event and a torn final line stay byte for byte as they are.
func TestTheChainPassLeavesEverythingElseByteForByte(t *testing.T) {
	st, root, _ := newStore(t)
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "a"}); err != nil {
		t.Fatal(err)
	}
	path := segment(root, "29")
	writeFile(t, path, readFile(t, path)+"not json at all\n"+takeoverLine(4242, dayOne)+"\n"+`{"v":1,"seq":9,"ts":"tor`)
	before := readFile(t, path)
	if _, _, _, err := st.chain(); err != nil {
		t.Fatal(err)
	}
	after := readFile(t, path)
	firstBefore, restBefore, _ := strings.Cut(before, "\n")
	firstAfter, restAfter, _ := strings.Cut(after, "\n")
	if firstAfter != firstBefore {
		t.Fatalf("a chained line must not change:\nwas %s\nis %s", firstBefore, firstAfter)
	}
	if !strings.HasPrefix(restAfter, "not json at all\n") {
		t.Fatalf("a line that is not an event must stay as it is, got %q", restAfter)
	}
	if restAfter == restBefore {
		t.Fatal("the never-chained line must receive its chain")
	}
	if !strings.HasSuffix(after, `{"v":1,"seq":9,"ts":"tor`) || strings.HasSuffix(after, "\n") {
		t.Fatalf("a torn final line must stay exactly as it is, got %q", after)
	}
	events, repaired, err := st.ReadAll()
	if err != nil || len(events) != 2 || !repaired {
		t.Fatalf("the log must hold the chained line and still report the torn tail, got %d events repaired=%v %v", len(events), repaired, err)
	}
	// Repeating the pass changes nothing more.
	if _, _, _, err := st.chain(); err != nil {
		t.Fatal(err)
	}
	if readFile(t, path) != after {
		t.Fatalf("the chain pass must be idempotent, got %q", readFile(t, path))
	}
}

// A segment that holds nothing but a torn line — the first write of a day, cut short — is
// emptied by the repair, and the log continues from there.
func TestASegmentThatIsOnlyATornLineIsEmptiedAndContinues(t *testing.T) {
	st, root, _ := newStore(t)
	path := segment(root, "29")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, `{"v":1,"seq":1,"ts":"tor`)
	next, err := st.Append(Event{Type: "task.step.completed", Key: "after"})
	if err != nil {
		t.Fatal(err)
	}
	if data := readFile(t, path); strings.Count(data, "\n") != 1 || !strings.Contains(data, `"key":"after"`) {
		t.Fatalf("the segment must hold the new event and nothing of the torn line, got %q", data)
	}
	if next.Seq != 1 || next.Prev != zeros {
		t.Fatalf("the chain must start over at the emptied segment, got %+v", next)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
}

// A file that ends in .jsonl but is neither a daily segment nor a takeover file may hold events.
// It is refused by name on every path — never skipped silently, so that nothing unreadable looks
// like an empty log. The letter case of the ending makes no difference.
func TestAnUnexpectedJsonlFileInTheEventsTreeIsRefused(t *testing.T) {
	for _, rel := range []string{
		"notes.jsonl",                 // directly under the events directory
		"2026-11-29.jsonl",            // a date, but not the layout of a segment
		"2026/13/01.jsonl",            // no calendar day
		"2026/1/29.jsonl",             // a day, but not zero-padded as every producer writes it
		"2026/11/29/x/y.jsonl",        // below a day directory
		"NOTES.JSONL",                 // ending in .jsonl in another letter case
		"2026/11/29/2026-11-29.JSONL", // the same inside a day directory
	} {
		st, root, _ := newStore(t)
		stray := filepath.Join(root, "state", "events", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(stray), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, stray, takeoverLine(4242, dayOne)+"\n")
		calls := map[string]func() error{
			"ReadAll": func() error { _, _, err := st.ReadAll(); return err },
			"Verify":  st.Verify,
			"Append":  func() error { _, err := st.Append(Event{Type: "task.step.completed", Key: "k"}); return err },
		}
		for name, call := range calls {
			err := call()
			var ce *core.Error
			if !errors.As(err, &ce) || ce.ExitCode() != core.ExitConfigInvalid {
				t.Fatalf("%s: %s must refuse the file with the invalid-vault code, got %v", rel, name, err)
			}
			if !strings.Contains(err.Error(), filepath.Base(stray)) {
				t.Fatalf("%s: %s must name the file, got %v", rel, name, err)
			}
		}
		// Refusing writes nothing: no segment came into being and the file is still there.
		if _, err := os.Stat(segment(root, "29")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: a refused append must write no segment, stat returned %v", rel, err)
		}
		if _, err := os.Stat(stray); err != nil {
			t.Fatalf("%s: the refused file must be left alone: %v", rel, err)
		}
	}
}

// The events path itself not being a directory cannot hold a log either.
func TestAnEventsPathThatIsAFileIsRefused(t *testing.T) {
	st, root, _ := newStore(t)
	if err := os.RemoveAll(filepath.Join(root, "state", "events")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "state", "events"), "")
	for name, call := range map[string]func() error{
		"ReadAll": func() error { _, _, err := st.ReadAll(); return err },
		"Verify":  st.Verify,
		"Append":  func() error { _, err := st.Append(Event{Type: "task.step.completed", Key: "k"}); return err },
	} {
		if err := call(); err == nil {
			t.Fatalf("%s must refuse an events path that is not a directory", name)
		}
	}
}

// An event that carries a hash is never rewritten — not even to make the chain look whole. An
// integrity violation is reported and left for the human (AR-REQ-0502: never repaired by the
// engine); the worklog only guarantees that it never repairs it. Whether such a state blocks work
// is the consistency check's decision, not the append's.
func TestATamperedEventIsNeverRewritten(t *testing.T) {
	st, root, _ := newStore(t)
	for _, key := range []string{"a", "b"} {
		if _, err := st.Append(Event{Type: "task.step.completed", Key: key}); err != nil {
			t.Fatal(err)
		}
	}
	path := segment(root, "29")
	writeFile(t, path, strings.Replace(readFile(t, path), `"key":"a"`, `"key":"x"`, 1))
	tampered := readFile(t, path)
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "c"}); err != nil {
		t.Fatalf("the append itself is not refused: %v", err)
	}
	if after := readFile(t, path); !strings.HasPrefix(after, tampered) {
		t.Fatalf("a tampered event must stay exactly as it is:\nwas %s\nis %s", tampered, after)
	}
	if err := st.Verify(); err == nil || !strings.Contains(err.Error(), "event 1") {
		t.Fatalf("Verify must still name the tampered event, got %v", err)
	}
}

// Stripping the hash of an event must not make the engine sign whatever follows it. The unchained
// line joins the chain at its predecessor; the chained lines after it keep the hashes they had,
// so a modification behind a stripped hash stays visible.
func TestAStrippedHashDoesNotGetLaterEventsResigned(t *testing.T) {
	st, root, _ := newStore(t)
	for _, key := range []string{"a", "b"} {
		if _, err := st.Append(Event{Type: "task.step.completed", Key: key}); err != nil {
			t.Fatal(err)
		}
	}
	path := segment(root, "29")
	parts := strings.Split(strings.TrimSuffix(readFile(t, path), "\n"), "\n")
	var stripped Event
	if !decodeEvent(parts[0], &stripped) {
		t.Fatal("the line must parse as one event")
	}
	stripped.Hash = "" // the hash is removed; seq and prev stay
	strippedLine, err := json.Marshal(stripped)
	if err != nil {
		t.Fatal(err)
	}
	modified := strings.Replace(parts[1], `"key":"b"`, `"key":"y"`, 1)
	writeFile(t, path, string(strippedLine)+"\n"+modified+"\n")
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "c"}); err != nil {
		t.Fatal(err)
	}
	if after := readFile(t, path); !strings.Contains(after, modified+"\n") {
		t.Fatalf("the modified event must not be re-signed, got %s", after)
	}
	if err := st.Verify(); err == nil || !strings.Contains(err.Error(), "event 2") {
		t.Fatalf("Verify must name the modified event, got %v", err)
	}
}

func TestNonIntegralNumbersAreRefused(t *testing.T) {
	st, root, _ := newStore(t)
	_, err := st.Append(Event{Type: "task.step.completed", Key: "f",
		Data: map[string]any{"ratio": 1.5}})
	if err == nil || !strings.Contains(err.Error(), "floating-point") {
		t.Fatalf("a non-integral number must be refused, got %v", err)
	}
	if _, err := os.Stat(segment(root, "29")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused event must leave no segment behind, stat returned %v", err)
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

// A takeover line that carries a floating-point number is not moved: the log holds integers only
// (03 §5.1). The file is claimed, nothing of it reaches the log, and every write repeats the
// refusal, naming the file — until the line is set right; then the next write completes the
// migration.
func TestATakeoverLineWithAFloatingPointNumberIsNotMoved(t *testing.T) {
	st, root, _ := newStore(t)
	bad := `{"v":1,"ts":"2026-11-29T08:00:00Z","type":"lock.takeover","data":{"stolen_pid":1.5}}`
	file := takeoverFile(t, root, dayOne, bad)
	for attempt := 1; attempt <= 2; attempt++ {
		_, err := st.Append(Event{Type: "task.step.completed", Key: "after"})
		if err == nil || !strings.Contains(err.Error(), "floating-point") || !strings.Contains(err.Error(), filepath.Base(file)) {
			t.Fatalf("write %d: the line must be refused by file and reason, got %v", attempt, err)
		}
	}
	// Nothing reaches the log. The file is claimed once and waits under its claimed name.
	if got := logKeys(t, st); len(got) != 0 {
		t.Fatalf("a refused migration must write no line, got %v", got)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the takeover file must have been claimed, stat returned %v", err)
	}
	claimed, err := filepath.Glob(filepath.Join(filepath.Dir(file), "*"+migratingSuffix))
	if err != nil || len(claimed) != 1 {
		t.Fatalf("exactly one claimed file must wait, got %v %v", claimed, err)
	}
	if audit := auditCopies(t, file); len(audit) != 0 {
		t.Fatalf("a refused file must not be finished, got %v", audit)
	}

	// The line set right where the file waits: the next write finishes the migration.
	writeFile(t, claimed[0], strings.Replace(bad, "1.5", "4242", 1)+"\n")
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "after"}); err != nil {
		t.Fatal(err)
	}
	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := logKeys(t, st); len(got) != 2 || got[1] != "after" || !strings.HasPrefix(got[0], "legacy:") {
		t.Fatalf("the corrected line must be moved by the next write, got %v", got)
	}
	if pid := events[0].Data["stolen_pid"]; pid != json.Number("4242") {
		t.Fatalf("the corrected number must be in the log, got %v", pid)
	}
	if _, err := os.Stat(claimed[0]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the claimed file must have taken its audit name, stat returned %v", err)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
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
	if data := readFile(t, segment(root, "29")); strings.Count(data, "\n") != 1 {
		t.Fatalf("the first day holds exactly one event: %q", data)
	}
	if data := readFile(t, segment(root, "30")); strings.Count(data, "\n") != 1 {
		t.Fatalf("the second day holds exactly one event: %q", data)
	}
	if err := (&Store{Dir: root, Clock: core.SystemClock{}}).Verify(); err != nil {
		t.Fatalf("the chain continues across segments, %v", err)
	}
	if second.Seq != 2 {
		t.Fatalf("the second day's event continues the chain, got %+v", second)
	}
}

func sum256(data []byte) string {
	digest := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(digest[:])
}

// A line is an event only if it is exactly one JSON object with a type and nothing after it. A
// torn line, an empty object, a null, a line holding two values or trailing bytes is not an
// event: the log does not read it and does not chain it; the chain pass leaves it as it is.
func TestALineThatIsNotOneEventIsNotAnEvent(t *testing.T) {
	st, root, _ := newStore(t)
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "a"}); err != nil {
		t.Fatal(err)
	}
	path := segment(root, "29")
	notEvents := []string{`{}`, `null`, `{"v":1,"type":"x"}{"v":1,"type":"y"}`, `{"v":1,"type":"x"} trailing`}
	writeFile(t, path, readFile(t, path)+strings.Join(notEvents, "\n")+"\n"+takeoverLine(4242, dayOne)+"\n")
	if _, _, _, err := st.chain(); err != nil {
		t.Fatal(err)
	}
	after := strings.Split(strings.TrimSuffix(readFile(t, path), "\n"), "\n")
	if len(after) != 6 {
		t.Fatalf("the segment must keep its six lines, got %d: %q", len(after), after)
	}
	for i, line := range notEvents {
		if after[i+1] != line {
			t.Fatalf("a line that is not an event must stay as it is, line %d: got %q", i+2, after[i+1])
		}
	}
	events, _, err := st.ReadAll()
	if err != nil || len(events) != 2 || events[0].Key != "a" || events[1].Type != "lock.takeover" {
		t.Fatalf("only the two event lines must be read, got %+v %v", events, err)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must run over the event lines only, %v", err)
	}
}

// Nothing may follow an event's object in its line, whatever the object's length. A JSON decoder
// reads in blocks, and an object ending exactly where a block ends — at 512 bytes, for one — hides
// from its read-ahead whatever stands behind it. The line is therefore checked as a whole.
func TestNothingMayFollowAnEventObjectWhateverItsLength(t *testing.T) {
	const head = `{"v":1,"type":"x","pad":"`
	for size := 480; size <= 1600; size++ {
		object := head + strings.Repeat("a", size-len(head)-2) + `"}`
		var e Event
		if !decodeEvent(object, &e) {
			t.Fatalf("an object of %d bytes is an event", size)
		}
		for name, behind := range map[string]string{
			"a second value": `{"v":1,"type":"y"}`,
			"stray bytes":    ` trailing`,
		} {
			if decodeEvent(object+behind, &e) {
				t.Fatalf("an object of %d bytes with %s behind it is not an event", size, name)
			}
		}
	}
}

// The file a migration closes takes a name no audit copy holds. Should one be there all the same —
// only an outside hand makes it — the migration stops with the file still claimed and both files
// as they are: an audit copy is never replaced. Its line is in the log once, and the next write
// completes the migration when the conflict is gone.
func TestTheCloseOfAMigrationNeverReplacesAnAuditCopy(t *testing.T) {
	st, root, _ := newStore(t)
	line := takeoverLine(4242, dayOne)
	file := takeoverFile(t, root, dayOne, line)
	claimed, audit, err := freeNames(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file, claimed); err != nil {
		t.Fatal(err)
	}
	kept := takeoverLine(1111, dayOne) + "\n"
	writeFile(t, audit, kept) // the conflict: an audit copy under the name the close would take
	for attempt := 1; attempt <= 2; attempt++ {
		_, err := st.Append(Event{Type: "task.step.completed", Key: "after"})
		var ce *core.Error
		if !errors.As(err, &ce) || ce.ExitCode() != core.ExitConfigInvalid || !strings.Contains(err.Error(), filepath.Base(audit)) {
			t.Fatalf("write %d: the close must refuse to replace the audit copy, naming it, got %v", attempt, err)
		}
	}
	if got := readFile(t, audit); got != kept {
		t.Fatalf("the audit copy must stay as it is, got %q", got)
	}
	if got := readFile(t, claimed); got != line+"\n" {
		t.Fatalf("the claimed file must wait as it is, got %q", got)
	}
	if got := logKeys(t, st); len(got) != 1 || !strings.HasPrefix(got[0], "legacy:") {
		t.Fatalf("the line must be in the log once, and a refused write must add nothing, got %v", got)
	}

	// The conflict gone — the copy moved out of the events tree, as the error says — the next
	// write completes the migration.
	if err := os.Rename(audit, filepath.Join(root, "state", "audit-copy-kept.jsonl")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "after"}); err != nil {
		t.Fatal(err)
	}
	if got := logKeys(t, st); len(got) != 2 || got[1] != "after" {
		t.Fatalf("the migration must complete without a duplicate, got %v", got)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
	if _, err := os.Stat(claimed); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the claimed file must have taken its audit name, stat returned %v", err)
	}
}

// A link in the events tree — the events directory itself, a directory inside it, or a file — is
// not followed: what lies behind it would be invisible to the log, which would read empty or
// short and then append behind a chain it has not seen. The tree is refused by name instead, like
// a stray file, on every path.
func TestALinkInTheEventsTreeIsRefused(t *testing.T) {
	for name, link := range map[string]func(t *testing.T, events string) string{
		"in place of the events directory": func(t *testing.T, events string) string {
			if err := os.RemoveAll(events); err != nil {
				t.Fatal(err)
			}
			return symlink(t, filepath.Join(t.TempDir(), "elsewhere"), events)
		},
		"to a directory inside it": func(t *testing.T, events string) string {
			return symlink(t, filepath.Join(t.TempDir(), "elsewhere"), filepath.Join(events, "2026"))
		},
		"to a file inside it": func(t *testing.T, events string) string {
			if err := os.MkdirAll(filepath.Join(events, "2026", "11"), 0o700); err != nil {
				t.Fatal(err)
			}
			return symlink(t, filepath.Join(t.TempDir(), "29.jsonl"), filepath.Join(events, "2026", "11", "29.jsonl"))
		},
	} {
		st, root, _ := newStore(t)
		path := link(t, filepath.Join(root, "state", "events"))
		for call, read := range map[string]func() error{
			"ReadAll": func() error { _, _, err := st.ReadAll(); return err },
			"Verify":  st.Verify,
			"Append":  func() error { _, err := st.Append(Event{Type: "task.step.completed", Key: "k"}); return err },
		} {
			err := read()
			var ce *core.Error
			if !errors.As(err, &ce) || ce.ExitCode() != core.ExitConfigInvalid {
				t.Fatalf("%s: %s must refuse the link with the invalid-vault code, got %v", name, call, err)
			}
			if !strings.Contains(err.Error(), filepath.Base(path)) {
				t.Fatalf("%s: %s must name the link, got %v", name, call, err)
			}
		}
		if _, err := os.Stat(segment(root, "29")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: a refused append must write no segment, stat returned %v", name, err)
		}
	}
}

// symlink creates a symbolic link and skips the test where the host withholds the right to.
func symlink(t *testing.T, target, link string) string {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("this host does not allow symbolic links: %v", err)
	}
	return link
}

// Windows reports a junction as neither a directory nor a link, so the symbolic-link test cannot
// stand in for it: followed, a junction is a directory, and that is how it is told apart. The
// same holds for a junction in place of the events directory.
func TestAJunctionInTheEventsTreeIsRefused(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junctions exist on Windows only")
	}
	junction := func(t *testing.T, target, link string) string {
		t.Helper()
		if out, err := platform.Run("", nil, "cmd", "/c", "mklink", "/J", link, target); err != nil {
			t.Skipf("this host does not allow junctions: %s %v", out, err)
		}
		return link
	}
	for name, link := range map[string]func(t *testing.T, events string) string{
		"in place of the events directory": func(t *testing.T, events string) string {
			return junction(t, filepath.Join(t.TempDir(), "elsewhere"), events)
		},
		"to a directory inside it": func(t *testing.T, events string) string {
			return junction(t, filepath.Join(t.TempDir(), "elsewhere"), filepath.Join(events, "2026"))
		},
	} {
		st, root, _ := newStore(t)
		events := filepath.Join(root, "state", "events")
		if name == "in place of the events directory" {
			if err := os.RemoveAll(events); err != nil {
				t.Fatal(err)
			}
		}
		path := link(t, events)
		for call, read := range map[string]func() error{
			"ReadAll": func() error { _, _, err := st.ReadAll(); return err },
			"Verify":  st.Verify,
			"Append":  func() error { _, err := st.Append(Event{Type: "task.step.completed", Key: "k"}); return err },
		} {
			err := read()
			var ce *core.Error
			if !errors.As(err, &ce) || ce.ExitCode() != core.ExitConfigInvalid {
				t.Fatalf("%s: %s must refuse the junction with the invalid-vault code, got %v", name, call, err)
			}
			if !strings.Contains(err.Error(), filepath.Base(path)) {
				t.Fatalf("%s: %s must name the junction, got %v", name, call, err)
			}
		}
		if _, err := os.Stat(segment(root, "29")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: a refused append must write no segment, stat returned %v", name, err)
		}
	}
}

// A file of a day directory named like what the migration makes of a takeover file — claimed, or
// kept as an audit copy — without being exactly that is refused: a claimed file whose name went
// wrong holds events that would never move, and nothing else is left behind it. The exact names
// stay what they are, and what an atomic write leaves behind is not log input either way.
func TestAFileNamedLikeAMigrationArtefactIsRefused(t *testing.T) {
	day := "2026/11/29/"
	for _, name := range []string{
		"2026-11-29.jsonl.migrating.bogus",
		"2026-11-29.jsonl.migrating.x1",
		"2026-11-29.jsonl.migrating.1.2",
		"2026-11-29.jsonl.migrated.bogus",
		"2026-11-29.JSONL.MIGRATING",
	} {
		st, root, _ := newStore(t)
		stray := filepath.Join(root, "state", "events", filepath.FromSlash(day+name))
		if err := os.MkdirAll(filepath.Dir(stray), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, stray, takeoverLine(4242, dayOne)+"\n")
		for call, read := range map[string]func() error{
			"ReadAll": func() error { _, _, err := st.ReadAll(); return err },
			"Verify":  st.Verify,
			"Append":  func() error { _, err := st.Append(Event{Type: "task.step.completed", Key: "k"}); return err },
		} {
			err := read()
			var ce *core.Error
			if !errors.As(err, &ce) || ce.ExitCode() != core.ExitConfigInvalid {
				t.Fatalf("%s: %s must refuse the file with the invalid-vault code, got %v", name, call, err)
			}
			if !strings.Contains(err.Error(), name) {
				t.Fatalf("%s: %s must name the file, got %v", name, call, err)
			}
		}
	}

	// The exact names are not refused: a claimed file waits for the next write, an audit copy is
	// kept and never read, and the temporary file of an atomic write is left alone — wherever an
	// event line sits in them, none is read before its time. Beside a kept audit copy the claimed
	// file carries the next free number, as the migration gives it.
	st, root, _ := newStore(t)
	month := filepath.Join(root, "state", "events", "2026", "11")
	dayDir := filepath.Join(month, "29")
	if err := os.MkdirAll(dayDir, 0o700); err != nil {
		t.Fatal(err)
	}
	line := takeoverLine(4242, dayOne) + "\n"
	kept := map[string]string{
		filepath.Join(dayDir, "2026-11-29.jsonl.migrated"): takeoverLine(1111, dayOne) + "\n",
		filepath.Join(dayDir, ".2026-11-29.jsonl.tmp-1"):   line,
		filepath.Join(month, ".29.jsonl.tmp-1"):            line,
	}
	for path, content := range kept {
		writeFile(t, path, content)
	}
	claimed := filepath.Join(dayDir, "2026-11-29.jsonl.migrating.1")
	writeFile(t, claimed, line)
	if got := logKeys(t, st); len(got) != 0 {
		t.Fatalf("none of these files is read before the next write, got %v", got)
	}
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "after"}); err != nil {
		t.Fatal(err)
	}
	if got := logKeys(t, st); len(got) != 2 || !strings.HasPrefix(got[0], "legacy:") || got[1] != "after" {
		t.Fatalf("only the claimed file's line must move, in the next write, got %v", got)
	}
	if _, err := os.Stat(claimed); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the claimed file must have taken its audit name, stat returned %v", err)
	}
	if got := readFile(t, filepath.Join(dayDir, "2026-11-29.jsonl.migrated.1")); got != line {
		t.Fatalf("the audit copy of the claimed file must hold the file as it was, got %q", got)
	}
	for path, content := range kept {
		if got := readFile(t, path); got != content {
			t.Fatalf("%s must be left as it is, got %q", filepath.Base(path), got)
		}
	}
}

// A special entry of the events tree — a socket here, standing in for a device or a pipe — is
// refused like a link: it is no plain file, whatever its name. The symbolic-link test needs a
// right that Windows withholds by default; this one needs none, and decides the same rule there.
func TestASpecialEntryInTheEventsTreeIsRefused(t *testing.T) {
	root := t.TempDir() // short: a socket's path may not be long
	entry := filepath.Join(root, "state", "events", "x.ipc")
	if err := os.MkdirAll(filepath.Dir(entry), 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", entry)
	if err != nil {
		t.Skipf("this host does not allow a socket file here: %v", err)
	}
	defer func() { // closing the listener removes the socket file with it
		if err := listener.Close(); err != nil {
			t.Errorf("close the listener: %v", err)
		}
	}()
	st := &Store{Dir: root, ProjectDir: root, Clock: fixedClock{dayOne}}
	for call, read := range map[string]func() error{
		"ReadAll": func() error { _, _, err := st.ReadAll(); return err },
		"Verify":  st.Verify,
		"Append":  func() error { _, err := st.Append(Event{Type: "task.step.completed", Key: "k"}); return err },
	} {
		err := read()
		var ce *core.Error
		if !errors.As(err, &ce) || ce.ExitCode() != core.ExitConfigInvalid {
			t.Fatalf("%s must refuse the special entry with the invalid-vault code, got %v", call, err)
		}
		if !strings.Contains(err.Error(), "x.ipc") {
			t.Fatalf("%s must name the entry, got %v", call, err)
		}
	}
	if _, err := os.Stat(segment(root, "29")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused append must write no segment, stat returned %v", err)
	}
}

// keyedTakeoverLine is the line the vault lock writes since it gives its takeover events a key
// (Q-009): the line it always wrote, and the key behind it.
func keyedTakeoverLine(pid int, at time.Time, key string) string {
	return fmt.Sprintf(`{"v":1,"ts":%q,"type":"lock.takeover","data":{"stolen_pid":%d,"stolen_host":%q,"taken_at":%q},"key":%q}`,
		at.Format(time.RFC3339Nano), pid, "host-a", at.Format(time.RFC3339Nano), key)
}

// Two takeover lines alike in every field but their key stay two events (Q-009): the log moves a
// line that carries a key under that key, and only a line without one by its bytes.
func TestTakeoverLinesWithKeysOfTheirOwnStayTwoEvents(t *testing.T) {
	st, root, _ := newStore(t)
	takeoverFile(t, root, dayOne, keyedTakeoverLine(4242, dayOne, "lock.takeover:one"))
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "first"}); err != nil {
		t.Fatal(err)
	}
	// The lock's next file of the day: a takeover alike in every field, another key.
	takeoverFile(t, root, dayOne, keyedTakeoverLine(4242, dayOne, "lock.takeover:two"))
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "second"}); err != nil {
		t.Fatal(err)
	}
	if got := logKeys(t, st); len(got) != 4 || got[0] != "lock.takeover:one" || got[2] != "lock.takeover:two" ||
		got[1] != "first" || got[3] != "second" {
		t.Fatalf("each keyed line must be in the log once, under its own key, got %v", got)
	}
	events, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if events[0].Data["stolen_pid"] != events[2].Data["stolen_pid"] || events[0].Ts != events[2].Ts {
		t.Fatalf("the two events must carry what the lock wrote in each, got %+v and %+v", events[0], events[2])
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
}

// A keyed line the lock carried into its next file — it read the file before the migration
// renamed it away — is still one event, recognised by its key.
func TestACarriedLineWithAKeyIsMovedOnce(t *testing.T) {
	st, root, _ := newStore(t)
	takeoverFile(t, root, dayOne, keyedTakeoverLine(4242, dayOne, "lock.takeover:one"))
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "first"}); err != nil {
		t.Fatal(err)
	}
	takeoverFile(t, root, dayOne,
		keyedTakeoverLine(4242, dayOne, "lock.takeover:one"), keyedTakeoverLine(5151, dayOne, "lock.takeover:two"))
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "second"}); err != nil {
		t.Fatal(err)
	}
	if got := logKeys(t, st); len(got) != 4 || got[0] != "lock.takeover:one" || got[2] != "lock.takeover:two" ||
		got[1] != "first" || got[3] != "second" {
		t.Fatalf("the carried line must be in the log once, got %v", got)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
}

// A line without a key is another record than a line with one, whatever their bytes otherwise:
// an older lock wrote the first, and its record is recognised by its bytes alone.
func TestAKeylessLineIsNotTheKeyedLineItLooksLike(t *testing.T) {
	st, root, _ := newStore(t)
	takeoverFile(t, root, dayOne,
		takeoverLine(4242, dayOne), keyedTakeoverLine(4242, dayOne, "lock.takeover:one"))
	if _, err := st.Append(Event{Type: "task.step.completed", Key: "after"}); err != nil {
		t.Fatal(err)
	}
	if got := logKeys(t, st); len(got) != 3 || !strings.HasPrefix(got[0], "legacy:") || got[1] != "lock.takeover:one" {
		t.Fatalf("the keyless line and the keyed line must be two events, got %v", got)
	}
	if err := st.Verify(); err != nil {
		t.Fatalf("the chain must verify, %v", err)
	}
}

// A record the lock carried into its next file while a claimed file of the same day still waits
// is moved once in the pass that takes both: what the first file had is still known when the
// second is read. It holds for a record with a key of its own and for one without.
func TestACarriedRecordIsMovedOnceWhenBothFilesWait(t *testing.T) {
	for name, records := range map[string][2]string{
		"without a key": {takeoverLine(4242, dayOne), takeoverLine(5151, dayOne.Add(time.Second))},
		"with keys":     {keyedTakeoverLine(4242, dayOne, "lock.takeover:one"), keyedTakeoverLine(5151, dayOne, "lock.takeover:two")},
	} {
		st, root, _ := newStore(t)
		carried, fresh := records[0], records[1]
		file := takeoverFile(t, root, dayOne, carried)
		// What a kill leaves after the claim: the first file waits under its claimed name, nothing
		// moved yet — and the lock has written its next file of the day to the same path.
		claimed, _, err := freeNames(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(file, claimed); err != nil {
			t.Fatal(err)
		}
		takeoverFile(t, root, dayOne, carried, fresh)
		if _, err := st.Append(Event{Type: "task.step.completed", Key: "after"}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		events, _, err := st.ReadAll()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(events) != 3 || events[2].Key != "after" {
			t.Fatalf("%s: the carried record must be in the log once, got %+v", name, events)
		}
		if first, second := events[0].Data["stolen_pid"], events[1].Data["stolen_pid"]; first != json.Number("4242") || second != json.Number("5151") {
			t.Fatalf("%s: the carried record and the fresh one must both be in the log, in order, got %v and %v", name, first, second)
		}
		if err := st.Verify(); err != nil {
			t.Fatalf("%s: the chain must verify, %v", name, err)
		}
		if audit := auditCopies(t, file); len(audit) != 2 {
			t.Fatalf("%s: each file must keep an audit copy, got %v", name, audit)
		}
	}
}
