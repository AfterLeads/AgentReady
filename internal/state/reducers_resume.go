package state

import "github.com/afterleads/agentready/internal/eventlog"

func init() {
	On("integrity.violation", func(*Snapshot, eventlog.Event) {}) // the escalation it opens carries the state
	On("handoff.recorded", func(*Snapshot, eventlog.Event) {})    // the record is a file; the session carries the rest
	// A dropped link takes the implementation facet with it: the task is no longer done.
	On("commit.unlinked", func(s *Snapshot, e eventlog.Event) {
		t := s.task(e.Subject["task"], e.Subject["feature"])
		c := e.Str("commit")
		kept := t.Commits[:0]
		for _, x := range t.Commits {
			if x != c {
				kept = append(kept, x)
			}
		}
		t.Commits = kept
		if t.Work == "done" {
			t.Work, t.DoneAt = "active", ""
		}
	})
}
