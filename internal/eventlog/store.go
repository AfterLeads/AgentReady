package eventlog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/platform"
)

// decodeEvent parses one line of the log into an event and reports whether the line is one:
// exactly one JSON value — an object — carrying a type, with nothing but space around it. A torn
// line, an empty object or a line that holds two values is not an event. Numbers stay as written
// (json.Number): an integer keeps every digit, so the hash covers all of it (03 §7).
func decodeEvent(line string, e *Event) bool {
	data := []byte(line)
	if !json.Valid(data) {
		return false // not one whole value: torn, or more than one
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(e); err != nil || e.Type == "" {
		return false
	}
	return true
}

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
	return filepath.Join(s.eventsDir(), t.UTC().Format("2006"), t.UTC().Format("01"),
		t.UTC().Format("02")+".jsonl")
}

func (s Store) eventsDir() string { return filepath.Join(s.Dir, "state", "events") }

// gitPosition captures where the transition happens — in the PROJECT, never in the vault's own
// repository. The engine knows one worktree, the main one. Outside a repository the branch and the
// head stay empty, and the position is never dirty.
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

// eventsTree is the classified events tree of one vault (03 §5.1): the daily segments in
// chronological order, the takeover files the vault lock writes in its own layout (Q-006), and the
// files a crash left in the middle of their migration.
type eventsTree struct {
	segments []string // state/events/YYYY/MM/DD.jsonl
	legacy   []string // state/events/YYYY/MM/DD/YYYY-MM-DD.jsonl, waiting for the next write
	pending  []string // … .jsonl.migrating: claimed by a migration that did not finish
}

const (
	migratingSuffix = ".migrating" // takes over the name of a claimed takeover file
	migratedSuffix  = ".migrated"  // ends the name of its audit copy
	claimedMarker   = ".jsonl" + migratingSuffix
	auditMarker     = ".jsonl" + migratedSuffix
)

// tree classifies the events tree. An unreadable tree is an error, never an empty log; a file
// that ends in .jsonl but is neither a daily segment nor a takeover file is refused for the same
// reason (fail-closed): nothing that might hold events is skipped silently. A link is refused
// too, in place of the events directory or inside it: what lies behind it is invisible to a walk
// that follows no link, and the next write would land behind a chain it has not seen.
func (s Store) tree() (eventsTree, error) {
	var t eventsTree
	eventsDir := s.eventsDir()
	info, err := os.Lstat(eventsDir) // not Stat: a link standing in for the directory is not one
	if errors.Is(err, fs.ErrNotExist) {
		return t, nil // a vault that has no events yet
	}
	if err != nil {
		return t, err
	}
	if !info.IsDir() {
		return t, refusal("read the worklog", "%s is not a plain directory; the worklog needs a directory of its own", eventsDir)
	}
	err = filepath.WalkDir(eventsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return nil
		case d.Type()&(fs.ModeSymlink|fs.ModeDevice|fs.ModeNamedPipe|fs.ModeSocket) != 0:
			return s.refusalFor(path, "is a link or a special entry, not a plain file; move it out of the events tree")
		case !d.Type().IsRegular():
			// Neither a directory nor a plain file, and no link by its type: Windows reports a
			// junction so. Followed, a junction is a directory; a file that leads nowhere — the
			// placeholder of a synchronised folder is marked the same way — is read as any file.
			if info, err := os.Stat(path); err != nil || info.IsDir() {
				return s.refusalFor(path, "is a link, not a plain file; move it out of the events tree")
			}
		}
		return classify(&t, eventsDir, path)
	})
	if err != nil {
		return eventsTree{}, err
	}
	sort.Strings(t.segments)
	sort.Strings(t.legacy)
	sort.Strings(t.pending)
	return t, nil
}

