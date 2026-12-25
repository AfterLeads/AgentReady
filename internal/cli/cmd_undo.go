package cli

import (
	"flag"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
)

func init() {
	Register(
		&Command{Path: "undo", Args: "[entry]", Summary: "Reverse the engine's last change that can be undone",
			Help: "Changes that record their inverse can be undone while nothing has changed since: a 'feature update' (the " +
				"branch goes back to where it was; the review and approval it made stale stay stale), an import into " +
				"config.yaml or a save of the settings page (the earlier file comes back; a person confirms) and a checkpoint " +
				"restore (the files it replaced come back). Without an entry the newest change that is not " +
				"undone yet is reversed, so running undo again steps further back. Each undo is an entry of its own: undoing it " +
				"does the change again. --list shows the recent changes and whether each can be undone now. A branch that moved " +
				"afterwards is never moved back, so later work is never thrown away.",
			Examples: []string{"agentready undo --list", "agentready undo", "agentready undo 42"},
			Flags:    func(fs *flag.FlagSet, c *Ctx) { c.BoolFlag(fs, "list", "list the recent changes that have an inverse") },
			Who:      WhoAny, Mutates: true, Run: runUndo},
		&Command{Path: "overlap", Summary: "List features in flight that change the same files",
			Help: "For each started, unmerged feature, the other features in flight whose branches change some of the same " +
				"files since they left their target. Shared files may still merge cleanly ('feature status' runs the trial " +
				"merge); the list tells you whom to talk to before the second merge. It reads git and changes nothing.",
			Examples: []string{"agentready overlap", "agentready overlap --json"},
			Who:      WhoAny, Run: runOverlap},
	)
}

func runUndo(c *Ctx) (any, error) {
	if len(c.Args) > 1 {
		return nil, core.M("AR-E0004", "{arg}", c.Args[1], "{cmd}", "undo")
	}
	var seq int64
	if len(c.Args) == 1 {
		n, err := strconv.ParseInt(strings.TrimPrefix(c.Args[0], "#"), 10, 64)
		if err != nil || n <= 0 {
			return nil, core.M("AR-E0005", "{value}", c.Args[0], "{name}", "[entry]", "{reason}", "an entry is the number 'agentready undo --list' shows",
				"{allowed}", "a positive number")
		}
		seq = n
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	list, err := e.UndoList(1 << 30)
	if err != nil {
		return nil, err
	}
	if c.Bool("list") {
		if len(list) > 20 {
			list = list[:20]
		}
		if len(list) == 0 {
			c.Printf("Nothing recorded can be undone.\n")
		}
		for _, u := range list {
			state := "can be undone"
			switch {
			case !u.Undoable:
				state = u.Why
			case u.Human:
				state = "can be undone by a person"
			}
			c.Printf("%5d  %s  %s: %s\n", u.Seq, u.At, u.What, state)
		}
		return list, nil
	}
	// A change that needs a person is confirmed before anything moves; the engine applies the same choice.
	for _, u := range list {
		if (seq == 0 && u.Next()) || u.Seq == seq {
			if u.Undoable && u.Target == "config.yaml" {
				return undoConfig(c, e, u)
			}
			if u.Undoable && u.Human {
				if err := c.HumanChannel("Undo " + u.What + "."); err != nil {
					return nil, err
				}
			}
			break
		}
	}
	res, err := e.Undo(seq)
	if err != nil {
		return nil, err
	}
	c.Printf("Undid %s (entry %d). 'agentready undo %d' does it again.\n", res.What, res.Undid, res.Seq)
	return res, nil
}

// undoConfig puts config.yaml back to what it was before a recorded change. When that loosens protection the person
// sees what changes and confirms it, and that is their approval of the weaker policy too.
func undoConfig(c *Ctx, e *engine.Engine, u engine.UndoEntry) (any, error) {
	p, err := e.PreviewConfigUndo(u.Seq)
	if err != nil {
		return nil, err
	}
	person := p.NeedsPerson || u.Human
	if person {
		if err := c.HumanChannel("Undo " + u.What + ":" + configLines(p)); err != nil {
			return nil, err
		}
	}
	res, err := e.ConfigUndo(u.Seq, person, "undone with agentready undo", "confirmed by a person with agentready undo")
	if err != nil {
		return nil, err
	}
	c.Printf("Undid %s (entry %d). 'agentready undo %d' does it again.\n", u.What, u.Seq, res.Seq)
	return &engine.UndoResult{Undid: u.Seq, What: u.What, Seq: res.Seq}, nil
}

func runOverlap(c *Ctx) (any, error) {
	if len(c.Args) > 0 {
		return nil, core.M("AR-E0004", "{arg}", c.Args[0], "{cmd}", "overlap")
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	r, err := e.Overlaps()
	if err != nil {
		return nil, err
	}
	shared := 0
	for _, f := range r.Features {
		for _, o := range f.Overlaps {
			if o.With < f.Feature {
				continue // each pair once
			}
			shared++
			c.Printf("%s (%s) and %s (%s): %s\n", f.Feature, f.Branch, o.With, o.Branch, strings.Join(o.Files, ", "))
		}
	}
	if shared == 0 {
		c.Printf("No two features in flight change the same files (%s).\n", core.Count(len(r.Features), "feature"))
	}
	return r, nil
}
