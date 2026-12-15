package engine

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/memory"
	"github.com/afterleads/agentready/internal/memory/secrets"
)

// InboxFile holds quick notes until they are promoted to memory or discarded.
const InboxFile = "state/inbox.jsonl"

// Inbox reads every note with its triage.
func (e *Engine) Inbox() ([]memory.Note, error) {
	b, err := os.ReadFile(e.V.Path(filepath.FromSlash(InboxFile)))
	if err != nil && !os.IsNotExist(err) {
		return nil, core.Internal(err)
	}
	return memory.ReadInbox(b), nil
}

// UntriagedNotes are the notes that session end reports.
func (e *Engine) UntriagedNotes() []memory.Note {
	ns, err := e.Inbox()
	if err != nil {
		return nil
	}
	return memory.Untriaged(ns)
}

func (e *Engine) inboxNote(id string) (*memory.Note, error) {
	ns, err := e.Inbox()
	if err != nil {
		return nil, err
	}
	for _, n := range ns {
		if n.ID == id {
			if n.Triaged != "" {
				return nil, core.M("AR-E0616", "{note}", id, "{how}", n.Triaged)
			}
			return &n, nil
		}
	}
	return nil, notFound(id, "inbox note", "list the notes with 'agentready memory candidates'")
}

// MemoryNote adds a quick note to the inbox: something worth keeping that is not yet an entry.
func (e *Engine) MemoryNote(text string, tags []string) (*memory.Note, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, core.M("AR-E0709", "{what}", "memory note", "{need}", "the text", "{why}", "a note keeps one observation", "{do}", "run 'agentready memory note \"…\"'")
	}
	for _, f := range secrets.Scan("inbox", text) {
		return nil, core.M("AR-E0612", "{rule}", f.Rule)
	}
	var n *memory.Note
	err := e.Mutate("memory note", func(t *Tx) error {
		ns, err := e.Inbox()
		if err != nil {
			return err
		}
		n = &memory.Note{ID: "NOTE-" + pad4(len(ns)+1), Text: text, Tags: lowerAll(tags), Session: e.ActorName(), At: e.Stamp()}
		for taken := map[string]bool{}; ; {
			for _, x := range ns {
				taken[x.ID] = true
			}
			if !taken[n.ID] {
				break
			}
			n.ID += "a"
		}
		if err := e.V.AppendJSONL(InboxFile, n); err != nil {
			return err
		}
		if err := t.Emit(eventlog.Event{Type: "memory.noted", Subject: map[string]string{"note": n.ID}, Data: map[string]any{"tags": n.Tags}}); err != nil {
			return err
		}
		t.Commit("memory note " + n.ID)
		return nil
	})
	return n, err
}

// PromoteInput files a note as an entry.
type PromoteInput struct {
	Note string
	MemoryInput
}

// PromoteResult is the entry a note became and the note's tags that the vocabulary does not know.
type PromoteResult struct {
	Note    string        `json:"note"`
	Entry   *memory.Entry `json:"entry"`
	Dropped []string      `json:"dropped_tags"`
}

