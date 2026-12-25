package cli

import (
	"flag"
	"strings"

	"github.com/afterleads/agentready/internal/engine"
)

func init() {
	Register(
		&Command{Path: "lazy on", Summary: "Switch Lazy mode on, with every setting it needs (human only)",
			Help: "Sets profile lazy and its whole preset in config.yaml in one change: one approval for a phase, the mandate " +
				"channel, blocked scope and budgets, and a more complete plan. Naming the profile alone in the file is not " +
				"enough, because a setting written there wins over the profile. It shows every change first and asks for a " +
				"code in your own terminal; 'agentready lazy off' takes it back. It approves nothing by itself: the engine " +
				"approves features only under a mandate, which you grant when you approve a plan, or with 'agentready " +
				"mandate grant' for a plan approved before. In an agent tool whose adapter is installed, type " +
				"/agentready-lazy on instead.",
			Examples: []string{"agentready lazy on", "agentready lazy on --json"},
			Who:      WhoHuman, Mutates: true, Run: runLazyOn},
		&Command{Path: "lazy off", Summary: "Switch Lazy mode off and put the earlier settings back",
			Help: "Every feature asks a person again from then on, and a mandate no longer counts. This only takes autonomy " +
				"away, so an agent may run it too; the settings Lazy mode holds stricter (scope, budgets, plan completeness) " +
				"then stay as they are. In your own terminal it asks for a code and puts those back as well. A phase that " +
				"works on an integration branch finishes there. In an agent tool, type /agentready-lazy off.",
			Examples: []string{"agentready lazy off", "agentready lazy off --json"},
			Who:      WhoAny, Mutates: true, Run: runLazyOff},
		&Command{Path: "lazy status", Summary: "Show whether Lazy mode is on, its mandate and what waits on you",
			Help:     "Says whether Lazy mode is on, fully or only half, which plans have a mandate, and what waits on you. It changes nothing.",
			Examples: []string{"agentready lazy status", "agentready lazy status --json"},
			Who:      WhoAny, Run: runLazyStatus},
		&Command{Path: "mandate grant", Summary: "Grant the Lazy mode mandate for a plan that is approved already (human only)",
			Help: "Approving a plan while Lazy mode is on grants its mandate. For a plan you approved before you switched Lazy " +
				"mode on, this shows what the mandate allows and, once you type the code, records it in a sealed approval of " +
				"its own. The approved plan itself does not change.",
			Examples: []string{"agentready mandate grant", "agentready mandate grant --plan AR-PLAN-0001"},
			Who:      WhoHuman, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "plan", "", "the plan (default: the only plan)") },
			Run:   runMandateGrant},
	)
}

// configLines shows a configuration change for a person: each setting, and which of them loosen protection.
func configLines(p *engine.ConfigPreview) string {
	var b strings.Builder
	for _, l := range engine.ChangeLines(p.Changes) {
		b.WriteString("\n  " + l)
	}
	if len(p.Weakens) > 0 {
		b.WriteString("\nThis loosens protection:\n  - " + strings.Join(p.Weakens, "\n  - "))
	}
	return b.String()
}

func runLazyOn(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	p, err := e.PreviewLazyOn()
	if err != nil {
		return nil, err
	}
	if len(p.Changes) > 0 || p.NeedsPerson {
		card := "Switch Lazy mode on:" + configLines(p.ConfigPreview)
		if err := c.HumanChannel(card); err != nil {
			return nil, err
		}
		e.Human = true
	}
	res, err := e.LazyOn("tty", "switched on with agentready lazy on")
	if err != nil {
		return nil, err
	}
	c.Printf("%s\n", res.Text(e))
	return res, nil
}

func runLazyOff(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	p, err := e.PreviewLazyOff()
	if err != nil {
		return nil, err
	}
	// At a person's terminal the code makes it the person's own switch, which also puts back what an agent's 'lazy off'
	// leaves in place.
	person := false
	if from := e.State.LazyFrom; (e.Cfg.Profile == "lazy" || from != nil && from.Kept) && c.humanProblem("lazy off") == nil {
		if err := c.confirmCode("Switch Lazy mode off and put your earlier settings back:" + configLines(p)); err != nil {
			return nil, err
		}
		person, e.Human = true, true
	}
	channel := ""
	if person {
		channel = "tty"
	}
	res, err := e.LazyOff(channel, person, "switched off with agentready lazy off")
	if err != nil {
		return nil, err
	}
	c.Printf("%s\n", res.Text(e))
	return res, nil
}

func runLazyStatus(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	c.Printf("%s\n", e.LazyStatus())
	on := e.Cfg.Profile == "lazy"
	return map[string]any{"on": on && len(e.Cfg.LazyGaps()) == 0, "profile": e.Cfg.Profile, "gaps": append([]string{}, e.Cfg.LazyGaps()...),
		"unseen": len(e.State.LazyUnseen), "held": e.LazyHeldOff(), "kept": e.LazyKept()}, nil
}

func runMandateGrant(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	r, card, err := e.MandateGrantCard(c.String("plan"))
	if err != nil {
		return nil, err
	}
	if err := c.HumanChannel(card); err != nil {
		return nil, err
	}
	e.Human = true
	v, err := e.MandateGrant(r)
	if err != nil {
		return nil, err
	}
	printMandate(c, v)
	return v, nil
}
