package engine

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
)

// AuditTypes are the event types of the audit trail: what the guard denied or asked about, what was
// requested and decided, what a hook blocked, escalations, integrity findings, the policy and the emergency stop.
var AuditTypes = []string{
	"guard.decision", "hook.blocked",
	"approval.requested", "approval.decided", "approval.consumed", "approval.cancelled", "approval.expired", "approval.invalidated",
	"request.ran",
	"escalation.opened", "escalation.resolved", "escalation.settled", "integrity.violation",
	"policy.adopted", "policy.approved", "policy.tightened",
	"stop.set", "stop.cleared",
	"mandate.granted", "mandate.revoked", "lazy.switched",
}

// auditDetail names the data keys shown for each audit event, in order.
var auditDetail = map[string][]string{
	"guard.decision":       {"decision", "tool", "category", "rule", "segment"},
	"hook.blocked":         {"hook", "code", "what"},
	"approval.requested":   {"kind", "expires_at"},
	"approval.decided":     {"kind", "approved", "channel"},
	"approval.consumed":    {"by"},
	"approval.cancelled":   {"kind", "reason"},
	"approval.expired":     {},
	"approval.invalidated": {"kind", "reason"},
	"request.ran":          {"request", "outcome"},
	"escalation.opened":    {"kind", "cause"},
	"escalation.resolved":  {"decision", "channel"},
	"escalation.settled":   {"by"},
	"integrity.violation":  {"check", "cause", "commit"},
	"policy.adopted":       {"by", "hash"},
	"policy.approved":      {"by", "hash", "weakens"},
	"policy.tightened":     {"from", "hash"},
	"stop.set":             {"reason"},
	"stop.cleared":         {"channel"},
	"mandate.granted":      {"revision"},
	"mandate.revoked":      {"reason"},
	"lazy.switched":        {"on", "channel"},
}

// AuditEntry is one line of the audit report.
type AuditEntry struct {
	Seq     int64             `json:"seq"`
	TS      string            `json:"ts"`
	Type    string            `json:"type"`
	Actor   string            `json:"actor"`
	Subject map[string]string `json:"subject"`
	Detail  string            `json:"detail"`
}

// AuditReport is the audit trail since a point, with the worklog's integrity.
type AuditReport struct {
	Since   string         `json:"since"`
	Entries []AuditEntry   `json:"entries"`
	Counts  map[string]int `json:"counts"`
	Intact  bool           `json:"intact"`
	Events  int64          `json:"events"`
	Problem string         `json:"problem,omitempty"`
}

var auditDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(T.*)?$`)

// Audit lists the audit events of the worklog. since is empty, an event sequence number or a date or timestamp
// (YYYY-MM-DD or RFC 3339, compared with the events' UTC times). types narrows the list to type prefixes.
func (e *Engine) Audit(since string, types []string) (*AuditReport, error) {
	var seq int64
	date := ""
	switch {
	case since == "":
	case auditDate.MatchString(since):
		date = auditDateKey(since)
	default:
		n, err := strconv.ParseInt(since, 10, 64)
		if err != nil || n < 1 {
			return nil, core.M("AR-E0005", "{value}", since, "{name}", "--since", "{reason}", "it is neither an event number nor a date", "{allowed}", "an event number such as 120, a date such as 2026-01-31, or an RFC 3339 time")
		}
		seq = n
	}
	wanted := map[string]bool{}
	for _, t := range AuditTypes {
		wanted[t] = true
	}
	keep := func(typ string) bool {
		if !wanted[typ] {
			return false
		}
		if len(types) == 0 {
			return true
		}
		for _, p := range types {
			if strings.HasPrefix(typ, p) {
				return true
			}
		}
		return false
	}
	r := &AuditReport{Since: since, Entries: []AuditEntry{}, Counts: map[string]int{}}
	err := e.Log.Each(func(ev eventlog.Event) error {
		if ev.Seq < seq || (date != "" && ev.TS < date) || !keep(ev.Type) {
			return nil
		}
		who := ev.Actor.Session
		if who == "" {
			who = ev.Actor.Role
		}
		subj := ev.Subject
		if subj == nil {
			subj = map[string]string{}
		}
		r.Entries = append(r.Entries, AuditEntry{Seq: ev.Seq, TS: ev.TS, Type: ev.Type, Actor: who, Subject: subj, Detail: auditLine(ev)})
		r.Counts[ev.Type]++
		return nil
	})
	if err != nil {
		return nil, err
	}
	v, err := e.Log.Verify()
	if err != nil {
		return nil, err
	}
	r.Events, r.Intact = v.Events, len(v.Problems) == 0
	if !r.Intact {
		r.Problem = fmt.Sprintf("event %d: %s", v.Problems[0].Seq, v.Problems[0].Reason)
	}
	return r, nil
}

// auditDateKey is the form of --since that compares with the events' times as text: a date as given, a time in UTC,
// since a time with an offset (2026-01-31T10:00:00+02:00) would otherwise compare by its local clock.
func auditDateKey(since string) string {
	if t, err := core.ParseTime(since); err == nil && strings.Contains(since, "T") {
		return core.FormatTime(t)
	}
	return since
}

// auditLine renders the data keys of an audit event that a reader needs, as key=value pairs.
func auditLine(ev eventlog.Event) string {
	var parts []string
	for _, k := range auditDetail[ev.Type] {
		v, ok := ev.Data[k]
		if !ok || v == nil || v == "" {
			continue
		}
		s := fmt.Sprint(v)
		if list, ok := v.([]any); ok {
			items := make([]string, 0, len(list))
			for _, x := range list {
				items = append(items, fmt.Sprint(x))
			}
			s = strings.Join(items, "; ")
		}
		// An agent writes some of these values (a reason, a cause): no control character or reordering mark reaches
		// the terminal, and a long value is cut between characters, never inside one.
		s = approval.Printable(s)
		if r := []rune(s); len(r) > 80 {
			s = string(r[:77]) + "..."
		}
		parts = append(parts, k+"="+s)
	}
	return strings.Join(parts, " ")
}

// SortedAuditCounts returns the counted types in the order of AuditTypes.
func SortedAuditCounts(c map[string]int) []string {
	var out []string
	for _, t := range AuditTypes {
		if c[t] > 0 {
			out = append(out, fmt.Sprintf("%s %d", t, c[t]))
		}
	}
	return out
}
