package cli

import (
	"flag"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/state"
)

func init() {
	Register(
		&Command{Path: "review request", Args: "[<feature>]", Summary: "Ask for the next review round of a feature or a plan revision",
			Help: "For a feature: requires every task done (F1) and a passing feature verify at head on a clean tree (F2). The round " +
				"records the merge base, head, changed files, tasks, requirements, criteria, plan revision and the required lenses: " +
				"the configured defaults, the feature's own, dependencies when a manifest or lockfile changed, security when a path " +
				"matches review.security_globs or the risk is medium or high, architecture when paths of components outside the " +
				"feature changed, and data, api or ui when matching specifications are cited. A later round covers the delta since " +
				"the previous head and every finding still open. At the round limit an escalation is opened and the request is " +
				"refused until a human decides. With --plan: a review of the proposed revision with the plan lenses.",
			Examples: []string{"agentready review request AR-FEAT-0001", "agentready review request --plan AR-PLAN-0001 --json"},
			Who:      WhoBoth, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "plan", "", "review the proposed revision of this plan") },
			Run:   runReviewRequest},
		&Command{Path: "review start", Args: "<review>", Summary: "Begin a reviewer part and print its role token once",
			Help: "Run in the reviewer's own context (a separate session with role reviewer). Refused for a session that worked on a " +
				"task of the feature, or that proposed the plan revision. Without --lens the part takes every required lens not " +
				"already held by another part; with --lens several reviewers can split the lenses. The role token is printed once " +
				"and only its hash is stored; review submit needs it.",
			Examples: []string{"agentready review start AR-REV-0001", "agentready review start AR-REV-0001 --lens security --lens dependencies --json"},
			Who:      WhoReviewer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.MultiFlag(fs, "lens", "take only this lens (repeatable)") },
			Run:   runReviewStart},
		&Command{Path: "review checklist answer", Summary: "Answer one item of a lens checklist",
			Help: "Every item of every lens of the part is answered pass, fail or na with a note saying what was checked. A fail " +
				"needs a finding of the same lens before the part can pass. The adversarial questions (lens adversarial) are " +
				"answered in writing with --note, at least one sentence each.",
			Examples: []string{"agentready review checklist answer --lens tests --item 2 --result pass --note \"every criterion has a named test\"",
				"agentready review checklist answer --lens adversarial --item 3 --note \"the store returns ErrUnavailable and the handler answers 503; covered by TestAR_AC_0042\""},
			Who: WhoReviewer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "review", "", "the review (default: the one this session holds a part of)")
				c.StrFlag(fs, "lens", "", "the lens (required)")
				c.StrFlag(fs, "item", "", "the item number (required)")
				c.StrFlag(fs, "result", "", "pass, fail or na (not for adversarial)")
				c.StrFlag(fs, "note", "", "what was checked (required)")
			},
			Run: runReviewAnswer},
		&Command{Path: "review pair judge", Summary: "Judge a contradiction candidate pair of a plan review",
			Help: "A plan review lists the requirement pairs that share an area and a subject tag. The part that holds the consistency " +
				"lens judges each pair consistent or conflicting with a note; a conflicting pair needs a finding of the consistency lens. " +
				"The part cannot pass while a pair is not judged.",
			Examples: []string{"agentready review pair judge --pair AR-REQ-0004,AR-REQ-0009 --judgement consistent --note \"0009 narrows 0004 to admins\"",
				"agentready review pair judge --review AR-REV-0003 --pair AR-REQ-0004,AR-REQ-0011 --judgement conflicting --note \"5 versus 3 sessions\""},
			Who: WhoReviewer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "review", "", "the review (default: the one this session holds a part of)")
				c.StrFlag(fs, "pair", "", "the two requirements, A,B (required)")
				c.StrFlag(fs, "judgement", "", "consistent or conflicting (required)")
				c.StrFlag(fs, "note", "", "why (required)")
			},
			Run: runReviewJudge},
		&Command{Path: "review finding add", Summary: "Record a finding",
			Help: "A finding has a severity (blocker violates a requirement, criterion or rule or breaks the build; major is wrong or " +
				"missing behaviour, a missing test or an architecture violation; minor is maintainability; nit is cosmetic), a lens " +
				"of the part, a location (a file and line, or a plan item), the text and a suggested fix. Blocker and major findings " +
				"stop a PASS until the reviewer confirms the fix.",
			Examples: []string{"agentready review finding add --severity major --lens tests --file internal/auth/expiry.go --line 42 --text \"expiry is not tested at the boundary\" --fix \"add a test at exactly 3600 s\"",
				"agentready review finding add --severity minor --lens completeness --item AR-FEAT-0003 --text \"no criterion for logout\" --json"},
			Who: WhoReviewer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "review", "", "the review (default: the one this session holds a part of)")
				c.StrFlag(fs, "severity", "", "blocker, major, minor or nit (required)")
				c.StrFlag(fs, "lens", "", "lens of the finding (required)")
				c.StrFlag(fs, "file", "", "file of the finding")
				c.IntFlag(fs, "line", 0, "line in the file")
				c.StrFlag(fs, "item", "", "plan item of the finding (plan reviews)")
				c.StrFlag(fs, "ac", "", "the requirement or criterion it concerns")
				c.StrFlag(fs, "text", "", "what is wrong (required)")
				c.StrFlag(fs, "fix", "", "the suggested fix")
				c.StrFlag(fs, "evidence", "", "what shows it: a command, a run, an input")
			},
			Run: runFindingAdd},
		&Command{Path: "review finding update", Args: "<finding>", Summary: "Confirm, reopen or withdraw a finding",
			Help: "The reviewer of a round confirms a resolution the implementer recorded, reopens it when the fix is not right, " +
				"or withdraws a finding that was wrong. --severity changes the severity. A finding of the human lens, a human's denial, " +
				"is never withdrawn or lowered: only a fix the reviewer confirms closes it.",
			Examples: []string{"agentready review finding update AR-FND-0001 --status confirmed --note \"the boundary test is there and passes\"",
				"agentready review finding update AR-FND-0002 --status reopened --note \"the test still uses 3599 s\" --json"},
			Who: WhoReviewer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "review", "", "the review (default: the one this session holds a part of)")
				c.StrFlag(fs, "status", "", "confirmed, reopened or withdrawn")
				c.StrFlag(fs, "severity", "", "a new severity")
				c.StrFlag(fs, "note", "", "why")
			},
			Run: runFindingUpdate},
		&Command{Path: "review submit", Summary: "Submit the verdict of this reviewer part",
			Help: "Needs the role token from review start. pass requires: no open blocker or major finding of the subject, every item " +
				"of the part's lenses answered (a fail with a finding), the adversarial questions answered when the part completes " +
				"the review, a clean tree, the head unchanged since the request and a passing verification run by this session at " +
				"that head (for a plan: the plan checks, run again now). request_changes requires an open blocker or major finding. " +
				"blocked needs a summary and opens an escalation. The review is PASS when every required lens has passed.",
			Examples: []string{"agentready review submit --verdict pass --token art_… --summary \"criteria covered; no findings\"",
				"agentready review submit --verdict request_changes --token art_… --summary \"two major findings in expiry handling\" --json"},
			Who: WhoReviewer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "review", "", "the review (default: the one this session holds a part of)")
				c.StrFlag(fs, "verdict", "", "pass, request_changes or blocked (required)")
				c.StrFlag(fs, "token", "", "the role token printed by review start (required)")
				c.StrFlag(fs, "summary", "", "at most five lines")
			},
			Run: runReviewSubmit},
		&Command{Path: "review show", Args: "<review|feature|plan>", Summary: "Show a review with its checklists and findings",
			Help:     "Shows a review, or the latest review of a feature or plan: scope, commits, runs, reviewer parts, findings and every checklist item with its answer.",
			Examples: []string{"agentready review show AR-REV-0001", "agentready review show AR-FEAT-0001 --json"},
			Who:      WhoAny, Run: runReviewShow},
		&Command{Path: "review list", Summary: "List reviews",
			Help:     "Lists the reviews with round, status and verdict, optionally of one feature or plan.",
			Examples: []string{"agentready review list", "agentready review list --subject AR-FEAT-0001 --json"},
			Who:      WhoAny,
			Flags:    func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "subject", "", "only reviews of this feature or plan") },
			Run:      runReviewList},
		&Command{Path: "finding resolve", Args: "<finding>", Summary: "Mark a finding fixed for the next round",
			Help: "The implementer records the commit on the feature branch that fixes the finding (for a plan finding: a note naming " +
				"the change). The reviewer of the next round confirms or reopens it; until then it still stops a PASS.",
			Examples: []string{"agentready finding resolve AR-FND-0001 --commit 3f2a91c --note \"boundary test added\"",
				"agentready finding resolve AR-FND-0004 --note \"criterion AR-AC-0031 added for logout\" --json"},
			Who: WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "commit", "", "the fixing commit on the feature branch")
				c.StrFlag(fs, "note", "", "what changed")
			},
			Run: runFindingResolve},
		&Command{Path: "finding list", Summary: "List findings",
			Help:     "Lists findings with severity, lens, status and location, optionally of one feature, plan or review, and only those not yet confirmed or withdrawn with --open.",
			Examples: []string{"agentready finding list --open", "agentready finding list --subject AR-FEAT-0001 --json"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "subject", "", "only findings of this feature, plan or review")
				c.BoolFlag(fs, "open", "only findings not yet confirmed or withdrawn")
			},
			Run: runFindingList},
	)
}

