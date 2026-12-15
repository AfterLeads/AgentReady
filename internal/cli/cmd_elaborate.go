package cli

import (
	"flag"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
)

func init() {
	Register(
		&Command{Path: "plan elaborate", Args: "<phase>", Summary: "Accept the tasks written for a feature-level phase",
			Help: "Rolling-wave elaboration: phases beyond planning.task_horizon_phases may be planned to feature level, and their tasks are " +
				"written at the start of the phase. The command compares the plan with its baseline. When the difference only adds task " +
				"files of features in that phase and the plan checks pass, the result becomes the new baseline revision at once. Any " +
				"other change (a requirement, a criterion, a feature's scope, a task of another phase), or planning.elaboration_approval: " +
				"human, opens and proposes a change request, which then needs a plan review and a human approval.",
			Examples: []string{"agentready plan elaborate AR-PHASE-0003", "agentready plan elaborate AR-PHASE-0003 --plan AR-PLAN-0002 --json"},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "plan", "", "the plan (default: the only plan)") },
			Run:   runPlanElaborate},
		&Command{Path: "plan stage", Args: "<stage>", Summary: "Record that a planning stage ended",
			Help: "The planning workflow has nine stages: " + strings.Join(engine.PlanningStages, ", ") + ". Recording the end of each " +
				"makes planning resumable: after an interruption 'agentready resume' names the next stage. The plan may not exist yet " +
				"(orient and understand come before its files); name it with --plan. Recording a stage again changes nothing.",
			Examples: []string{"agentready plan stage clarify --plan AR-PLAN-0001 --note \"5 questions answered\"",
				"agentready plan stage orient --plan AR-PLAN-0002 --json"},
			Who: WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "plan", "", "the plan (default: the only plan)")
				c.StrFlag(fs, "note", "", "what the stage produced, in one line")
			},
			Run: runPlanStage},
	)
}

func runPlanElaborate(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	if len(c.Args) == 0 {
		return nil, core.M("AR-E0709", "{what}", "plan elaborate", "{need}", "the phase", "{why}", "elaboration writes the tasks of one phase", "{do}", "run 'agentready plan elaborate <phase>'")
	}
	res, err := e.Elaborate(c.String("plan"), c.Args[0])
	if err != nil {
		if res != nil && res.Proposal != nil && len(res.Proposal.Diags) > 0 {
			printDiags(c, res.Proposal.Diags)
		}
		return res, err
	}
	c.Printf("%s %s: %d tasks (%s)\n", res.Plan, res.Phase, len(res.Tasks), joinList(res.Tasks))
	if res.Auto {
		c.Printf("Accepted automatically: revision %d is the baseline\n", res.Revision)
	} else {
		c.Printf("Not only new tasks, so it needs approval:\n")
		for _, w := range res.Why {
			c.Printf("  - %s\n", w)
		}
		c.Printf("Change request %s proposed revision %d\n", res.Change.Change.ID, res.Revision)
	}
	c.Printf("Next: %s\n", res.Next)
	return res, nil
}

func runPlanStage(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	if len(c.Args) == 0 {
		return nil, core.M("AR-E0709", "{what}", "plan stage", "{need}", "the stage", "{why}", "the stages are "+strings.Join(engine.PlanningStages, ", "), "{do}", "run 'agentready plan stage <stage> --plan <plan>'")
	}
	v, err := e.CompleteStage(c.String("plan"), c.Args[0], c.String("note"))
	if err != nil {
		return nil, err
	}
	c.Printf("%s: %d of %d planning stages done (%s)\n", v.Plan, len(v.Completed), len(engine.PlanningStages), joinList(v.Completed))
	if v.Next != "" {
		c.Printf("Next stage: %s\n", v.Next)
	} else {
		c.Printf("Planning is complete\n")
	}
	return v, nil
}
