package cli

import (
	"flag"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/engine"
)

func init() {
	Register(
		&Command{Path: "approval request", Summary: "Ask the human to approve a feature merge, a phase gate or a plan revision; print the card",
			Help: "With --feature: requires every task done (F1), a passing feature verify at head (F2), a PASS review at head with no " +
				"open blocker or major finding (F3) and no open escalation (F5), and by policy a human test. It creates a pending " +
				"approval bound to the branch, head, tree, target, plan revision, tasks, reviews and runs, and prints the card with " +
				"the human test script and the exact approve and deny commands. With --phase: requires the phase Definition of Done " +
				"(every feature merged, the phase profile passing at the head of the target branch, evidence for every exit " +
				"criterion, no open blocker or escalation) and binds to that head and the plan baseline; the card shows the phase " +
				"summary, and 'phase close' completes with it. With --plan: requires a PASS plan review of the " +
				"current proposed revision and binds to its number and hash; the card shows the overview. Show the card to the " +
				"human and continue with other ready work: only the human decides, in their own terminal.",
			Examples: []string{"agentready approval request --feature AR-FEAT-0001", "agentready approval request --phase AR-PHASE-0001",
				"agentready approval request --plan AR-PLAN-0001 --json"},
			Who: WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "feature", "", "approve the merge of this feature")
				c.StrFlag(fs, "phase", "", "approve closing this phase")
				c.StrFlag(fs, "plan", "", "approve the proposed revision of this plan")
			},
			Run: runApprovalRequest},
		&Command{Path: "approval list", Summary: "List approvals with the status that holds now",
			Help: "Every approval record with its kind, subject and the status that holds now: a pending or approved approval whose " +
				"branch moved, whose plan changed or whose time ran out shows as invalidated or expired; a record whose seal is " +
				"missing or wrong shows as unsealed and is ignored.",
			Examples: []string{"agentready approval list", "agentready approval list --subject AR-FEAT-0001 --json"},
			Who:      WhoAny,
			Flags:    func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "subject", "", "only approvals of this feature or plan") },
			Run:      runApprovalList},
		&Command{Path: "approval show", Args: "<approval|feature|plan>", Summary: "Show an approval and its card",
			Help:     "An approval, or the latest approval of a feature or plan: the card, the status that holds now and why, and the decision.",
			Examples: []string{"agentready approval show AR-APR-0001", "agentready approval show AR-FEAT-0001 --json"},
			Who:      WhoAny,
			Run:      runApprovalShow},
		&Command{Path: "approve", Args: "<approval>", Summary: "Approve in your own terminal (human only)",
			Help: "Human channel: an interactive terminal, no agent marker in the environment and a code typed back. The card is shown " +
				"first. A merge approval marks every covered task approved; a plan-revision approval makes that revision the " +
				"baseline. The decision is sealed with your key. An agent, a script or a wrong code changes nothing (exit 5).",
			Examples: []string{"agentready approve AR-APR-0001", "agentready approve AR-APR-0002"},
			Who:      WhoHuman, Mutates: true,
			Run: func(c *Ctx) (any, error) { return runDecide(c, true) }},
		&Command{Path: "deny", Args: "<approval>", Summary: "Deny in your own terminal with what you saw (human only)",
			Help: "Human channel, like approve. --note says what you saw; for a feature it becomes a blocker finding that the next " +
				"review round must see fixed. A denied plan revision is rejected and the baseline stays in force.",
			Examples: []string{"agentready deny AR-APR-0001 --note \"the login page shows a blank screen\"", "agentready deny AR-APR-0002 --note \"phase 2 is too large\""},
			Who:      WhoHuman, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "note", "", "what you saw (required)") },
			Run:   func(c *Ctx) (any, error) { return runDecide(c, false) }},
		&Command{Path: "resolve", Args: "<escalation>", Summary: "Decide on an escalation in your own terminal (human only)",
			Help: "Human channel, like approve. extend:<n> allows n more attempts or review rounds and lets the work continue; replan " +
				"blocks the tasks until a new plan revision is approved; takeover releases the lease so that you continue the work " +
				"yourself; cancel blocks the tasks until a plan change removes or replaces them. The decision is recorded and sealed.",
			Examples: []string{"agentready resolve AR-ESC-0001 --decision extend:2", "agentready resolve AR-ESC-0002 --decision replan --note \"split the feature\""},
			Who:      WhoHuman, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "decision", "", "extend:<n>, replan, takeover or cancel (required)")
				c.StrFlag(fs, "note", "", "why")
			},
			Run: runResolve},
		&Command{Path: "key rotate", Summary: "Replace the approval key in your own terminal (human only)",
			Help: "Human channel, like approve. A new key replaces the old one; every pending or approved approval that has not been " +
				"used becomes invalid and must be requested again; every other validly sealed record is sealed again with the new key.",
			Examples: []string{"agentready key rotate", "agentready key rotate --vault ../other/.agentready"},
			Who:      WhoHuman, Mutates: true,
			Run: runKeyRotate},
	)
}

