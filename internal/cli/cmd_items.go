package cli

import (
	"flag"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/plan"
	"github.com/afterleads/agentready/internal/trace"
)

func init() {
	newCmd := func(kind, args, summary, help string, examples []string, flags func(fs *flag.FlagSet, c *Ctx)) *Command {
		return &Command{Path: "new " + kind, Args: args, Summary: summary, Help: help, Examples: examples, Who: WhoImplementer,
			Mutates: true, Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "title", "", "the item's title")
				flags(fs, c)
			}, Run: func(c *Ctx) (any, error) { return runNew(c, kind) }}
	}
	reqFlags := func(fs *flag.FlagSet, c *Ctx) {
		c.StrFlag(fs, "statement", "", "what the system shall do")
		c.StrFlag(fs, "priority", "should", "must, should, could or wont")
		c.StrFlag(fs, "area", "", "the functional area")
		c.StrFlag(fs, "source", "user", "user, doc, code or inferred")
		c.MultiFlag(fs, "ac", "an acceptance criterion (repeatable): Given …, when …, then …")
		c.StrFlag(fs, "level", "unit", "the test level of the criteria")
	}
	Register(
		newCmd("req", "", "Scaffold a functional requirement with its acceptance criteria",
			"Allocates an AR-REQ identifier (and one AR-AC per --ac) and writes specs/requirements/<id>-<slug>.md from the template. "+
				"The requirement starts as a draft; edit the file, then run 'agentready lint'.",
			[]string{"agentready new req --title \"Session limit\" --priority must --ac \"Given 5 sessions, when a user signs in, then the oldest is revoked.\"", "agentready new req --title \"Export to CSV\" --json"},
			reqFlags),
		newCmd("nfr", "", "Scaffold a measurable non-functional requirement",
			"Like 'new req', with the category, metric, target and measurement that make it measurable.",
			[]string{"agentready new nfr --title \"Start-up time\" --category performance --metric \"cold start\" --target \"< 200 ms\" --measurement \"benchmark in CI\"", "agentready new nfr --title \"Keyboard access\" --category accessibility"},
			func(fs *flag.FlagSet, c *Ctx) {
				reqFlags(fs, c)
				c.StrFlag(fs, "category", "", "performance, security, reliability, accessibility …")
				c.StrFlag(fs, "metric", "", "what is measured")
				c.StrFlag(fs, "target", "", "the value to reach")
				c.StrFlag(fs, "measurement", "", "how it is measured")
			}),
		newCmd("spec", "", "Scaffold a specification of a given type",
			"Writes specs/design/<id>-<slug>.md with the sections the type requires. Templates can be overridden in "+items.OverrideDir+".",
			[]string{"agentready new spec --type architecture --title \"System architecture\"", "agentready new spec --type api --title \"Public API\""},
			func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "type", "", strings.Join(items.SpecTypes, ", "))
			}),
		newCmd("adr", "", "Scaffold an architecture decision record",
			"Writes specs/decisions/<id>-<slug>.md with context, decision, alternatives, consequences and revisit-when.",
			[]string{"agentready new adr --title \"Store events as JSON lines\"", "agentready new adr --title \"Use SQLite\" --json"},
			func(*flag.FlagSet, *Ctx) {}),
		newCmd("plan", "", "Scaffold a plan with its first phase and epic",
			"Writes plans/<id>-<slug>/plan.yaml and PLAN.md. --workflow records the shape the planning agent chose from the request "+
				"(quick, bugfix, feature, release, product, refactor; 'agentready plan workflows' lists them) with --reason, which the "+
				"approval card shows. A new product's first plan starts with the Bootstrap phase; any other plan with an empty first phase.",
			[]string{"agentready new plan --title \"Empty password crash\" --workflow bugfix --reason \"the login page crashes on an empty password\"",
				"agentready new plan --title \"Version 1\" --goal \"A usable first release\" --workflow product --reason \"a new product in an empty folder\"",
				"agentready new plan --title \"Hardening\" --mode existing --priority 2"},
			func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "goal", "", "the outcome the plan delivers")
				c.StrFlag(fs, "workflow", "", "the plan's shape: "+strings.Join(items.PlanWorkflows(), ", "))
				c.StrFlag(fs, "reason", "", "why the workflow fits the request, in one line (shown on the approval card)")
				c.StrFlag(fs, "mode", "", "new or existing (default: the project's mode)")
				c.IntFlag(fs, "priority", 0, "the plan's order among plans (1 first)")
			}),
		newCmd("phase", "", "Add a phase to a plan's roadmap",
			"Appends the phase to plan.yaml, keeping its comments. A phase closes when its exit criteria hold.",
			[]string{"agentready new phase --plan AR-PLAN-0001 --title \"Core\" --exit \"A user can sign in\"", "agentready new phase --title \"Polish\" --goal \"Release quality\""},
			func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "plan", "", "the plan (optional when there is one)")
				c.StrFlag(fs, "goal", "", "what the phase delivers")
				c.MultiFlag(fs, "exit", "an exit criterion (repeatable)")
			}),
		newCmd("epic", "", "Add an epic to a phase",
			"Appends the epic to the phase in plan.yaml.",
			[]string{"agentready new epic --phase AR-PHASE-0002 --title \"Accounts\"", "agentready new epic --phase AR-PHASE-0002 --title \"Billing\" --json"},
			func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "phase", "", "the phase")
			}),
		newCmd("feature", "", "Scaffold a feature in an epic",
			"Writes plans/<plan>/features/<id>-<slug>.md and lists the feature in its epic. A feature is one branch and a vertical slice a human can try.",
			[]string{"agentready new feature --epic AR-EPIC-0002 --title \"Session limit\"", "agentready new feature --epic AR-EPIC-0002 --title \"Fix login\" --kind fix --branch fix/p02-login"},
			func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "epic", "", "the epic")
				c.StrFlag(fs, "kind", "feat", strings.Join(items.FeatureKinds, ", "))
				c.StrFlag(fs, "branch", "", "the branch (default <kind>/p<phase>-<slug>)")
			}),
		newCmd("task", "", "Scaffold a task in a feature",
			"Writes plans/<plan>/tasks/<id>-<slug>.md with steps, scope, the task gates of the configuration and a budget.",
			[]string{"agentready new task --feature AR-FEAT-0003 --title \"Limit check in the session store\"", "agentready new task --feature AR-FEAT-0003 --title \"Docs\" --json"},
			func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "feature", "", "the feature")
			}),
		&Command{Path: "lint", Args: "[paths…]", Summary: "Check items: schema, references and file format",
			Help: "Reads every requirement, specification, decision, register and plan of the vault and reports each problem with its file and line. " +
				"Paths limit the report to files under them. Exit 3 when there are errors; warnings never fail.",
			Examples: []string{"agentready lint", "agentready lint specs/requirements --json"},
			Who:      WhoAny, Run: runLint},
		&Command{Path: "trace", Summary: "Show traceability gaps and regenerate the matrix view",
			Help: "Follows every requirement to its criteria, features, tasks and status, writes views/TRACEABILITY.md and lists the gaps. " +
				"Each requirement's status is derived: implemented once every feature that verifies it is merged, verified once each criterion also has passing evidence at the protected head. " +
				"It also reports drift: approved plan files changed since their baseline, merged criteria without a passing test at the head, and tracked files that cite an unknown or deprecated identifier. " +
				"Exit 1 when there are gaps; drift alone never fails.",
			Examples: []string{"agentready trace", "agentready trace --json"},
			Who:      WhoAny, Run: runTrace},
		&Command{Path: "impact", Args: "<ID…>", Summary: "List what changing items would affect",
			Help: "Follows each requirement, criterion, specification, decision, feature or task to the requirements and criteria that depend on it, " +
				"then to the specifications, features, tasks and tests that trace to them, and to the reviews and approvals a change would make stale. Exit 9 when an identifier is unknown.",
			Examples: []string{"agentready impact AR-REQ-0001", "agentready impact AR-SPEC-0002 AR-ADR-0001 --json"},
			Who:      WhoAny, Run: runImpact},
		&Command{Path: "plan list", Summary: "List plans with their status and size",
			Help:     "Plans in priority order with mode, status, revision and counts of phases, features and tasks.",
			Examples: []string{"agentready plan list", "agentready plan list --json"},
			Who:      WhoAny, Run: runPlanList},
		&Command{Path: "plan show", Args: "<plan>", Summary: "Show a plan's roadmap with the state of every item",
			Help:     "Phases, epics, features and tasks as a tree, each with its engine state.",
			Examples: []string{"agentready plan show AR-PLAN-0001", "agentready plan show AR-PLAN-0001 --rev 1 --file specs/requirements/AR-REQ-0001-sign-in.md"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.IntFlag(fs, "rev", 0, "show the plan file (or --file) as it was at this revision")
				c.StrFlag(fs, "file", "", "with --rev: a vault-relative item file of that revision")
			},
			Run: runPlanShow},
		&Command{Path: "plan check", Args: "[plans…]", Summary: "Check plans: allocation, coverage, scopes and the dependency graph",
			Help: "Runs the item errors and the plan rules: every approved requirement allocated, every criterion covered by a task, scopes declared " +
				"and not overlapping, no dependency cycles. Exit 1 when anything fails.",
			Examples: []string{"agentready plan check", "agentready plan check AR-PLAN-0001 --json"},
			Who:      WhoAny, Run: runPlanCheck},
		&Command{Path: "next", Summary: "Show ready work in order, with the reason for everything else",
			Help: "Evaluates the Definition of Ready for every open task in plan priority and roadmap order. When nothing is ready it says what the " +
				"project waits for. --parallel N picks up to N tasks of independent features whose scopes do not overlap.",
			Examples: []string{"agentready next", "agentready next --parallel 3 --json"},
			Who:      WhoAny,
			Flags:    func(fs *flag.FlagSet, c *Ctx) { c.IntFlag(fs, "parallel", 0, "pick up to N independent units") },
			Run:      runNext},
		&Command{Path: "question add", Summary: "Record an open question",
			Help:     "Adds the question to specs/registers/questions.yaml. Items it --blocks are not ready until it is answered.",
			Examples: []string{"agentready question add --question \"Which mail provider?\" --blocks AR-FEAT-0004", "agentready question add --question \"Keep v1 API?\" --option yes --option no --recommended yes"},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "question", "", "the question")
				c.StrFlag(fs, "context", "", "what the answer depends on")
				c.MultiFlag(fs, "option", "a possible answer (repeatable)")
				c.StrFlag(fs, "recommended", "", "the recommended answer")
				c.ListFlag(fs, "blocks", "items that wait for the answer")
			},
			Run: runQuestionAdd},
		&Command{Path: "question answer", Args: "<question>", Summary: "Answer a question",
			Help:     "Records the answer, who gave it and when. Blocked items become ready once nothing else holds them.",
			Examples: []string{"agentready question answer AR-Q-0003 --answer \"Postmark\"", "agentready question answer AR-Q-0003 --answer \"No\" --json"},
			Who:      WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "answer", "", "the answer") },
			Run:   runQuestionAnswer},
		&Command{Path: "question list", Summary: "List questions",
			Help:     "Open questions first, with what they block.",
			Examples: []string{"agentready question list", "agentready question list --json"},
			Who:      WhoAny, Run: runQuestionList},
		&Command{Path: "assumption add", Summary: "Record an assumption with its basis and risk",
			Help:     "Adds the assumption to specs/registers/assumptions.yaml.",
			Examples: []string{"agentready assumption add --text \"Users have one account\" --basis \"interviews\" --risk-if-false \"merge flow needed\"", "agentready assumption add --text \"Load under 100 rps\" --basis \"analytics\" --risk-if-false \"scale out\" --affects AR-NFR-0002"},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "text", "", "the assumption")
				c.StrFlag(fs, "basis", "", "why it is believed")
				c.StrFlag(fs, "risk-if-false", "", "what happens if it is wrong")
				c.StrFlag(fs, "validate-by", "", "how or when it will be checked")
				c.ListFlag(fs, "affects", "items that rest on it")
			},
			Run: runAssumptionAdd},
		&Command{Path: "assumption validate", Args: "<assumption>", Summary: "Record whether an assumption held",
			Help:     "--outcome validated or invalidated, with a note on the evidence. An invalidated assumption is a reason to revisit the items it affects.",
			Examples: []string{"agentready assumption validate AR-ASM-0002 --outcome validated --note \"logs show 1.02 accounts per user\"", "agentready assumption validate AR-ASM-0002 --outcome invalidated --note \"shared accounts are common\""},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "outcome", "", "validated or invalidated")
				c.StrFlag(fs, "note", "", "the evidence")
			},
			Run: runAssumptionValidate},
		&Command{Path: "risk add", Summary: "Record a risk",
			Help:     "Adds the risk to specs/registers/risks.yaml with its category, likelihood, impact and mitigation.",
			Examples: []string{"agentready risk add --description \"Provider rate limits\" --category technical --likelihood medium --impact high --mitigation \"queue and retry\"", "agentready risk add --description \"Key person leaves\" --category delivery --likelihood low --impact high --mitigation \"pairing\""},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "description", "", "the risk")
				c.StrFlag(fs, "category", "technical", strings.Join(items.RiskCategories, ", "))
				c.StrFlag(fs, "likelihood", "medium", "low, medium or high")
				c.StrFlag(fs, "impact", "medium", "low, medium or high")
				c.StrFlag(fs, "mitigation", "", "how the risk is reduced")
				c.StrFlag(fs, "owner", "", "who watches it")
			},
			Run: runRiskAdd},
		&Command{Path: "risk update", Args: "<risk>", Summary: "Change a risk's status, likelihood, impact or mitigation",
			Help:     "Only the flags given change.",
			Examples: []string{"agentready risk update AR-RISK-0001 --status mitigated", "agentready risk update AR-RISK-0001 --likelihood low --mitigation \"cache added\""},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "status", "", strings.Join(items.RiskStatuses, ", "))
				c.StrFlag(fs, "likelihood", "", "low, medium or high")
				c.StrFlag(fs, "impact", "", "low, medium or high")
				c.StrFlag(fs, "mitigation", "", "how the risk is reduced")
			},
			Run: runRiskUpdate},
	)
	StatusHook = append(StatusHook, statusItems)
}

