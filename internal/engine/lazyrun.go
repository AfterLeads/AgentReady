package engine

import (
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/guard"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/lazy"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/review"
)

// Who does a Lazy mode step.
const (
	StepAgent    = "agent"    // the implementer session
	StepReviewer = "reviewer" // a fresh reviewer session that never saw the implementer's work
	StepTester   = "tester"   // a fresh tester session: writes and seals acceptance tests from the specification
	StepPerson   = "person"   // the person, at their own terminal
	StepDone     = "done"
)

// agentStep reports whether a step is done by an agent session (the implementer, a reviewer or a tester).
func agentStep(who string) bool { return who == StepAgent || who == StepReviewer || who == StepTester }

// LazyStep is the next step of a Lazy mode run: who does it, what, the command, and why it comes now.
type LazyStep struct {
	Who     string `json:"who"`
	What    string `json:"what"`
	Command string `json:"command,omitempty"`
	Why     string `json:"why,omitempty"`
	Plan    string `json:"plan,omitempty"`
	Feature string `json:"feature,omitempty"`
	Task    string `json:"task,omitempty"`
	Hint    string `json:"hint,omitempty"` // the person's hint for this step, after a rescue
	// IfStuck is what the person can do when the agent cannot finish the step, shown when the driver stops on it.
	IfStuck string `json:"if_stuck,omitempty"`
}

// LazyNext decides the one next step of a Lazy mode run from the state, the plan and the evidence. It reads only. A
// driver, or a person, repeats it: run the step, then ask again. Steps for the person are the only ones that need
// them; everything else is the agent's or a fresh reviewer's.
func (e *Engine) LazyNext(planID string) (*LazyStep, error) {
	st, err := e.lazyNext(planID)
	if err != nil || !agentStep(st.Who) {
		return st, err
	}
	k := LazyKey(st)
	if a := e.lazyAttempts()[k]; a != nil && a.Count >= RescueAfter {
		return &LazyStep{Who: StepPerson, Plan: st.Plan, Feature: st.Feature, Task: st.Task, What: "help the agent: it is stuck on " + st.What,
			Command: "agentready lazy rescue", Why: itoa(a.Count) + " runs of this step changed nothing"}, nil
	}
	if h := e.State.LazyRescue; h != nil && h.Step == k {
		st.Hint = h.Hint
	}
	return st, nil
}

