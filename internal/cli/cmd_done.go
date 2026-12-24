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
		&Command{Path: "task done", Args: "<task>", Summary: "Verify the Definition of Done and complete the task",
			Help: "The engine itself checks, in this order, and stops at the first group that fails, listing every failure of that " +
				"group: D1 the session holds the lease and every step is complete; D2 the tree is clean; D3 a commit on the feature " +
				"branch carries the task trailer (git.commit.trailer, Refs by default); D4 every changed path lies in the task scope, " +
				"the feature scope or docs.globs and the size limits hold; D5 the task's gates pass in a run made now at head; D6 every " +
				"criterion with method test is named by a passing test, every other has an evidence note; D7 the diff adds no " +
				"placeholder (dod.placeholders) and no skipped test; D8 a documentation path changed or the task records docs: " +
				"{none: reason}; D9 every fact to verify has a source note; D10 no budget is exceeded when budgets.mode is block. " +
				"Refusals in D5 to D7 count as attempts: at the attempt limit, or when the same failure repeats, an escalation is " +
				"opened and the task is blocked until a human resolves it. On a done task it prints the recorded evidence and " +
				"changes nothing.",
			Examples: []string{"agentready task done AR-TASK-0001", "agentready task done AR-TASK-0001 --note \"retried after fixing the fixture\" --json"},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "note", "", "what was tried; kept with the attempt in the task's history")
			},
			Run: runTaskDone},
		&Command{Path: "task block", Args: "<task>", Summary: "Block a task with a reason, a kind and an unblock condition",
			Help: "Records why the task cannot go on, its kind (question, request, dependency, environment) and the condition that " +
				"unblocks it. The lease is given up; next skips the task and says why.",
			Examples: []string{"agentready task block AR-TASK-0002 --kind question --reason \"token lifetime unknown\" --until \"AR-Q-0003 is answered\"",
				"agentready task block AR-TASK-0002 --kind environment --reason \"staging is down\" --until \"staging answers\" --json"},
			Who: WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "reason", "", "why the task cannot go on (required)")
				c.StrFlag(fs, "kind", "", "question, request, dependency or environment (required)")
				c.StrFlag(fs, "until", "", "the condition that unblocks it (required)")
			},
			Run: runTaskBlock},
		&Command{Path: "task unblock", Args: "<task>", Summary: "Restore a blocked task",
			Help: "Restores the work status the task had before the block. A task blocked by an escalation stays blocked until a " +
				"human resolves the escalation.",
			Examples: []string{"agentready task unblock AR-TASK-0002", "agentready task unblock AR-TASK-0002 --reason \"AR-Q-0003 answered\""},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "reason", "", "what changed") },
			Run:   runTaskUnblock},
		&Command{Path: "task attribute", Args: "<task> <commit>", Summary: "Link a commit made without the task trailer",
			Help: "Links a commit of the feature branch (made after the branch started) to the task, for a commit whose message lacks " +
				"the trailer. task done then counts its files.",
			Examples: []string{"agentready task attribute AR-TASK-0001 3f2a91c", "agentready task attribute AR-TASK-0001 HEAD~1 --json"},
			Who:      WhoImplementer, Mutates: true, Run: runTaskAttribute},
		&Command{Path: "evidence add", Summary: "Record manual evidence, a fact's source or a tracked exception",
			Help: "--criterion records the evidence of a criterion verified by manual check, inspection or analysis (criteria " +
				"with method test need a passing test). --fact records the primary source of a fact the task declares in " +
				"verify_facts (--source is required). --exception allows a placeholder or a skipped test in a path for the task, " +
				"with the reason and its tracking reference. --exit records the evidence of a phase's exit criterion, named " +
				"<phase>#<n> (the phase gate needs one for every exit criterion that is not a verified criterion). With none of " +
				"them the note is a remark on the task.",
			Examples: []string{"agentready evidence add --criterion AR-AC-0007 --note \"checked the screen reader output by hand\"",
				"agentready evidence add --task AR-TASK-0003 --fact \"tokens expire after 3600 s\" --source https://example.com/docs/tokens --note \"stated in the token reference\"",
				"agentready evidence add --exit AR-PHASE-0001#2 --note \"CI run 41 built from a clean checkout\""},
			Who: WhoBoth, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "task", "", "task the note belongs to (default: the one this session holds)")
				c.StrFlag(fs, "criterion", "", "criterion the note is evidence for")
				c.StrFlag(fs, "fact", "", "fact to verify, exactly as the task declares it")
				c.StrFlag(fs, "exception", "", "path or glob where a placeholder or skipped test is allowed")
				c.StrFlag(fs, "exit", "", "exit criterion of a phase the note is evidence for: <phase>#<n>")
				c.StrFlag(fs, "source", "", "the primary source: a URL or document")
				c.StrFlag(fs, "note", "", "what shows the evidence (required)")
			},
			Run: runEvidenceAdd},
		&Command{Path: "evidence list", Summary: "List evidence notes and runs",
			Help:     "Lists the notes and the runs (verification, imported results, recorded commands) of a task, or of the whole project.",
			Examples: []string{"agentready evidence list", "agentready evidence list --task AR-TASK-0001 --json"},
			Who:      WhoAny,
			Flags:    func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "task", "", "only this task") },
			Run:      runEvidenceList},
		&Command{Path: "evidence import", Args: "<file>", Summary: "Store a test report produced elsewhere as a run",
			Help: "Reads a JUnit XML, go test -json or TAP report made by another system (CI, a staging environment) and stores it " +
				"as a run with the criteria its passing tests name. A report in which no test passed or failed is refused. Imported runs are labelled with their environment, test level and " +
				"the commit they tested, and count toward the levels and environments a phase requires; task done and feature " +
				"verify still run the gates themselves.",
			Examples: []string{"agentready evidence import ci/junit.xml --environment ci",
				"agentready evidence import e2e.xml --environment windows --level e2e --head 3f2a91c", "agentready evidence import results.json --parser gotest --gate unit --task AR-TASK-0001"},
			Who: WhoBoth, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "parser", "junit", "junit, gotest (go test -json) or tap")
				c.StrFlag(fs, "gate", "imported", "the gate the report belongs to")
				c.StrFlag(fs, "environment", "", "where it ran, for example ci or staging")
				c.StrFlag(fs, "task", "", "task the run is evidence for")
				c.StrFlag(fs, "level", "", "the test level it shows: unit, integration, e2e, regression, security or performance")
				c.StrFlag(fs, "head", "", "the commit it tested (default: the current head)")
			},
			Run: runEvidenceImport},
		&Command{Path: "evidence key", Summary: "Make the key that signs merge evidence (human only)",
			Help: "Human channel, like approve. Makes the Ed25519 key that signs each merge's evidence note while evidence.sign is " +
				"on, in your user folder, outside every repository. With a key already there it shows its public half; --replace " +
				"makes a new one. --public writes the public key to a file, for the repository, so that anyone can check the notes.",
			Examples: []string{"agentready evidence key --public .agentready-evidence.pub", "agentready evidence key --replace --public .agentready-evidence.pub"},
			Who:      WhoHuman, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.BoolFlag(fs, "replace", "make a new key even if one exists")
				c.StrFlag(fs, "public", "", "write the public key to this file")
			},
			Run: runEvidenceKey},
		&Command{Path: "evidence verify", Args: "[<rev>]", Summary: "Check the evidence notes of merge commits, with or without a vault",
			Help: "Reads the merge commits reachable from <rev> (default HEAD) that carry the AgentReady-Evidence trailer and checks " +
				"each one's note in refs/notes/agentready-evidence: the note exists, its hash equals the trailer and its manifest, " +
				"and the manifest's head is a parent of the commit. With --key every note must be signed by that public key. It " +
				"reads git only, so it runs in CI and in a clone without the vault; fetch the notes first.",
			Examples: []string{"agentready evidence verify", "agentready evidence verify origin/main --key .agentready-evidence.pub --limit 200 --json"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "key", "", "public key file every note must be signed by")
				c.IntFlag(fs, "limit", 500, "read at most this many commits")
			},
			Run: runEvidenceVerify},
		&Command{Path: "feature verify", Args: "<feature>", Summary: "Run the feature profile at head on a clean tree",
			Help: "Requires the feature branch and a clean tree, runs the gates of gate_profiles.feature and records the run for the " +
				"feature. A passing run at the current head is prerequisite F2 of a merge. Exits 1 when a gate fails.",
			Examples: []string{"agentready feature verify AR-FEAT-0001", "agentready feature verify AR-FEAT-0001 --json"},
			Who:      WhoImplementer, Mutates: true, Run: runFeatureVerify},
		&Command{Path: "feature status", Args: "<feature>", Summary: "List a feature's merge prerequisites",
			Help: "Each prerequisite known so far with pass or fail, what is missing and the command that satisfies it: F1 every task " +
				"done, F2 a passing feature verify at head, F3 the latest review PASS at head with no open blocker or major " +
				"finding, F4 a valid human approval of the head and the plan revision, F5 no open escalation, F6 a clean trial merge " +
				"into the target (the merge profile runs on the merged tree at merge time), F7 rollback or migration evidence for a " +
				"feature with risk high or the tag migration. Exits 1 when one fails.",
			Examples: []string{"agentready feature status AR-FEAT-0001", "agentready feature status AR-FEAT-0001 --json"},
			Who:      WhoAny, Run: runFeatureStatus},
	)
	StatusHook = append(StatusHook, statusProgress)
}

