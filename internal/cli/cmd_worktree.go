package cli

import (
	"flag"
	"strconv"
	"strings"
)

func init() {
	Register(
		&Command{Path: "worktree add", Args: "<feature>", Summary: "Give a feature its own worktree",
			Help: "An unstarted feature is started in a new worktree (as 'feature start --worktree' does). A started feature gets " +
				"a worktree for its existing branch; the branch may not be checked out anywhere else. Worktrees go to " +
				"worktrees.location (inside: .agentready/worktrees/<branch>; sibling: ../<repository>.worktrees/<branch>). Every " +
				"worktree shares the vault, the worklog and the lock; each runs its own session.",
			Examples: []string{"agentready worktree add AR-FEAT-0002", "agentready worktree add AR-FEAT-0003 --json"},
			Who:      WhoImplementer, Mutates: true,
			Run: runWorktreeAdd},
		&Command{Path: "worktree list", Summary: "List the worktrees with their feature, changes, merge state and sessions",
			Help: "Every working tree of the repository: its branch and head, the feature it belongs to, how many files are not " +
				"committed, whether its head is merged into the feature's target, and the live sessions and leased tasks in it.",
			Examples: []string{"agentready worktree list", "agentready worktree list --json"},
			Who:      WhoAny,
			Run:      runWorktreeList},
		&Command{Path: "worktree retire", Args: "<feature|branch|path>", Summary: "Remove a worktree whose work is merged",
			Help: "Refuses the main working tree, a worktree with uncommitted or untracked files, one whose head is not merged into " +
				"the feature's target, and one where a live session works or a task is leased. With worktrees.cleanup: after-merge " +
				"the worktree is removed at once with 'git worktree remove' (never --force); with request, a worktree-remove request " +
				"is filed for the human to approve, and 'agentready request run <RQ>' removes it. The branch always stays.",
			Examples: []string{"agentready worktree retire AR-FEAT-0002", "agentready worktree retire feat/p02-export --reason \"merged on Friday\""},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "reason", "", "why, for the request card (worktrees.cleanup: request)")
			},
			Run: runWorktreeRetire},
	)
}

func runWorktreeAdd(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<feature>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, err := e.WorktreeAdd(id)
	if err != nil {
		return nil, conditions(c, err)
	}
	switch {
	case res.Already:
		c.Printf("%s already has its worktree: %s (%s)\n", res.Feature, res.Worktree, res.Branch)
	case res.Started:
		c.Printf("%s started on %s in the new worktree %s\n", res.Feature, res.Branch, res.Worktree)
	default:
		c.Printf("%s: worktree %s for %s\n", res.Feature, res.Worktree, res.Branch)
	}
	c.Printf("Next: cd %s, start a session there ('agentready session start …'), then 'agentready next'\n", res.Worktree)
	return res, nil
}

func runWorktreeList(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	list, err := e.WorktreeList()
	if err != nil {
		return nil, err
	}
	for _, w := range list {
		var notes []string
		switch {
		case w.Missing:
			notes = append(notes, "missing on disk")
		case w.Dirty > 0:
			notes = append(notes, strconv.Itoa(w.Dirty)+" uncommitted")
		default:
			notes = append(notes, "clean")
		}
		if !w.Main && w.Merged {
			notes = append(notes, "merged into "+w.Target)
		} else if !w.Main {
			notes = append(notes, "not merged into "+w.Target)
		}
		if len(w.Sessions) > 0 {
			notes = append(notes, "sessions "+strings.Join(w.Sessions, ", "))
		}
		if len(w.Leases) > 0 {
			notes = append(notes, "leases "+strings.Join(w.Leases, ", "))
		}
		c.Printf("%-24s %-28s %s %s · %s\n", w.Name, orDash(w.Branch), short(w.Head), orDash(w.Feature), strings.Join(notes, " · "))
		c.Printf("  %s\n", w.Path)
	}
	return list, nil
}

func runWorktreeRetire(c *Ctx) (any, error) {
	arg, err := c.Arg(0, "<feature|branch|path>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, err := e.WorktreeRetire(arg, c.String("reason"))
	if err != nil {
		return nil, err
	}
	if res.Request != nil {
		c.Printf("%s", res.Request.Card)
		if res.Request.Next != "" {
			c.Printf("\nNext    : %s\n", res.Request.Next)
		}
		return res, nil
	}
	c.Printf("Removed the worktree %s; the branch %s stays.\n", res.Worktree, orDash(res.Branch))
	return res, nil
}
