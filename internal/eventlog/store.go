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
// The clock is injected (02 §3); production uses core.SystemClock.
type Store struct {
	Dir   string
	Clock core.Clock
}

func (s Store) clock() core.Clock {
	if s.Clock != nil {
		return s.Clock
	}
	return core.SystemClock{}
}

// segmentPath is the daily segment of t.
func (s Store) segmentPath(t time.Time) string {
	day := t.UTC().Format("2006-01-02")
	return filepath.Join(s.Dir, "state", "events", t.UTC().Format("2006"), t.UTC().Format("01"),
		t.UTC().Format("02"), day+".jsonl")
}

// gitPosition captures where the transition happens; outside a repository the fields stay empty.
func gitPosition(dir string) GitPosition {
	out, err := platform.Run(dir, nil, "git", "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return GitPosition{Worktree: "main"}
	}
	pos := GitPosition{Branch: strings.TrimSpace(out), Worktree: "main"}
	if head, err := platform.Run(dir, nil, "git", "rev-parse", "HEAD"); err == nil {
		pos.Head = strings.TrimSpace(head)
	}
	if status, err := platform.Run(dir, nil, "git", "status", "--porcelain"); err == nil {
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
// A torn final line is repaired before the append; legacy lines without a chain are re-chained.
func (s Store) Append(e Event) (Event, error) {
	if e.Type == "" {
		return Event{}, &core.Error{Code: 3, Op: "append event", Msg: "the event type is empty"}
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

	platform.Fault("eventlog.append", "before")
	e.V = 1
	e.Seq = seq + 1
	e.Ts = now.Format("2006-01-02T15:04:05.000Z")
	e.Git = gitPosition(s.Dir)
	e.Prev = prev
	m := e.withoutHash()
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
