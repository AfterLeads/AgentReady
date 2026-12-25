package cli

import (
	"encoding/json"
	"flag"
	"strconv"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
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
				"unless --branch names another), why each is set, and the plan limits of GitHub. --rulesets uses a repository " +
				"ruleset named 'agentready <branch>' instead, updated in place when applied again. With --apply it files a " +
				"remote-protect request; after the human approves it, 'agentready request run <RQ>' applies the settings with " +
				"'gh api'. Nothing changes on GitHub without that approval.",
			Examples: []string{"agentready remote protect", "agentready remote protect --rulesets",
				"agentready remote protect --rulesets --apply --reason \"protect main on GitHub\""},
			Who: WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "branch", "", "the protected branch (default: the default branch)")
				c.BoolFlag(fs, "apply", "file the request that applies the settings after approval")
				c.BoolFlag(fs, "rulesets", "use a repository ruleset instead of classic branch protection")
				c.StrFlag(fs, "reason", "", "why, for the request card")
			},
			Run: runRemoteProtect},
		&Command{Path: "remote check", Summary: "Compare the rules GitHub applies to a protected branch with the merge mode",
			Help: "Reads with gh every ruleset and the classic branch protection that apply to a protected branch (the default " +
				"branch unless --branch names another) and compares them with what git.merge.mode needs: no force push, no " +
				"deletion, merge commits allowed, and a pull request required in pr mode only. It changes nothing; it exits 1 " +
				"when GitHub has drifted, and 'agentready remote protect --apply' repairs it.",
			Examples: []string{"agentready remote check", "agentready remote check --branch release --json"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "branch", "", "the protected branch (default: the default branch)")
			},
			Run: runRemoteCheck},
		&Command{Path: "remote trust", Args: "[remote]", Summary: "Record the address of a remote as the one protected branches follow",
			Help: "A protected branch moves by 'git pull' only to what its remote itself reports, and only when that remote is " +
				"the one that was trusted: the address and the git settings that decide which server answers (url.*.insteadOf, " +
				"core.sshCommand, certificate checks, a proxy without them) are recorded in your user folder, sealed with the " +
				"approval key. The first use of AgentReady records the remotes that exist then. Run this after you change an " +
				"address, add a remote or move to another machine. It shows each remote with its old and new address, records what " +
				"it showed once you type the code, and asks the remote whether it answers. Without a name it covers every " +
				"configured remote. No password is ever recorded.",
			Examples: []string{"agentready remote trust", "agentready remote trust upstream"},
			Who:      WhoHuman, Mutates: true,
			Run: runRemoteTrust},
		&Command{Path: "ci init", Summary: "Write a GitHub Actions workflow that checks the evidence of every merge",
			Help: "Writes " + engine.CIWorkflowPath + ": on each push to the default branch and each pull request it fetches the " +
				"evidence notes and runs 'agentready evidence verify', with --key when " + engine.EvidencePublicKey + " is " +
				"committed. The token is read-only, the action is pinned to a full commit hash and the release is installed after " +
				"its checksum is checked. It never replaces an existing file unless --force is set; --dry-run prints it.",
			Examples: []string{"agentready ci init", "agentready ci init --dry-run"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.BoolFlag(fs, "force", "replace an existing workflow file")
				c.BoolFlag(fs, "dry-run", "print the workflow and write nothing")
			},
			Run: runCIInit},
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

func runRemoteTrust(c *Ctx) (any, error) {
	name := ""
	if len(c.Args) > 0 {
		name = c.Args[0]
	}
	var plan *engine.RemoteTrust
	e, err := human(c, func(e *engine.Engine) (string, error) {
		var err error
		if plan, err = e.PlanRemoteTrust(name); err != nil {
			return "", err
		}
		return plan.Text(), nil
	})
	if err != nil {
		return nil, err
	}
	if err := e.TrustRemotes(plan); err != nil {
		return nil, err
	}
	for _, v := range plan.Remotes {
		c.Printf("Trusted %s: %s\n", approval.Printable(v.Name), approval.Printable(v.URL))
	}
	for _, a := range plan.Answers {
		c.Printf("  %s\n", approval.Printable(a))
	}
	return plan, nil
}

func runRemoteProtect(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	v, err := e.RemoteProtect(c.String("branch"), c.Bool("apply"), c.Bool("rulesets"), c.String("reason"))
	if err != nil {
		return nil, err
	}
	if v.Ruleset != nil {
		body, _ := json.MarshalIndent(v.Ruleset, "", "  ")
		c.Printf("Ruleset %q for %s on %s (%s mode):\n%s\n", v.Ruleset.Name, v.Branch, v.Repo, v.Mode, body)
	} else {
		body, _ := json.MarshalIndent(v.Settings, "", "  ")
		c.Printf("Branch protection for %s on %s (%s mode):\n%s\n", v.Branch, v.Repo, v.Mode, body)
	}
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

func runRemoteCheck(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	rc, err := e.RemoteCheckBranch(c.String("branch"))
	if err != nil {
		return nil, err
	}
	c.Printf("GitHub rules for %s on %s (%s mode)\n", rc.Branch, rc.Repo, rc.Mode)
	for _, f := range rc.Findings {
		mark := "ok   "
		if !f.OK {
			mark = "DRIFT"
		}
		c.Printf("  %s  %-13s %s (want: %s)\n", mark, f.Setting, f.Have, f.Want)
	}
	if rc.Drift > 0 {
		return nil, core.M("AR-E0995", "{repo}", rc.Repo, "{branch}", rc.Branch, "{n}", strconv.Itoa(rc.Drift)).With("findings", rc.Findings)
	}
	c.Println("GitHub matches the local rules.")
	return rc, nil
}

func runCIInit(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	res, err := e.CIInit(c.Bool("force"), c.Bool("dry-run"))
	if err != nil {
		return nil, err
	}
	if !res.Written {
		c.Printf("%s", res.Content)
		return res, nil
	}
	c.Printf("Wrote %s (installs AgentReady %s", res.Path, res.Version)
	if res.Key {
		c.Printf(", checks signatures against %s", engine.EvidencePublicKey)
	}
	c.Printf(").\nCommit it, and push the notes: git push origin refs/notes/agentready-evidence\n")
	return res, nil
}