// requireWho enforces the command's role column for a session in use.
func requireWho(c *Ctx, e *engine.Engine) error {
	switch c.Cmd.Who {
	case WhoImplementer:
		return e.RequireRole(c.Cmd.Path, "implementer")
	case WhoReviewer:
		return e.RequireRole(c.Cmd.Path, "reviewer")
	case WhoBoth:
		return e.RequireRole(c.Cmd.Path, "implementer", "reviewer")
	}
	return nil
}

func mutating(c *Ctx) (*engine.Engine, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	return e, requireWho(c, e)
}

func runNew(c *Ctx, kind string) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	n := engine.NewItem{Kind: kind, Title: c.String("title"), Statement: c.String("statement"), Priority: c.String("priority"),
		Area: c.String("area"), Source: c.String("source"), Criteria: c.List("ac"), Level: c.String("level"),
		Category: c.String("category"), Metric: c.String("metric"), Target: c.String("target"), Measurement: c.String("measurement"),
		Type: c.String("type"), Goal: c.String("goal"), Mode: c.String("mode"), PlanOrder: c.Int("priority"), Plan: c.String("plan"),
		Phase: c.String("phase"), Epic: c.String("epic"), Feature: c.String("feature"), FeatureKind: c.String("kind"),
		Branch: c.String("branch"), Exit: c.List("exit"), Workflow: c.String("workflow"), WorkflowReason: c.String("reason")}
	if kind == "spec" && n.Type == "" {
		return nil, core.M("AR-E0709", "{what}", "new spec", "{need}", "--type", "{why}", "the type decides the required sections", "{do}", "pass --type with one of "+strings.Join(items.SpecTypes, ", "))
	}
	switch kind {
	case "epic":
		if n.Phase == "" {
			return nil, core.M("AR-E0709", "{what}", "new epic", "{need}", "--phase", "{why}", "an epic belongs to a phase", "{do}", "pass --phase <phase>; 'agentready plan show <plan>' lists them")
		}
	case "feature":
		if n.Epic == "" {
			return nil, core.M("AR-E0709", "{what}", "new feature", "{need}", "--epic", "{why}", "a feature belongs to an epic", "{do}", "pass --epic <epic>; 'agentready plan show <plan>' lists them")
		}
	case "task":
		if n.Feature == "" {
			return nil, core.M("AR-E0709", "{what}", "new task", "{need}", "--feature", "{why}", "a task belongs to a feature", "{do}", "pass --feature <feature>")
		}
	}
	res, err := e.Create(n)
	if err != nil {
		return nil, err
	}
	c.Printf("Created %s in %s\n", res.ID, res.File)
	if len(res.Also) > 0 {
		c.Printf("Also    %s\n", strings.Join(res.Also, ", "))
	}
	c.Printf("Next    edit the file, then run: agentready lint\n")
	return res, nil
}

