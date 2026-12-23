package cli

import (
	"flag"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
)

func init() {
	Register(
		&Command{Path: "merge", Args: "<feature>", Summary: "Merge an approved feature into its target with a merge commit",
			Help: "Takes the merge lock (a second merge waits), checks every prerequisite of 'feature status' (a review that is not " +
				"PASS at head or an approval that no longer holds exits 5), requires a clean tree, switches to the target (or uses the " +
				"worktree that has it), fast-forwards it from the remote (divergence stops the merge), runs 'git merge --no-ff " +
				"--no-commit', runs gate_profiles.merge on the merged tree (the feature profile when it is empty) and commits with " +
				"the trailers AgentReady-Feature, AgentReady-Review, AgentReady-Approval, Reviewed-by and Approved-by. A conflict " +
				"(exit 7) or a failing gate (exit 1) aborts and leaves branch and target unchanged. The approval is consumed, the " +
				"target is pushed when git.push is auto, and git.merge.after_merge is applied. The engine never resets or reverts " +
				"the target: a red target after the merge opens an escalation. --preview changes nothing: it lists the commits and " +
				"files the merge would bring in, the conflicts with the target, the gates that would run, what still blocks it and " +
				"the merge message as far as it is known, and exits 1 when the merge could not run now.",
			Examples: []string{"agentready merge AR-FEAT-0001", "agentready merge AR-FEAT-0001 --preview", "agentready merge AR-FEAT-0001 --json"},
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.BoolFlag(fs, "preview", "show what the merge would do and change nothing")
			},
			Who: WhoImplementer, Mutates: true, Run: runMerge},
		&Command{Path: "feature update", Args: "<feature>", Summary: "Merge the target into the feature branch (never a rebase)",
			Help: "Runs on the feature branch with a clean tree. Fast-forwards the target from the remote, then merges it into the " +
				"branch with a merge commit. A conflict is left in progress for you to resolve and commit (exit 7). Either way the " +
				"latest review round becomes stale and the approval is invalidated: verify, review and approval follow again and " +
				"cover the merge delta.",
			Examples: []string{"agentready feature update AR-FEAT-0001", "agentready feature update AR-FEAT-0001 --json"},
			Who:      WhoImplementer, Mutates: true, Run: runFeatureUpdate},
		&Command{Path: "push", Args: "[branch]", Summary: "Push a branch to git.remote, never with force",
			Help: "Pushes the current branch, or the one given, to git.remote with a plain refspec: a refusal by the remote is " +
				"reported, never forced. The pre-push hook still decides what may reach a protected branch. Refused when git.push " +
				"is never. With git.push: auto the engine also pushes the feature branch after task done and the target after merge.",
			Examples: []string{"agentready push", "agentready push feat/sign-in"},
			Who:      WhoImplementer, Mutates: true, Run: runPush},
	)
}

