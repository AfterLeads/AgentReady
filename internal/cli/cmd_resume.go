package cli

import (
	"flag"
	"strings"

	"github.com/afterleads/agentready/internal/engine"
)

func init() {
	Register(
		&Command{Path: "resume", Summary: "Check consistency and report where every task in progress stands",
			Help: "Runs the consistency check (C1 to C13) over git, the worklog, the snapshot, the baseline and the files, then " +
				"reports every task in progress: its class (clean, dirty, diverged, orphaned, corrupt), the step to continue with, " +
				"the uncommitted files compared with the last checkpoint, the commits since it, what passed and what failed last, " +
				"the last commands and one recommended command. It first takes a checkpoint and repairs only what is mechanical " +
				"and safe (a stale lock, an interrupted worklog line, the snapshot while the worklog chain is intact, an interrupted " +
				"merge). It never discards work. " +
				"An integrity violation (a commit on a protected branch that was not accounted for, a linked commit that left its " +
				"branch) opens an escalation that stops all work until a human restores the repository or accepts the state. " +
				"--check stops after the check, repairs nothing, works while work is stopped and exits 1 unless everything is " +
				"consistent.",
			Examples: []string{"agentready resume", "agentready resume --check", "agentready resume --json"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.BoolFlag(fs, "check", "run the consistency check only and repair nothing")
			},
			Run: runResume},
	)
}

func runResume(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	check := c.Bool("check")
	rep, err := e.Resume(check)
	if err != nil {
		return nil, err
	}
	// Uncommitted and unattributed changes come first: they are what a resumed agent must not lose.
	if len(rep.Uncommitted) > 0 {
		c.Printf("Uncommitted changes (%d):\n", len(rep.Uncommitted))
		for _, f := range rep.Uncommitted {
			c.Printf("  %s\n", f)
		}
	}
	if len(rep.Unattributed) > 0 {
		c.Printf("Commits linked to no task (%d):\n", len(rep.Unattributed))
		for _, x := range rep.Unattributed {
			c.Printf("  %s\n", x)
		}
	}
	if len(rep.Uncommitted)+len(rep.Unattributed) > 0 {
		c.Printf("\n")
	}
	if rep.Checkpoint != "" {
		c.Printf("Checkpoint %s taken before reconciling.\n\n", rep.Checkpoint)
	}
	c.Printf("Consistency check:\n")
	for _, ch := range rep.Checks {
		mark := map[string]string{engine.CheckOK: "ok  ", engine.CheckInfo: "info", engine.CheckRepaired: "fixd",
			engine.CheckFail: "FAIL", engine.CheckViolation: "STOP"}[ch.Result]
		c.Printf("  %s %-4s %-22s %s\n", mark, ch.ID, ch.Name, ch.Detail)
		for _, it := range ch.Items {
			c.Printf("            - %s\n", it)
		}
		if ch.Do != "" && ch.Result != engine.CheckOK && ch.Result != engine.CheckRepaired {
			c.Printf("            do: %s\n", ch.Do)
		}
	}
	for _, r := range rep.Repairs {
		c.Printf("  repaired: %s\n", r)
	}
	for _, x := range rep.Closed {
		c.Printf("  closed %s: the check passes again\n", x)
	}
	for _, x := range rep.Escalations {
		c.Printf("  open integrity escalation %s\n", x)
	}
	for _, t := range rep.Tasks {
		c.Printf("\n%s (%s on %s): %s, %s\n", t.Task, t.Feature, orDashCLI(t.Branch), t.Class, t.Why)
		c.Printf("  continue at : %s (last done %s)\n", orDashCLI(t.Cursor), orDashCLI(t.LastDone))
		if t.Checkpoint != "" {
			c.Printf("  checkpoint  : %s\n", t.Checkpoint)
		}
		for _, f := range t.Files {
			c.Printf("  file        : %s (%s)\n", f.Path, f.State)
		}
		for _, x := range t.Commits {
			c.Printf("  commit      : %s\n", x)
		}
		for _, x := range t.Verified {
			c.Printf("  passed      : %s\n", x)
		}
		for _, x := range t.Failed {
			c.Printf("  failed      : %s\n", x)
		}
		for _, x := range t.Commands {
			c.Printf("  command     : %s\n", x)
		}
		if t.Note != "" {
			c.Printf("  note        : %s\n", t.Note)
		}
		c.Printf("  next        : %s\n", t.Recommend)
	}
	for _, p := range rep.Planning {
		c.Printf("\n%s planning: %d of %d stages done (%s), next %s\n", p.Plan, len(p.Completed), len(engine.PlanningStages),
			strings.Join(p.Completed, ", "), p.Next)
	}
	if rep.Recommend != "" {
		c.Printf("\nRecommended: %s\n", rep.Recommend)
	}
	if !rep.Consistent {
		c.ExitCode = 1
	}
	return rep, nil
}

func orDashCLI(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}