// LintData is the output of lint and plan check.
type LintData struct {
	Errors   int          `json:"errors"`
	Warnings int          `json:"warnings"`
	Files    int          `json:"files"`
	Problems []items.Diag `json:"problems"`
}

func diagData(s *items.Set, d []items.Diag) LintData {
	out := LintData{Problems: d, Files: len(s.Files)}
	if out.Problems == nil {
		out.Problems = []items.Diag{}
	}
	for _, x := range d {
		if x.Severity == items.Error {
			out.Errors++
		} else {
			out.Warnings++
		}
	}
	return out
}

func printDiags(c *Ctx, d []items.Diag) {
	for _, x := range d {
		loc := x.File
		if loc == "" {
			loc = "(plan)"
		}
		if x.Line > 0 {
			loc += ":" + strconv.Itoa(x.Line)
		}
		item := ""
		if x.Item != "" {
			item = " " + x.Item
		}
		c.Printf("%s: %s %s%s: %s\n", loc, x.Severity, x.Rule, item, x.Message)
	}
}

func runLint(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	s, d, err := e.Lint(c.Args...)
	if err != nil {
		return nil, err
	}
	data := diagData(s, d)
	printDiags(c, d)
	c.Printf("%s checked: %s, %s\n", core.Count(data.Files, "file"), core.Count(data.Errors, "error"), core.Count(data.Warnings, "warning"))
	if data.Errors > 0 {
		return data, core.M("AR-E0701", "{n}", core.Count(data.Errors, "error"))
	}
	return data, nil
}

