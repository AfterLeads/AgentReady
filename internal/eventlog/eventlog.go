// Package eventlog is the append-only, hash-chained worklog: one JSON object per line in daily files under
// state/events/YYYY/MM/DD.jsonl. The engine alone fills seq, ts, git, prev and hash.
package eventlog

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
)

// Version is the envelope version.
const Version = 1

// Genesis is the prev value of the first event.
var Genesis = "sha256:" + strings.Repeat("0", 64)

// Actor says who caused an event.
type Actor struct {
	Role    string `json:"role,omitempty"`
	Session string `json:"session,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Model   string `json:"model,omitempty"`
	OSUser  string `json:"os_user,omitempty"`
}

// Git is the repository position when the event happened.
type Git struct {
	Worktree string `json:"worktree,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Head     string `json:"head,omitempty"`
	Dirty    bool   `json:"dirty,omitempty"`
}

// Event is one worklog entry.
type Event struct {
	V       int               `json:"v"`
	Seq     int64             `json:"seq"`
	TS      string            `json:"ts"`
	Type    string            `json:"type"`
	Actor   Actor             `json:"actor"`
	Subject map[string]string `json:"subject,omitempty"`
	Data    map[string]any    `json:"data,omitempty"`
	Git     *Git              `json:"git,omitempty"`
	Key     string            `json:"key,omitempty"`
	Prev    string            `json:"prev"`
	Hash    string            `json:"hash"`
}

// Str returns a string from Data.
func (e Event) Str(k string) string {
	if v, ok := e.Data[k].(string); ok {
		return v
	}
	return ""
}

// Int returns an integer data value, whether the event was built in memory or decoded from the log.
func (e Event) Int(k string) int {
	switch v := e.Data[k].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	}
	return 0
}

