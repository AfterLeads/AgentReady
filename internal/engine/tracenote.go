package engine

import (
	"strings"
)

// TraceRef holds the trace notes: one note per commit made in an agent session.
const TraceRef = "refs/notes/agentready"

// traceNote is the note for a commit made in an agent session, or "" when no agent session is in use. It holds
// identifiers only, never titles, so it can travel with the commit like any other note.
func (e *Engine) traceNote(branch string) string {
	a := e.Actor()
	if a.Session == "" || a.Role == "human" {
		return ""
	}
	var b strings.Builder
	b.WriteString("agentready trace\n")
	field := func(k, v string) {
		if v != "" {
			b.WriteString(k + ": " + v + "\n")
		}
	}
	field("session", a.Session)
	field("tool", a.Tool)
	field("model", a.Model)
	field("role", a.Role)
	field("branch", branch)
	field("feature", e.featureOfBranch(branch))
	field("task", e.leasedTask(a.Session))
	field("at", e.Stamp())
	return b.String()
}

// writeTraceNote notes the commit, best effort: a note that cannot be written never gets in the way of the commit.
func (e *Engine) writeTraceNote(head, branch string) {
	if !e.Cfg.Evidence.TraceNotes {
		return
	}
	if note := e.traceNote(branch); note != "" {
		_ = e.Work.AddNote(TraceRef, head, note)
	}
}
