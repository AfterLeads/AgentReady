package cli

import (
	"flag"
	"strconv"

	"github.com/afterleads/agentready/internal/adapter"
	"github.com/afterleads/agentready/internal/engine"
)

func init() {
	engine.CommandTree = func() []adapter.Command {
		var out []adapter.Command
		for _, c := range Commands() {
			out = append(out, adapter.Command{Path: c.Path, Mutates: c.Mutates})
		}
		return out
	}
	Register(
		&Command{Path: "kit lint", Summary: "Check the skills and agent roles",
			Help: "Checks the five skills and four roles in the vault's kit/ (or, with --embedded, the engine's own): names, " +
				"descriptions and body limits, that referenced files exist, that every engine command they name exists, the " +
				"two preflight checks, that the context skill is read-only, and the structure of the plan, start, resume and " +
				"review skills.",
			Examples: []string{"agentready kit lint", "agentready kit lint --embedded --json"},
			Who:      WhoAny,
			Flags:    func(fs *flag.FlagSet, c *Ctx) { c.BoolFlag(fs, "embedded", "lint the kit built into the engine") },
			Run:      runKitLint},
		&Command{Path: "kit export", Summary: "Write the engine's skills and roles to the vault's kit/",
			Help: "Makes kit/skills and kit/agents in the vault equal to the kit built into this engine, with a generated " +
				"skill index, and removes skill and role files the engine no longer ships. kit/overrides is never touched. " +
				"--check changes nothing and exits 1 when the vault's copy differs.",
			Examples: []string{"agentready kit export", "agentready kit export --check --json"},
			Who:      WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.BoolFlag(fs, "check", "only report differences") },
			Run:   runKitExport},
	)
}

func runKitLint(c *Ctx) (any, error) {
	var ps []adapter.Problem
	var where string
	var err error
	if c.Bool("embedded") {
		ps, where, err = engine.LintEmbeddedKit() // the engine's own kit: no vault needed
	} else {
		e, oerr := c.Engine()
		if oerr != nil {
			return nil, oerr
		}
		ps, where, err = e.KitLint(false)
	}
	for _, p := range ps {
		loc := p.File
		if p.Line > 0 {
			loc += ":" + strconv.Itoa(p.Line)
		}
		c.Printf("%s %s %s\n", loc, p.Rule, p.Msg)
	}
	if err == nil {
		c.Printf("The %s is clean\n", where)
	}
	return map[string]any{"where": where, "problems": ps}, err
}

func runKitExport(c *Ctx) (any, error) {
	check := c.Bool("check")
	var e *engine.Engine
	var err error
	if check {
		e, err = c.Engine()
	} else {
		e, err = mutating(c)
	}
	if err != nil {
		return nil, err
	}
	r, err := e.KitExport(check)
	if r != nil {
		for _, d := range r.Drift {
			c.Printf("%-8s kit/%s\n", d.State, d.Path)
		}
		if !check {
			c.Printf("%d files written, %d removed\n", len(r.Written), len(r.Removed))
		} else if err == nil {
			c.Printf("The vault's kit equals this engine's kit\n")
		}
	}
	return r, err
}
