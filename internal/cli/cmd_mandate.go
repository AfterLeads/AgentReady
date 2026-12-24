package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/engine"
)

func init() {
	Register(
		&Command{Path: "feature mutate", Args: "<feature>", Summary: "Plant faults in a feature's new code and see whether its tests catch them",
			Help: "Swaps one operator at a time (== and !=, < and >=, && and ||, + and -, true and false) in up to 12 source lines " +
				"the feature added since it left its target, and runs the command gates of the feature profile on a fresh " +
				"checkout of its head for each. A fault the tests do not catch marks a line whose behaviour nothing checks. " +
				"The repository is not changed. Lazy mode needs the share caught, at the feature's head, to reach " +
				"lazy.mutation_min before the mandate approves the merge.",
			Examples: []string{"agentready feature mutate AR-FEAT-0001", "agentready feature mutate AR-FEAT-0001 --json"},
			Who:      WhoAny, Mutates: true, Run: runFeatureMutate},
		&Command{Path: "tests seal", Args: "<path>…", Summary: "Seal acceptance tests of a feature so the implementer cannot change them (reviewer or tester)",
			Help: "A tester session, the examiner, writes acceptance tests from the specification and seals them; a reviewer " +
				"may seal tests it has read. A visible sealed file must be at its path, unchanged, at the feature's head: in " +
				"Lazy mode, changing or removing one stops the run. --hidden keeps the files in the vault and takes them out " +
				"of the working tree when git does not track them, so the implementer never sees them; 'tests run-sealed' " +
				"runs them on a fresh checkout. Sealing a path again replaces it. An implementer session cannot seal.",
			Examples: []string{"agentready tests seal --feature AR-FEAT-0001 internal/auth/accept_test.go", "agentready tests seal --feature AR-FEAT-0001 --hidden internal/auth/hidden_test.go"},
			Who:      WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "feature", "", "the feature the tests judge")
				c.BoolFlag(fs, "hidden", "keep the files in the vault only")
			},
			Run: runTestsSeal},
		&Command{Path: "tests run-sealed", Args: "<feature>", Summary: "Run a feature's hidden sealed tests on a fresh checkout of its head",
			Help: "Copies the hidden sealed tests from the vault into a temporary checkout of the feature's head and runs the " +
				"command gates of the feature profile there. The working tree never holds them. Lazy mode needs a passing " +
				"run at the head before the mandate approves the merge.",
			Examples: []string{"agentready tests run-sealed AR-FEAT-0001", "agentready tests run-sealed AR-FEAT-0001 --json"},
			Who:      WhoAny, Mutates: true, Run: runTestsRunSealed},
		&Command{Path: "mandate show", Summary: "Show the Lazy mode mandate of a plan and whether it holds",
			Help: "With profile lazy, approving a plan revision at your terminal also grants a mandate: the engine may approve " +
				"the plan's features for you within its risk tiers and limits. The mandate is part of the sealed approval, " +
				"so it holds only as you saw it; config.yaml can narrow it, never widen it. This shows what was granted, what " +
				"holds now and, when it does not hold, why. It reads only.",
			Examples: []string{"agentready mandate show", "agentready mandate show --plan AR-PLAN-0001 --json"},
			Who:      WhoAny,
			Flags:    func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "plan", "", "the plan (default: the only plan)") },
			Run:      runMandateShow},
		&Command{Path: "mandate revoke", Summary: "End the Lazy mode mandate of a plan",
			Help: "From then on every feature of the plan asks a person, as with profile phase-gated. Revoking only takes " +
				"autonomy away, so anyone may run it, an agent too. Approving a new plan revision under profile lazy grants " +
				"a new mandate.",
			Examples: []string{"agentready mandate revoke --reason \"I want to see each feature\"", "agentready mandate revoke --plan AR-PLAN-0001 --reason \"pausing\""},
			Who:      WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "plan", "", "the plan (default: the only plan)")
				c.StrFlag(fs, "reason", "", "why the mandate ends")
			},
			Run: runMandateRevoke},
		&Command{Path: "mandate checkpoint", Summary: "Look at what Lazy mode approved for you since your last look (human only)",
			Help: "Lists the merges into phase branches that the mandate approved since the last checkpoint, with their risk tier " +
				"and whether they were listed for you. Confirming in your own terminal records that you looked, so the " +
				"mandate may approve up to lazy.max_unseen_merges more before it waits for you again. Every merge you accept " +
				"adds to the trust its area earned: after 8 in a row (12 when the reviewers may share the builder's model " +
				"family) the area merges wider changes without a listing, never past lazy.checkpoint_tier. --turn-down " +
				"drops an area a level; the merge stays on the phase branch, so tell the agent what to change, and the " +
				"phase gate still asks you before anything reaches the protected branch.",
			Examples: []string{"agentready mandate checkpoint", "agentready mandate checkpoint --turn-down AR-FEAT-0007 --note \"the list is not sorted\""},
			Who:      WhoHuman, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "turn-down", "", "features you do not accept, separated by commas")
				c.StrFlag(fs, "note", "", "what is wrong with them, for the agent")
			},
			Run: runMandateCheckpoint},
	)
}