func runReviewRequest(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	var v *engine.ReviewView
	if p := c.String("plan"); p != "" {
		v, err = e.ReviewRequestPlan(p)
	} else {
		id, aerr := c.Arg(0, "<feature>")
		if aerr != nil {
			return nil, aerr
		}
		v, err = e.ReviewRequest(id)
	}
	if err != nil {
		return nil, err
	}
	r := v.Review
	if r.Feature != "" {
		c.Printf("%s · %s round %d · %s %s..%s · %s · %s\n", r.ID, r.Feature, r.Round, r.Branch, gitx.ShortOid(r.Base), gitx.ShortOid(r.Head), core.Count(len(r.Files), "file"), core.Count(len(v.Commits), "commit"))
	} else {
		c.Printf("%s · %s revision %d round %d · %s\n", r.ID, r.Plan, r.Revision, r.Round, core.Count(len(r.Files), "item"))
	}
	for _, l := range r.Lenses {
		c.Printf("  lens %-13s %s\n", l, r.Why[l])
	}
	if len(r.Carried) > 0 {
		c.Printf("Carried  : %s\n", strings.Join(r.Carried, ", "))
	}
	c.Printf("Next     : %s\n", v.Next)
	return v, nil
}

func runReviewStart(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<review>")
	if err != nil {
		return nil, err
	}
	e, err := c.Engine() // the engine checks separation before the role, so the refusal says why
	if err != nil {
		return nil, err
	}
	v, err := e.ReviewStart(id, c.List("lens"))
	if err != nil {
		return nil, err
	}
	part := v.Parts[len(v.Parts)-1]
	c.Printf("%s started · lenses %s\n", v.ID, strings.Join(part.Lenses, ", "))
	c.Printf("Token    : %s   (shown once; review submit needs it)\n", v.Token)
	for _, w := range v.Warnings {
		c.Printf("Warning  : %s\n", w)
	}
	c.Printf("Next     : %s\n", v.Next)
	return v, nil
}

