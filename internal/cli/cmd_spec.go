package cli

import (
	"strconv"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/speccheck"
)

func init() {
	Register(
		&Command{Path: "spec score", Args: "[plan]", Summary: "Score the completeness of a plan's specification",
			Help: "Applies the completeness rules CMP-01 to CMP-11 to every requirement, criterion, feature, task and specification the plan " +
				"rests on (the whole vault when it has several plans and none is named). Each item scores 100 minus the weights of the rules " +
				"it breaks; the plan scores the mean. Exit 1 when the score is below planning.min_completeness, which also refuses " +
				"'plan propose'.",
			Examples: []string{"agentready spec score", "agentready spec score AR-PLAN-0001 --json"},
			Who:      WhoAny, Run: runSpecScore},
		&Command{Path: "spec check", Args: "[plan]", Summary: "Check requirement syntax and the glossary",
			Help: "Reports each requirement statement without exactly one normative keyword, in the style planning.requirement_style " +
				"names (rfc2119 or ears), conflicting glossary definitions, and capitalised terms the glossary does not define. " +
				"Exit 1 when there are errors; warnings never fail.",
			Examples: []string{"agentready spec check", "agentready spec check AR-PLAN-0001 --json"},
			Who:      WhoAny, Run: runSpecCheck},
	)
}

func runSpecScore(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	rep, err := e.SpecScore(planArg(c))
	if err != nil {
		return nil, err
	}
	for _, it := range rep.Items {
		if len(it.Defects) == 0 {
			continue
		}
		c.Printf("%3d  %s (%s)\n", it.Score, it.Item, it.Kind)
		for _, d := range it.Defects {
			loc := d.File
			if d.Line > 0 {
				loc += ":" + strconv.Itoa(d.Line)
			}
			c.Printf("       %s −%d %s  %s\n", d.Rule, d.Weight, d.Message, loc)
		}
	}
	scope := "the vault"
	if rep.Plan != "" {
		scope = rep.Plan
	}
	verdict := "passes"
	if !rep.Pass {
		verdict = "is below"
	}
	noun := "defects"
	if rep.Defects == 1 {
		noun = "defect"
	}
	c.Printf("%s: completeness %s over %d items, %d %s; %s the minimum of %d\n", scope,
		speccheck.FormatScore(rep.Score), len(rep.Items), rep.Defects, noun, verdict, rep.Min)
	if !rep.Pass {
		return rep, core.M("AR-E0710", "{score}", speccheck.FormatScore(rep.Score), "{min}", strconv.Itoa(rep.Min), "{plan}", scope, "{n}", strconv.Itoa(rep.Defects))
	}
	return rep, nil
}

func runSpecCheck(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	s, d, err := e.SpecCheck(planArg(c))
	if err != nil {
		return nil, err
	}
	data := diagData(s, d)
	printDiags(c, d)
	c.Printf("spec check: %s, %s\n", core.Count(data.Errors, "error"), core.Count(data.Warnings, "warning"))
	if data.Errors > 0 {
		return data, core.M("AR-E0711", "{n}", strconv.Itoa(data.Errors))
	}
	return data, nil
}
