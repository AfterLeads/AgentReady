package state

import "github.com/afterleads/agentready/internal/eventlog"

// Reducers of the item and plan event types.
func init() {
	On("item.created", func(s *Snapshot, e eventlog.Event) {
		if id := e.Subject["item"]; id != "" {
			s.Items[id] = e.Str("file")
		}
	})
	On("register.updated", func(*Snapshot, eventlog.Event) {})
}