func runApprovalRequest(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	v, err := e.ApprovalRequest(engine.ApprovalRequestOptions{Feature: c.String("feature"), Phase: c.String("phase"), Plan: c.String("plan")})
	if err != nil {
		return nil, err
	}
	c.Printf("%s", v.Card)
	if v.Next != "" {
		c.Printf("\nNext    : %s\n", v.Next)
	}
	return v, nil
}

func runApprovalList(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	vs, err := e.ApprovalList(c.String("subject"))
	if err != nil {
		return nil, err
	}
	if len(vs) == 0 {
		c.Printf("No approvals.\n")
	}
	for _, v := range vs {
		line := v.ID + "  " + v.Kind + "  " + subjectOf(v) + "  " + v.Effective
		if v.Problem != "" {
			line += "  (" + v.Problem + ")"
		}
		c.Printf("%s\n", line)
	}
	return vs, nil
}

func subjectOf(v *engine.ApprovalView) string {
	if v.Subject.Feature != "" {
		return v.Subject.Feature
	}
	return v.Subject.Plan
}

func runApprovalShow(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<approval|feature|plan>")
	if err != nil {
		return nil, err
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.ApprovalShow(id)
	if err != nil {
		return nil, err
	}
	c.Printf("%s", v.Card)
	c.Printf("\nStatus  : %s", v.Effective)
	if v.Problem != "" {
		c.Printf(" — %s", v.Problem)
	}
	c.Printf("\n")
	if d := v.Decision; d != nil {
		verb := map[bool]string{true: "approved", false: "denied"}[d.Approved]
		c.Printf("Decision: %s by %s through %s at %s", verb, d.By, d.Channel, d.At)
		if d.Note != "" {
			c.Printf(" — %s", d.Note)
		}
		c.Printf("\n")
	}
	if v.Next != "" {
		c.Printf("Next    : %s\n", v.Next)
	}
	return v, nil
}

// human opens the engine for a human-channel command and proves the human: the card first, then the typed code.
func human(c *Ctx, card func(*engine.Engine) (string, error)) (*engine.Engine, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	text, err := card(e)
	if err != nil {
		return nil, err
	}
	if err := c.HumanChannel(strings.TrimRight(text, "\n")); err != nil {
		return nil, err
	}
	e.Human = true
	return e, nil
}

func runDecide(c *Ctx, approve bool) (any, error) {
	id, err := c.Arg(0, "<approval>")
	if err != nil {
		return nil, err
	}
	note := ""
	if !approve {
		if note, err = c.Need("note"); err != nil {
			return nil, err
		}
	}
	e, err := human(c, func(e *engine.Engine) (string, error) { return e.PendingCard(id) })
	if err != nil {
		return nil, err
	}
	v, err := e.Decide(id, approve, note, "tty")
	if err != nil {
		return nil, err
	}
	c.Printf("%s %s: %s\nNext    : %s\n", v.ID, v.Status, headline(v), v.Next)
	return v, nil
}

func headline(v *engine.ApprovalView) string {
	switch v.Kind {
	case approval.KindPlanRevision:
		return "plan " + v.Subject.Plan + " revision " + strconv.Itoa(v.Subject.PlanRevision)
	case approval.KindPhaseGate:
		return "close phase " + v.Subject.Phase + ": " + v.Subject.Branch + " → " + v.Subject.Target
	case approval.KindMerge:
		return "merge " + v.Subject.Feature + " → " + v.Subject.Target
	}
	if v.Summary.Title != "" { // a request, a policy, an escalation: the card's own title says what it is
		return v.Kind + ": " + v.Summary.Title
	}
	return v.Kind
}

func runResolve(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<escalation>")
	if err != nil {
		return nil, err
	}
	decision, err := c.Need("decision")
	if err != nil {
		return nil, err
	}
	e, err := human(c, func(e *engine.Engine) (string, error) { return e.EscalationCard(id) })
	if err != nil {
		return nil, err
	}
	res, err := e.Resolve(id, decision, c.String("note"), "tty")
	if err != nil {
		return nil, err
	}
	c.Printf("%s resolved: %s\nNext    : %s\n", res.Escalation.ID, res.Decision, res.Next)
	return res, nil
}

func runKeyRotate(c *Ctx) (any, error) {
	e, err := human(c, func(*engine.Engine) (string, error) {
		return "Rotate the approval key: every pending or approved approval that has not been used becomes invalid.", nil
	})
	if err != nil {
		return nil, err
	}
	res, err := e.KeyRotate()
	if err != nil {
		return nil, err
	}
	c.Printf("The approval key is replaced. %d records sealed again; %d live approvals invalidated.\n", len(res.Resealed), len(res.Invalidated))
	if len(res.Invalidated) > 0 {
		c.Printf("Invalidated: %s — the agent asks for new approvals.\n", strings.Join(res.Invalidated, ", "))
	}
	if len(res.Unsealed) > 0 {
		c.Printf("Left unsealed (they had no valid seal): %s\n", strings.Join(res.Unsealed, ", "))
	}
	return res, nil
}