func runTaskDone(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<task>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, derr := e.TaskDone(id, c.String("note"), gateProgress(c))
	if res == nil {
		return nil, derr
	}
	for _, w := range res.Warnings {
		c.Warn(engine.WarnBudget, w)
	}
	switch {
	case res.Already:
		c.Printf("%s is already done · evidence %s\n", res.Task, strings.Join(res.Runs, ", "))
	case res.Done:
		c.Printf("%s is done · evidence %s · %s · %s\n", res.Task, strings.Join(res.Runs, ", "), core.Count(len(res.Commits), "commit"), core.Count(len(res.Files), "file"))
		for _, crit := range sortedTestKeys(res.Tests) {
			c.Printf("  %s ← %s\n", crit, strings.Join(res.Tests[crit], ", "))
		}
		if res.Docs == "waived" {
			c.Printf("Documentation: not needed (recorded in the task)\n")
		}
		c.Printf("Next     : agentready next\n")
	case res.Refused != nil:
		r := res.Refused
		if r.Run != "" {
			c.Printf("Run      : %s\n", r.Run)
		}
		if r.Counted {
			c.Printf("Attempt  : %d of %d\n", r.Attempt, r.Limit)
		}
		if r.Escalation != "" {
			c.Printf("Escalation: %s opened; the task is blocked until a human resolves it\n", r.Escalation)
		}
		return res, conditions(c, derr)
	}
	return res, derr
}

