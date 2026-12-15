package cli

import (
	"flag"
	"strconv"

	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/trace"
)

func init() {
	Register(
		&Command{Path: "pcr open", Summary: "Open a change request on an approved plan",
			Help: "Records the plan's approved revision as the base of the request. Edits to the plan's items, those already made and those " +
				"made while it is open, belong to it: they are under change, not drift, and tasks that depend on them neither start nor " +
				"finish until the decision. One change request per plan is open at a time; a second exits 7.",
			Examples: []string{"agentready pcr open --plan AR-PLAN-0001 --reason \"sessions limit changes to 3\"",
				"agentready pcr open --plan AR-PLAN-0001 --reason \"split the export feature\" --json"},
			Who: WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "plan", "", "the approved plan (default: the only plan)")
				c.StrFlag(fs, "reason", "", "why the approved plan changes (required)")
			},
			Run: runPCROpen},
		&Command{Path: "pcr propose", Args: "[pcr|plan]", Summary: "Check the change and record its proposed revision",
			Help: "Runs lint, plan check, trace, spec check and spec score, computes the difference from the base revision and the impact of " +
				"the changed items (features, tasks, tests, reviews and approvals), renders the record changes/AR-PCR-….md and records the " +
				"proposed revision. Then: 'review request --plan', and after PASS 'approval request --plan'. Approval makes the revision " +
				"the baseline; a denial restores the base content, and the rejected edits stay in the vault history.",
			Examples: []string{"agentready pcr propose", "agentready pcr propose AR-PCR-0001 --json"},
			Who:      WhoImplementer, Mutates: true, Run: runPCRPropose},
		&Command{Path: "pcr cancel", Args: "<pcr|plan>", Summary: "Withdraw a change request and restore the base content",
			Help: "Withdraws the request's proposed revision, commits the edits as they stand to the vault history, and restores every changed " +
				"file to the base revision. The base revision stays the baseline.",
			Examples: []string{"agentready pcr cancel AR-PCR-0001 --reason \"not needed after all\"", "agentready pcr cancel AR-PLAN-0001 --reason \"superseded\" --json"},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "reason", "", "why it is cancelled (required)") },
			Run:   runPCRCancel},
		&Command{Path: "pcr show", Args: "[pcr|plan]", Summary: "Show a change request, its record and what is under change",
			Help:     "Prints the record changes/AR-PCR-….md (diff, checks, impact and decision) and, while the request is open, the files it changes.",
			Examples: []string{"agentready pcr show", "agentready pcr show AR-PCR-0001 --json"},
			Who:      WhoAny, Run: runPCRShow},
	)
}

func pcrArg(c *Ctx) string {
	if len(c.Args) > 0 {
		return c.Args[0]
	}
	return ""
}

func printChange(c *Ctx, v *engine.ChangeView) {
	ch := v.Change
	line := ch.ID + " on " + ch.Plan + " (base revision " + strconv.Itoa(ch.Base)
	if ch.Revision > 0 {
		line += ", proposed revision " + strconv.Itoa(ch.Revision)
	}
	c.Printf("%s): %s\n", line, ch.Status)
	if len(v.UnderChange) > 0 {
		c.Printf("  under change: %s\n", joinList(v.UnderChange))
	}
	if len(v.Restored) > 0 {
		c.Printf("  restored: %s\n", joinList(v.Restored))
	}
	if v.Impact != nil {
		c.Printf("%s", trace.FormatImpact(*v.Impact))
	}
	if v.Next != "" {
		c.Printf("Next: %s\n", v.Next)
	}
}

func joinList(l []string) string {
	out := ""
	for i, x := range l {
		if i > 0 {
			out += ", "
		}
		out += x
	}
	return out
}

func runPCROpen(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	v, err := e.PCROpen(c.String("plan"), c.String("reason"))
	if err != nil {
		return nil, err
	}
	printChange(c, v)
	return v, nil
}

func runPCRPropose(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	v, err := e.PCRPropose(pcrArg(c))
	if err != nil {
		if v != nil && v.Proposal != nil && len(v.Proposal.Diags) > 0 {
			printDiags(c, v.Proposal.Diags)
			return v, err
		}
		return nil, err
	}
	printChange(c, v)
	return v, nil
}

func runPCRCancel(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	v, err := e.PCRCancel(pcrArg(c), c.String("reason"))
	if err != nil {
		return nil, err
	}
	printChange(c, v)
	return v, nil
}

func runPCRShow(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.PCRShow(pcrArg(c))
	if err != nil {
		return nil, err
	}
	if v.Text != "" {
		c.Printf("%s\n", v.Text)
	}
	printChange(c, v)
	return v, nil
}
