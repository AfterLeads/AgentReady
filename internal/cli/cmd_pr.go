package cli

import (
	"encoding/json"
	"flag"

	"github.com/afterleads/agentready/internal/gitx"
)

func init() {
	Register(
		&Command{Path: "pr create", Args: "<feature>", Summary: "Push a feature branch and open its pull request (pull-request mode)",
			Help: "With git.merge.mode: pr. Every merge prerequisite but the approval must hold (feature status F1 to F3, F5 to F7): " +
				"a human approves by merging the pull request on GitHub with a merge commit. The title and body are generated from " +
				"the feature's identifiers, tasks, review and verification; titles and human-test text appear only with " +
				"privacy.public_titles: true. A pull request that is already open gets the new head, title and body. gh must be " +
				"installed and signed in; AGENTREADY_GH names another program.",
			Examples: []string{"agentready pr create AR-FEAT-0001", "agentready pr create AR-FEAT-0001 --json"},
			Who:      WhoImplementer, Mutates: true,
			Run: runPRCreate},
		&Command{Path: "pr sync", Args: "[feature]", Summary: "Record the pull requests a human merged on GitHub",
			Help: "Reads each open pull request of the project with gh. One merged at the head it was opened at, with a merge " +
				"commit, is recorded as the approval (channel github-pr) and the merge of the feature, and the local target is " +
				"fast-forwarded to it. A merge at another head, into another branch, or without a merge commit (squash, rebase) " +
				"is an integrity violation: an escalation opens and work stops until a human decides.",
			Examples: []string{"agentready pr sync", "agentready pr sync AR-FEAT-0001 --json"},
			Who:      WhoImplementer, Mutates: true,
			Run: runPRSync},
		&Command{Path: "remote protect", Summary: "Show, or apply after approval, branch protection on GitHub",
			Help: "Prints the branch-protection settings that match git.merge.mode for a protected branch (the default branch " +
				"unless --branch names another), why each is set, and the plan limits of GitHub. With --apply it files a " +
				"remote-protect request; after the human approves it, 'agentready request run <RQ>' applies the settings with " +
				"'gh api'. Nothing changes on GitHub without that approval.",
			Examples: []string{"agentready remote protect", "agentready remote protect --apply --reason \"protect main on GitHub\""},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "branch", "", "the protected branch (default: the default branch)")
				c.BoolFlag(fs, "apply", "file the request that applies the settings after approval")
				c.StrFlag(fs, "reason", "", "why, for the request card")
			},
			Run: runRemoteProtect},
	)
}

func runPRCreate(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<feature>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, err := e.PRCreate(id)
	if err != nil {
		return nil, conditions(c, err)
	}
	switch {
	case res.Already:
		c.Printf("%s already has the open pull request #%d at %s: %s\n", res.Feature, res.Number, gitx.ShortOid(res.Head), res.URL)
	case res.Updated:
		c.Printf("Updated pull request #%d of %s to %s: %s\n", res.Number, res.Feature, gitx.ShortOid(res.Head), res.URL)
	default:
		c.Printf("Opened pull request #%d: %s → %s (%s)\n  %s\n", res.Number, res.Branch, res.Target, res.Title, res.URL)
	}
	c.Println("Next: a human merges it on GitHub with \"Create a merge commit\"; then run 'agentready pr sync'")
	return res, nil
}

func runPRSync(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	only := ""
	if len(c.Args) > 0 {
		only = c.Args[0]
	}
	list, err := e.PRSync(only)
	for _, it := range list {
		c.Printf("#%d %s: %s — %s\n", it.Number, it.Feature, it.State, it.Note)
	}
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		c.Println("No open pull requests to sync.")
	}
	return list, nil
}

func runRemoteProtect(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	v, err := e.RemoteProtect(c.String("branch"), c.Bool("apply"), c.String("reason"))
	if err != nil {
		return nil, err
	}
	body, _ := json.MarshalIndent(v.Settings, "", "  ")
	c.Printf("Branch protection for %s on %s (%s mode):\n%s\n", v.Branch, v.Repo, v.Mode, body)
	c.Println("Why:")
	for _, x := range v.Explain {
		c.Printf("  - %s\n", x)
	}
	c.Println("Limits:")
	for _, x := range v.Limits {
		c.Printf("  - %s\n", x)
	}
	if v.Request == nil {
		c.Printf("Applies with: %s\nNothing changed. Run with --apply to file the request a human approves.\n", v.Command)
		return v, nil
	}
	c.Printf("%s\n", v.Request.Card)
	c.Printf("Filed %s. After the human approves it: agentready request run %s\n", v.Request.ID, v.Request.ID)
	return v, nil
}