func runMerge(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<feature>")
	if err != nil {
		return nil, err
	}
	if c.Bool("preview") {
		return runMergePreview(c, id)
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, err := e.Merge(id, gateProgress(c))
	if err != nil {
		return nil, conditions(c, err)
	}
	c.Printf("Merged %s (%s @ %s) into %s: %s\n", res.Feature, res.Branch, short(res.Head), res.Target, short(res.Commit))
	c.Printf("  parents  : %s\n", strings.Join(shortAll(res.Parents), " "))
	c.Printf("  gates    : %s profile on the merged tree, %s\n", res.Profile, res.Run)
	switch {
	case res.Approval != "":
		c.Printf("  approval : %s consumed · review %s\n", res.Approval, orDash(res.Review))
	case res.Lazy != nil:
		c.Printf("  approval : the mandate of %s (%s, %s) · review %s\n", res.Lazy.Mandate, res.Lazy.Tier, res.Lazy.Decision, orDash(res.Review))
	default: // into a phase branch: the phase gate approves the whole phase
		c.Printf("  approval : at the phase gate · review %s\n", orDash(res.Review))
	}
	if len(res.Pushed) > 0 {
		c.Printf("  pushed   : %s\n", strings.Join(res.Pushed, ", "))
	}
	if res.Archived != "" {
		c.Printf("  archived : %s as %s\n", res.Branch, res.Archived)
		if res.DeleteRequest != "" {
			c.Printf("  delete   : %s kept until a human approves %s, then 'agentready request run %s'\n", res.Branch, res.DeleteRequest, res.DeleteRequest)
		}
	}
	for _, w := range res.Warnings {
		c.Printf("  warning  : %s\n", w)
	}
	if res.Escalation != "" {
		c.Printf("The target is red after the merge (%s): escalation %s is open. The engine never resets or reverts it;\n"+
			"plan a fix feature from the red target and merge it through review and approval.\n", orDash(res.PostRun), res.Escalation)
		c.ExitCode = 1
		return res, nil
	}
	c.Println("Next: agentready next")
	return res, nil
}

func runFeatureUpdate(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<feature>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, err := e.FeatureUpdate(id)
	if res == nil {
		return nil, conditions(c, err)
	}
	switch {
	case res.Already:
		c.Printf("%s already contains %s at %s; nothing to merge\n", res.Branch, res.Target, short(res.TargetHead))
		return res, nil
	case len(res.Conflicts) > 0:
		c.Printf("Merging %s (%s) into %s stopped on conflicts:\n", res.Target, short(res.TargetHead), res.Branch)
		for _, f := range res.Conflicts {
			c.Printf("  - %s\n", f)
		}
	default:
		c.Printf("Merged %s (%s) into %s: %s\n", res.Target, short(res.TargetHead), res.Branch, short(res.Commit))
	}
	if len(res.Stale) > 0 {
		c.Printf("  now stale: %s\n", strings.Join(res.Stale, ", "))
	}
	if err == nil {
		c.Printf("Next: agentready feature verify %s, then a new review round\n", res.Feature)
	}
	return res, err
}

func runPush(c *Ctx) (any, error) {
	branch := ""
	if len(c.Args) > 0 {
		branch = c.Args[0]
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, err := e.Push(branch)
	if err != nil {
		return nil, err
	}
	c.Printf("Pushed %s (%s) to %s\n", res.Branch, short(res.Head), res.Remote)
	return res, nil
}

func shortAll(oids []string) []string {
	out := make([]string, 0, len(oids))
	for _, o := range oids {
		out = append(out, short(o))
	}
	return out
}

func runMergePreview(c *Ctx, id string) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	p, err := e.MergePreview(id)
	if err != nil {
		return nil, err
	}
	c.Printf("Preview: merge %s (%s @ %s) into %s\n", p.Feature, p.Branch, orDash(p.Head), p.Target)
	c.Printf("  commits  : %d\n", len(p.Commits))
	for _, l := range p.Commits {
		c.Printf("             %s\n", l)
	}
	c.Printf("  files    : %d\n", len(p.Files))
	if len(p.Conflicts) > 0 {
		c.Printf("  conflicts: %s\n", strings.Join(p.Conflicts, ", "))
	}
	c.Printf("  gates    : %s profile: %s\n", p.Profile, orDash(strings.Join(p.Gates, ", ")))
	for _, b := range p.Blockers {
		c.Printf("  blocked  : %s\n", b)
	}
	c.Printf("  message  :\n")
	for _, l := range strings.Split(strings.TrimRight(p.Message, "\n"), "\n") {
		c.Printf("             %s\n", l)
	}
	if !p.Ready {
		return p, core.M("AR-E0989", "{feature}", p.Feature, "{n}", strconv.Itoa(len(p.Blockers))).With("blockers", p.Blockers)
	}
	c.Printf("Ready: 'agentready merge %s' would run now.\n", p.Feature)
	return p, nil
}
