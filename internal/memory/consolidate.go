package memory

import (
	"encoding/json"
	"sort"
	"strings"
)

// Note is a quick note in the inbox (state/inbox.jsonl). Triage lines carry the note's identifier and a
// Triaged value; the latest line for an identifier wins.
type Note struct {
	ID      string   `json:"id"`
	Text    string   `json:"text,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	Session string   `json:"session,omitempty"`
	At      string   `json:"at,omitempty"`
	Triaged string   `json:"triaged,omitempty"` // promoted | discarded
	Entry   string   `json:"entry,omitempty"`   // the entry a promoted note became
	Reason  string   `json:"reason,omitempty"`  // why a note was discarded
}

// ReadInbox folds the inbox lines into notes in the order they were taken. Unreadable lines are skipped: the inbox
// is a convenience, and a torn last line must not block triage.
func ReadInbox(data []byte) []Note {
	var order []string
	notes := map[string]*Note{}
	for _, l := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		var n Note
		if json.Unmarshal([]byte(l), &n) != nil || n.ID == "" {
			continue
		}
		cur, ok := notes[n.ID]
		if !ok {
			order = append(order, n.ID)
			c := n
			notes[n.ID] = &c
			continue
		}
		if n.Text != "" {
			cur.Text, cur.Tags, cur.Session, cur.At = n.Text, n.Tags, n.Session, n.At
		}
		if n.Triaged != "" {
			cur.Triaged, cur.Entry, cur.Reason = n.Triaged, n.Entry, n.Reason
		}
	}
	out := make([]Note, 0, len(order))
	for _, id := range order {
		out = append(out, *notes[id])
	}
	return out
}

// Untriaged returns the notes that are neither promoted nor discarded.
func Untriaged(ns []Note) []Note {
	out := []Note{}
	for _, n := range ns {
		if n.Triaged == "" {
			out = append(out, n)
		}
	}
	return out
}

// Remove cuts an entry out of a file: from its heading to its metadata line and the blank line after it. It returns
// the new file and the entry's text.
func Remove(data []byte, file, id string) ([]byte, string, bool) {
	es, _ := Parse(file, data)
	var e *Entry
	for i := range es {
		if es[i].ID == id {
			e = &es[i]
		}
	}
	if e == nil {
		return data, "", false
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	start, end := e.Line-1, e.Line
	for end < len(lines) {
		end++
		if metaRE.MatchString(strings.TrimSpace(lines[end-1])) {
			break
		}
		if end < len(lines) && (strings.HasPrefix(lines[end], "#")) {
			break
		}
	}
	block := strings.Join(lines[start:end], "\n") + "\n"
	if end < len(lines) && strings.TrimSpace(lines[end]) == "" {
		end++
	}
	rest := append(append([]string{}, lines[:start]...), lines[end:]...)
	return []byte(strings.Join(rest, "\n")), block, true
}

// KnownTags keeps the tags that the vocabulary allows; nil vocabulary keeps all.
func KnownTags(vocab, tags []string) (kept, dropped []string) {
	for _, t := range tags {
		if vocab == nil || TagKnown(vocab, t) {
			kept = append(kept, t)
		} else {
			dropped = append(dropped, t)
		}
	}
	sort.Strings(dropped)
	return kept, dropped
}
