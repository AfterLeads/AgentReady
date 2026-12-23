package cli

import (
	"flag"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/items"
)

func init() {
	Register(
		&Command{Path: "plan workflows", Summary: "List the workflows a plan can take, and when each fits",
			Help: "The person describes what they want and never names a workflow: the planning agent chooses one from this list " +
				"and says which in one line. Six are plan shapes (quick, bugfix, feature, release, product, refactor), recorded in " +
				"plan.yaml and shown on the approval card; four are routes that start no plan of their own (change, adopt, " +
				"investigate, clarify).",
			Examples: []string{"agentready plan workflows", "agentready plan workflows --json"},
			Who:      WhoAny, Run: runPlanWorkflows},
		&Command{Path: "plan suggest", Args: "[<the person's words>]", Summary: "Suggest the workflow for a request",
			Help: "Reads only. The agent passes the signals it read in the person's words, in any language (--signal, repeatable: " +
				strings.Join(engine.Signals, ", ") + "); the engine adds what it knows of the project (code, approved plans, plans " +
				"still being planned, plan documents from other tools) and applies the catalogue's rules in order. It prints the " +
				"pick and why, the alternatives, and, when two are close, the one question that separates them.",
			Examples: []string{"agentready plan suggest --signal wrong-behaviour \"the login page crashes when the password is empty\"",
				"agentready plan suggest --signal new-product \"an app to book doctor appointments\" --json"},
			Who: WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.ListFlag(fs, "signal", "what the words show (repeatable): "+strings.Join(engine.Signals, ", "))
			},
			Run: runPlanSuggest},
		&Command{Path: "plan workflow", Args: "<workflow>", Summary: "Record or switch a plan's workflow, with the reason",
			Help: "Writes workflow and workflow_reason in plan.yaml; the approval card shows both. Use it when the size found while " +
				"planning differs from the first choice (plan check says so with PLC-09 and PLC-10). An approved plan's workflow " +
				"changes only inside an open change request.",
			Examples: []string{"agentready plan workflow feature --plan AR-PLAN-0002 --reason \"exploring the code showed a new settings screen, not one spot\"",
				"agentready plan workflow bugfix --reason \"the totals are wrong since last week; a test can show it\" --json"},
			Who: WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "plan", "", "the plan (default: the only plan)")
				c.StrFlag(fs, "reason", "", "why the workflow fits the request, in one line (shown on the approval card)")
			},
			Run: runPlanWorkflow},
	)
}

func runPlanWorkflows(c *Ctx) (any, error) {
	for _, w := range items.Workflows {
		kind := "plan"
		if w.Route {
			kind = "route"
		}
		c.Printf("%-12s %-24s %s\n", w.ID, w.Name, kind)
		c.Printf("%-12s when: %s\n", "", w.When)
		c.Printf("%-12s does: %s\n", "", w.Shape)
	}
	return items.Workflows, nil
}

func runPlanSuggest(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.SuggestWorkflow(strings.Join(c.Args, " "), c.List("signal"))
	if err != nil {
		return nil, err
	}
	c.Printf("Workflow: %s (%s)\n", v.Name, v.Pick)
	for _, w := range v.Why {
		if w != "" {
			c.Printf("  because %s\n", w)
		}
	}
	c.Printf("Shape: %s\n", v.Shape)
	if len(v.Also) > 0 {
		c.Printf("Also could fit: %s\n", strings.Join(v.Also, ", "))
	}
	if v.Ask != "" {
		c.Printf("Not sure: ask the person first: %s\n", v.Ask)
	}
	if v.Continue != "" {
		c.Printf("Note: %s\n", v.Continue)
	}
	c.Printf("Facts: %s\n", strings.Join(v.Facts, "; "))
	c.Printf("Next: %s\n", v.Next)
	return v, nil
}

func runPlanWorkflow(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	if len(c.Args) == 0 {
		return nil, core.M("AR-E0709", "{what}", "plan workflow", "{need}", "the workflow", "{why}", "the plan workflows are "+strings.Join(items.PlanWorkflows(), ", "),
			"{do}", "run 'agentready plan workflow <workflow> --plan <plan> --reason \"…\"'")
	}
	p, err := e.SetWorkflow(c.String("plan"), c.Args[0], c.String("reason"))
	if err != nil {
		return nil, err
	}
	c.Printf("%s: workflow %s — %s\n", p.ID, items.WorkflowLabel(p.Workflow), p.WorkflowReason)
	c.Printf("Next: agentready plan check\n")
	return p, nil
}
