package eventlog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/platform"
)

func jsonUnmarshal(line string, e *Event) error { return json.Unmarshal([]byte(line), e) }

// Store is the worklog of one vault: the daily segments under state/events and the chain state.
// The clock is injected (02 §3); production uses core.SystemClock. ProjectDir is the project root
// whose git position the events record — the vault has its own repository and never reports it.
type Store struct {
	Dir        string
	ProjectDir string
	Clock      core.Clock
}

func (s Store) clock() core.Clock {
	if s.Clock != nil {
		return s.Clock
	}
	return core.SystemClock{}
}

// segmentPath is the daily segment of t (03 §5.1): state/events/YYYY/MM/DD.jsonl.
func (s Store) segmentPath(t time.Time) string {
	return filepath.Join(s.Dir, "state", "events", t.UTC().Format("2006"), t.UTC().Format("01"),
		t.UTC().Format("02")+".jsonl")
}

// gitPosition captures where the transition happens — in the PROJECT, never in the vault's own
// repository; outside a repository the fields stay empty.
func gitPosition(projectDir string) GitPosition {
	out, err := platform.Run(projectDir, nil, "git", "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return GitPosition{Worktree: "main"}
	}
	pos := GitPosition{Branch: strings.TrimSpace(out), Worktree: "main"}
	if head, err := platform.Run(projectDir, nil, "git", "rev-parse", "HEAD"); err == nil {
		pos.Head = strings.TrimSpace(head)
	}
	if status, err := platform.Run(projectDir, nil, "git", "status", "--porcelain"); err == nil {
		pos.Dirty = strings.TrimSpace(status) != ""
	}
	return pos
}

// ReadAll loads every valid event across the segments in chain order. A torn final line (a crash
// between the write and the flush, AR-REQ-0414) is tolerated and reported as repaired; legacy lines
// without seq/prev/hash (Q-006) are passed through as they were written.
func (s Store) ReadAll() ([]Event, bool, error) {
	var events []Event
	repaired := false
	days, err := s.segmentDays()
	if err != nil {
		return nil, false, err
	}
	for _, day := range days {
		data, err := os.ReadFile(day)
		if err != nil {
			return nil, false, err
		}
		text := string(data)
		torn := false
		if text != "" && !strings.HasSuffix(text, "\n") {
			torn = true
		}
		for _, line := range strings.Split(text, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var e Event
			if err := jsonUnmarshal(line, &e); err != nil {
				continue // a torn or unreadable line is skipped by the reader
			}
			events = append(events, e)
		}
		if torn {
			repaired = true // the next write truncates the torn tail before appending
		}
	}
	return events, repaired, nil
}

// segmentDays lists the segment files in chronological order.
func (s Store) segmentDays() ([]string, error) {
	var days []string
	eventsDir := filepath.Join(s.Dir, "state", "events")
	_ = filepath.WalkDir(eventsDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
			days = append(days, p)
		}
		return nil
	})
	sort.Strings(days)
	return days, nil
}

// tail returns the last event's sequence and hash across all segments (empty chain: seq 0, no prev).
func (s Store) tail() (int64, string, []string, error) {
	events, _, err := s.ReadAll()
	if err != nil {
		return 0, "", nil, err
	}
	if len(events) == 0 {
		return 0, "", nil, nil
	}
	last := events[len(events)-1]
	days, err := s.segmentDays()
	return last.Seq, last.Hash, days, err
}

// Append adds one event to the log: the engine produces seq, ts, git position, prev and hash
// (GR-21). A key already present replays the original event with nothing appended (AR-REQ-0413).
// A torn final line is repaired before the append; legacy lines without a chain (the Q-006 takeover
// events) are re-chained in place; non-integral numbers are refused (03 §5.1); the first event's
// prev is the 64 zeros of 03 §7.
func (s Store) Append(e Event) (Event, error) {
	if e.Type == "" {
		return Event{}, &core.Error{Code: core.ExitConfigInvalid, Op: "append event", Msg: "the event type is empty"}
	}
	if existing, ok, err := s.findByKey(e.Key); err != nil {
		return Event{}, err
	} else if ok {
		return existing, nil
	}
	now := s.clock().Now()
	seq, prev, _, err := s.tail()
	if err != nil {
		return Event{}, err
	}

	segment := s.segmentPath(now)
	if err := s.repairTail(segment); err != nil {
		return Event{}, err
	}
	seq, prev, err = s.rechain(segment, seq, prev)
	if err != nil {
		return Event{}, err
	}

	platform.Fault("eventlog.append", "before")
	e.V = 1
	e.Seq = seq + 1
	e.Ts = now.Format("2006-01-02T15:04:05.000Z")
	e.Git = gitPosition(s.ProjectDir)
	if prev == "" {
		prev = strings.Repeat("0", 64) // the first event's prev is the 64 zeros (03 §7)
	}
	e.Prev = prev
	m := e.withoutHash()
	if err := rejectFloatingPoint(m); err != nil {
		return Event{}, err
	}
	hash, err := hashOf(m)
	if err != nil {
		return Event{}, err
	}
	e.Hash = hash

	if err := platform.MkdirAllUser(filepath.Dir(segment)); err != nil {
		return Event{}, err
	}
	f, err := os.OpenFile(segment, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return Event{}, err
	}
	line, err := json.Marshal(e)
	if err == nil {
		_, err = fmt.Fprintf(f, "%s\n", line)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return Event{}, err
	}
	platform.Fault("eventlog.append", "after")
	return e, nil
}