func runReviewAnswer(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	for _, f := range []string{"lens", "item"} {
		if c.String(f) == "" {
			return nil, core.M("AR-E0840", "{what}", "review checklist answer", "{need}", "--"+f, "{why}", "an answer names its lens and item number",
				"{do}", "pass --lens <lens> --item <n>; 'agentready review show <review>' lists them")
		}
	}
	a, err := e.ReviewAnswer(c.String("review"), c.String("lens"), c.String("item"), c.String("result"), c.String("note"))
	if err != nil {
		return nil, err
	}
	c.Printf("%s item %s: %s\n", c.String("lens"), c.String("item"), a.Result)
	return a, nil
}

func runReviewJudge(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	if c.String("pair") == "" {
		return nil, core.M("AR-E0840", "{what}", "review pair judge", "{need}", "--pair", "{why}", "a judgement names the two requirements",
			"{do}", "pass --pair A,B; 'agentready review show <review>' lists the pairs")
	}
	j, err := e.ReviewJudge(c.String("review"), c.String("pair"), c.String("judgement"), c.String("note"))
	if err != nil {
		return nil, err
	}
	c.Printf("%s: %s\n", c.String("pair"), j.Judgement)
	return j, nil
}

func runFindingAdd(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	f, err := e.FindingAdd(engine.FindingInput{Review: c.String("review"), Severity: c.String("severity"), Lens: c.String("lens"), File: c.String("file"),
		Line: c.Int("line"), Item: c.String("item"), Criterion: c.String("ac"), Text: c.String("text"), Fix: c.String("fix"), Evidence: c.String("evidence")})
	if err != nil {
		return nil, err
	}
	c.Printf("%s · %s · %s · %s\n", f.ID, f.Severity, f.Lens, findingWhere(f))
	return f, nil
}