func sortedTestKeys(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func runTaskBlock(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<task>")
	if err != nil {
		return nil, err
	}
	for _, f := range []string{"reason", "kind", "until"} {
		if strings.TrimSpace(c.String(f)) == "" {
			return nil, core.M("AR-E0840", "{what}", "task block", "{need}", "--"+f, "{why}", "a block records its reason, its kind and the condition that ends it",
				"{do}", "pass --reason, --kind and --until")
		}
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, err := e.TaskBlock(id, c.String("reason"), c.String("kind"), c.String("until"))
	if err != nil {
		return nil, err
	}
	c.Printf("%s is blocked (%s): %s\nUnblocked when: %s\nNext     : agentready next\n", res.Task, res.Kind, res.Reason, res.Until)
	return res, nil
}

func runTaskUnblock(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<task>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, err := e.TaskUnblock(id, c.String("reason"))
	if err != nil {
		return nil, err
	}
	c.Printf("%s is unblocked and %s again\n", res.Task, res.Work)
	return res, nil
}

func runTaskAttribute(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<task>")
	if err != nil {
		return nil, err
	}
	commit, err := c.Arg(1, "<commit>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, err := e.TaskAttribute(id, commit)
	if err != nil {
		return nil, err
	}
	verb := "linked to"
	if res["already_linked"] == true {
		verb = "was already linked to"
	}
	c.Printf("%s %s %s (%s)\n", gitx.ShortOid(res["commit"].(string)), verb, res["task"], core.Count(len(res["files"].([]string)), "file"))
	return res, nil
}

func runEvidenceAdd(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	n, err := e.EvidenceAdd(engine.EvidenceNote{Task: c.String("task"), Criterion: c.String("criterion"), Fact: c.String("fact"),
		Exception: c.String("exception"), Exit: c.String("exit"), Text: c.String("note"), Source: c.String("source")})
	if err != nil {
		return nil, err
	}
	what := n.Kind
	if n.Ref != "" {
		what += " " + n.Ref
	}
	if n.Task != "" {
		what += " (" + n.Task + ")"
	}
	c.Printf("Recorded %s\n", what)
	return n, nil
}

func runEvidenceList(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	l, err := e.ListEvidence(c.String("task"))
	if err != nil {
		return nil, err
	}
	if len(l.Notes) == 0 && len(l.Runs) == 0 {
		c.Println("No evidence yet.")
	}
	for _, n := range l.Notes {
		ref := n.Ref
		if ref == "" {
			ref = n.Task
		}
		src := ""
		if n.Source != "" {
			src = " [" + n.Source + "]"
		}
		c.Printf("note  %-9s %s: %s%s\n", n.Kind, ref, n.Text, src)
	}
	for _, r := range l.Runs {
		mark := ""
		if r.Kind == "verify" && !r.Evidence {
			mark = " (dirty tree: information only)"
		}
		c.Printf("run   %s %-7s %-8s %s %s%s\n", r.ID, r.Kind, orDash(r.Profile), r.Result, orDash(r.Task), mark)
	}
	return l, nil
}

func runEvidenceImport(c *Ctx) (any, error) {
	file, err := c.Arg(0, "<file>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	rec, err := e.EvidenceImport(engine.ImportOptions{File: file, Parser: c.String("parser"), Gate: c.String("gate"),
		Environment: c.String("environment"), Task: c.String("task"), Level: c.String("level"), Head: c.String("head")})
	if err != nil {
		return nil, err
	}
	g := rec.Gates[0]
	c.Printf("%s · imported %s · %s · %s\n", rec.ID, g.ID, strings.ToUpper(rec.Result), g.Summary)
	if len(rec.Criteria.Covered) > 0 {
		c.Printf("Criteria covered: %s\n", strings.Join(rec.Criteria.Covered, ", "))
	}
	return rec, nil
}

func runFeatureVerify(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<feature>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	rec, verr := e.FeatureVerify(id, gateProgress(c))
	if rec == nil {
		return nil, conditions(c, verr)
	}
	printRun(c, rec)
	return rec, verr
}

func runFeatureStatus(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<feature>")
	if err != nil {
		return nil, err
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.FeatureStatus(id)
	if err != nil {
		return nil, err
	}
	c.Printf("%s %s · %s · branch %s @ %s\n", v.Feature, v.Title, v.Status, orDash(v.Branch), orDash(v.Head))
	for _, p := range v.Prerequisites {
		mark := "PASS"
		if !p.Pass {
			mark = "FAIL"
		}
		c.Printf("  %s %s  %s\n", p.ID, mark, p.Text)
		for _, d := range p.Detail {
			c.Printf("          %s\n", d)
		}
		if !p.Pass && p.Command != "" {
			c.Printf("          do: %s\n", p.Command)
		}
	}
	for _, x := range v.Conflicts {
		what := "the target " + x.With
		if x.Feature {
			what = x.With + " (" + x.Branch + ", in flight)"
		}
		c.Printf("Conflicts with %s: %s\n", what, strings.Join(x.Files, ", "))
	}
	for _, x := range v.Overlaps {
		c.Printf("Also changed by %s (%s): %s\n", x.With, x.Branch, strings.Join(x.Files, ", "))
	}
	switch {
	case v.MergedInto != "":
		c.Printf("Merged into %s by %s.\n", v.MergedInto, short(v.MergeCommit))
	case v.Eligible:
		c.Printf("Every prerequisite holds: 'agentready merge %s' can run.\n", v.Feature)
	default:
		c.ExitCode = 1
	}
	return v, nil
}

// statusProgress adds blocked tasks, decisions waiting for a human and task counts to status, and refreshes
// views/PROGRESS.md and the progress page.
func statusProgress(e *engine.Engine, d *StatusData) {
	p, err := e.BuildProgress()
	if err != nil {
		return
	}
	d.Tasks = p.Totals
	d.Blocked = append(d.Blocked, p.Blocked...)
	for _, x := range p.Pending {
		if !containsStr(d.Pending, x) {
			d.Pending = append(d.Pending, x)
		}
	}
	_ = e.WriteProgressViews(p, "")
}

func containsStr(l []string, x string) bool {
	for _, y := range l {
		if y == x {
			return true
		}
	}
	return false
}