// repairTail truncates a torn final line of the segment (a valid prefix without its newline or an
// unreadable tail) so the append lands on a clean boundary (AR-REQ-0414).
func (s Store) repairTail(segment string) error {
	data, err := os.ReadFile(segment)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	text := string(data)
	if text == "" || strings.HasSuffix(text, "\n") {
		return nil
	}
	trimmed := strings.TrimRight(text, "\n")
	lines := strings.Split(trimmed, "\n")
	kept := strings.Join(lines[:len(lines)-1], "\n")
	if kept != "" {
		kept += "\n"
	}
	return platform.AtomicWritePoint("eventlog.repair.tail", segment, []byte(kept), 0o600)
}

// rechain gives the segment's legacy lines (written without a chain before eventlog existed, Q-006)
// their sequence, prev and hash in place, continuing from the chain head the caller passes, and
// returns the segment's tail after the rewrite.
func (s Store) rechain(segment string, seq int64, prev string) (int64, string, error) {
	data, err := os.ReadFile(segment)
	if os.IsNotExist(err) {
		return seq, prev, nil
	}
	if err != nil {
		return seq, prev, err
	}
	var out []string
	changed := false
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var e Event
		if err := jsonUnmarshal(line, &e); err != nil {
			continue // torn remnants: the repair handled the tail
		}
		if e.Hash == "" {
			e.V = 1
			e.Seq = seq + 1
			if prev == "" {
				prev = strings.Repeat("0", 64) // the first event's prev is the 64 zeros (03 section 7)
			}
			e.Prev = prev
			h, herr := hashOf(e.withoutHash())
			if herr != nil {
				return seq, prev, herr
			}
			e.Hash = h
			nb, merr := json.Marshal(e)
			if merr != nil {
				return seq, prev, merr
			}
			line = string(nb)
			changed = true
		}
		seq, prev = e.Seq, e.Hash
		out = append(out, line)
	}
	if changed {
		content := strings.Join(out, "\n") + "\n"
		if err := platform.AtomicWritePoint("eventlog.rechain", segment, []byte(content), 0o600); err != nil {
			return seq, prev, err
		}
	}
	return seq, prev, nil
}

// rejectFloatingPoint refuses non-integral numbers anywhere in the event — the log carries integers
// or strings, never floating-point values (03 §5.1).
func rejectFloatingPoint(v any) error {
	switch value := v.(type) {
	case float64:
		if value != float64(int64(value)) {
			return &core.Error{Code: core.ExitConfigInvalid, Op: "append event",
				Msg: fmt.Sprintf("the number %v is not an integer (03 §5.1: no floating-point values)", value)}
		}
	case map[string]any:
		for _, item := range value {
			if err := rejectFloatingPoint(item); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range value {
			if err := rejectFloatingPoint(item); err != nil {
				return err
			}
		}
	}
	return nil
}

// findByKey scans the segments for an idempotency key and returns the original event.
func (s Store) findByKey(key string) (Event, bool, error) {
	if key == "" {
		return Event{}, false, nil
	}
	events, _, err := s.ReadAll()
	if err != nil {
		return Event{}, false, err
	}
	for _, e := range events {
		if e.Key == key {
			return e, true, nil
		}
	}
	return Event{}, false, nil
}

// Verify walks the whole log in order and returns an error naming the first broken link: wrong
// sequence, wrong prev or a hash that does not cover the event.
func (s Store) Verify() error {
	events, _, err := s.ReadAll()
	if err != nil {
		return err
	}
	var prevHash string
	for i, e := range events {
		wantSeq := int64(i + 1)
		if e.Seq != wantSeq {
			return fmt.Errorf("event %d: seq %d, expected %d", i+1, e.Seq, wantSeq)
		}
		if i > 0 && e.Prev != prevHash {
			return fmt.Errorf("event %d: prev %q does not link to %q", i+1, e.Prev, prevHash)
		}
		hash, err := hashOf(e.withoutHash())
		if err != nil {
			return fmt.Errorf("event %d: %v", i+1, err)
		}
		if e.Hash != hash {
			return fmt.Errorf("event %d: hash %q does not cover the event (%q)", i+1, e.Hash, hash)
		}
		prevHash = e.Hash
	}
	return nil
}