func runFindingUpdate(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<finding>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	f, err := e.FindingUpdate(id, c.String("status"), c.String("severity"), c.String("note"), c.String("review"))
	if err != nil {
		return nil, err
	}
	c.Printf("%s is %s (%s)\n", f.ID, f.Status, f.Severity)
	return f, nil
}

func runReviewSubmit(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	if c.String("verdict") == "" {
		return nil, core.M("AR-E0908", "{flag}", "--verdict", "{values}", "pass, request_changes, blocked", "{what}", "review submit concludes this reviewer part")
	}
	v, err := e.ReviewSubmit(c.String("review"), c.String("verdict"), c.String("token"), c.String("summary"))
	if err != nil {
		return nil, err
	}
	verdict := "not decided yet"
	if v.Verdict != "" {
		verdict = strings.ToUpper(v.Verdict)
	}
	c.Printf("%s · part %s · review %s\n", v.ID, strings.ToUpper(c.String("verdict")), verdict)
	if v.Escalation != "" {
		c.Printf("Escalation: %s\n", v.Escalation)
	}
	c.Printf("Next     : %s\n", v.Next)
	return v, nil
}

func runReviewShow(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<review|feature|plan>")
	if err != nil {
		return nil, err
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.ReviewShow(id)
	if err != nil {
		return nil, err
	}
	c.Printf("%s", engine.RenderReview(v)[strings.Index(engine.RenderReview(v), "\n# ")+1:])
	return v, nil
}

func runReviewList(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	rs := e.ReviewList(c.String("subject"))
	if len(rs) == 0 {
		c.Printf("No reviews.\n")
	}
	for _, r := range rs {
		subject := r.Feature
		if subject == "" {
			subject = r.Plan + " r" + strconv.Itoa(r.Revision)
		}
		c.Printf("%s  %-16s round %d  %-9s %s\n", r.ID, subject, r.Round, r.Status, orDash(strings.ToUpper(r.Verdict)))
	}
	return rs, nil
}

func runFindingResolve(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<finding>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	f, err := e.FindingResolve(id, c.String("commit"), c.String("note"))
	if err != nil {
		return nil, err
	}
	c.Printf("%s is resolved%s; the next review round confirms or reopens it\n", f.ID, orBlank(" by "+gitx.ShortOid(f.Commit), f.Commit))
	return f, nil
}

func runFindingList(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	fs := e.FindingList(c.String("subject"), c.Bool("open"))
	if len(fs) == 0 {
		c.Printf("No findings.\n")
	}
	for _, f := range fs {
		c.Printf("%s  %-7s %-12s %-9s %s  %s\n", f.ID, f.Severity, f.Lens, f.Status, findingWhere(f), f.Text)
	}
	return fs, nil
}

func findingWhere(f *state.Finding) string {
	switch {
	case f.File != "" && f.Line > 0:
		return f.File + ":" + strconv.Itoa(f.Line)
	case f.File != "":
		return f.File
	}
	return f.Item
}

func orBlank(s, cond string) string {
	if cond == "" {
		return ""
	}
	return s
}