func runTrace(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	res, err := e.Trace()
	if err != nil {
		return nil, err
	}
	for _, g := range res.Gaps {
		c.Printf("%s %s: %s\n", g.Rule, g.Item, g.Message)
	}
	for _, g := range res.Drift {
		c.Printf("%s %s: %s\n", g.Rule, g.Item, g.Message)
	}
	c.Printf("%s traced, %s, %d drifted; matrix written to views/TRACEABILITY.md\n", core.Count(len(res.Requirements), "requirement"), core.Count(len(res.Gaps), "gap"), len(res.Drift))
	if len(res.Gaps) > 0 {
		return res, core.M("AR-E0706", "{n}", strconv.Itoa(len(res.Gaps)))
	}
	return res, nil
}

func runImpact(c *Ctx) (any, error) {
	if len(c.Args) == 0 {
		return nil, core.M("AR-E0709", "{what}", "impact", "{need}", "at least one identifier", "{why}", "impact follows the items you name", "{do}", "run 'agentready impact <ID…>'")
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	im, err := e.Impact(c.Args)
	if err != nil {
		return im, err
	}
	c.Printf("%s", trace.FormatImpact(im))
	return im, nil
}

// PlanRow is one line of plan list.
type PlanRow struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Mode     string `json:"mode"`
	Priority int    `json:"priority"`
	Status   string `json:"status"`
	Revision int    `json:"revision"`
	Phases   int    `json:"phases"`
	Features int    `json:"features"`
	Tasks    int    `json:"tasks"`
	Dir      string `json:"dir"`
}

