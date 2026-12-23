package engine

import (
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/platform"
)

// Signals are what the planning agent reads in the person's words, in any language. The engine adds what it knows of
// the project and applies the catalogue's rules; the agent decides and says which workflow it chose and why.
var Signals = []string{"wrong-behaviour", "new-capability", "several", "new-product", "same-behaviour", "question",
	"changes-approved", "documents", "vague", "small"}

// SuggestView is the engine's advice on a workflow: the pick, why, the alternatives, a question that separates the
// two closest when it is not sure, and the facts it used.
type SuggestView struct {
	Pick     string   `json:"pick"`
	Name     string   `json:"name"`
	Route    bool     `json:"route"`
	Shape    string   `json:"shape"`
	Why      []string `json:"why"`
	Also     []string `json:"also"`          // other workflows that could fit, by id
	Ask      string   `json:"ask,omitempty"` // one question that separates the pick from the closest alternative
	Facts    []string `json:"facts"`
	Continue string   `json:"continue,omitempty"` // a plan still in planning that the words may be about
	Next     string   `json:"next"`
	Signals  []string `json:"signals"`
}

// projectHasCode reports whether the project holds anything beyond the repository's own and the agent tools' files.
func projectHasCode(root string) bool {
	entries, err := platform.ListDir(root)
	if err != nil {
		return false
	}
	for _, e := range entries {
		n := e.Name()
		low := strings.ToLower(n)
		switch {
		case strings.HasPrefix(n, "."), n == brand.VaultDir, low == "agents.md", low == "claude.md",
			strings.HasPrefix(low, "readme"), strings.HasPrefix(low, "license"), strings.HasPrefix(low, "licence"):
			continue
		}
		return true
	}
	return false
}

// planDocuments lists plan documents written with other tools that 'adopt import' reads.
func planDocuments(root string) []string {
	var out []string
	if platform.Exists(root + "/openspec") {
		out = append(out, "openspec/")
	}
	if entries, err := platform.ListDir(root + "/specs"); err == nil {
		for _, e := range entries {
			if e.IsDir() && platform.Exists(root+"/specs/"+e.Name()+"/spec.md") {
				out = append(out, "specs/"+e.Name()+"/spec.md")
			}
		}
	}
	if len(out) > 5 {
		out = append(out[:5], "…")
	}
	return out
}

