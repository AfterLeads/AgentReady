package state

// Session is what the snapshot holds of one session (03 §6): what it was started with, where, and
// how it ended. Ended is empty while the session is live.
type Session struct {
	ID       string `json:"id"`
	Tool     string `json:"tool"`
	Model    string `json:"model"`
	Role     string `json:"role"`
	Host     string `json:"host"`
	Worktree string `json:"worktree"`
	Started  string `json:"started"`
	Ended    string `json:"ended"`
	Note     string `json:"note"`
}

// Sessions returns every session of the snapshot by its identifier. A record the snapshot holds
// in another form is read as far as it goes and never fails the read: a field that is no text is
// empty, and a record that is no object is a session with nothing known of it but its end. The
// snapshot is read, never changed.
func Sessions(snap Snapshot) map[string]Session {
	out := map[string]Session{}
	for id, raw := range object(snap.Data, "sessions") {
		record, _ := raw.(map[string]any)
		out[id] = Session{
			ID: id, Tool: text(record["tool"]), Model: text(record["model"]), Role: text(record["role"]),
			Host: text(record["host"]), Worktree: text(record["worktree"]), Started: text(record["started"]),
			Ended: text(record["ended"]), Note: text(record["note"]),
		}
	}
	return out
}

// ActiveSession returns the live session of a worktree: empty when it has none.
func ActiveSession(snap Snapshot, worktree string) string {
	return text(object(snap.Data, "active_sessions")[worktree])
}

// object returns the object at data[key]; nil when it holds none. A nil map is read as empty.
func object(data map[string]any, key string) map[string]any {
	m, _ := data[key].(map[string]any)
	return m
}