// lazyNext is LazyNext before the rescue: the step the state and the evidence call for.
func (e *Engine) lazyNext(planID string) (*LazyStep, error) {
	if e.State.Stop != nil {
		return &LazyStep{Who: StepPerson, What: "look at why work stopped, then clear the stop", Command: "agentready stop --clear",
			Why: e.State.Stop.Reason}, nil
	}
	if e.Cfg.Profile != "lazy" {
		return &LazyStep{Who: StepPerson, What: "switch Lazy mode on", Command: "agentready lazy on",
			Why: "profile is " + e.Cfg.Profile}, nil
	}
	if gaps := e.Cfg.LazyGaps(); len(gaps) > 0 {
		return &LazyStep{Who: StepPerson, What: "switch Lazy mode on fully", Command: "agentready lazy on",
			Why: "it is only half on: " + strings.Join(gaps, "; ")}, nil
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	if planID == "" && len(s.Plans) == 0 { // a new product starts with the person describing it
		return &LazyStep{Who: StepPerson, What: "describe what you want to your agent in your own words: open it in this folder and run its plan command; it chooses how to plan it, and the interview comes first",
			Command: "/agentready-plan", Why: "the project has no plan yet"}, nil
	}
	p, err := e.findPlan(s, planID)
	if err != nil {
		return nil, err
	}
	st := &LazyStep{Plan: p.ID}
	step := func(who, what, cmd, why string) (*LazyStep, error) {
		st.Who, st.What, st.Command, st.Why = who, what, cmd, why
		return st, nil
	}
	ps := e.State.Plans[p.ID]
	if ps == nil || ps.Baseline == 0 {
		return e.lazyPlanStep(s, p, st)
	}
	// Without a mandate (revoked, lapsed, or never granted) the run goes on and every merge asks the person, as under
	// phase-gated: the feature's verdict is human and its step asks for their approval.
	mv, err := e.Mandate(p.ID)
	if err != nil {
		return nil, err
	}
	if iv := e.interviewOf(s, p.ID); iv.Open > 0 { // a question from the build: the agent asked instead of guessing
		return step(StepPerson, "answer the open questions", "agentready interview answer <n> \"…\"", iv.Why)
	}
	if bar := e.Production(); !bar.Answered {
		return step(StepPerson, lazyAnswersWhat, lazyAnswersCommand, "the production bar depends on the answers")
	}
	if n := len(e.State.LazyUnseen); mv.Status == MandateActive && n >= mv.Holds.MaxUnseenMerges {
		return step(StepPerson, "look at the merges approved for you", "agentready mandate checkpoint",
			itoa(n)+" merges since your last look; the mandate waits for you")
	}
	for _, ph := range p.Roadmap {
		if next, done, err := e.lazyPhaseStep(s, p, ph.Phase, st); err != nil || !done {
			return next, err
		}
	}
	return step(StepDone, "every phase of "+p.ID+" is closed", "agentready release tag <version>", "the plan is complete; tag a release when you want one")
}

// The six production questions are the person's: an agent session the driver starts has no one to ask, and an
// answer it guessed could take items off the production bar.
const (
	lazyAnswersWhat    = "say what the product handles: answer the six production questions in your own terminal, or to your agent in its plan command (/agentready-plan)"
	lazyAnswersCommand = "agentready production answers --accounts yes|no --personal-data yes|no --payments yes|no --public yes|no --multi-tenant yes|no --uploads yes|no"
)

// lazyPlanStep is the next step before the plan has an approved baseline.
func (e *Engine) lazyPlanStep(s *items.Set, p *items.Plan, st *LazyStep) (*LazyStep, error) {
	step := func(who, what, cmd, why string) (*LazyStep, error) {
		st.Who, st.What, st.Command, st.Why = who, what, cmd, why
		return st, nil
	}
	if iv := e.interviewOf(s, p.ID); !iv.Done {
		switch {
		case iv.Open > 0:
			return step(StepPerson, "answer the open questions", "agentready interview answer <n> \"…\"", iv.Why)
		case len(iv.Gaps) > 0: // the interview is a conversation: it runs in the agent tool with the person there
			return step(StepPerson, "answer the interview in your agent tool: run its plan command; it asks about each open area", "/agentready-plan", iv.Why)
		}
		return step(StepReviewer, "hunt for questions nobody asked: read the plan and every settled area afresh, ask each new one with 'agentready interview ask', then record the round",
			"agentready interview round --found <n>", iv.Why)
	}
	ps := e.State.Plans[p.ID]
	if bar := e.Production(); !bar.Answered && (ps == nil || ps.Proposed == 0) {
		return step(StepPerson, lazyAnswersWhat, lazyAnswersCommand, "the production bar on the plan card depends on the answers")
	}
	if ps == nil || ps.Proposed == 0 {
		return step(StepAgent, "propose the plan", "agentready plan propose "+p.ID+" --reason \"first complete plan\"", "the interview is done")
	}
	var last string
	for _, rv := range e.reviewsOf("plan", p.ID) {
		if rv.Status != "stale" && rv.Revision == ps.Proposed {
			last = rv.Status + " " + rv.Verdict
		}
	}
	switch {
	case last == "":
		return step(StepAgent, "ask for the plan review", "agentready review request --plan "+p.ID, "every plan revision is reviewed before approval")
	case strings.HasPrefix(last, "submitted pass"):
	case strings.HasPrefix(last, "submitted"):
		return step(StepAgent, "revise the plan from the review's findings, then propose again", "agentready review show "+p.ID, "the plan review did not pass")
	default:
		return step(StepReviewer, "review the plan in a fresh reviewer session: start the session with the role reviewer first, on its own",
			"agentready review start "+e.openReview(review.KindPlan, p.ID), "the plan review is "+last)
	}
	for _, id := range sortedKeys(e.State.Approvals) {
		if a := e.State.Approvals[id]; a.Kind == "plan-revision" && a.Plan == p.ID && a.Revision == ps.Proposed && a.Status == "pending" {
			return step(StepPerson, "read the plan card, with the mandate it grants, and approve it", "agentready approve "+id,
				"approving the plan is what lets the engine approve routine work for you")
		}
	}
	return step(StepAgent, "ask for the plan approval", "agentready approval request --plan "+p.ID, "the plan review passed")
}

// lazyPhaseStep is the next step inside one phase; done is true when the phase is closed and the run moves on.
func (e *Engine) lazyPhaseStep(s *items.Set, p *items.Plan, phase string, st *LazyStep) (*LazyStep, bool, error) {
	if ph := e.State.Phases[phase]; ph != nil && ph.Status == "closed" {
		return nil, true, nil
	}
	step := func(who, what, cmd, why string) (*LazyStep, bool, error) {
		st.Who, st.What, st.Command, st.Why = who, what, cmd, why
		return st, false, nil
	}
	var features []string
	for _, id := range sortedKeys(s.Features) {
		if s.Features[id].Phase == phase {
			features = append(features, id)
		}
	}
	next, err := e.Next(0)
	if err != nil {
		return nil, false, err
	}
	for _, fid := range features {
		fs := e.State.Features[fid]
		st.Feature = fid
		if fs == nil || fs.Branch == "" {
			continue
		}
		if fs.Status == "integrated" {
			continue
		}
		v, err := e.FeatureStatus(fid)
		if err != nil {
			return nil, false, err
		}
		pre := map[string]Prerequisite{}
		for _, x := range v.Prerequisites {
			pre[x.ID] = x
		}
		switch {
		case !pre["F1"].Pass:
			for _, u := range next.Ready {
				if u.Feature == fid {
					st.Task = u.Task
					return step(StepAgent, "work on "+u.Task+" ("+u.Title+") in a fresh session", "agentready task start "+u.Task, "the next ready task of "+fid)
				}
			}
			for _, u := range next.InProgress {
				if u.Feature == fid {
					st.Task = u.Task
					return step(StepAgent, "finish "+u.Task+" ("+u.Title+")", "agentready task done "+u.Task, "the task is in progress")
				}
			}
			return step(StepAgent, "unblock the tasks of "+fid, "agentready next", strings.Join(pre["F1"].Detail, "; "))
		case !pre["F2"].Pass:
			return step(StepAgent, "verify the feature", "agentready feature verify "+fid, strings.Join(pre["F2"].Detail, "; "))
		case !pre["F5"].Pass:
			return step(StepPerson, "decide the open escalation or request", pre["F5"].Command, strings.Join(pre["F5"].Detail, "; "))
		case !pre["F3"].Pass:
			cmd := "agentready review request " + fid
			if strings.Contains(strings.Join(pre["F3"].Detail, " "), "requested") || strings.Contains(strings.Join(pre["F3"].Detail, " "), "started") {
				return step(StepReviewer, "review the feature in a fresh reviewer session: start the session with the role reviewer first, on its own",
					"agentready review start "+e.openReview(review.KindFeature, fid), strings.Join(pre["F3"].Detail, "; "))
			}
			return step(StepAgent, "ask for the review, or fix its findings first", cmd, strings.Join(pre["F3"].Detail, "; "))
		}
		if l := v.Lazy; l != nil {
			why := strings.Join(l.Why, "; ")
			switch {
			case l.Decision == string(lazy.Auto), l.Decision == string(lazy.Checkpoint):
				return step(StepAgent, "merge "+fid+" into the phase branch (the mandate approved it, "+l.Tier+")", "agentready merge "+fid, why)
			case l.Decision != string(lazy.NotReady) && pre["F4"].Pass: // the person approved what the mandate left to them
				return step(StepAgent, "merge "+fid+" into the phase branch (the person approved it)", "agentready merge "+fid, strings.Join(pre["F4"].Detail, "; "))
			}
			switch l.Decision {
			case string(lazy.Stop):
				return step(StepPerson, "look at "+fid+": the mandate stopped it; if the change is right, approve the merge yourself ('agentready approval request --feature "+
					fid+"', then 'agentready approve <id>'), otherwise tell your agent what to put back", "agentready feature status "+fid, why)
			case string(lazy.NotReady):
				return step(StepAgent, "make "+fid+" ready", "agentready feature status "+fid, why)
			}
			switch {
			case strings.Contains(why, "feature mutate"):
				return step(StepAgent, "run the planted fault check", "agentready feature mutate "+fid, why)
			case strings.Contains(why, "hidden sealed tests fail at head"):
				// The tester's hidden tests judge the product; the implementer sees the failures, never the tests.
				st, _, err := step(StepAgent, "fix "+fid+" so the hidden acceptance tests pass: run them to see which fail and why, change the product (never a test), commit, and run them again",
					"agentready tests run-sealed "+fid, why)
				if st != nil {
					st.IfStuck = "a hidden test may be wrong rather than the product: start a fresh tester session to look at it and seal it again ('agentready tests seal --feature " +
						fid + " --hidden <path>'), or seal it again yourself"
				}
				return st, false, err
			case strings.Contains(why, "tests run-sealed"):
				return step(StepAgent, "run the hidden sealed tests", "agentready tests run-sealed "+fid, why)
			case strings.Contains(why, "no sealed acceptance tests"):
				// One model writes and reviews here, so a fresh tester writes acceptance tests from the criteria that
				// the implementer never sees, and seals the feature's own tests it has read: a later change that
				// weakens them, or a product that fails the hidden ones, stops the mandate.
				cmd := "agentready tests seal --feature " + fid + " --hidden <your new test files>"
				if len(l.Tests) > 0 {
					cmd = "agentready tests seal --feature " + fid + " " + strings.Join(l.Tests, " ") + "; then " + cmd
				}
				return step(StepTester, "write and seal acceptance tests for "+fid+" in a fresh tester session: start the session with the role tester first, on its own; seal the feature's tests that prove its criteria, then write one test per criterion from the specification in new test files and seal them hidden",
					cmd, why)
			case lazy.WantsReviewer(l.Why):
				return step(StepAgent, "ask for a second opinion from another fresh reviewer session", "agentready review request "+fid, why)
			}
			for _, id := range sortedKeys(e.State.Approvals) {
				if a := e.State.Approvals[id]; a.Kind == "merge" && a.Feature == fid && a.Status == "pending" {
					return step(StepPerson, "read the card of "+fid+" and decide", "agentready approve "+id, why)
				}
			}
			return step(StepAgent, "ask the person to approve "+fid, "agentready approval request --feature "+fid, why)
		}
		if f4 := pre["F4"]; !f4.Pass { // Lazy mode does not decide here (approval.channels lacks mandate): the person does
			why := strings.Join(f4.Detail, "; ")
			for _, id := range sortedKeys(e.State.Approvals) {
				if a := e.State.Approvals[id]; a.Kind == "merge" && a.Feature == fid && a.Status == "pending" {
					return step(StepPerson, "read the card of "+fid+" and decide", "agentready approve "+id, why)
				}
			}
			return step(StepAgent, "ask the person to approve "+fid, "agentready approval request --feature "+fid, why)
		}
		return step(StepAgent, "merge "+fid, "agentready merge "+fid, "")
	}
	st.Feature = ""
	for _, u := range next.Ready {
		if s.Features[s.Resolve(u.Feature)] != nil && s.Features[s.Resolve(u.Feature)].Phase == phase {
			st.Feature, st.Task = u.Feature, u.Task
			if fs := e.State.Features[u.Feature]; fs == nil || fs.Branch == "" {
				return step(StepAgent, "start "+u.Feature, "agentready feature start "+u.Feature, "its first task is ready")
			}
		}
	}
	d, err := e.phaseDoD(s, phase)
	if err != nil {
		return nil, false, err
	}
	switch {
	case !d.Ready:
		for _, c := range d.Conditions[:4] {
			if !c.Pass {
				if strings.Contains(c.Command, "config.yaml") { // the settings are the person's: an agent cannot change them
					return step(StepPerson, "meet "+c.ID+": "+c.Text+" ("+c.Command+")", "agentready ui", strings.Join(c.Detail, "; "))
				}
				cmd := c.Command
				if c.ID == "P2" && d.Target != "" { // the phase profile runs on the phase branch, with nothing uncommitted
					cmd = "git switch " + strings.TrimPrefix(d.Target, "refs/heads/") + " && agentready verify --profile " + d.Profile
				}
				if c.ID == "P3" && cmd == "agentready production bar" {
					// What a real product of this kind needs: the agent shows each item or does the work that meets it;
					// an item it cannot meet is the person's to waive, or to give a task to.
					var open []string
					for _, x := range c.Detail {
						if f := strings.Fields(strings.TrimPrefix(x, "production bar ")); strings.HasPrefix(x, "production bar PB-") && len(f) > 0 {
							open = append(open, strings.TrimSuffix(f[0], ":"))
						}
					}
					st, _, err := step(StepAgent, "meet the production bar: for each open item, show what meets it with 'agentready production evidence <item> --note …', or do the small work that meets it within the plan's scope; say which items you cannot meet",
						cmd, strings.Join(c.Detail, "; "))
					if st != nil && len(open) > 0 {
						st.IfStuck = "decide " + strings.Join(open, ", ") + " yourself: 'agentready production waive " + open[0] +
							" --reason \"<why it does not apply>\"' if it does not apply to this product, or ask your agent to add a task that meets it ('/agentready-plan')"
					}
					return st, false, err
				}
				return step(StepAgent, "meet "+c.ID+": "+c.Text, cmd, strings.Join(c.Detail, "; "))
			}
		}
	case d.Approval == "" && d.Gate != "auto":
		for _, id := range sortedKeys(e.State.Approvals) {
			if a := e.State.Approvals[id]; a.Kind == "phase-gate" && a.Subject == phase && a.Status == "pending" {
				return step(StepPerson, "read the phase card and approve the phase", "agentready approve "+id,
					"the phase gate is your checkpoint before anything reaches the protected branch")
			}
		}
		return step(StepAgent, "ask for the phase gate", "agentready phase close "+phase, "every condition of the phase holds")
	}
	return step(StepAgent, "close the phase", "agentready phase close "+phase, "the phase gate is approved")
}

// LazyTools are the agent tools the driver can run, each with its fixed headless command. None of them starts the
// tool with its own safety switched off, and the guard checks the composed command before it runs. Each one reads
// the step's instructions from standard input (codex exec reads them there when its prompt is "-"), so the
// instructions are never part of the command line: on Windows an npm-installed tool is a .cmd file that cmd.exe
// runs, and cmd.exe would cut an argument at its first line break and read characters such as & and | in it.
var LazyTools = map[string][]string{
	"claude-code": {"claude", "-p"},
	"opencode":    {"opencode", "run"},
	"codex":       {"codex", "exec", "-"},
}

// lazyRoleArgs pick the tool's own agent for a step where the tool tells the guard which agent makes each call:
// OpenCode and Claude Code name the agent in every call, so a reviewer or tester step runs as that agent, or the
// guard sees the implementer.
var lazyRoleArgs = map[string]map[string][]string{
	"opencode":    {StepReviewer: {"--agent", "agentready-reviewer"}, StepTester: {"--agent", "agentready-tester"}},
	"claude-code": {StepReviewer: {"--agent", "agentready-reviewer"}, StepTester: {"--agent", "agentready-tester"}},
}

// openReview is the identifier of the newest review of a subject that is requested or started, or "<review>".
func (e *Engine) openReview(kind, subject string) string {
	id := "<review>"
	for _, rv := range e.reviewsOf(kind, subject) {
		if rv.Status == "requested" || rv.Status == "started" {
			id = rv.ID
		}
	}
	return id
}

// LazyPrompt is what the driver tells a fresh agent session for one step.
func LazyPrompt(st *LazyStep) string {
	role := "implementer"
	switch st.Who {
	case StepReviewer:
		role = "reviewer"
	case StepTester:
		role = "tester"
	}
	var b strings.Builder
	b.WriteString("You work on this project with AgentReady in Lazy mode. Start an AgentReady session with the role " + role +
		", read AGENTREADY.md and memory/INDEX.md in the vault, and do exactly this one step, then end the session:\n\n")
	b.WriteString("Step: " + st.What + "\n")
	if st.Command != "" {
		b.WriteString("Command: " + st.Command + "\n")
	}
	if st.Why != "" {
		b.WriteString("Why now: " + st.Why + "\n")
	}
	if st.Hint != "" {
		b.WriteString("Earlier tries of this step changed nothing. The person's hint: " + st.Hint + "\n")
	}
	b.WriteString("\nWhen something needs the person, stop and say what; never try to approve anything yourself.\n")
	return b.String()
}

// LazyToolArgv is the command line that runs one step with a tool, and the step's instructions, which go on the
// tool's standard input for every tool. generic runs command through the shell. The command line holds only fixed
// words, never text from the plan or the person. The guard decides the line first, as it would for an agent's own
// command.
func (e *Engine) LazyToolArgv(tool, command string, st *LazyStep) ([]string, string, error) {
	prompt := LazyPrompt(st)
	var argv []string
	switch {
	case tool == "generic":
		if strings.TrimSpace(command) == "" {
			return nil, "", core.M("AR-E0002", "{arg}", "--command", "{cmd}", "lazy run")
		}
		argv = platform.ShellArgs(command)
	case LazyTools[tool] != nil:
		argv = append(append([]string{}, LazyTools[tool]...), lazyRoleArgs[tool][st.Who]...)
	default:
		return nil, "", core.M("AR-E0005", "{value}", tool, "{name}", "--tool", "{reason}", "the driver runs only tools with a fixed headless command",
			"{allowed}", "claude-code, opencode, codex, generic")
	}
	line := command // the prompt is data for the tool, not part of the command line the guard reads
	if tool != "generic" {
		line = strings.Join(LazyTools[tool], " ")
	}
	if g, err := Guard(); err == nil {
		ctx := e.GuardContext()
		if d := g.Decide(&ctx, guard.Call{Kind: guard.KindShell, Command: line, Dialect: defaultDialect(), Cwd: e.Work.Dir}); d.Decision == guard.Deny {
			return nil, "", core.M("AR-E0005", "{value}", firstLine(line), "{name}", "the tool command", "{reason}", "the guard denies it: "+d.Rule,
				"{allowed}", "a tool command that keeps the tool's own safety on")
		}
	}
	return argv, prompt, nil
}