// MemoryPromote turns a note into an entry with provenance: by default the note's text, tags, session and date.
// The confidence class is always chosen by whoever promotes it.
func (e *Engine) MemoryPromote(in PromoteInput) (*PromoteResult, error) {
	n, err := e.inboxNote(in.Note)
	if err != nil {
		return nil, err
	}
	m := in.MemoryInput
	if m.Title == "" {
		m.Title = firstWords(n.Text, 8)
	}
	if m.Body == "" {
		m.Body = n.Text
	}
	if m.Src == "" {
		m.Src = "session"
	}
	res := &PromoteResult{Note: n.ID, Dropped: []string{}}
	if len(m.Tags) == 0 {
		var vocab []string
		if ix, err := os.ReadFile(e.V.Path("memory", "INDEX.md")); err == nil {
			vocab = memory.ParseIndex(ix).Tags
		}
		kept, dropped := memory.KnownTags(vocab, n.Tags)
		m.Tags = kept
		if dropped != nil {
			res.Dropped = dropped
		}
	}
	if n.Session != "" {
		m.By = n.Session
	}
	if len(n.At) >= 10 {
		m.At = n.At[:10]
	}
	err = e.Mutate("memory promote", func(t *Tx) error {
		ents, err := e.addEntries(t, []MemoryInput{m})
		if err != nil {
			return err
		}
		res.Entry = &ents[0]
		if err := e.V.AppendJSONL(InboxFile, memory.Note{ID: n.ID, Triaged: "promoted", Entry: res.Entry.ID, At: e.Stamp()}); err != nil {
			return err
		}
		if err := t.Emit(eventlog.Event{Type: "memory.triaged", Subject: map[string]string{"note": n.ID}, Data: map[string]any{"result": "promoted", "entry": res.Entry.ID}}); err != nil {
			return err
		}
		t.Commit("memory promote " + n.ID + " to " + res.Entry.ID + " in " + res.Entry.File)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// MemoryDiscard closes a note without an entry, with the reason.
func (e *Engine) MemoryDiscard(id, reason string) (*memory.Note, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, core.M("AR-E0709", "{what}", "memory discard", "{need}", "--reason", "{why}", "a discarded note keeps why it was not worth an entry", "{do}", "pass --reason \"…\"")
	}
	n, err := e.inboxNote(id)
	if err != nil {
		return nil, err
	}
	err = e.Mutate("memory discard", func(t *Tx) error {
		if err := e.V.AppendJSONL(InboxFile, memory.Note{ID: n.ID, Triaged: "discarded", Reason: reason, At: e.Stamp()}); err != nil {
			return err
		}
		if err := t.Emit(eventlog.Event{Type: "memory.triaged", Subject: map[string]string{"note": n.ID}, Data: map[string]any{"result": "discarded"}}); err != nil {
			return err
		}
		t.Commit("memory discard " + n.ID + ": " + reason)
		return nil
	})
	n.Triaged, n.Reason = "discarded", reason
	return n, err
}

// SupersedeResult names the old entry, its successor and where the old text went.
type SupersedeResult struct {
	Old       string        `json:"old"`
	New       string        `json:"new"`
	Successor *memory.Entry `json:"successor,omitempty"`
	History   string        `json:"history"`
}

// MemorySupersede replaces an entry. The successor is either written now, from in (in the old entry's
// file and section by default, with supersedes set), or an existing entry named by by. The old entry moves to
// history/superseded-YYYY.md with a link to its successor; the vault's git history keeps every version.
func (e *Engine) MemorySupersede(old, by string, in MemoryInput) (*SupersedeResult, error) {
	v, err := e.LoadMemory()
	if err != nil {
		return nil, err
	}
	var target *memory.Entry
	for i := range v.Entries {
		if v.Entries[i].ID == old {
			target = &v.Entries[i]
		}
	}
	if target == nil {
		return nil, notFound(old, "memory entry", "list the live entries with 'agentready memory list'")
	}
	if by != "" {
		found := false
		for _, x := range v.Entries {
			found = found || (x.ID == by && by != old)
		}
		if !found {
			return nil, notFound(by, "memory entry", "name a live entry other than "+old+", or write the successor with --title and --body")
		}
	} else if strings.TrimSpace(in.Title) == "" {
		return nil, core.M("AR-E0709", "{what}", "memory supersede", "{need}", "--by <entry> or --title and --body", "{why}", "a superseded entry links its successor", "{do}", "run 'agentready memory supersede "+old+" --by AR-MEM-…' or write the new fact with --title, --body, --conf and --src")
	}
	res := &SupersedeResult{Old: old, History: "history/superseded-" + e.Now().UTC().Format("2006") + ".md"}
	err = e.Mutate("memory supersede", func(t *Tx) error {
		rel := "memory/" + target.File
		data, err := os.ReadFile(e.V.Path(filepath.FromSlash(rel)))
		if err != nil {
			return core.Internal(err)
		}
		rest, block, ok := memory.Remove(data, target.File, old)
		if !ok {
			return notFound(old, "memory entry", "list the live entries with 'agentready memory list'")
		}
		if err := e.V.Write(rel, rest); err != nil {
			return err
		}
		res.New = by
		if by == "" {
			if in.File == "" {
				in.File, in.Section = target.File, target.Section
			}
			if in.Key == "" {
				in.Key = target.Key
			}
			if len(in.Tags) == 0 {
				in.Tags = target.Tags
			}
			in.Supersedes = old
			ents, err := e.addEntries(t, []MemoryInput{in})
			if err != nil {
				return err
			}
			res.New, res.Successor = ents[0].ID, &ents[0]
		}
		hist := "memory/" + res.History
		have, err := os.ReadFile(e.V.Path(filepath.FromSlash(hist)))
		if err != nil && !os.IsNotExist(err) {
			return core.Internal(err)
		}
		if len(have) == 0 {
			have = []byte("# Superseded entries " + e.Now().UTC().Format("2006") + "\n" + ActiveMarker + "\n")
		}
		link := "Superseded by " + res.New + " on " + e.Now().UTC().Format("2006-01-02") + " (was in " + target.File + "; see " + successorFile(res, v.Entries) + ").\n"
		if err := e.V.Write(hist, []byte(strings.TrimRight(string(have), "\n")+"\n\n"+strings.TrimRight(block, "\n")+"\n"+link)); err != nil {
			return err
		}
		if err := t.Emit(eventlog.Event{Type: "memory.superseded", Subject: map[string]string{"memory": old}, Data: map[string]any{"by": res.New, "file": target.File}}); err != nil {
			return err
		}
		t.Commit("memory supersede " + old + " by " + res.New)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func successorFile(r *SupersedeResult, es []memory.Entry) string {
	if r.Successor != nil {
		return r.Successor.File
	}
	for _, x := range es {
		if x.ID == r.New {
			return x.File
		}
	}
	return "memory"
}

func lowerAll(xs []string) []string {
	out := []string{}
	for _, x := range xs {
		if x = strings.ToLower(strings.TrimSpace(x)); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func firstWords(s string, n int) string {
	w := strings.Fields(s)
	if len(w) > n {
		return strings.Join(w[:n], " ") + "…"
	}
	return strings.Join(w, " ")
}

func pad4(n int) string {
	s := strconv.Itoa(n)
	for len(s) < 4 {
		s = "0" + s
	}
	return s
}