// classify sorts one file of the events tree into its kind. Only a calendar day written the way
// every producer writes it (2006/01/02) makes a daily segment or a takeover file. The audit copies
// of migrated files and the temporary files of an atomic write are not log input. Anything else
// that is named like a log file is refused (fail-closed): a name ending in .jsonl, in whatever
// letter case, that is neither a daily segment nor a takeover file, or one imitating the names
// the migration gives a takeover file. Nothing that might hold events is skipped silently.
func classify(t *eventsTree, eventsDir, path string) error {
	rel, err := filepath.Rel(eventsDir, path)
	if err != nil {
		return err
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) == 3 && strings.HasSuffix(parts[2], ".jsonl") &&
		isDate(parts[0], parts[1], strings.TrimSuffix(parts[2], ".jsonl")) {
		t.segments = append(t.segments, path)
		return nil
	}
	if len(parts) == 4 && isDate(parts[0], parts[1], parts[2]) {
		switch name := parts[3]; {
		case strings.HasSuffix(name, ".jsonl"):
			t.legacy = append(t.legacy, path)
			return nil
		case isClaimedName(name):
			t.pending = append(t.pending, path)
			return nil
		case isAuditName(name):
			return nil // the audit copy of a migrated file: kept for audit, never read
		case strings.Contains(strings.ToLower(name), ".jsonl.migrat"):
			return refusal("read the worklog",
				"%s is named like a takeover file the migration claimed or kept, and is neither; move it out of the events tree",
				filepath.ToSlash(rel))
		}
	}
	if lower := strings.ToLower(filepath.Base(path)); strings.HasSuffix(lower, ".jsonl") {
		return refusal("read the worklog",
			"%s is neither a daily segment (state/events/YYYY/MM/DD.jsonl) nor a takeover file; move it out of the events tree",
			filepath.ToSlash(rel))
	}
	return nil
}

// refusal is the fail-closed error of the worklog: exit code 3, the operation named, and what was
// refused — a path of the events tree and what to do with it.
func refusal(op, format string, args ...any) error {
	return &core.Error{Code: core.ExitConfigInvalid, Op: op, Msg: fmt.Sprintf(format, args...)}
}

// refusalFor refuses one entry of the events tree by its path relative to the events directory.
func (s Store) refusalFor(path, what string) error {
	rel, err := filepath.Rel(s.eventsDir(), path)
	if err != nil {
		rel = path
	}
	return refusal("read the worklog", "%s %s", filepath.ToSlash(rel), what)
}

// isDate reports whether three directory names are a calendar day in the zero-padded form every
// producer writes (2006/01/02).
func isDate(year, month, day string) bool {
	if len(year) != 4 || len(month) != 2 || len(day) != 2 {
		return false
	}
	_, err := time.Parse("2006-01-02", year+"-"+month+"-"+day)
	return err == nil
}

// isClaimedName reports whether a file name is that of a takeover file a migration claimed: it
// ends in the claimed marker, or in the marker and a number when the plain name was taken.
func isClaimedName(name string) bool { return hasSuffixNumber(name, claimedMarker) }

// isAuditName reports whether a file name is that of the audit copy of a migrated takeover file.
func isAuditName(name string) bool { return hasSuffixNumber(name, auditMarker) }

// hasSuffixNumber reports whether a name ends in the marker, or in the marker, a dot and digits.
func hasSuffixNumber(name, marker string) bool {
	at := strings.LastIndex(name, marker)
	if at < 0 {
		return false
	}
	rest := name[at+len(marker):]
	if rest == "" {
		return true
	}
	number, ok := strings.CutPrefix(rest, ".")
	return ok && number != "" && strings.IndexFunc(number, func(r rune) bool { return r < '0' || r > '9' }) < 0
}

// ReadAll loads every valid event of the daily segments in chain order. A torn final line (a
// crash between the write and the flush, AR-REQ-0414) is skipped and reported: the next write
// truncates it, wherever in the log it lies. Takeover files waiting for the migration are not
// part of the log until the next write moves them in.
func (s Store) ReadAll() ([]Event, bool, error) {
	t, err := s.tree()
	if err != nil {
		return nil, false, err
	}
	return readSegments(t.segments)
}

// readSegments reads events in file order; repaired reports a segment whose final line is torn.
func readSegments(segments []string) ([]Event, bool, error) {
	var events []Event
	torn := false
	for _, segment := range segments {
		data, err := os.ReadFile(segment)
		if err != nil {
			return nil, false, err
		}
		text := string(data)
		torn = torn || (text != "" && !strings.HasSuffix(text, "\n"))
		for _, line := range lines(text) {
			var e Event
			if !decodeEvent(line, &e) {
				continue // a torn or unreadable line is not an event
			}
			events = append(events, e)
		}
	}
	return events, torn, nil
}

// lines splits a segment into its lines; a final line without its newline (a torn one) is
// returned as it is.
func lines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

