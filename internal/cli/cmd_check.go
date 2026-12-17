package cli

import (
	"flag"
	"slices"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/checks"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
)

func init() {
	Register(
		&Command{Path: "check", Args: "[<check>…]", Summary: "Run the repository checks over the working tree or the staged files",
			Help: "Runs the named checks (" + strings.Join(engine.CheckNames(), ", ") + "), or all of them, over the " +
				"working tree; with --staged, over exactly what the next commit holds. The docs check runs by default only " +
				"when a gate runs builtin:docs. A finding is new unless checks.exceptions covers it with an end date that " +
				"has not passed, or the baseline (accepted with 'check accept') holds it. Exits 1 when anything is new. " +
				"--format writes the report as text, json, sarif (for code scanning), junit or markdown. Nothing is changed.",
			Examples: []string{"agentready check", "agentready check secrets workflows --staged", "agentready check --format sarif > checks.sarif"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.BoolFlag(fs, "staged", "check the staged files instead of the working tree")
				c.StrFlag(fs, "format", "text", "the report's format: "+strings.Join(checks.Formats, ", "))
			},
			Run: runCheck},
		&Command{Path: "check accept", Summary: "Accept the checks' current findings as the baseline (human channel)",
			Help: "Records every current finding of every check that no exception covers as the baseline, so that only " +
				"findings made later fail 'check' and the check gates. The baseline is replaced as a whole, so a finding " +
				"that was fixed leaves it and comes back as new if it returns. Accepting findings is a human decision and " +
				"needs a reason.",
			Examples: []string{"agentready check accept --reason \"existing large files, tracked in issue 12\"",
				"agentready check accept --reason \"whitespace in generated files, cleaned up next release\" --json"},
			Who: WhoHuman, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "reason", "", "why these findings are accepted (at least 10 characters)")
			},
			Run: runCheckAccept},
	)
}

func runCheck(c *Ctx) (any, error) {
	format := c.String("format")
	if !slices.Contains(checks.Formats, format) {
		return nil, core.M("AR-E0703", "{value}", format, "{what}", "report format", "{allowed}", strings.Join(checks.Formats, ", "))
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	run, err := e.Check(c.Args, c.Bool("staged"))
	if err != nil {
		return nil, err
	}
	r := run.Report
	c.Printf("%s", checks.Render(format, r))
	if format == "text" {
		for _, x := range r.Sorted.Expired {
			c.Printf("exception for %s %s ended on %s: %s\n", x.Check, x.Rule, x.Until, x.Reason)
		}
		c.Printf("%s\n", checks.Summary(r))
	}
	for _, x := range r.Sorted.Expired {
		c.Warn("AR-W0967", "the checks.exceptions entry for "+x.Check+" "+x.Rule+" ended on "+x.Until)
	}
	out := map[string]any{"checks": r.Checks, "files": r.Files, "staged": run.Staged, "new": r.Sorted.New,
		"known": len(r.Sorted.Known), "excepted": len(r.Sorted.Excepted), "expired": r.Sorted.Expired}
	if n := len(r.Sorted.New); n > 0 {
		return out, core.M("AR-E0967", "{n}", strconv.Itoa(n))
	}
	return out, nil
}

func runCheckAccept(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	if err := c.HumanChannel("Accept every current finding of the repository checks as the baseline: they will no longer fail checks or gates."); err != nil {
		return nil, err
	}
	a, err := e.CheckAccept(c.String("reason"))
	if err != nil {
		return nil, err
	}
	c.Printf("accepted %s as the baseline (%s)\n", core.Count(a.Findings, "finding"), core.Count(a.Entries, "entry", "entries"))
	return a, nil
}
