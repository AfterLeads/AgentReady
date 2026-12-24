package engine

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/afterleads/agentready/internal/eventlog"
)

// TestAuditLineShowsAgentTextSafely: a reason an agent wrote reaches the audit report without control characters, and
// a long value in Arabic is cut between characters.
func TestAuditLineShowsAgentTextSafely(t *testing.T) {
	ev := eventlog.Event{Type: "approval.cancelled", Data: map[string]any{"kind": "request",
		"reason": "withdrawn\n  9999 2026-01-01 stop.cleared human \x1b[2Kforged"}}
	line := auditLine(ev)
	if strings.ContainsAny(line, "\n\x1b") {
		t.Fatalf("the audit line carries control characters: %q", line)
	}
	long := strings.Repeat("سبب ", 40)
	line = auditLine(eventlog.Event{Type: "approval.cancelled", Data: map[string]any{"reason": long}})
	if !utf8.ValidString(line) || !strings.HasSuffix(line, "...") {
		t.Fatalf("a long Arabic reason was cut inside a character: %q", line)
	}
}

// TestAuditSinceComparesTimesInUTC: a --since time with an offset is compared with the events' UTC times in UTC.
func TestAuditSinceComparesTimesInUTC(t *testing.T) {
	if got := auditDateKey("2026-01-31T10:00:00+02:00"); got != "2026-01-31T08:00:00.000Z" {
		t.Fatalf("auditDateKey = %q, want the UTC time", got)
	}
	if got := auditDateKey("2026-01-31"); got != "2026-01-31" {
		t.Fatalf("a date changed: %q", got)
	}
}
