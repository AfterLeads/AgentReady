package approval

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
	// Every value goes through Printable: much of the card is text an agent wrote (a reason, a title, test steps),
	// and a line break or an escape sequence in it could add lines to the card or draw over the ones above it.
	line := func(label, text string) { fmt.Fprintf(&b, "%-8s: %s\n", label, Printable(text)) }
	fmt.Fprintf(&b, "AgentReady approval needed — %s (%s)\n", Printable(r.ID), Printable(Headline(r)))
	if r.Summary.Sandbox {
		b.WriteString("SANDBOX: no human approval — this project approves automatically after a PASS review\n")
	}
	if d := r.Decision; d != nil && d.Channel == "mandate" {
		b.WriteString("LAZY MODE: approved without a person under the mandate of " + Printable(strings.TrimPrefix(d.By, "mandate ")+": "+d.Note) + "\n")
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
		if r.Summary.Workflow != "" {
			line("Workflow", r.Summary.Workflow+" — "+r.Summary.WorkflowReason)
			line("", "not the right size? deny it and tell your agent \"bigger\", \"smaller\" or the workflow you want")
		}
		if len(r.Summary.Overview) > 0 {
			line("Overview", strings.Join(r.Summary.Overview, " · "))
		}
		if r.Mandate != nil {
			for i, l := range MandateLines(r.Mandate.Lazy) {
				label := "Mandate"
				if i > 0 {
					label = ""
				}
				line(label, l)
			}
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

// MandateLines says in plain words what approving a plan under profile lazy lets the engine do.
func MandateLines(l config.Lazy) []string {
	upTo := func(t string) string {
		if t == "T0" {
			return "T0"
		}
		return "T0 to " + t
	}
	out := []string{"approving this plan also lets the engine approve its features for you, by risk tier:",
		"· " + upTo(l.AutoTier) + ": approved for you once every check passes"}
	if l.CheckpointTier != l.AutoTier {
		out = append(out, "· "+l.CheckpointTier+": approved for you and listed for a look at your next checkpoint")
	}
	out = append(out, "· anything higher, and every T3 change, still asks you",
		fmt.Sprintf("· it stops for you after %d approvals you have not looked at, or %d guard denials in a row (%d in all)",
			l.MaxUnseenMerges, l.Tripwires.DenialsInARow, l.Tripwires.DenialsTotal),
		"· reviewers: "+independenceWords(l.Independence)+fmt.Sprintf("; a T2 change needs %d", l.ReviewersT2))
	if l.MutationMin > 0 {
		out = append(out, fmt.Sprintf("· the tests must catch %d%% of faults planted on purpose", l.MutationMin))
	}
	out = append(out, "it ends when a new revision is approved or you run 'agentready mandate revoke'; config.yaml can narrow it, never widen it")
	return out
}

func independenceWords(v string) string {
	switch v {
	case "family":
		return "a model of another family"
	case "model":
		return "another model of the same family or better"
	case "session":
		return "fresh sessions, the same model allowed, with extra checks"
	}
	return "the most separated setup available, with extra checks when it is one model"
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

// Printable makes text safe to show on one line of a terminal: control characters (line breaks, tabs, carriage
// returns, escape sequences) and the Unicode characters that reorder text or break lines are shown as \x.. or \u....
// escapes, and so are bytes that are not UTF-8. Text an agent wrote then cannot add lines to a card, draw over the
// lines above it or show itself in another order than it is stored.
func Printable(s string) string {
	clean := true
	for _, r := range s {
		if r == utf8.RuneError || unicode.IsControl(r) || reorders(r) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n <= 1:
			fmt.Fprintf(&b, "\\x%02x", s[i])
		case unicode.IsControl(r) && r < 0x100:
			fmt.Fprintf(&b, "\\x%02x", r)
		case unicode.IsControl(r) || reorders(r):
			fmt.Fprintf(&b, "\\u%04x", r)
		default:
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

// reorders reports the bidirectional embedding, override and isolate controls, the Arabic letter mark and the line
// and paragraph separators: characters that change how a terminal lays out the text around them.
func reorders(r rune) bool {
	return r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 || r == 0x061c || r == 0x2028 || r == 0x2029
}
