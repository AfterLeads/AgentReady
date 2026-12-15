package approval

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/config"
)

// Policy is the effective approval policy: it comes from the autonomy profile and the approval
// settings, which override it.
type Policy struct {
	Granularity      string   `json:"granularity"` // feature or phase
	ExpiryHours      int      `json:"expiry_hours"`
	RequireHumanTest bool     `json:"require_human_test"`
	Channels         []string `json:"channels"`
	Auto             bool     `json:"auto"` // approvals are granted without a human (profile sandbox only)
}

// PolicyOf reads the policy from a configuration.
func PolicyOf(c config.Config) Policy {
	p := Policy{Granularity: c.Approval.Granularity, ExpiryHours: c.Approval.ExpiryHours, RequireHumanTest: c.Approval.RequireHumanTest,
		Channels: append([]string{}, c.Approval.Channels...)}
	if p.Granularity == "" {
		p.Granularity = "feature"
	}
	if p.ExpiryHours <= 0 {
		p.ExpiryHours = 72
	}
	for _, ch := range p.Channels {
		if ch == "auto" && c.Profile == "sandbox" {
			p.Auto = true
		}
	}
	return p
}

// Accepts reports whether a channel may decide.
func (p Policy) Accepts(channel string) bool {
	for _, ch := range p.Channels {
		if ch == channel {
			return true
		}
	}
	return false
}

// ExpiresAt is the expiry of an approval requested at t.
func (p Policy) ExpiresAt(t time.Time) time.Time {
	return t.Add(time.Duration(p.ExpiryHours) * time.Hour)
}

// IsExpired reports whether the record's expiry has passed at now. A record without a valid expiry is expired.
func IsExpired(r *Record, now time.Time) bool {
	t, err := time.Parse(time.RFC3339, r.ExpiresAt)
	return err != nil || !now.Before(t)
}

// HumanTestOK reports whether a feature's human test satisfies the policy: with require_human_test the card needs
// steps or the documented reason why none are needed.
func (p Policy) HumanTestOK(steps int, none string) bool {
	return !p.RequireHumanTest || steps > 0 || strings.TrimSpace(none) != ""
}

// Card renders the approval card.
func Card(r *Record) string {
	var b strings.Builder
	line := func(label, text string) { fmt.Fprintf(&b, "%-8s: %s\n", label, text) }
	fmt.Fprintf(&b, "AgentReady approval needed — %s (%s)\n", r.ID, Headline(r))
	if r.Summary.Sandbox {
		b.WriteString("SANDBOX: no human approval — this project approves automatically after a PASS review\n")
	}
	s := r.Subject
	switch {
	case r.Request != nil:
		q := r.Request
		line("Effect", q.Effect)
		line("Exact", q.Exact)
		for _, w := range q.Weakens {
			line("", "· "+w)
		}
		line("Risk", q.Risk)
		line("Reason", q.Reason)
		if q.Task != "" {
			line("Task", q.Task)
		}
	case r.Kind == KindPlanRevision:
		what := "revision " + strconv.Itoa(s.PlanRevision) + " of " + s.Plan
		if r.Summary.Title != "" {
			what += " (" + r.Summary.Title + ")"
		}
		if r.Summary.Files > 0 {
			what += " · " + plural(r.Summary.Files, "changed file")
		}
		line("What", what+" · "+shortHash(s.PlanHash))
		if len(r.Summary.Overview) > 0 {
			line("Overview", strings.Join(r.Summary.Overview, " · "))
		}
	case r.Kind == KindPhaseGate:
		what := "phase " + s.Phase
		if r.Summary.Title != "" {
			what += " (" + r.Summary.Title + ")"
		}
		if s.Branch != "" && s.Branch != s.Target {
			line("What", what+" · "+s.Branch+" @ "+short(s.Head)+" → "+s.Target+" (--no-ff)")
		} else {
			line("What", what+" · "+s.Target+" @ "+short(s.Head))
		}
		for i, o := range r.Summary.Overview {
			label := "Summary"
			if i > 0 {
				label = ""
			}
			line(label, o)
		}
	default:
		what := "branch " + s.Branch + " @ " + short(s.Head)
		if r.Summary.Commits > 0 {
			what += " · " + plural(r.Summary.Commits, "commit")
		}
		if r.Summary.Files > 0 {
			what += fmt.Sprintf(" · %s (+%d −%d)", plural(r.Summary.Files, "file"), r.Summary.Insertions, r.Summary.Deletions)
		}
		line("What", what)
		covers := strings.Join(s.Tasks, ", ")
		if covers == "" {
			covers = "no task"
		}
		if len(r.Summary.Closes) > 0 {
			covers += " · closes " + strings.Join(r.Summary.Closes, ", ")
		}
		line("Covers", covers)
	}
	if r.Summary.Review != "" {
		line("Review", r.Summary.Review)
	}
	if r.Summary.Verify != "" {
		line("Verify", r.Summary.Verify)
	}
	switch {
	case len(r.HumanTest) > 0:
		for i, st := range r.HumanTest {
			label := "Test it"
			if i > 0 {
				label = ""
			}
			line(label, fmt.Sprintf("%d. %s  Expected: %s", i+1, st.Do, st.Expect))
		}
	case r.NoTest != "":
		line("Test it", "not needed: "+r.NoTest)
	}
	if r.Request != nil {
		line("Approve", "in your own terminal →  agentready approve "+r.ID)
		line("Deny", "in your own terminal →  agentready deny "+r.ID+" --note \"why not\"")
		line("Expires", expiry(r.ExpiresAt)+" — nothing runs before approval; then 'agentready request run "+r.ID+"' runs it once")
		return b.String()
	}
	line("Approve", "in your own terminal →  agentready approve "+r.ID)
	line("Deny", "in your own terminal →  agentready deny "+r.ID+" --note \"what you saw\"")
	expires := expiry(r.ExpiresAt)
	switch r.Kind {
	case KindPlanRevision:
		line("Expires", expires+" — any change to the plan's items cancels this request")
	case KindPhaseGate:
		on := s.Target
		if s.Branch != "" {
			on = s.Branch
		}
		line("Expires", expires+" — any new commit on "+on+" cancels this request")
	default:
		line("Expires", expires+" — any new commit on the branch cancels this request")
	}
	return b.String()
}

func expiry(at string) string {
	if t, err := time.Parse(time.RFC3339, at); err == nil {
		return t.UTC().Format("2006-01-02 15:04") + " UTC"
	}
	return at
}

// Headline names what is approved: "merge AR-FEAT-0021 → main" or "plan AR-PLAN-0001 revision 3".
func Headline(r *Record) string {
	s := r.Subject
	if r.Request != nil {
		return "request " + r.Request.Kind
	}
	switch r.Kind {
	case KindPlanRevision:
		return "plan " + s.Plan + " revision " + strconv.Itoa(s.PlanRevision)
	case KindMerge:
		return "merge " + s.Feature + " → " + s.Target
	case KindPhaseGate:
		return "close phase " + s.Phase
	case KindEscalation:
		return "escalation decision"
	}
	return r.Kind
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

func short(oid string) string {
	if len(oid) > 7 {
		return oid[:7]
	}
	return oid
}

func shortHash(h string) string {
	const keep = len("sha256:") + 12
	if len(h) > keep {
		return h[:keep]
	}
	return h
}