func runFeatureMutate(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.FeatureMutate(c.Args[0])
	if err != nil {
		return nil, err
	}
	c.Printf("%s at %s: the tests caught %d of %d planted faults (%d%%)\n", v.Feature, gitShort(v.Head), v.Caught, v.Planted, v.Score)
	for _, m := range v.Mutants {
		mark := "caught by " + m.By
		if !m.Caught {
			mark = "MISSED: no test checks this line"
		}
		c.Printf("  %s:%d %s → %s  %s\n", m.Path, m.Line, m.From, m.To, mark)
	}
	return v, nil
}

func gitShort(oid string) string {
	if len(oid) > 7 {
		return oid[:7]
	}
	return oid
}

func runMandateShow(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.Mandate(c.String("plan"))
	if err != nil {
		return nil, err
	}
	printMandate(c, v)
	return v, nil
}

func runMandateRevoke(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.RevokeMandate(c.String("plan"), c.String("reason"))
	if err != nil {
		return nil, err
	}
	printMandate(c, v)
	return v, nil
}

func printMandate(c *Ctx, v *engine.MandateView) {
	head := "Mandate of " + v.Plan + ": " + v.Status
	if v.Approval != "" {
		head += " (" + v.Approval
		if v.Revision > 0 {
			head += ", revision " + strconv.Itoa(v.Revision)
		}
		head += ")"
	}
	c.Printf("%s\n", head)
	if v.Reason != "" {
		c.Printf("  %s\n", v.Reason)
	}
	for _, l := range v.Lines {
		c.Printf("  %s\n", strings.TrimSpace(l))
	}
	var areas []string
	for a := range v.Areas {
		areas = append(areas, a)
	}
	sort.Strings(areas)
	for _, a := range areas {
		c.Printf("  trust in %s: %s (%d accepted in a row)\n", a, v.Areas[a].Level, v.Areas[a].Streak)
	}
}

func runMandateCheckpoint(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	unseen := e.State.LazyUnseen
	if len(unseen) == 0 {
		c.Printf("Nothing was approved under the mandate since your last look.\n")
		return map[string]any{"features": []string{}}, nil
	}
	var down []string
	for _, x := range strings.Split(c.String("turn-down"), ",") {
		if x = strings.TrimSpace(x); x != "" {
			down = append(down, x)
		}
	}
	what := "Mark as looked at " + strconv.Itoa(len(unseen)) + " merges the mandate approved:\n  " + strings.Join(unseen, "\n  ")
	if len(down) > 0 {
		what += "\nTurn down: " + strings.Join(down, ", ")
	}
	if err := c.HumanChannel(what); err != nil {
		return nil, err
	}
	cp, err := e.MandateCheckpoint("tty", down, c.String("note"))
	if err != nil {
		return nil, err
	}
	c.Printf("Looked at %d merges; the mandate may approve again.\n", len(cp.Seen))
	for _, a := range sortedAreaKeys(cp) {
		c.Printf("  %s: %s (%d accepted in a row)\n", a, cp.Areas[a].Level, cp.Areas[a].Streak)
	}
	return cp, nil
}