// Verify walks the daily segments in order and returns an error naming the first link that does
// not hold: a wrong sequence, a prev that does not link (the first event links to the 64 zeros of
// 03 §7) or a hash that does not cover its event. Takeover files waiting for the migration are
// migration input, not part of the chain.
func (s Store) Verify() error {
	t, err := s.tree()
	if err != nil {
		return err
	}
	events, _, err := readSegments(t.segments)
	if err != nil {
		return err
	}
	prev := strings.Repeat("0", 64)
	for i, e := range events {
		if e.Seq != int64(i+1) {
			return fmt.Errorf("event %d: seq %d, expected %d", i+1, e.Seq, i+1)
		}
		if e.Prev != prev {
			return fmt.Errorf("event %d: prev %q does not link to %q", i+1, e.Prev, prev)
		}
		hash, err := hashOf(e.withoutHash())
		if err != nil {
			return fmt.Errorf("event %d: %v", i+1, err)
		}
		if e.Hash != hash {
			return fmt.Errorf("event %d: hash %q does not cover the event (%q)", i+1, e.Hash, hash)
		}
		prev = e.Hash
	}
	return nil
}

// Append adds one event to the log: the engine produces seq, ts, git position, prev and hash
// (GR-21). A key already in the log replays the original event with nothing appended
// (AR-REQ-0413). Before the event is written the log is brought up to date — torn final lines
// are truncated, the takeover files move in and their lines join the chain (Q-006) — so the new
// event continues the chain of everything that happened before it. The event joins the end of
// the chain whatever day the clock says (see chainEnd).
func (s Store) Append(e Event) (Event, error) {
	if e.Type == "" {
		return Event{}, &core.Error{Code: core.ExitConfigInvalid, Op: "append event", Msg: "the event type is empty"}
	}
	t, err := s.tree()
	if err != nil {
		return Event{}, err
	}
	if existing, ok, err := findKey(t.segments, e.Key); err != nil {
		return Event{}, err
	} else if ok {
		return existing, nil
	}
	if err := repairTails(t.segments); err != nil {
		return Event{}, err
	}
	if err := s.absorb(t); err != nil {
		return Event{}, err
	}
	seq, prev, last, err := s.chain()
	if err != nil {
		return Event{}, err
	}
	now := s.clock().Now()
	e.V = 1
	e.Seq = seq + 1
	e.Ts = now.UTC().Format("2006-01-02T15:04:05.000Z")
	e.Git = gitPosition(s.ProjectDir)
	e.Prev = prev
	if err := rejectFloatingPoint(e.withoutHash()); err != nil {
		return Event{}, err
	}
	if e.Hash, err = hashOf(e.withoutHash()); err != nil {
		return Event{}, err
	}
	if err := appendLine("eventlog.append", chainEnd(s.segmentPath(now), last), e); err != nil {
		return Event{}, err
	}
	return e, nil
}