// SuggestWorkflow advises the workflow for a request. It reads only: the agent passes the signals it read in the
// person's words, the engine adds the project's facts and applies the rules in their order; the first that matches
// wins. When the words leave two workflows close, it says the question that separates them.
func (e *Engine) SuggestWorkflow(words string, signals []string) (*SuggestView, error) {
	for _, sg := range signals {
		if !oneOf(sg, Signals) {
			return nil, badValue(sg, "signal", Signals)
		}
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	has := func(x string) bool { return oneOf(x, signals) }
	v := &SuggestView{Why: []string{}, Also: []string{}, Facts: []string{}, Signals: append([]string{}, signals...)}
	sort.Strings(v.Signals)

	root := e.Repo.Dir
	code := projectHasCode(root)
	var approved, planning []string
	for _, id := range sortedKeys(s.Plans) {
		ps := e.State.Plans[id]
		switch {
		case ps != nil && ps.Baseline > 0 && ps.Status != "completed" && ps.Status != "cancelled" && ps.Status != "superseded":
			approved = append(approved, id)
		case ps == nil || ps.Baseline == 0:
			planning = append(planning, id)
		}
	}
	docs := planDocuments(root)
	if code {
		v.Facts = append(v.Facts, "the project has code")
	} else {
		v.Facts = append(v.Facts, "the project has no code yet")
	}
	if len(approved) > 0 {
		v.Facts = append(v.Facts, "approved plans: "+strings.Join(approved, ", "))
	}
	if len(planning) > 0 {
		v.Facts = append(v.Facts, "plans not yet approved: "+strings.Join(planning, ", "))
		pv := e.stageView(planning[0])
		v.Continue = planning[0] + " is still being planned"
		if pv.Next != "" && len(pv.Completed) > 0 {
			v.Continue += " (next stage: " + pv.Next + ")"
		}
		v.Continue += ": if the words are about it, continue it instead of starting a new plan"
	}
	if len(docs) > 0 {
		v.Facts = append(v.Facts, "plan documents from other tools: "+strings.Join(docs, ", "))
	}

	pick := func(id string, why ...string) {
		if v.Pick == "" {
			v.Pick = id
			v.Why = append(v.Why, why...)
		} else if id != v.Pick && !oneOf(id, v.Also) {
			v.Also = append(v.Also, id)
		}
	}
	// The rules, in order. A later rule that also matches becomes an alternative.
	if has("vague") {
		pick("clarify", "the words name no goal a test could decide")
	}
	if has("question") {
		pick("investigate", "the person asks a question, or the build depends on an answer nobody has yet")
	}
	if has("changes-approved") {
		if len(approved) > 0 {
			pick("change", "the words change what an approved plan holds")
		} else {
			v.Why = append(v.Why, "no plan is approved yet, so nothing needs a change request")
		}
	}
	if has("documents") || (len(docs) > 0 && len(signals) == 0) {
		pick("adopt", "plan documents written elsewhere exist; import them first")
	}
	switch {
	case has("same-behaviour") && (has("new-capability") || has("wrong-behaviour")):
		pick("release", "it mixes keeping behaviour with changing it: several features in one plan")
	case has("same-behaviour"):
		pick("refactor", "what users see must not change")
	}
	if has("new-product") {
		if !code && len(approved) == 0 {
			pick("product", "a new product in an empty project")
		} else {
			pick("release", "a large build next to existing code; a separate product belongs in its own folder")
			v.Ask = "Should this live inside this project, or be a separate product in its own folder?"
		}
	}
	switch {
	case has("several"), has("wrong-behaviour") && has("new-capability"):
		pick("release", "several things delivered together")
	case has("new-capability") && has("small"):
		pick("quick", "a small, clear addition")
	case has("new-capability"):
		if !code && len(approved) == 0 {
			pick("product", "the first capability of a project with no code also sets up the repository")
		} else {
			pick("feature", "one new capability in an existing product")
		}
	case has("wrong-behaviour"):
		pick("bugfix", "something behaves wrongly and a test can show it")
		if has("small") {
			pick("quick", "")
		}
	case has("small"):
		pick("quick", "a small, clear change with nothing to reproduce")
	}
	if v.Pick == "" { // nothing read: lean one size heavier, never to a new product in an existing project
		if !code && len(approved) == 0 {
			pick("product", "an empty project: a new product starts with setting it up")
		} else {
			pick("feature", "no clear signal: one feature is the safe middle; check the size again after exploring the code")
			v.Also = append(v.Also, "quick", "bugfix", "release")
			v.Ask = "Is this one new capability, a fix of something that behaves wrongly, or several things together?"
		}
	}
	if v.Ask == "" && len(v.Also) > 0 {
		v.Ask = separating(v.Pick, v.Also[0])
	}
	w := items.WorkflowByID(v.Pick)
	v.Name, v.Route, v.Shape = w.Name, w.Route, w.Shape
	title := strings.TrimSpace(words)
	if len([]rune(title)) > 60 {
		title = string([]rune(title)[:60]) + "…"
	}
	if title == "" {
		title = "…"
	}
	switch v.Pick {
	case "change":
		v.Next = "agentready pcr open --plan " + approved[0] + " --reason \"…\""
	case "adopt":
		v.Next = "agentready adopt import <file>"
	case "investigate":
		v.Next = "write analysis/research.md with sources, then agentready new adr --title \"…\""
	case "clarify":
		v.Next = "ask the person one question with three or four concrete options"
	default:
		v.Next = "agentready new plan --title " + strconv.Quote(title) + " --workflow " + v.Pick + " --reason \"…\""
	}
	return v, nil
}

// separating is the question that tells two workflows apart, put to the person in their words.
func separating(a, b string) string {
	pair := []string{a, b}
	sort.Strings(pair)
	switch strings.Join(pair, "+") {
	case "bugfix+quick":
		return "Is something behaving wrongly that a test can show, or is it a small change of wording or settings?"
	case "bugfix+feature", "bugfix+release":
		return "Is the main point fixing what behaves wrongly, or adding something new?"
	case "feature+release":
		return "Is this one capability, or several that could each ship on their own?"
	case "feature+quick":
		return "Is this a small change in one spot, or a capability with its own screens or rules?"
	case "feature+refactor", "refactor+release":
		return "Should users see anything new, or must everything they see stay the same?"
	case "adopt+product", "adopt+feature", "adopt+release":
		return "Should I import your existing plan documents, or plan from your words?"
	}
	return ""
}

// SetWorkflow records or switches a plan's workflow and the reason the approval card shows. Before approval it is an
// edit of the plan's files like any other; once the plan is approved, only inside an open change request, because
// the approval sealed it.
func (e *Engine) SetWorkflow(planID, workflow, reason string) (*items.Plan, error) {
	if err := checkWorkflow(workflow, reason); err != nil {
		return nil, err
	}
	var out *items.Plan
	err := e.Mutate("plan workflow", func(t *Tx) error {
		s, err := e.LoadItems()
		if err != nil {
			return err
		}
		p, err := e.findPlan(s, planID)
		if err != nil {
			return err
		}
		if ps := e.State.Plans[p.ID]; ps != nil && ps.Baseline > 0 && e.openChange(p.ID) == nil {
			return core.M("AR-E0716", "{plan}", p.ID)
		}
		from := p.Workflow
		if err := e.editPlan(p, func(b []byte) ([]byte, error) { return items.SetWorkflow(b, workflow, strings.TrimSpace(reason)) }); err != nil {
			return err
		}
		if err := t.Emit(eventlog.Event{Type: "plan.workflow", Subject: map[string]string{"plan": p.ID},
			Data: map[string]any{"workflow": workflow, "from": from, "reason": strings.TrimSpace(reason)}}); err != nil {
			return err
		}
		t.Commit("plan " + p.ID + " workflow " + workflow)
		p.Workflow, p.WorkflowReason = workflow, strings.TrimSpace(reason)
		out = p
		return nil
	})
	return out, err
}

// checkWorkflow refuses a route, an unknown workflow or a reason the card cannot show.
func checkWorkflow(workflow, reason string) error {
	w := items.WorkflowByID(workflow)
	if w == nil {
		return badValue(workflow, "workflow", items.PlanWorkflows())
	}
	if w.Route {
		return core.M("AR-E0715", "{workflow}", w.Name+" ("+w.ID+")", "{why}", "it is a route: "+w.When, "{do}", w.Shape)
	}
	r := strings.TrimSpace(reason)
	if r == "" || strings.ContainsAny(r, "\r\n") || len([]rune(r)) > items.MaxWorkflowReason {
		return core.M("AR-E0717", "{max}", strconv.Itoa(items.MaxWorkflowReason))
	}
	return nil
}

// anyApprovedPlan reports whether some plan has an approved baseline.
func (e *Engine) anyApprovedPlan() bool {
	for _, ps := range e.State.Plans {
		if ps != nil && ps.Baseline > 0 {
			return true
		}
	}
	return false
}
