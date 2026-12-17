package engine

import (
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/platform"
)

// GateView is a configured gate with its latest recorded result.
type GateView struct {
	ID      string   `json:"id"`
	Command string   `json:"command"`
	Tags    []string `json:"tags"`
	Result  string   `json:"result"` // pass | fail | timeout | error, or "" when it has not run
	Run     string   `json:"run,omitempty"`
	At      string   `json:"at,omitempty"`
	Summary string   `json:"summary,omitempty"`
}

// BranchView is a feature branch in flight, with the files it changes and the other branches that change them too.
type BranchView struct {
	Feature  string    `json:"feature"`
	Title    string    `json:"title"`
	Branch   string    `json:"branch"`
	Status   string    `json:"status"`
	Changed  int       `json:"changed"`
	Overlaps []Overlap `json:"overlaps"`
}

// RuleView is one rule in effect, as config.yaml sets it.
type RuleView struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// runsScanned bounds how many stored runs the overview reads to find each gate's latest result.
const runsScanned = 50

// gateViews lists the configured gates with their latest results, newest run first.
func (e *Engine) gateViews() []GateView {
	out := make([]GateView, 0, len(e.Cfg.Gates))
	index := map[string]int{}
	for _, g := range e.Cfg.Gates {
		index[g.ID] = len(out)
		tags := append([]string{}, g.Tags...)
		out = append(out, GateView{ID: g.ID, Command: g.Run, Tags: tags})
	}
	names, _ := platform.ListDir(e.V.Path("state", "runs"))
	var runs []string
	for _, n := range names {
		if strings.HasPrefix(n.Name(), "AR-RUN-") && n.IsDir() {
			runs = append(runs, n.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(runs)))
	left := len(out)
	for i := 0; i < len(runs) && i < runsScanned && left > 0; i++ {
		var r VerifyRecord
		if ok, err := e.V.ReadJSON("state/runs/"+runs[i]+"/run.json", &r); err != nil || !ok {
			continue
		}
		for _, g := range r.Gates {
			j, known := index[g.ID]
			if !known || out[j].Result != "" || g.Skipped {
				continue
			}
			out[j].Result, out[j].Run, out[j].At, out[j].Summary = g.Result, r.ID, r.Started, g.Summary
			left--
		}
	}
	return out
}

// branchViews lists the feature branches in flight. Each branch's changes are read once and compared in memory.
func (e *Engine) branchViews(titles map[string]string) []BranchView {
	ids, tips := e.inFlight()
	changed := map[string][]string{}
	for _, id := range ids {
		fs := e.State.Features[id]
		files, err := e.changedSince(e.targetOf(fs), tips[id])
		if err == nil {
			changed[id] = files
		}
	}
	out := make([]BranchView, 0, len(ids))
	for _, id := range ids {
		fs := e.State.Features[id]
		b := BranchView{Feature: id, Title: titles[id], Branch: fs.Branch, Status: fs.Status, Changed: len(changed[id]), Overlaps: []Overlap{}}
		for _, other := range ids {
			if other == id {
				continue
			}
			if both := intersect(changed[id], changed[other]); len(both) > 0 {
				b.Overlaps = append(b.Overlaps, Overlap{With: other, Branch: e.State.Features[other].Branch, Files: both})
			}
		}
		out = append(out, b)
	}
	return out
}

// ruleViews lists the rules that decide what agents may do and what waits for a person.
func (e *Engine) ruleViews() []RuleView {
	c := e.Cfg
	onOff := func(b bool) string {
		if b {
			return "on"
		}
		return "off"
	}
	list := func(v []string) string {
		if len(v) == 0 {
			return "none"
		}
		return strings.Join(v, ", ")
	}
	days := "not set"
	if c.Deps.MinReleaseDays > 0 {
		days = strconv.Itoa(c.Deps.MinReleaseDays)
	}
	return []RuleView{
		{"git.protected_branches", list(c.Git.ProtectedBranches)},
		{"git.merge.mode", c.Git.Merge.Mode},
		{"git.commit.signing", c.Git.Commit.Signing},
		{"approval.granularity", c.Approval.Granularity},
		{"approval.phase_gate", c.Approval.PhaseGate},
		{"review.model_diversity", c.Review.ModelDiversity},
		{"review.required_lenses", list(c.Review.RequiredLenses)},
		{"scope.enforcement", c.Scope.Enforcement},
		{"guard.require_mcp_pins", onOff(c.Guard.RequireMCPPins)},
		{"deps.min_release_days", days},
		{"evidence.trace_notes", onOff(c.Evidence.TraceNotes)},
	}
}
