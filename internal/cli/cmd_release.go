package cli

import (
	"flag"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"

	"github.com/afterleads/agentready/internal/gitx"
)

func init() {
	Register(
		&Command{Path: "release tag", Args: "<version>", Summary: "Create an annotated release tag on a protected branch",
			Help: "Tags the tip of a protected branch (the default branch unless --branch names another) with an annotated tag. " +
				"The name must match git.tags.release (by default v<major>.<minor>.<patch>); any branch that is not protected is " +
				"refused, so a release only ever marks reviewed and approved work. Tagging the same commit again changes nothing; a " +
				"tag of that name on another commit is never moved. With git.push: auto the tag is pushed.",
			Examples: []string{"agentready release tag v1.2.0", "agentready release tag v1.2.1 --message \"fixes the export\" --json"},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "branch", "", "the protected branch to tag (default: the default branch)")
				c.StrFlag(fs, "message", "", "the tag message (default: Release <version>)")
			},
			Run: runReleaseTag},
		&Command{Path: "report release-notes", Summary: "List the features merged between two tags, grouped by kind",
			Help: "Reads the merges recorded in the worklog and keeps the features whose merge commit is reachable from --to and " +
				"not from --from: features, fixes, refactoring and the other kinds, each with its merge commit, its pull request " +
				"in pull-request mode, and its requirements. Like commit messages the notes name identifiers only; titles appear " +
				"with privacy.public_titles. It reads only.",
			Examples: []string{"agentready report release-notes --from v1.0.0 --to v1.1.0", "agentready report release-notes --from v1.1.0 --json"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "from", "", "the earlier tag")
				c.StrFlag(fs, "to", "", "the later tag or revision (default: the default branch)")
			},
			Run: runReleaseNotes},
		&Command{Path: "report baseline", Summary: "Check the repository against the OpenSSF OSPS Baseline, Level 1",
			Help: "Evaluates each Level 1 control of the Open Source Project Security Baseline (version " + engine.BaselineVersion + ") " +
				"from the committed files, the repository checks and the local rules: met, not met, or manual when only a " +
				"person or the hosting service can tell (multi-factor sign-in, a public repository). It reads only; nothing " +
				"leaves the machine.",
			Examples: []string{"agentready report baseline", "agentready report baseline --json"},
			Who:      WhoAny,
			Run:      runReportBaseline},
		&Command{Path: "report audit", Summary: "List what the guard denied, what was requested and decided, and what hooks blocked",
			Help: "Reads the worklog and lists the audit events: guard decisions that denied or asked, approvals requested, " +
				"decided, used, cancelled or invalidated, requests carried out, hook blocks, escalations, integrity findings, " +
				"policy changes and the emergency stop. --since takes an event number or a date (YYYY-MM-DD or an RFC 3339 " +
				"time); --type narrows the list to event types that start with the given prefixes. The report ends with " +
				"the integrity of the worklog, the same check as 'log verify'. It reads only.",
			Examples: []string{"agentready report audit --since 2026-01-31", "agentready report audit --type guard,hook --json"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "since", "", "an event number or a date to start from")
				c.ListFlag(fs, "type", "comma-separated event type prefixes, such as guard,approval")
			},
			Run: runReportAudit},
		&Command{Path: "rollback plan", Args: "<feature>", Summary: "Print the revert procedure of a merged feature and file a request",
			Help: "Names the merge commit that brought the feature into its target, the files a revert changes, later commits that " +
				"touch them, and the exact steps. It files a rollback request; after a human approves it, 'request run' stages " +
				"git revert -m 1 --no-commit on the current feature branch, which must contain the merge. The agent commits the " +
				"revert with the task trailer and it takes the normal flow: verify, review, approval, merge. History is never " +
				"rewritten.",
			Examples: []string{"agentready rollback plan AR-FEAT-0007 --reason \"the export corrupts large files\"", "agentready rollback plan AR-FEAT-0007 --reason \"a security regression\" --json"},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "reason", "", "why the feature is rolled back, for the request card")
			},
			Run: runRollbackPlan},
	)
}