func sortedAreaKeys(cp *engine.MandateLook) []string {
	var out []string
	for k := range cp.Areas {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func runTestsSeal(c *Ctx) (any, error) {
	feature, err := c.Need("feature")
	if err != nil {
		return nil, err
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.TestsSeal(feature, c.Args, c.Bool("hidden"))
	if err != nil {
		return nil, err
	}
	removed := map[string]bool{}
	for _, p := range v.Removed {
		removed[p] = true
	}
	for _, f := range v.Files {
		kind := "visible"
		switch {
		case f.Hidden && removed[f.Path]:
			kind = "hidden: kept in the vault and taken out of the working tree"
		case f.Hidden:
			kind = "hidden"
		}
		c.Printf("sealed %s (%s)\n", f.Path, kind)
	}
	return v, nil
}

func runTestsRunSealed(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.TestsRunSealed(c.Args[0])
	if err != nil {
		return nil, err
	}
	if v.Passed {
		c.Printf("%d hidden sealed test file(s) of %s pass at %s\n", v.Hidden, v.Feature, gitShort(v.Head))
	} else {
		c.Printf("the hidden sealed tests of %s fail at %s (gate %s)\n", v.Feature, gitShort(v.Head), v.Failed)
	}
	return v, nil
}

func init() {
	Register(
		&Command{Path: "interview status", Summary: "Show the coverage map of the Lazy mode interview",
			Help: "Lists every area of the product (users and roles, data kept, personal data, money, integrations, scale, " +
				"where it runs, laws and regions, languages, look and feel, budget, what it must never do) and, for each " +
				"feature, its happy path, errors, limits, permissions, empty and first use, and examples, with how each was " +
				"settled. There is no cap on questions: the interview is done when no area is open and the last full " +
				"round of the question hunt, run after the last area was settled, found nothing new. Under profile lazy a " +
				"plan cannot be proposed before that.",
			Examples: []string{"agentready interview status", "agentready interview status --plan AR-PLAN-0001 --json"},
			Who:      WhoAny,
			Flags:    func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "plan", "", "the plan (default: the only plan)") },
			Run:      runInterviewStatus},
		&Command{Path: "interview settle", Args: "<area>", Summary: "Record how an area of the interview was settled",
			Help: "--by answer when the person answered, assumption when the person was shown the assumption and did not " +
				"object, n/a when the area does not apply; --note says what. Every assumption is listed on the plan's " +
				"approval card, so the person sees it before granting the mandate.",
			Examples: []string{"agentready interview settle money --by n/a --note \"no payments in version 1\"",
				"agentready interview settle errors --feature AR-FEAT-0002 --by answer --note \"a wrong password shows a message and keeps the email\""},
			Who: WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "plan", "", "the plan (default: the only plan)")
				c.StrFlag(fs, "feature", "", "a feature, for one of its areas")
				c.StrFlag(fs, "by", "", "answer, assumption or n/a")
				c.StrFlag(fs, "note", "", "what was settled")
			},
			Run: runInterviewSettle},
		&Command{Path: "interview round", Summary: "Record the end of a full round of the question hunt",
			Help: "After going over the whole plan again for anything unclear, record how many new questions the round found. " +
				"The interview is done only after a round that found none.",
			Examples: []string{"agentready interview round --found 4", "agentready interview round --found 0"},
			Who:      WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "plan", "", "the plan (default: the only plan)")
				c.IntFlag(fs, "found", -1, "new questions this round found")
			},
			Run: runInterviewRound},
		&Command{Path: "interview ask", Args: "<question>", Summary: "Ask the person a question instead of guessing",
			Help: "Records a question for the person, tagged with the interview area it belongs to (--topic, and --feature " +
				"for a feature's area). The question hunt asks each new question it finds this way, and an agent that meets " +
				"something unclear during the build asks here instead of guessing. Under profile lazy the run waits for the " +
				"answer; 'interview status' lists the questions.",
			Examples: []string{"agentready interview ask --topic money \"Are refunds allowed after 30 days?\"",
				"agentready interview ask --topic errors --feature AR-FEAT-0002 \"What does the user see when the code expired?\""},
			Who: WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "plan", "", "the plan (default: the only plan)")
				c.StrFlag(fs, "feature", "", "a feature, for one of its areas")
				c.StrFlag(fs, "topic", "", "the interview area the question belongs to")
			},
			Run: runInterviewAsk},
		&Command{Path: "interview answer", Args: "<n> <answer>", Summary: "Answer a question, in your own terminal",
			Help: "Records your answer to question <n> from 'interview status'. An area of the interview that was still open is " +
				"settled by the answer. Only a person answers, at their terminal.",
			Examples: []string{"agentready interview answer 3 \"No refunds after 30 days; show the policy link\"",
				"agentready interview answer 4 \"Yes, dates follow the user's locale\" --plan AR-PLAN-0001"},
			Who: WhoHuman, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "plan", "", "the plan (default: the only plan)") },
			Run:   runInterviewAnswer},
	)
}

