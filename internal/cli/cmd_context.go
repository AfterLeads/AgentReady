package cli

import (
	"flag"
	"fmt"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/memory"
)

// orientCap bounds each list (the memory files twice as many) of 'context --orient' so the whole stays within 120 lines.
const orientCap = 8

func init() {
	Register(
		&Command{Path: "memory search", Args: "<words>", Summary: "Find memory entries by words, best match first",
			Help: "Ranks the live entries with BM25 over their title (weighted double), text, tags and identifier; common words " +
				"are ignored and expired entries are left out. --tag requires every given tag; --conf accepts any given class.",
			Examples: []string{"agentready memory search \"release checklist\"", "agentready memory search stripe webhook --tag integration:stripe --conf verified --json"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.ListFlag(fs, "tag", "only entries with every one of these tags")
				c.ListFlag(fs, "conf", "only entries of these confidence classes")
				c.IntFlag(fs, "limit", 10, "at most this many results")
			},
			Run: runMemorySearch},
		&Command{Path: "context", Summary: "Print what to read before starting, within the size budget",
			Help: "--orient prints a read-only overview for a newcomer in at most 120 lines: plans, work in progress, what is " +
				"ready next, the memory files and where everything is. --task, --feature, --role and --activity evaluate the " +
				"loading map in memory/INDEX.md against the task's components and tags (and its feature's tags) and list the " +
				"memory files and sections to read, then related entries from other files, stopping at " +
				"memory.context_budget_lines; expired entries are dropped. --print prints the text itself.",
			Examples: []string{"agentready context --orient", "agentready context --task AR-TASK-0012 --print",
				"agentready context --role reviewer --feature AR-FEAT-0003 --json"},
			Who: WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.BoolFlag(fs, "orient", "an overview of the project and the vault")
				c.StrFlag(fs, "task", "", "the task about to be worked on")
				c.StrFlag(fs, "feature", "", "the feature about to be worked on")
				c.StrFlag(fs, "role", "", "the role: implementer, reviewer, planner")
				c.StrFlag(fs, "activity", "", "the activity: planning, debugging")
				c.BoolFlag(fs, "print", "print the text of every place on the list")
			},
			Run: runContext},
	)
}

func runMemorySearch(c *Ctx) (any, error) {
	if len(c.Args) == 0 {
		return nil, core.M("AR-E0709", "{what}", "search words", "{need}", "one or more words", "{why}", "the search ranks entries by them",
			"{do}", "agentready memory search \"release checklist\"")
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	hits, err := e.MemorySearch(strings.Join(c.Args, " "), c.List("tag"), c.List("conf"), c.Int("limit"))
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		c.Printf("No entry matches\n")
	}
	for _, h := range hits {
		c.Printf("%5.2f  %s  %s\n       %s · %s\n", h.Score, h.Entry.ID, h.Entry.Title, h.Entry.File, h.Entry.Conf)
	}
	return map[string]any{"hits": hits}, nil
}