func planStatus(e *engine.Engine, id string) (string, int) {
	if p := e.State.Plans[id]; p != nil && p.Status != "" {
		return p.Status, p.Revision
	}
	return "draft", 0
}

func runPlanList(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	rows := []PlanRow{}
	for _, id := range sortedIDs(s.Plans) {
		p := s.Plans[id]
		st, rev := planStatus(e, id)
		r := PlanRow{ID: id, Title: p.Title, Mode: p.Mode, Priority: p.Priority, Status: st, Revision: rev, Phases: len(p.Roadmap), Dir: p.Dir}
		for _, f := range s.Features {
			if f.Plan == id {
				r.Features++
			}
		}
		for _, t := range s.Tasks {
			if f := s.Features[s.Resolve(t.Feature)]; f != nil && f.Plan == id {
				r.Tasks++
			}
		}
		rows = append(rows, r)
	}
	sortRows(rows)
	if len(rows) == 0 {
		c.Println("No plans yet: agentready new plan --title \"…\" --goal \"…\"")
	}
	for _, r := range rows {
		c.Printf("%s  %-9s rev %d  p%d  %s  (%d phases, %d features, %d tasks)  %s\n", r.ID, r.Status, r.Revision, r.Priority, r.Mode, r.Phases, r.Features, r.Tasks, r.Title)
	}
	return rows, nil
}

func sortRows(rows []PlanRow) {
	for i := 1; i < len(rows); i++ {
		for j := i; j > 0 && rows[j].Priority < rows[j-1].Priority; j-- {
			rows[j], rows[j-1] = rows[j-1], rows[j]
		}
	}
}