func printInterview(c *Ctx, v *engine.InterviewView) {
	state := "done"
	if !v.Done {
		state = "not done: " + v.Why
	}
	c.Printf("Interview of %s: %s\n  %d areas settled, %d answered by the person, %d assumptions\n", v.Plan, state, v.Settled, v.Answered, len(v.Assumptions))
	for _, a := range v.Assumptions {
		c.Printf("  assumed: %s\n", a)
	}
	for _, g := range v.Gaps {
		c.Printf("  open: %s\n", g)
	}
	for _, q := range v.Questions {
		where := q.Topic
		if q.Feature != "" {
			where = q.Feature + " " + q.Topic
		}
		if q.Answer == "" {
			c.Printf("  question #%d (%s): %s\n", q.N, where, q.Text)
		} else {
			c.Printf("  answered #%d (%s): %s → %s\n", q.N, where, q.Text, q.Answer)
		}
	}
}

func runInterviewAsk(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	topic, err := c.Need("topic")
	if err != nil {
		return nil, err
	}
	if _, err := c.Arg(0, "<question>"); err != nil {
		return nil, err
	}
	q, err := e.InterviewAsk(c.String("plan"), c.String("feature"), topic, strings.Join(c.Args, " "))
	if err != nil {
		return nil, err
	}
	c.Printf("Question #%d is waiting for the person; carry on with work it does not touch.\n", q.N)
	return q, nil
}

func runInterviewAnswer(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	first, err := c.Arg(0, "<n>")
	if err != nil {
		return nil, err
	}
	if _, err := c.Arg(1, "<answer>"); err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(strings.TrimPrefix(first, "#"))
	if err != nil {
		return nil, core.M("AR-E0005", "{value}", first, "{name}", "<n>", "{reason}", "the number of a question", "{allowed}", "a number from 'agentready interview status'")
	}
	s, err := e.Interview(c.String("plan"))
	if err != nil {
		return nil, err
	}
	answer := strings.Join(c.Args[1:], " ")
	text := ""
	if n >= 1 && n <= len(s.Questions) {
		text = s.Questions[n-1].Text
	}
	if err := c.HumanChannel("Answer question #" + strconv.Itoa(n) + " (" + text + "):\n  " + answer); err != nil {
		return nil, err
	}
	q, err := e.InterviewAnswer(c.String("plan"), n, answer, "tty")
	if err != nil {
		return nil, err
	}
	c.Printf("Answered #%d.\n", q.N)
	return q, nil
}