func runReleaseNotes(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	n, err := e.ReleaseNotesBetween(c.String("from"), c.String("to"))
	if err != nil {
		return nil, err
	}
	c.Printf("%s", n.Markdown)
	return n, nil
}

func runReportAudit(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	r, err := e.Audit(c.String("since"), c.List("type"))
	if err != nil {
		return nil, err
	}
	for _, a := range r.Entries {
		subj := make([]string, 0, len(a.Subject))
		for k, v := range a.Subject {
			subj = append(subj, k+"="+v)
		}
		sort.Strings(subj)
		c.Printf("%6d %s %-21s %-14s %s %s\n", a.Seq, a.TS, a.Type, orDash(a.Actor), strings.Join(subj, " "), a.Detail)
	}
	switch {
	case len(r.Entries) == 0 && r.Since != "":
		c.Printf("No audit events since %s.\n", r.Since)
	case len(r.Entries) == 0:
		c.Printf("No audit events.\n")
	default:
		c.Printf("\n%d audit events: %s\n", len(r.Entries), strings.Join(engine.SortedAuditCounts(r.Counts), ", "))
	}
	if !r.Intact {
		c.Printf("The worklog is broken at %s; run 'agentready log verify'.\n", r.Problem)
		return r, core.M("AR-E1001", "{seq}", strings.SplitN(strings.TrimPrefix(r.Problem, "event "), ":", 2)[0], "{reason}", r.Problem)
	}
	c.Printf("Worklog intact: %s.\n", core.Count(int(r.Events), "event"))
	return r, nil
}

func runRollbackPlan(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<feature>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	v, err := e.RollbackPlan(id, c.String("reason"))
	if err != nil {
		return nil, err
	}
	c.Printf("Rollback of %s: revert the merge %s on %s (keep parent %d), changing %d files\n", v.Feature, gitx.ShortOid(v.Commit), v.Target, v.Mainline, len(v.Files))
	for i, p := range v.Procedure {
		c.Printf("  %d. %s\n", i+1, p)
	}
	c.Printf("\n%s\n", v.Request.Card)
	c.Printf("Filed %s. After the human approves it, on the rollback feature branch: agentready request run %s\n", v.Request.ID, v.Request.ID)
	return v, nil
}

func runReleaseTag(c *Ctx) (any, error) {
	name, err := c.Arg(0, "<version>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, err := e.ReleaseTag(name, c.String("branch"), c.String("message"))
	if err != nil {
		return nil, err
	}
	if res.Already {
		c.Printf("%s already marks %s at %s; nothing changed\n", res.Tag, res.Branch, gitx.ShortOid(res.Commit))
		return res, nil
	}
	c.Printf("Tagged %s at %s (%s)\n", res.Branch, gitx.ShortOid(res.Commit), res.Tag)
	if res.Pushed {
		c.Printf("  pushed the tag\n")
	}
	return res, nil
}

func runReportBaseline(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	r, err := e.BaselineReport()
	if err != nil {
		return nil, err
	}
	c.Printf("OpenSSF OSPS Baseline %s, Level %d: %d met, %d not met, %d to check by hand\n", r.Version, r.Level, r.Met, r.NotMet, r.Manual)
	for _, ctl := range r.Controls {
		mark := map[string]string{"met": "met    ", "not met": "NOT MET", "manual": "manual "}[ctl.Status]
		c.Printf("  %s  %s  %s: %s\n", mark, ctl.ID, ctl.Text, ctl.Why)
		for i, f := range ctl.Files {
			if i == 5 {
				c.Printf("             … and %d more\n", len(ctl.Files)-5)
				break
			}
			c.Printf("             %s\n", f)
		}
	}
	return r, nil
}
