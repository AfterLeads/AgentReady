package cli

import (
	"errors"
	"flag"
	"fmt"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/items"
)

func init() {
	Register(
		&Command{Path: "phase close", Args: "<phase>", Summary: "Close a phase at its gate: the annotated tag, the event and the vault tag",
			Help: "Closes a phase when its Definition of Done holds: every feature merged (P1), the phase profile passing at " +
				"the head of the target branch on a clean tree (P2), evidence for every exit criterion (P3) and no open blocker " +
				"finding or escalation (P4). With approval.phase_gate: human it also needs the human's phase-gate approval bound " +
				"to that head (P5): the first call asks for it and prints the card, and after the human approves, the next call " +
				"closes the phase. Closing creates the annotated tag named by git.tags.phase at that head, records phase.closed, " +
				"tags the vault phase/<phase> and reminds you to back up the vault. Closing a closed phase again changes nothing. " +
				"With approval.granularity: phase (integration-branch mode) the target is the phase's integration branch, and closing " +
				"first merges it into the protected branch with --no-ff; the tag marks the integration head that passed.",
			Examples: []string{"agentready phase close AR-PHASE-0001", "agentready phase close AR-PHASE-0002 --json"},
			Who:      WhoImplementer, Mutates: true,
			Run: runPhaseClose},
		&Command{Path: "report dod", Summary: "Evaluate the phase or release Definition of Done from evidence",
			Help: "For one phase (--phase) or every phase: the conditions P1 to P5 of the phase gate with what holds and what " +
				"is missing, the features with whether they are merged, and each exit criterion with its evidence. It reads " +
				"only; 'phase close' acts on the same evaluation. With --level release it evaluates the release instead: " +
				"every must requirement verified (R1), a trace without gaps (R2), every phase closed (R3), the checklist " +
				"under 'Build and release' in the operations specification ticked (R4) and no open blocker finding or " +
				"escalation (R5); it exits 1 while any of them fails.",
			Examples: []string{"agentready report dod", "agentready report dod --phase AR-PHASE-0001 --json",
				"agentready report dod --level release"},
			Who: WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "phase", "", "only this phase")
				c.StrFlag(fs, "level", "phase", "phase or release")
			},
			Run: runReportDoD},
	)
	StatusHook = append(StatusHook, statusPhases)
}

// statusPhases lists each phase that has features: closed with its tag, or open with how many features are merged;
// a phase whose features are all merged is to be closed before anything else.
func statusPhases(e *engine.Engine, d *StatusData) {
	s, err := e.LoadItems()
	if err != nil {
		return
	}
	for _, pid := range sortedPlanIDs(s) {
		for _, ph := range s.Plans[pid].Roadmap {
			total, merged := 0, 0
			for _, f := range s.Features {
				if f.Phase != ph.Phase {
					continue
				}
				total++
				if fs := e.State.Features[f.ID]; fs != nil && fs.MergedAt != "" {
					merged++
				}
			}
			if st := e.State.Phases[ph.Phase]; st != nil && st.Status == "closed" {
				d.Phases = append(d.Phases, ph.Phase+" "+ph.Title+": closed at "+st.Tag)
				continue
			}
			if total == 0 {
				continue
			}
			line := fmt.Sprintf("%s %s: open, %d of %d features merged", ph.Phase, ph.Title, merged, total)
			if merged == total {
				line += "; close it first: agentready phase close " + ph.Phase
				if d.Next == "" && d.Session != "" && d.Stop == nil {
					d.Next = "agentready report dod --phase " + ph.Phase + ", then agentready phase close " + ph.Phase
				}
			}
			d.Phases = append(d.Phases, line)
		}
	}
}