func runInterviewStatus(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.Interview(c.String("plan"))
	if err != nil {
		return nil, err
	}
	printInterview(c, v)
	return v, nil
}

func runInterviewSettle(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.InterviewSettle(c.String("plan"), c.String("feature"), c.Args[0], c.String("by"), c.String("note"))
	if err != nil {
		return nil, err
	}
	printInterview(c, v)
	return v, nil
}

func runInterviewRound(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.InterviewRound(c.String("plan"), c.Int("found"))
	if err != nil {
		return nil, err
	}
	printInterview(c, v)
	return v, nil
}

func init() {
	Register(
		&Command{Path: "production bar", Summary: "List what a real product of this kind needs, and how each item stands",
			Help: "Lazy mode adds production requirements whether or not the person asked: no secrets in the code, pinned and " +
				"checked libraries, tests before every merge, and, depending on the project's types and what it handles, " +
				"safe sign-in, access only to what each person may see, privacy, payments that never charge twice, " +
				"backups with a restore tried, and more. Each item is met by evidence or waived by a person. Under " +
				"profile lazy the plan's last phase cannot close while one is open.",
			Examples: []string{"agentready production bar", "agentready production bar --json"},
			Who:      WhoAny, Run: runProductionBar},
		&Command{Path: "production answers", Summary: "Record what the product handles, from the interview",
			Help: "Six plain questions pick the production bar: will people sign in, does it keep personal data, does money " +
				"move through it, is it reachable from the internet, do several customers share it, can people upload " +
				"files. Every answer is required, yes or no. Changing an earlier yes to no takes items off the bar, so " +
				"only a person does it, in their own terminal.",
			Examples: []string{"agentready production answers --accounts yes --personal-data yes --payments no --public yes --multi-tenant no --uploads no",
				"agentready production answers --accounts no --personal-data no --payments no --public no --multi-tenant no --uploads no --json"},
			Who: WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				for _, k := range engine.ProductionAnswers {
					c.StrFlag(fs, strings.ReplaceAll(k, "_", "-"), "", "yes or no")
				}
			},
			Run: runProductionAnswers},
		&Command{Path: "production evidence", Args: "<item>", Summary: "Record what shows that an item of the production bar is met",
			Help:     "The note is shown to the person at the phase gate beside the item: name the test, the run or the check behind it.",
			Examples: []string{"agentready production evidence PB-AUTH --note \"auth suite in internal/auth: lockout after 5 tries, session expiry\"", "agentready production evidence PB-DOCS --note \"README steps run in CI\" --json"},
			Who:      WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "note", "", "what shows it") },
			Run:   runProductionEvidence},
		&Command{Path: "production waive", Args: "<item>", Summary: "Decide that an item of the production bar does not apply (human only)",
			Help:     "Only a person decides that a production requirement does not apply to the product, in their own terminal.",
			Examples: []string{"agentready production waive PB-PERF --reason \"an internal tool for three people\"", "agentready production waive PB-A11Y --reason \"…\""},
			Who:      WhoHuman, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "reason", "", "why it does not apply") },
			Run:   runProductionWaive},
	)
}

func printProduction(c *Ctx, v *engine.ProductionView) {
	if !v.Answered {
		c.Printf("What the product handles is not recorded yet: agentready production answers …\n")
	}
	c.Printf("Production bar (%s): %d items, %d open\n", strings.Join(v.Types, ", "), len(v.Items), v.Open)
	for _, r := range v.Items {
		line := fmt.Sprintf("  %-11s %-6s %s", r.ID, r.Status, r.Plain)
		if r.Note != "" {
			line += " (" + r.Note + ")"
		}
		c.Printf("%s\n", line)
	}
}

func runProductionBar(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v := e.Production()
	printProduction(c, v)
	return v, nil
}