// Strs returns a list-of-strings data value.
func (e Event) Strs(k string) []string {
	switch v := e.Data[k].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// Canonical encodes v with sorted object keys, no insignificant whitespace and no HTML escaping. Floating-point
// numbers are refused.
func Canonical(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var generic any
	if err := dec.Decode(&generic); err != nil {
		return nil, err
	}
	if err := noFloats(generic); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(generic); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func noFloats(v any) error {
	switch t := v.(type) {
	case json.Number:
		if strings.ContainsAny(string(t), ".eE") {
			return fmt.Errorf("floating-point number %s is not allowed", t)
		}
	case map[string]any:
		for _, x := range t {
			if err := noFloats(x); err != nil {
				return err
			}
		}
	case []any:
		for _, x := range t {
			if err := noFloats(x); err != nil {
				return err
			}
		}
	}
	return nil
}

// HashOf returns "sha256:<hex>" of the canonical form of v.
func HashOf(v any) (string, error) {
	b, err := Canonical(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// ComputeHash returns the hash of an event: SHA-256 of its canonical form without the hash field.
func ComputeHash(e Event) (string, error) {
	raw, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return "", err
	}
	delete(m, "hash")
	return HashOf(m)
}

// Log is the worklog of one vault.
type Log struct {
	Dir   string // state/events
	Clock core.Clock
}

// Tip is the position of the last event.
type Tip struct {
	Seq  int64
	Hash string
}

// files returns the daily files in chronological order.
func (l Log) files() ([]string, error) {
	var out []string
	err := platform.Walk(l.Dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return filepath.SkipAll
			}
			return err
		}
		if !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// LastEvent returns the last complete event, or ok=false for an empty log.
func (l Log) LastEvent() (Event, bool, error) {
	files, err := l.files()
	if err != nil {
		return Event{}, false, err
	}
	for i := len(files) - 1; i >= 0; i-- {
		b, err := os.ReadFile(files[i])
		if err != nil {
			return Event{}, false, err
		}
		if i := bytes.LastIndexByte(b, '\n'); i < len(b)-1 {
			b = b[:i+1] // ignore an interrupted last line
		}
		lines := bytes.Split(bytes.TrimRight(b, "\n"), []byte("\n"))
		for j := len(lines) - 1; j >= 0; j-- {
			if len(bytes.TrimSpace(lines[j])) == 0 {
				continue
			}
			var e Event
			if err := json.Unmarshal(lines[j], &e); err != nil {
				return Event{}, false, core.M("AR-E1001", "{seq}", "after the last good one", "{reason}", "the last line of "+filepath.Base(files[i])+" is not valid JSON")
			}
			return e, true, nil
		}
	}
	return Event{}, false, nil
}

// Tip returns the sequence number and hash of the last event.
func (l Log) Tip() (Tip, error) {
	e, ok, err := l.LastEvent()
	if err != nil || !ok {
		return Tip{Seq: 0, Hash: Genesis}, err
	}
	return Tip{Seq: e.Seq, Hash: e.Hash}, nil
}

// Append completes the envelope of each event (v, seq, ts, prev, hash) and appends it with a durable write. The caller
// holds the vault lock. The completed events are returned.
func (l Log) Append(events ...Event) ([]Event, error) {
	tip, err := l.Tip()
	if err != nil {
		return nil, err
	}
	now := l.Clock.Now()
	path := filepath.Join(l.Dir, now.Format("2006"), now.Format("01"), now.Format("02")+".jsonl")
	// Files are read in name order, so an event never goes into a file older than the newest one: when the clock
	// steps back (a corrected system clock, or two writers with different clocks) it joins the newest file, which
	// keeps reading order and sequence order the same.
	if files, err := l.files(); err != nil {
		return nil, err
	} else if n := len(files); n > 0 && path < files[n-1] {
		path = files[n-1]
	}
	if err := platform.MkdirAll(filepath.Dir(path)); err != nil {
		return nil, core.M("AR-E0106", "{path}", path, "{reason}", err.Error())
	}
	var buf bytes.Buffer
	out := make([]Event, 0, len(events))
	for _, e := range events {
		e.V = Version
		e.Seq = tip.Seq + 1
		e.TS = core.FormatTime(now)
		e.Prev = tip.Hash
		h, err := ComputeHash(e)
		if err != nil {
			return nil, core.Internal(fmt.Errorf("event %s: %w", e.Type, err))
		}
		e.Hash = h
		line, err := Canonical(e)
		if err != nil {
			return nil, core.Internal(err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
		tip = Tip{Seq: e.Seq, Hash: e.Hash}
		out = append(out, e)
	}
	if err := platform.AppendSync(path, buf.Bytes()); err != nil {
		return nil, core.M("AR-E0106", "{path}", path, "{reason}", err.Error())
	}
	return out, nil
}

// Each calls fn for every event in order. It stops at the first error.
func (l Log) Each(fn func(Event) error) error {
	files, err := l.files()
	if err != nil {
		return err
	}
	for _, f := range files {
		if err := eachIn(f, fn); err != nil {
			return err
		}
	}
	return nil
}

func eachIn(path string, fn func(Event) error) error {
	fh, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = fh.Close() }()
	r := bufio.NewReaderSize(fh, 64*1024)
	n := 0
	for {
		line, err := r.ReadBytes('\n')
		if err == io.EOF && len(line) > 0 {
			return nil // an interrupted last line was never written as an event; RepairTornTail removes it
		}
		if len(bytes.TrimSpace(line)) > 0 {
			n++
			var e Event
			if uerr := json.Unmarshal(line, &e); uerr != nil {
				return core.M("AR-E1001", "{seq}", fmt.Sprintf("line %d of %s", n, filepath.Base(path)), "{reason}", "the line is not valid JSON")
			}
			if ferr := fn(e); ferr != nil {
				return ferr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// EachFrom calls fn for every event from the daily file that holds sequence number seq onwards, in order: the
// events before seq in that file come too, the files before it are not read. With seq 0 it is Each.
func (l Log) EachFrom(seq int64, fn func(Event) error) error {
	files, err := l.files()
	if err != nil {
		return err
	}
	start := 0
	if seq > 0 {
		for i := len(files) - 1; i >= 0; i-- {
			first, ok, err := firstSeq(files[i])
			if err != nil {
				return err
			}
			if ok && first <= seq {
				start = i
				break
			}
		}
	}
	for _, f := range files[start:] {
		if err := eachIn(f, fn); err != nil {
			return err
		}
	}
	return nil
}

// firstSeq reads the sequence number of the first event of a daily file.
func firstSeq(path string) (int64, bool, error) {
	fh, err := os.Open(path)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = fh.Close() }()
	line, err := bufio.NewReaderSize(fh, 64*1024).ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, false, err
	}
	var head struct {
		Seq int64 `json:"seq"`
	}
	if len(bytes.TrimSpace(line)) == 0 || json.Unmarshal(line, &head) != nil {
		return 0, false, nil
	}
	return head.Seq, true, nil
}

// Last returns up to n of the newest complete events, oldest first, reading the daily files from the newest back
// and decoding only the lines it returns, so its cost does not grow with the log. An interrupted last line is left
// out, as Each leaves it out.
func (l Log) Last(n int) ([]Event, error) {
	if n <= 0 {
		return nil, nil
	}
	files, err := l.files()
	if err != nil {
		return nil, err
	}
	var lines [][]byte // newest first
	for i := len(files) - 1; i >= 0 && len(lines) < n; i-- {
		b, err := os.ReadFile(files[i])
		if err != nil {
			return nil, err
		}
		if len(b) > 0 && b[len(b)-1] != '\n' { // an interrupted last line
			if j := bytes.LastIndexByte(b, '\n'); j >= 0 {
				b = b[:j+1]
			} else {
				b = nil
			}
		}
		parts := bytes.Split(bytes.TrimRight(b, "\n"), []byte{'\n'})
		for k := len(parts) - 1; k >= 0 && len(lines) < n; k-- {
			if len(bytes.TrimSpace(parts[k])) > 0 {
				lines = append(lines, parts[k])
			}
		}
	}
	out := make([]Event, len(lines))
	for i, line := range lines {
		if err := json.Unmarshal(line, &out[len(lines)-1-i]); err != nil {
			return nil, core.M("AR-E1001", "{seq}", "near the end", "{reason}", "a line is not valid JSON")
		}
	}
	return out, nil
}

// All returns every event (tests and small vaults).
func (l Log) All() ([]Event, error) {
	var out []Event
	err := l.Each(func(e Event) error { out = append(out, e); return nil })
	return out, err
}

// Problem is one integrity finding of Verify.
type Problem struct {
	Seq    int64  `json:"seq"`
	File   string `json:"file"`
	Reason string `json:"reason"`
}

// Verification is the result of Verify.
type Verification struct {
	Events   int64     `json:"events"`
	Files    int       `json:"files"`
	Tip      string    `json:"tip"`
	Problems []Problem `json:"problems"`
}

// Verify checks every line: valid JSON, consecutive sequence numbers, the chain of prev values and every hash.
func (l Log) Verify() (Verification, error) {
	files, err := l.files()
	if err != nil {
		return Verification{}, err
	}
	v := Verification{Files: len(files), Tip: Genesis, Problems: []Problem{}}
	var seq int64
	prev := Genesis
	for _, f := range files {
		rel := filepath.ToSlash(strings.TrimPrefix(f, l.Dir+string(filepath.Separator)))
		b, err := os.ReadFile(f)
		if err != nil {
			return v, err
		}
		if len(b) > 0 && b[len(b)-1] != '\n' {
			v.Problems = append(v.Problems, Problem{Seq: seq + 1, File: rel, Reason: "the last line is incomplete (an interrupted write); 'agentready doctor --fix' repairs it"})
		}
		for _, line := range bytes.Split(b, []byte("\n")) {
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			var e Event
			if err := json.Unmarshal(line, &e); err != nil {
				if !bytes.HasSuffix(b, line) || b[len(b)-1] == '\n' {
					v.Problems = append(v.Problems, Problem{Seq: seq + 1, File: rel, Reason: "line is not valid JSON"})
				}
				continue
			}
			v.Events++
			if e.Seq != seq+1 {
				v.Problems = append(v.Problems, Problem{Seq: e.Seq, File: rel, Reason: fmt.Sprintf("expected sequence number %d", seq+1)})
			}
			if e.Prev != prev {
				v.Problems = append(v.Problems, Problem{Seq: e.Seq, File: rel, Reason: "prev does not match the hash of the event before it"})
			}
			if h, err := ComputeHash(e); err != nil || h != e.Hash {
				v.Problems = append(v.Problems, Problem{Seq: e.Seq, File: rel, Reason: "hash does not match the content (the event was changed after it was written)"})
			}
			seq, prev = e.Seq, e.Hash
		}
	}
	v.Tip = prev
	return v, nil
}

// RepairTornTail removes an incomplete last line left by an interrupted write. It reports what it removed.
func (l Log) RepairTornTail() (removed string, err error) {
	files, err := l.files()
	if err != nil || len(files) == 0 {
		return "", err
	}
	f := files[len(files)-1]
	b, err := os.ReadFile(f)
	if err != nil {
		return "", err
	}
	if len(b) == 0 || b[len(b)-1] == '\n' {
		return "", nil
	}
	cut := bytes.LastIndexByte(b, '\n') + 1
	if err := platform.TruncateTo(f, int64(cut)); err != nil {
		return "", err
	}
	return string(b[cut:]), nil
}