func runContext(c *Ctx) (any, error) {
	in := engine.ContextInput{Task: c.String("task"), Feature: c.String("feature"), Role: c.String("role"), Activity: c.String("activity")}
	orient := c.Bool("orient")
	if orient && (in != engine.ContextInput{}) {
		return nil, core.M("AR-E0703", "{value}", "--orient with --task, --feature, --role or --activity", "{what}", "flag combination", "{allowed}", "--orient alone, or any of the others")
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	if orient {
		r, err := e.Orient()
		if err != nil {
			return nil, err
		}
		printOrient(c, r)
		return r, nil
	}
	r, err := e.Context(in)
	if err != nil {
		return nil, err
	}
	var subj []string
	for _, p := range [][2]string{{"task", r.Subject.Task}, {"feature", r.Subject.Feature}, {"role", r.Subject.Role}, {"activity", r.Subject.Activity}} {
		if p[1] != "" {
			subj = append(subj, p[0]+" "+p[1])
		}
	}
	if len(subj) == 0 {
		subj = []string{"any work"}
	}
	c.Printf("Read before starting (%s) · %d of %d lines\n", strings.Join(subj, ", "), r.Lines, r.Budget)
	if len(r.Subject.Components)+len(r.Subject.Tags) > 0 {
		c.Printf("Components: %s · Tags: %s\n", orDash(strings.Join(r.Subject.Components, ", ")), orDash(strings.Join(r.Subject.Tags, ", ")))
	}
	for _, rd := range r.Reads {
		where := brand.VaultDir + "/memory/" + rd.File
		if rd.Section != "" {
			where += " § " + rd.Section
		}
		if rd.Missing {
			c.Printf("  - %s  (%s; not written yet)\n", where, rd.Why)
			continue
		}
		c.Printf("  - %s  (%s; %s)\n", where, rd.Why, lineCount(rd.Lines))
	}
	if len(r.Related) > 0 {
		c.Printf("Related entries in other files:\n")
		for _, en := range r.Related {
			c.Printf("  - %s  %s  (%s)\n", en.ID, en.Title, en.File)
		}
	}
	if len(r.OverBudget) > 0 {
		c.Printf("Left out, over the budget: %s\n", strings.Join(r.OverBudget, ", "))
	}
	if len(r.Expired) > 0 {
		c.Printf("Dropped as expired: %s\n", strings.Join(r.Expired, ", "))
	}
	if c.Bool("print") {
		for _, rd := range r.Reads {
			if rd.Missing {
				continue
			}
			c.Printf("\n===== memory/%s =====\n%s", rd.File+sectionSuffix(rd.Section), rd.Text)
		}
		for _, en := range r.Related {
			c.Printf("\n===== %s (memory/%s) =====\n%s", en.ID, en.File, memory.Format(en))
		}
	}
	return r, nil
}

func sectionSuffix(s string) string {
	if s == "" {
		return ""
	}
	return "#" + s
}

func capped(c *Ctx, xs []string, none string, limit int) {
	if len(xs) == 0 {
		c.Printf("  %s\n", none)
	}
	for i, x := range xs {
		if i == limit {
			c.Printf("  … and %d more\n", len(xs)-limit)
			break
		}
		c.Printf("  %s\n", x)
	}
}

func printOrient(c *Ctx, r *engine.OrientReport) {
	name := r.Project
	if name == "" {
		name = "this project"
	}
	c.Printf("%s · %s · profile %s · %s project\n", brand.Product, name, r.Profile, r.Mode)
	c.Printf("\nPlans\n")
	var xs []string
	for _, p := range r.Plans {
		xs = append(xs, fmt.Sprintf("%s  %s  (%s)", p.ID, p.Title, p.Status))
	}
	capped(c, xs, "none yet: agentready plan suggest \"…\", then agentready new plan --title \"…\"", orientCap)
	c.Printf("\nIn progress\n")
	xs = nil
	for _, t := range r.Active {
		x := t.ID + "  " + t.Title
		if t.Cursor != "" {
			x += "  (after " + t.Cursor + ")"
		}
		xs = append(xs, x)
	}
	capped(c, xs, "nothing", orientCap)
	c.Printf("\nReady next\n")
	if len(r.Next) == 0 && len(r.Awaiting) > 0 {
		capped(c, r.Awaiting, "", orientCap)
	} else {
		capped(c, r.Next, "nothing is ready: agentready next explains why", orientCap)
	}
	c.Printf("\nMemory (%s/memory/, start with INDEX.md)\n", brand.VaultDir)
	xs = nil
	for _, m := range r.Memory {
		xs = append(xs, fmt.Sprintf("%-18s %s", m.File, m.Holds))
	}
	capped(c, xs, "no index yet: agentready init", 2*orientCap)
	if r.Inbox > 0 {
		c.Printf("  %d inbox notes wait for triage: agentready memory candidates\n", r.Inbox)
	}
	c.Printf("\nWhere things are (in %s/)\n", brand.VaultDir)
	for _, w := range [][2]string{{"config.yaml", "settings and policy"}, {"specs/", "requirements, specifications, decisions"},
		{"plans/", "plans, features, tasks"}, {"records/", "reviews, approvals, requests, handoffs"},
		{"views/", "progress and traceability views"}, {"kit/", "skills and role definitions"}} {
		c.Printf("  %-12s %s\n", w[0], w[1])
	}
	c.Printf("\nKey commands\n")
	for _, k := range [][2]string{{"agentready status", "the current state and what waits for a human"},
		{"agentready next", "ready work in order, with the reason for the rest"},
		{"agentready context --task <T>", "what to read before a task"},
		{"agentready memory search <words>", "find what the project already knows"},
		{"agentready help <command>", "every command, with examples"}} {
		c.Printf("  %-34s %s\n", k[0], k[1])
	}
}

func lineCount(n int) string {
	if n == 1 {
		return "1 line"
	}
	return fmt.Sprintf("%d lines", n)
}