func runProductionAnswers(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	answers := map[string]string{}
	for _, k := range engine.ProductionAnswers {
		answers[k] = c.String(strings.ReplaceAll(k, "_", "-"))
	}
	if no := e.ProductionNarrowing(answers); len(no) > 0 {
		if err := c.HumanChannel("Change to no what the product handles: " + strings.Join(no, ", ") +
			"\n  this takes items off the production bar"); err != nil {
			return nil, err
		}
	}
	v, err := e.ProductionSetAnswers(answers)
	if err != nil {
		return nil, err
	}
	printProduction(c, v)
	return v, nil
}

func runProductionEvidence(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.ProductionEvidence(c.Args[0], c.String("note"))
	if err != nil {
		return nil, err
	}
	printProduction(c, v)
	return v, nil
}

func runProductionWaive(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	if err := c.HumanChannel("Waive " + strings.ToUpper(c.Args[0]) + " of the production bar: " + c.String("reason")); err != nil {
		return nil, err
	}
	v, err := e.ProductionWaive(c.Args[0], c.String("reason"), "tty")
	if err != nil {
		return nil, err
	}
	printProduction(c, v)
	return v, nil
}

func init() {
	Register(
		&Command{Path: "lazy next", Summary: "Show the one next step of the Lazy mode run, and who takes it",
			Help: "Reads the plan, the state and the evidence and names the next step: the agent's (an implementer session), " +
				"a fresh reviewer session's, or yours. It covers the interview, the plan's proposal, review and approval, the " +
				"production answers, each feature's tasks, verify, review and the mandate's checks, merges into the phase " +
				"branch, your checkpoints and the phase gate. Run the step, then ask again. It reads only.",
			Examples: []string{"agentready lazy next", "agentready lazy next --plan AR-PLAN-0001 --json"},
			Who:      WhoAny,
			Flags:    func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "plan", "", "the plan (default: the only plan)") },
			Run:      runLazyNext},
	)
}

func runLazyNext(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	st, err := e.LazyNext(c.String("plan"))
	if err != nil {
		return nil, err
	}
	who := map[string]string{engine.StepAgent: "Agent", engine.StepReviewer: "Fresh reviewer session", engine.StepTester: "Fresh tester session", engine.StepPerson: "You",
		engine.StepDone: "Done"}[st.Who]
	c.Printf("%s: %s\n", who, st.What)
	if st.Command != "" {
		c.Printf("  %s\n", st.Command)
	}
	if st.Why != "" {
		c.Printf("  why: %s\n", st.Why)
	}
	return st, nil
}

func init() {
	Register(
		&Command{Path: "lazy run", Summary: "Run the Lazy mode steps with your agent tool until one needs you",
			Help: "Repeats 'lazy next': each agent or reviewer step runs in a fresh session of the tool, started with its fixed " +
				"headless command (claude -p, opencode run, codex exec -) and never with the tool's own safety switched off; " +
				"the step's instructions go on the tool's standard input, never on its command line. " +
				"The guard checks the command first, and an agent cannot start the driver. The run stops at the first step that needs you, when the plan is done, " +
				"after --max-steps, or when a step makes no progress twice in a row. --tool generic runs --command through " +
				"the shell, with the instructions on standard input too. --dry-run prints the next command without running it.",
			Examples: []string{"agentready lazy run --tool claude-code", "agentready lazy run --tool opencode --max-steps 5 --dry-run"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "plan", "", "the plan (default: the only plan)")
				c.StrFlag(fs, "tool", "", "claude-code, opencode, codex or generic")
				c.StrFlag(fs, "command", "", "with --tool generic: the command that runs one step")
				c.IntFlag(fs, "max-steps", 20, "stop after this many steps")
				c.IntFlag(fs, "step-minutes", 60, "the longest one step may run")
				c.BoolFlag(fs, "dry-run", "print the next command and run nothing")
			},
			Run: runLazyRun},
	)
}