// findKey scans the segments for an idempotency key and returns the original event. A segment
// that cannot be read is an error: it must never pass for a key that is not there.
func findKey(segments []string, key string) (Event, bool, error) {
	if key == "" {
		return Event{}, false, nil
	}
	events, _, err := readSegments(segments)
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

// appendLine writes one event as the last line of a segment and flushes it to disk. The fault
// points are named after the caller's write (02 §5).
func appendLine(point, segment string, e Event) error {
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err := platform.MkdirAllUser(filepath.Dir(segment)); err != nil {
		return err
	}
	platform.Fault(point, "before")
	f, err := os.OpenFile(segment, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "%s\n", line)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	platform.Fault(point, "after")
	return nil
}

// repairTails truncates the torn final line of every daily segment — a crash can tear any day's
// file, and AR-REQ-0414 repairs it on the next write wherever it lies.
func repairTails(segments []string) error {
	for _, segment := range segments {
		data, err := os.ReadFile(segment)
		if err != nil {
			return err
		}
		text := string(data)
		if text == "" || strings.HasSuffix(text, "\n") {
			continue
		}
		// everything up to the last complete line; the partial one never was an event
		kept := text[:strings.LastIndex(text, "\n")+1]
		if err := platform.AtomicWritePoint("eventlog.repair.tail", segment, []byte(kept), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// absorb moves the takeover files the vault lock writes in its own layout (Q-006) into the log:
// every event line joins the daily segment at the end of the chain and the file is renamed aside,
// kept for audit — events are never deleted (03 §9). A file is claimed before anything is
// appended, so the lock's writer can start a new file at the same path at any time; every moved
// line carries a key — its own where it has one, else one derived from its bytes — so a migration
// a crash interrupted completes when repeated without duplicating or losing a line (AR-REQ-0413,
// AR-REQ-0511).
func (s Store) absorb(t eventsTree) error {
	if len(t.pending) == 0 && len(t.legacy) == 0 {
		return nil
	}
	present, err := keysOf(t.segments)
	if err != nil {
		return err
	}
	last := t.last()
	// A file a crash left claimed is finished first; then what the lock wrote since is taken over.
	for _, claimed := range t.pending {
		last = chainEnd(daySegment(claimed), last)
		if err := finish(claimed, auditName(claimed), last, present); err != nil {
			return err
		}
	}
	for _, legacy := range t.legacy {
		claimed, audit, err := freeNames(legacy)
		if err != nil {
			return err
		}
		platform.Fault("eventlog.absorb.claim", "before")
		if err := os.Rename(legacy, claimed); err != nil {
			return err
		}
		platform.Fault("eventlog.absorb.claim", "after")
		last = chainEnd(daySegment(claimed), last)
		if err := finish(claimed, audit, last, present); err != nil {
			return err
		}
	}
	return nil
}

// last is the log's last segment — where the chain ends — or none for an empty log.
func (t eventsTree) last() string {
	if len(t.segments) == 0 {
		return ""
	}
	return t.segments[len(t.segments)-1]
}

// daySegment is the daily segment of the day a claimed takeover file lies in.
func daySegment(claimed string) string {
	day := filepath.Base(filepath.Dir(claimed))
	return filepath.Join(filepath.Dir(filepath.Dir(claimed)), day+".jsonl")
}

// chainEnd is the segment a line of the given day is appended to: the day's own, unless the log
// already holds a later day. The chain follows the order of the files, so a line never lands
// before the log's end: a takeover file another host wrote with a clock a day behind, or an event
// of a clock that went backwards, joins the last day's segment and keeps its own timestamp.
func chainEnd(own, last string) string {
	if last > own {
		return last
	}
	return own
}

// movedLine is one event line of a takeover file: its text and the parsed event.
type movedLine struct {
	text  string
	event Event
}

// takeoverLines parses the event lines of a claimed takeover file in order — every line the file
// holds, because nothing can add to it once it is claimed. Lines that are not events are left out;
// the audit copy keeps them verbatim. A number that is not an integer refuses the file (03 §5.1:
// the log carries integers or strings), naming it.
func takeoverLines(path string) ([]movedLine, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []movedLine
	for _, text := range lines(string(platform.NormaliseText(data))) {
		var event Event
		if !decodeEvent(text, &event) {
			continue
		}
		if err := rejectFloatingPoint(event.withoutHash()); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		out = append(out, movedLine{text: text, event: event})
	}
	return out, nil
}

// finish moves the lines of one claimed takeover file to the segment at the end of the chain,
// without their chain (the chain pass joins them, AR-REQ-0401), skipping the ones already in the
// log; then the file takes its audit name. A line that carries a key of its own moves under it
// (Q-009); one without — the lock wrote so before it gave its takeover events a key — under a key
// derived from its bytes. A refusal or a kill on the way leaves the file claimed, and the next
// write repeats exactly this step.
func finish(claimed, audit, target string, present map[string]bool) error {
	lines, err := takeoverLines(claimed)
	if err != nil {
		return err
	}
	seen := map[string]int{}
	for _, line := range lines {
		key := line.event.Key
		if key == "" {
			key = legacyKey(line.text, seen)
		}
		if present[key] {
			continue // written before a crash, or carried into this file: already in the log
		}
		line.event.Key = key
		if err := appendLine("eventlog.absorb.line", target, line.event); err != nil {
			return err
		}
		present[key] = true
	}
	// A name is never reused and an audit copy is never replaced: should one hold the audit name
	// all the same, the file stays claimed and the error names both, for a human to tell apart.
	if exists, err := fileExists(audit); err != nil {
		return err
	} else if exists {
		return refusal("move a takeover file",
			"%s already holds an audit copy and a name is never reused; move one of the two out of the events tree, the other being %s",
			audit, claimed)
	}
	platform.Fault("eventlog.absorb.close", "before")
	if err := os.Rename(claimed, audit); err != nil {
		return err
	}
	platform.Fault("eventlog.absorb.close", "after")
	return nil
}

// legacyKey is the idempotency key of a moved takeover line that carries none: the digest of the
// line's own bytes and, for an identical line repeated in one file, its occurrence. The bytes are
// all such a line carries across files, so the key survives a crash and is the same when the lock's
// writer carries an already moved line into its next file.
func legacyKey(line string, seen map[string]int) string {
	n := seen[line]
	seen[line] = n + 1
	sum := sha256.Sum256([]byte(line))
	return fmt.Sprintf("legacy:%s:%d", hex.EncodeToString(sum[:]), n)
}

// freeNames returns the claimed and the audit name of one takeover file: the first suffix neither
// name has taken, because audit copies are kept and a name is never reused.
func freeNames(legacy string) (claimed, audit string, err error) {
	for n := 0; ; n++ {
		number := ""
		if n > 0 {
			number = "." + strconv.Itoa(n)
		}
		claimed, audit = legacy+migratingSuffix+number, legacy+migratedSuffix+number
		taken := false
		for _, name := range []string{claimed, audit} {
			exists, err := fileExists(name)
			if err != nil {
				return "", "", err
			}
			taken = taken || exists
		}
		if !taken {
			return claimed, audit, nil
		}
	}
}

// auditName is the audit name of a claimed file: the migrating suffix becomes the migrated one.
func auditName(claimed string) string {
	at := strings.LastIndex(claimed, migratingSuffix)
	return claimed[:at] + migratedSuffix + claimed[at+len(migratingSuffix):]
}

func fileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// chain joins the events that were never chained to the chain at their predecessor, in file
// order, and returns the chain's head: the sequence and the hash the next event continues from.
// The never-chained events are the takeover lines Q-006 hands over to this package. An event
// that already carries a hash is left exactly as it is, even where it no longer agrees with its
// predecessor: that is an integrity violation, which the engine reports (Verify) and never
// repairs (AR-REQ-0502, 03 §7). Each changed segment is one atomic write and no write depends on
// another, so a kill at any point leaves a state the next pass completes. The pass also returns
// the log's last segment, where the chain ends.
func (s Store) chain() (seq int64, prev, last string, err error) {
	t, err := s.tree()
	if err != nil {
		return 0, "", "", err
	}
	prev = strings.Repeat("0", 64) // 03 §7: the chain starts at the 64 zeros
	for _, segment := range t.segments {
		data, err := os.ReadFile(segment)
		if err != nil {
			return 0, "", "", err
		}
		text := string(data)
		source := lines(text)
		joined := append([]string(nil), source...)
		changed := false
		for i, line := range source {
			var e Event
			if !decodeEvent(line, &e) {
				continue // not an event line: kept as it is
			}
			if e.Hash == "" {
				if err := rejectFloatingPoint(e.withoutHash()); err != nil {
					return 0, "", "", err
				}
				e.Seq, e.Prev = seq+1, prev
				hash, err := hashOf(e.withoutHash())
				if err != nil {
					return 0, "", "", err
				}
				e.Hash = hash
				line, err := json.Marshal(e)
				if err != nil {
					return 0, "", "", err
				}
				joined[i], changed = string(line), true
			}
			seq, prev = e.Seq, e.Hash
		}
		if changed {
			content := strings.Join(joined, "\n")
			if strings.HasSuffix(text, "\n") {
				content += "\n"
			}
			if err := platform.AtomicWritePoint("eventlog.rechain", segment, []byte(content), 0o600); err != nil {
				return 0, "", "", err
			}
		}
	}
	return seq, prev, t.last(), nil
}

// keysOf is the set of idempotency keys in the segments.
func keysOf(segments []string) (map[string]bool, error) {
	events, _, err := readSegments(segments)
	if err != nil {
		return nil, err
	}
	present := map[string]bool{}
	for _, e := range events {
		if e.Key != "" {
			present[e.Key] = true
		}
	}
	return present, nil
}

// rejectFloatingPoint refuses a number that is not written as an integer anywhere in the event —
// the log carries integers or strings, never floating-point values (03 §5.1).
func rejectFloatingPoint(v any) error {
	switch value := v.(type) {
	case json.Number:
		if !isInteger(value) {
			return &core.Error{Code: core.ExitConfigInvalid, Op: "append event",
				Msg: fmt.Sprintf("the number %s is not an integer (03 §5.1: no floating-point values)", value)}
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

// isInteger reports whether a number is written as an integer literal: digits only.
func isInteger(n json.Number) bool {
	digits := strings.TrimPrefix(n.String(), "-")
	if digits == "" {
		return false
	}
	return strings.IndexFunc(digits, func(r rune) bool { return r < '0' || r > '9' }) < 0
}
