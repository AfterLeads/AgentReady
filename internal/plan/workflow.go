package plan

import (
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/state"
)

// workflowShape checks a plan against its workflow. Only what contradicts the workflow's structure is an error
// (PLC-09): more phases or features than the shape has room for, or a feature of a kind the shape excludes, so the
// workflow the approval card names is always true. A smaller workflow that would fit is a warning (PLC-10), and so
// is a plan the reviewer should look at for its size; a plan not yet approved that names no workflow is an error
// (PLC-11), because the person never names one and the card must say which the agent chose. Approved plans written
// before workflows existed keep working: for them the missing workflow is only a warning.
func workflowShape(s *items.Set, snap *state.Snapshot, p *items.Plan) []items.Diag {
	var out []items.Diag
	file := p.File
	add := func(rule, sev, msg string) {
		out = append(out, items.Diag{Rule: rule, Severity: sev, File: file, Item: p.ID, Line: p.Line("workflow"), Message: msg})
	}
	approved := snap != nil && snap.Plans[p.ID] != nil && snap.Plans[p.ID].Baseline > 0
	if p.Workflow == "" {
		msg := p.ID + " names no workflow: choose the one that fits the request ('agentready plan suggest'), then 'agentready plan workflow <id> --plan " +
			p.ID + " --reason \"…\"'; the approval card shows it"
		if approved {
			add("PLC-11", items.Warn, msg)
		} else {
			add("PLC-11", items.Error, msg)
		}
		return out
	}
	w := items.WorkflowByID(p.Workflow)
	if w == nil || w.Route {
		return out // lint reports the value
	}
	var features []*items.Feature
	for _, id := range sortedKeys(s.Features) {
		if s.Features[id].Plan == p.ID {
			features = append(features, s.Features[id])
		}
	}
	phases := len(p.Roadmap)
	switchTo := func(why string) string {
		do := "switch the workflow: 'agentready plan workflow <id> --plan " + p.ID + " --reason \"…\"'"
		if approved {
			do = "switch the workflow inside a change request: 'agentready pcr open', 'agentready plan workflow <id> --plan " + p.ID + " --reason \"…\"', then 'agentready pcr propose'"
		}
		return p.ID + " is a " + w.Name + " (" + w.ID + ") but " + why + ": " + do
	}
	if w.MaxPhases > 0 && phases > w.MaxPhases {
		add("PLC-09", items.Error, switchTo("its roadmap has "+strconv.Itoa(phases)+" phases (a "+w.Name+" has "+strconv.Itoa(w.MaxPhases)+")"))
	}
	if w.MaxFeatures > 0 && len(features) > w.MaxFeatures {
		add("PLC-09", items.Error, switchTo("it has "+strconv.Itoa(len(features))+" features (a "+w.Name+" has "+strconv.Itoa(w.MaxFeatures)+")"))
	}
	if len(w.Kinds) > 0 {
		var off []string
		for _, f := range features {
			if !contains(w.Kinds, f.Kind) {
				off = append(off, f.ID+" ("+f.Kind+")")
			}
		}
		if len(off) > 0 {
			add("PLC-09", items.Error, switchTo(strings.Join(off, ", ")+" is not of kind "+strings.Join(w.Kinds, ", ")))
		}
	}
	// Warnings: a smaller workflow fits, or the reviewer should weigh the size.
	smaller := func(to, why string) {
		add("PLC-10", items.Warn, p.ID+" is a "+w.Name+" but "+why+": "+items.WorkflowLabel(to)+" may fit better; the plan review weighs it")
	}
	switch w.ID {
	case "feature":
		if len(features) > 3 {
			smaller("release", strconv.Itoa(len(features))+" features is more than one capability in slices")
		}
	case "release":
		if len(features) == 1 {
			smaller("feature", "it has one feature")
		}
	case "product":
		if phases == 1 && len(features) <= 1 {
			smaller("feature", "it has one phase and at most one feature")
		}
		if p.Mode == "existing" {
			smaller("release", "the project has code already; a new product is built from nothing")
		}
	}
	// A fix keeps the bug fix rule in every workflow: a criterion verified by test, which reproduces the bug first.
	for _, f := range features {
		if f.Kind != "fix" {
			continue
		}
		tested := false
		for _, a := range f.Acceptance {
			if c := s.Criteria[s.Resolve(a)]; c != nil && c.Verify.Method == "test" {
				tested = true
			}
		}
		if !tested {
			add("PLC-10", items.Warn, f.ID+" is a fix with no criterion verified by test: add the criterion its first test reproduces the bug against")
		}
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