// LazyRunResult is what lazy run did.
type LazyRunResult struct {
	Steps   []engine.LazyStep `json:"steps"`
	Stopped *engine.LazyStep  `json:"stopped_at"`
	Why     string            `json:"why"`
}

func runLazyRun(c *Ctx) (any, error) {
	tool, err := c.Need("tool")
	if err != nil {
		return nil, err
	}
	if c.agentMarker() != "" { // an agent starting the driver would start agents inside itself
		return nil, core.M("AR-E0401", "{cmd}", "lazy run")
	}
	res := &LazyRunResult{Steps: []engine.LazyStep{}}
	lastKey, lastSeq, still := "", int64(-1), 0
	for i := 0; ; i++ {
		env, err := c.EngineEnv()
		if err != nil {
			return nil, err
		}
		e, err := engine.Open(env) // a fresh read of the state after each step
		if err != nil {
			return nil, err
		}
		st, err := e.LazyNext(c.String("plan"))
		if err != nil {
			return nil, err
		}
		stop := func(why string) (any, error) {
			res.Stopped, res.Why = st, why
			c.Printf("Stopped: %s\n  next: %s", why, st.What)
			if st.Command != "" {
				c.Printf(" (%s)", st.Command)
			}
			c.Printf("\n")
			if st.IfStuck != "" && st.Who != engine.StepPerson && st.Who != engine.StepDone {
				c.Printf("  if your agent cannot: %s\n", st.IfStuck)
			}
			return res, nil
		}
		switch {
		case st.Who == engine.StepPerson:
			return stop("the next step is yours")
		case st.Who == engine.StepDone:
			return stop("the plan is done")
		case i >= c.Int("max-steps"):
			return stop("--max-steps reached")
		}
		key := st.Who + " " + st.What + " " + st.Command
		if key == lastKey && e.State.LastSeq == lastSeq {
			if still++; still >= 2 {
				return stop("the last two runs of this step changed nothing; look at what the agent reported")
			}
		} else {
			still = 0
		}
		lastKey, lastSeq = key, e.State.LastSeq
		argv, prompt, err := e.LazyToolArgv(tool, c.String("command"), st)
		if err != nil {
			return nil, err
		}
		if c.Bool("dry-run") {
			c.Printf("Next step (%s): %s\n  %s\n", st.Who, st.What, strings.Join(argv, " "))
			if st.Command != "" {
				c.Printf("  the step runs: %s\n", st.Command)
			}
			c.Printf("  the tool reads these instructions on standard input:\n%s", indent(prompt, "    "))
			res.Stopped, res.Why = st, "dry run"
			return res, nil
		}
		c.Printf("Step %d (%s): %s\n", i+1, st.Who, st.What)
		step, _ := json.Marshal(st)
		pr, rerr := platform.Run(platform.Cmd{Args: argv, Dir: e.Work.Dir, Stdin: strings.NewReader(prompt), Timeout: time.Duration(c.Int("step-minutes")) * time.Minute,
			Extra: []string{"AGENTREADY_LAZY_STEP=" + string(step), "AGENTREADY_LAZY_COMMAND=" + st.Command}, Cap: 64 * 1024})
		if rerr != nil {
			return nil, rerr
		}
		if after, err := engine.Open(env); err == nil { // count a run that changed nothing, for the rescue
			after.RecordLazyAttempt(st, after.State.LastSeq != lastSeq, pr.ExitCode, pr.TimedOut, string(pr.Stdout)+"\n"+string(pr.Stderr))
		}
		switch {
		case pr.TimedOut:
			c.Printf("  the step timed out after %d minutes\n", c.Int("step-minutes"))
		case pr.ExitCode != 0:
			c.Printf("  the tool exited %d\n", pr.ExitCode)
		}
		res.Steps = append(res.Steps, *st)
	}
}

// indent puts prefix before every line of s and ends it with a line break.
func indent(s, prefix string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = prefix + l
		}
	}
	return strings.Join(lines, "\n") + "\n"
}