func sortedPlanIDs(s *items.Set) []string {
	ids := make([]string, 0, len(s.Plans))
	for id := range s.Plans {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func runPhaseClose(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	id, err := c.Arg(0, "phase")
	if err != nil {
		return nil, err
	}
	res, err := e.PhaseClose(id)
	if err != nil {
		var ce *core.Error
		if errors.As(err, &ce) && ce.Code == "AR-E0942" {
			if card, _ := ce.Details["card"].(string); card != "" {
				c.Printf("%s\n", card)
			}
		}
		return nil, err
	}
	switch {
	case res.Already:
		c.Printf("%s is already closed (tag %s at %s); nothing changed\n", res.Phase, res.Tag, gitx.ShortOid(res.Head))
	default:
		c.Printf("Closed %s: tag %s at %s, vault tag %s\n", res.Phase, res.Tag, gitx.ShortOid(res.Head), res.VaultTag)
		if res.MergeCommit != "" {
			c.Printf("  merged %s into %s with --no-ff: %s\n", res.Integration, res.Into, gitx.ShortOid(res.MergeCommit))
		}
		for _, l := range res.Summary {
			c.Printf("  %s\n", l)
		}
	}
	c.Printf("Next: %s\n", res.Next)
	return res, nil
}

func runReportDoD(c *Ctx) (any, error) {
	level := c.String("level")
	if level != "phase" && level != "release" {
		return nil, core.M("AR-E0703", "{value}", level, "{what}", "level", "{allowed}", "phase, release")
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	if level == "release" {
		if c.String("phase") != "" {
			return nil, core.M("AR-E0003", "{flag}", "--phase", "{reason}", "the release level covers every phase", "{cmd}", "report dod")
		}
		return runReleaseDoD(c, e)
	}
	var list []*engine.PhaseDoD
	if id := c.String("phase"); id != "" {
		d, err := e.PhaseStatus(id)
		if err != nil {
			return nil, err
		}
		list = append(list, d)
	} else if list, err = e.AllPhases(); err != nil {
		return nil, err
	}
	for i, d := range list {
		if i > 0 {
			c.Printf("\n")
		}
		state := d.Status
		switch {
		case d.Status == "closed":
			state += " (tag " + d.Tag + ")"
		case d.Closable:
			state += ", ready to close"
		case d.Ready:
			state += ", waits for the human's approval"
		}
		c.Printf("%s %s — %s\n", d.Phase, d.Title, state)
		for _, cd := range d.Conditions {
			mark := "✗"
			if cd.Pass {
				mark = "✓"
			}
			line := "  " + mark + " " + cd.ID + " " + cd.Text
			if len(cd.Detail) > 0 && !cd.Pass {
				line += ": " + strings.Join(cd.Detail, "; ")
			}
			c.Printf("%s\n", line)
			if !cd.Pass && cd.Command != "" {
				c.Printf("      → %s\n", cd.Command)
			}
		}
		for _, x := range d.Exit {
			ev := x.Evidence
			if ev == "" {
				ev = "no evidence yet"
			}
			c.Printf("  %s %s — %s\n", x.Ref, x.Text, ev)
		}
	}
	if len(list) == 1 {
		return list[0], nil
	}
	return map[string]any{"phases": list}, nil
}

// runReleaseDoD prints the release conditions and the checklist; it fails while any condition fails.
func runReleaseDoD(c *Ctx, e *engine.Engine) (any, error) {
	d, err := e.ReleaseStatus()
	if err != nil {
		return nil, err
	}
	state := "not ready"
	if d.Ready {
		state = "ready"
	}
	c.Printf("Release — %s\n", state)
	for _, cd := range d.Conditions {
		mark := "✗"
		if cd.Pass {
			mark = "✓"
		}
		line := "  " + mark + " " + cd.ID + " " + cd.Text
		if len(cd.Detail) > 0 && !cd.Pass {
			line += ": " + strings.Join(cd.Detail, "; ")
		}
		c.Printf("%s\n", line)
	}
	if len(d.Checklist) > 0 {
		c.Printf("Checklist:\n")
		for _, it := range d.Checklist {
			box := "[ ]"
			if it.Done {
				box = "[x]"
			}
			c.Printf("  %s %s (%s)\n", box, it.Text, it.Spec)
		}
	}
	if !d.Ready {
		return nil, d.NotReady()
	}
	return d, nil
}