func sortedIDs[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// PlanTree is the output of plan show.
type PlanTree struct {
	PlanRow
	Goal   string      `json:"goal"`
	Phases []PhaseNode `json:"roadmap"`
}

// PhaseNode is a phase of plan show.
type PhaseNode struct {
	ID     string     `json:"id"`
	Title  string     `json:"title"`
	Status string     `json:"status"`
	Exit   []string   `json:"exit_criteria"`
	Epics  []EpicNode `json:"epics"`
}

// EpicNode is an epic of plan show.
type EpicNode struct {
	ID       string        `json:"id"`
	Title    string        `json:"title"`
	Features []FeatureNode `json:"features"`
}

// FeatureNode is a feature of plan show.
type FeatureNode struct {
	ID     string     `json:"id"`
	Title  string     `json:"title"`
	Branch string     `json:"branch"`
	Status string     `json:"status"`
	Tasks  []TaskNode `json:"tasks"`
}

// TaskNode is a task of plan show.
type TaskNode struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

func runPlanShow(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<plan>")
	if err != nil {
		return nil, err
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	p := s.Plans[s.Resolve(id)]
	if p == nil {
		return nil, core.M("AR-E0702", "{id}", id, "{what}", "plan", "{do}", "run 'agentready plan list'")
	}
	if c.Int("rev") > 0 {
		return runPlanShowRevision(c, e, p.ID)
	}
	st, rev := planStatus(e, p.ID)
	tree := PlanTree{PlanRow: PlanRow{ID: p.ID, Title: p.Title, Mode: p.Mode, Priority: p.Priority, Status: st, Revision: rev, Phases: len(p.Roadmap), Dir: p.Dir}, Goal: p.Goal}
	c.Printf("%s %s (%s, rev %d)\nGoal: %s\n", p.ID, p.Title, st, rev, p.Goal)
	for _, ph := range p.Roadmap {
		pn := PhaseNode{ID: ph.Phase, Title: ph.Title, Status: "open", Exit: ph.ExitCriteria, Epics: []EpicNode{}}
		if x := e.State.Phases[ph.Phase]; x != nil && x.Status != "" {
			pn.Status = x.Status
		}
		c.Printf("  %s %s [%s]\n", ph.Phase, ph.Title, pn.Status)
		for _, ep := range ph.Epics {
			en := EpicNode{ID: ep.Epic, Title: ep.Title, Features: []FeatureNode{}}
			c.Printf("    %s %s\n", ep.Epic, ep.Title)
			for _, fid := range ep.Features {
				fid = s.Resolve(fid)
				f := s.Features[fid]
				fn := FeatureNode{ID: fid, Status: "planned", Tasks: []TaskNode{}}
				if f == nil {
					fn.Status = "missing"
				} else {
					fn.Title, fn.Branch = f.Title, f.Branch
				}
				if x := e.State.Features[fid]; x != nil && x.Status != "" {
					fn.Status = x.Status
				}
				c.Printf("      %s %s [%s] %s\n", fid, fn.Title, fn.Status, fn.Branch)
				for _, tid := range sortedIDs(s.Tasks) {
					t := s.Tasks[tid]
					if s.Resolve(t.Feature) != fid {
						continue
					}
					tn := TaskNode{ID: tid, Title: t.Title, Status: "todo"}
					if x := e.State.Tasks[tid]; x != nil && x.Work != "" {
						tn.Status = x.Work
					}
					c.Printf("        %s %s [%s]\n", tid, t.Title, tn.Status)
					fn.Tasks = append(fn.Tasks, tn)
				}
				en.Features = append(en.Features, fn)
			}
			pn.Epics = append(pn.Epics, en)
		}
		tree.Phases = append(tree.Phases, pn)
	}
	return tree, nil
}

func runPlanCheck(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	s, d, err := e.PlanCheck(c.Args...)
	if err != nil {
		return nil, err
	}
	data := diagData(s, d)
	printDiags(c, d)
	c.Printf("plan check: %s, %s\n", core.Count(data.Errors, "error"), core.Count(data.Warnings, "warning"))
	if data.Errors > 0 {
		return data, core.M("AR-E0705", "{n}", strconv.Itoa(data.Errors))
	}
	return data, nil
}

func runNext(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	res, err := e.Next(c.Int("parallel"))
	if err != nil {
		return nil, err
	}
	printUnits := func(title string, us []plan.Unit) {
		for _, u := range us {
			c.Printf("%s %s %s (%s)\n", title, u.Task, u.Title, u.Feature)
			for _, d := range u.Do {
				c.Printf("    do: %s\n", d)
			}
			for _, r := range u.Reasons {
				c.Printf("    - %s\n", r)
			}
		}
	}
	if len(res.Ready) > 0 {
		printUnits("READY  ", res.Ready[:1])
		printUnits("ready  ", res.Ready[1:])
	} else {
		c.Println("Nothing is ready.")
	}
	printUnits("active ", res.InProgress)
	printUnits("waiting", res.Waiting)
	for _, a := range res.Awaiting {
		c.Printf("waiting for %s\n", a)
	}
	if c.Int("parallel") > 0 {
		c.Printf("Parallel: %d units\n", len(res.Parallel))
		for _, u := range res.Parallel {
			c.Printf("  %s (%s)\n", u.Task, u.Feature)
		}
		for _, o := range res.Overlaps {
			c.Printf("  kept apart: %s and %s overlap at %s\n", o.A, o.B, o.Path)
		}
	}
	return res, nil
}

func runQuestionAdd(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	text, err := c.Need("question")
	if err != nil {
		return nil, err
	}
	res, err := e.AddEntry(items.QuestionsFile, core.KindQ, func(id string) any {
		return items.Question{ID: id, Question: text, Context: c.String("context"), Options: c.List("option"), Recommended: c.String("recommended"), Blocks: c.List("blocks"), Status: "open"}
	})
	if err != nil {
		return nil, err
	}
	c.Printf("Recorded %s in %s\n", res.ID, res.File)
	return res, nil
}

func runQuestionAnswer(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<question>")
	if err != nil {
		return nil, err
	}
	answer, err := c.Need("answer")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	check := func(s *items.Set, rid string) error {
		for _, q := range s.Questions {
			if q.ID == rid {
				if q.Status != "open" {
					return core.M("AR-E0708", "{id}", rid, "{status}", q.Status, "{why}", "only an open question can be answered", "{do}", "add a new question if the answer must change")
				}
				return nil
			}
		}
		return core.M("AR-E0702", "{id}", id, "{what}", "question", "{do}", "run 'agentready question list'")
	}
	res, err := e.UpdateEntry(items.QuestionsFile, id, "question answer", "answered", check,
		map[string]any{"status": "answered", "answer": answer, "answered_by": e.ActorName(), "answered_at": e.Stamp()})
	if err != nil {
		return nil, err
	}
	c.Printf("Answered %s\n", res.ID)
	return res, nil
}

func runQuestionList(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	out := []*items.Question{}
	for _, open := range []bool{true, false} {
		for _, q := range s.Questions {
			if (q.Status == "open") == open {
				out = append(out, q)
			}
		}
	}
	for _, q := range out {
		line := q.ID + " [" + q.Status + "] " + q.Question
		if len(q.Blocks) > 0 && q.Status == "open" {
			line += " (blocks " + strings.Join(q.Blocks, ", ") + ")"
		}
		if q.Answer != "" {
			line += " → " + q.Answer
		}
		c.Println(line)
	}
	if len(out) == 0 {
		c.Println("No questions.")
	}
	return out, nil
}

func runAssumptionAdd(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	var vals [3]string
	for i, k := range []string{"text", "basis", "risk-if-false"} {
		if vals[i], err = c.Need(k); err != nil {
			return nil, err
		}
	}
	res, err := e.AddEntry(items.AssumptionsFile, core.KindASM, func(id string) any {
		return items.Assumption{ID: id, Text: vals[0], Basis: vals[1], RiskIfFalse: vals[2], ValidateBy: c.String("validate-by"), Affects: c.List("affects"), Status: "open"}
	})
	if err != nil {
		return nil, err
	}
	c.Printf("Recorded %s in %s\n", res.ID, res.File)
	return res, nil
}

func runAssumptionValidate(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<assumption>")
	if err != nil {
		return nil, err
	}
	outcome, err := c.Need("outcome")
	if err != nil {
		return nil, err
	}
	if outcome != "validated" && outcome != "invalidated" {
		return nil, core.M("AR-E0703", "{value}", strconv.Quote(outcome), "{what}", "outcome", "{allowed}", "validated, invalidated")
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	check := func(s *items.Set, rid string) error {
		for _, a := range s.Assumptions {
			if a.ID == rid {
				if a.Status != "open" {
					return core.M("AR-E0708", "{id}", rid, "{status}", a.Status, "{why}", "an assumption is validated once", "{do}", "record a new assumption if the facts changed")
				}
				return nil
			}
		}
		return core.M("AR-E0702", "{id}", id, "{what}", "assumption", "{do}", "check specs/registers/assumptions.yaml")
	}
	res, err := e.UpdateEntry(items.AssumptionsFile, id, "assumption validate", outcome, check,
		map[string]any{"status": outcome, "outcome": c.String("note"), "validated_by": e.ActorName(), "validated_at": e.Stamp()})
	if err != nil {
		return nil, err
	}
	c.Printf("%s is %s\n", res.ID, outcome)
	return res, nil
}

func runRiskAdd(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	desc, err := c.Need("description")
	if err != nil {
		return nil, err
	}
	mit, err := c.Need("mitigation")
	if err != nil {
		return nil, err
	}
	cat, l, i := c.String("category"), c.String("likelihood"), c.String("impact")
	if err := enums(map[string][2]any{"category": {cat, items.RiskCategories}, "likelihood": {l, items.Risks3}, "impact": {i, items.Risks3}}); err != nil {
		return nil, err
	}
	res, err := e.AddEntry(items.RisksFile, core.KindRISK, func(id string) any {
		return items.Risk{ID: id, Description: desc, Category: cat, Likelihood: l, Impact: i, Mitigation: mit, Owner: c.String("owner"), Status: "open"}
	})
	if err != nil {
		return nil, err
	}
	c.Printf("Recorded %s in %s\n", res.ID, res.File)
	return res, nil
}

func enums(m map[string][2]any) error {
	for _, k := range sortedIDs(m) {
		v := m[k][0].(string)
		allowed := m[k][1].([]string)
		if v == "" {
			continue
		}
		ok := false
		for _, a := range allowed {
			ok = ok || a == v
		}
		if !ok {
			return core.M("AR-E0703", "{value}", strconv.Quote(v), "{what}", k, "{allowed}", strings.Join(allowed, ", "))
		}
	}
	return nil
}

func runRiskUpdate(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<risk>")
	if err != nil {
		return nil, err
	}
	st, l, i, mit := c.String("status"), c.String("likelihood"), c.String("impact"), c.String("mitigation")
	if err := enums(map[string][2]any{"status": {st, items.RiskStatuses}, "likelihood": {l, items.Risks3}, "impact": {i, items.Risks3}}); err != nil {
		return nil, err
	}
	fields := map[string]any{}
	for k, v := range map[string]string{"status": st, "likelihood": l, "impact": i, "mitigation": mit} {
		if v != "" {
			fields[k] = v
		}
	}
	if len(fields) == 0 {
		return nil, core.M("AR-E0709", "{what}", "risk update", "{need}", "at least one of --status, --likelihood, --impact, --mitigation", "{why}", "nothing would change", "{do}", "pass the fields to change")
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	check := func(s *items.Set, rid string) error {
		for _, r := range s.Risks {
			if r.ID == rid {
				return nil
			}
		}
		return core.M("AR-E0702", "{id}", id, "{what}", "risk", "{do}", "check specs/registers/risks.yaml")
	}
	status := st
	if status == "" {
		status = "updated"
	}
	res, err := e.UpdateEntry(items.RisksFile, id, "risk update", status, check, fields)
	if err != nil {
		return nil, err
	}
	c.Printf("Updated %s\n", res.ID)
	return res, nil
}

// statusItems adds what waits on a human and the next ready task to status.
func statusItems(e *engine.Engine, d *StatusData) {
	s, err := e.LoadItems()
	if err != nil {
		return
	}
	for _, q := range s.Questions {
		if line := "answer " + q.ID + ": " + q.Question; q.Status == "open" && len(q.Blocks) > 0 && !containsStr(d.Pending, line) {
			d.Pending = append(d.Pending, line)
		}
	}
	if n := items.Errors(items.Check(s, e.CheckOptions())); n > 0 {
		d.Warnings = append(d.Warnings, strconv.Itoa(n)+" item errors: agentready lint")
	}
	if e.State.Stop != nil || e.SessionID() == "" {
		return
	}
	res := plan.Next(s, e.State, e.SessionID(), 0)
	for _, u := range res.InProgress {
		d.Active = append(d.Active, u.Task+" "+u.Title+" ("+u.Feature+")")
	}
	if len(res.Ready) > 0 && len(res.Ready[0].Do) > 0 {
		d.Next = res.Ready[0].Do[0]
	}
}
