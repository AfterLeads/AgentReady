package cli

import (
	"flag"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/engine"
)

func init() {
	Register(
		&Command{Path: "lazy report", Summary: "Show what Lazy mode merged for you since your last look",
			Help: "The checkpoint report: every merge the mandate approved without you since your last 'mandate checkpoint', " +
				"the ones to look at first on top (the riskier tiers, the ones that waited for a checkpoint, and any with an " +
				"open question), with why each got its tier, what the decision rested on, the files it changed and how to try " +
				"it from the feature's human test. --markdown prints the same as Markdown, to keep or share. It changes nothing; " +
				"'mandate checkpoint' records that you looked.",
			Examples: []string{"agentready lazy report", "agentready lazy report --markdown > checkpoint.md"},
			Who:      WhoAny,
			Flags:    func(fs *flag.FlagSet, c *Ctx) { c.BoolFlag(fs, "markdown", "print the report as Markdown") },
			Run:      runLazyReport},
		&Command{Path: "lazy inbox", Summary: "List everything that waits on you, what blocks the run first",
			Help: "One list of what Lazy mode needs from you: the step the run waits for, the agent's requests to decide, and " +
				"the merges to look at, each with the command that answers it. It changes nothing.",
			Examples: []string{"agentready lazy inbox", "agentready lazy inbox --json"},
			Who:      WhoAny,
			Flags:    func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "plan", "", "the plan (default: the only plan)") },
			Run:      runLazyInbox},
	)
}

func runLazyReport(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	r, err := e.LazyReport()
	if err != nil {
		return nil, err
	}
	md := c.Bool("markdown")
	since := "the plan was approved"
	if r.Since != "" {
		since = "your last look (" + r.Since + ")"
	}
	if md {
		c.Printf("# Lazy mode checkpoint\n\n")
	}
	if len(r.Merges) == 0 {
		c.Printf("Nothing was merged for you since %s.\n", since)
		return r, nil
	}
	c.Printf("%d merged for you since %s; the mandate waits for you after %d.\n", len(r.Merges), since, r.Max)
	first := true
	for i, m := range r.Merges {
		if i == 0 && m.First {
			c.Printf("\n%s\n", heading(md, "Look at these first"))
		} else if first && !m.First {
			c.Printf("\n%s\n", heading(md, map[bool]string{true: "The rest", false: "What was merged"}[i > 0]))
			first = false
		}
		printLazyMerge(c, m, md)
	}
	c.Printf("\nWhen you have looked: agentready mandate checkpoint (to turn one down: --turn-down <feature>)\n")
	return r, nil
}

func heading(md bool, s string) string {
	if md {
		return "## " + s + "\n"
	}
	return s + ":"
}

func printLazyMerge(c *Ctx, m *engine.LazyMerge, md bool) {
	title := m.Feature
	if m.Title != "" {
		title += " " + m.Title
	}
	if m.Area != "" {
		title += " (" + m.Area + ")"
	}
	how := map[string]string{"auto": "approved at once", "checkpoint": "approved, waiting for your checkpoint"}[m.Decision]
	if how == "" {
		how = m.Decision
	}
	lead, sub := "  ", "    "
	if md {
		lead, sub = "- ", "  - "
	}
	c.Printf("%s%s: %s, %s\n", lead, title, m.Tier, how)
	if len(m.Why) > 0 {
		c.Printf("%sopen: %s\n", sub, strings.Join(m.Why, "; "))
	}
	if len(m.Evidence) > 0 {
		c.Printf("%sresting on: %s\n", sub, strings.Join(m.Evidence, "; "))
	}
	if n := len(m.Files); n > 0 {
		shown := m.Files
		if n > 5 {
			shown = m.Files[:5]
		}
		more := ""
		if n > 5 {
			more = ", …"
		}
		c.Printf("%s%d files: %s%s\n", sub, n, strings.Join(shown, ", "), more)
	}
	for _, t := range m.Try {
		c.Printf("%stry it: %s\n", sub, t)
	}
	if m.Commit != "" {
		c.Printf("%smerge %s into %s\n", sub, gitShort(m.Commit), strings.TrimPrefix(m.Target, "refs/heads/"))
	}
}

func runLazyInbox(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	items, err := e.LazyInbox(c.String("plan"))
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		c.Printf("Nothing waits on you.\n")
		return items, nil
	}
	for _, it := range items {
		mark := "  "
		if it.Blocks {
			mark = "! "
		}
		c.Printf("%s%s\n    %s\n", mark, it.What, it.Command)
		if it.Why != "" {
			c.Printf("    why: %s\n", it.Why)
		}
	}
	return items, nil
}

func init() {
	Register(&Command{Path: "lazy rescue", Summary: "See why the agent is stuck on a step, and give it a hint",
		Help: "When " + itoaCLI(engine.RescueAfter) + " runs of one step changed nothing, the run stops and asks you. This shows the step, " +
			"how its last run ended and the end of what the tool printed, and what the evidence says is still missing. " +
			"--hint, in your own terminal, gives the agent fresh tries with your hint in its prompt; you can also do the " +
			"step yourself and run 'agentready lazy run' again.",
		Examples: []string{"agentready lazy rescue", `agentready lazy rescue --hint "the test needs the TZ variable set to UTC"`},
		Who:      WhoAny,
		Flags: func(fs *flag.FlagSet, c *Ctx) {
			c.StrFlag(fs, "plan", "", "the plan (default: the only plan)")
			c.StrFlag(fs, "hint", "", "your hint for the agent (your own terminal only)")
		},
		Run: runLazyRescue})
}

func itoaCLI(n int) string { return strconv.Itoa(n) }

func runLazyRescue(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	r, err := e.LazyRescue(c.String("plan"))
	if err != nil {
		return nil, err
	}
	if r == nil {
		c.Printf("No step is stuck.\n")
		return map[string]any{"stuck": false}, nil
	}
	c.Printf("The agent is stuck on: %s\n", r.Step.What)
	if r.Step.Command != "" {
		c.Printf("  command: %s\n", r.Step.Command)
	}
	a := r.Attempt
	ended := "exit " + strconv.Itoa(a.Exit)
	if a.TimedOut {
		ended = "timed out"
	}
	c.Printf("  %d runs changed nothing; the last one %s at %s\n", a.Count, ended, a.At)
	for _, m := range r.Missing {
		c.Printf("  still missing: %s\n", m)
	}
	if r.Hint != "" {
		c.Printf("  your earlier hint: %s\n", r.Hint)
	}
	if a.Tail != "" {
		c.Printf("\nThe end of what the tool printed:\n%s\n", a.Tail)
	}
	hint := strings.TrimSpace(c.String("hint"))
	if hint == "" {
		c.Printf("\nGive the agent a hint with --hint \"…\", or do the step yourself, then run 'agentready lazy run' again.\n")
		return r, nil
	}
	if err := c.HumanChannel("Give the agent this hint for \"" + r.Step.What + "\":\n  " + hint); err != nil {
		return nil, err
	}
	if err := e.LazyRescueHint(r, hint, "tty"); err != nil {
		return nil, err
	}
	r.Hint = hint
	c.Printf("\nThe hint is recorded; the agent gets fresh tries of this step with it.\n")
	return r, nil
}
