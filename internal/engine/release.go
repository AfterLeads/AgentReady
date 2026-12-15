package engine

import (
	"regexp"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/trace"
)

// ReleaseDoD is the release-level Definition of Done: every must requirement verified (R1),
// a trace without gaps (R2), every phase closed (R3), the release checklist of the operations specification ticked
// (R4) and no open blocker finding or escalation (R5).
type ReleaseDoD struct {
	Ready      bool             `json:"ready"`
	Conditions []PhaseCondition `json:"conditions"`
	Checklist  []ReleaseItem    `json:"checklist"`
}

// ReleaseItem is one line of a release checklist.
type ReleaseItem struct {
	Spec string `json:"spec"`
	Text string `json:"text"`
	Done bool   `json:"done"`
}

// checklistRE matches a Markdown task-list line: "- [ ] text" or "- [x] text".
var checklistRE = regexp.MustCompile(`^\s*[-*]\s+\[([ xX])\]\s+(.+?)\s*$`)

// ReleaseChecklistSection is the section of an operations specification that holds the release checklist.
const ReleaseChecklistSection = "Build and release"

// ReleaseStatus evaluates the release Definition of Done from the items, the evidence and the state. It reads only.
func (e *Engine) ReleaseStatus() (*ReleaseDoD, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	res := trace.Build(s, e.State)
	d := &ReleaseDoD{Conditions: []PhaseCondition{}, Checklist: []ReleaseItem{}}

	r1 := PhaseCondition{ID: "R1", Text: "every must requirement is verified", Pass: true, Detail: []string{}}
	status := map[string]string{}
	for _, rs := range res.Requirements {
		status[rs.Requirement] = rs.Status
	}
	for _, id := range sortedKeys(s.Requirements) {
		r := s.Requirements[id]
		if r.Priority != "must" || r.Status == "deprecated" {
			continue
		}
		if st := status[id]; st != "verified" {
			r1.Pass = false
			if st == "" {
				st = "not traced"
			}
			r1.Detail = append(r1.Detail, id+" is "+st)
		}
	}
	if !r1.Pass {
		r1.Command = "agentready trace"
	}

	r2 := PhaseCondition{ID: "R2", Text: "the trace has no gap", Pass: len(res.Gaps) == 0, Detail: []string{}}
	for _, g := range res.Gaps {
		r2.Detail = append(r2.Detail, g.Message)
	}
	if !r2.Pass {
		r2.Command = "agentready trace"
	}

	r3 := PhaseCondition{ID: "R3", Text: "every phase is closed", Pass: true, Detail: []string{}}
	phases := 0
	for _, pid := range sortedKeys(s.Plans) {
		for _, ph := range s.Plans[pid].Roadmap {
			phases++
			pd, err := e.phaseDoD(s, ph.Phase)
			if err != nil {
				return nil, err
			}
			if pd.Status != "closed" {
				if r3.Pass {
					r3.Command = "agentready report dod --phase " + pd.Phase
				}
				r3.Pass = false
				r3.Detail = append(r3.Detail, pd.Phase+" is "+pd.Status)
			}
		}
	}
	if phases == 0 {
		r3.Pass = false
		r3.Detail = append(r3.Detail, "no plan has a phase")
		r3.Command = "agentready new phase --title \"First release\""
	}

	r4 := PhaseCondition{ID: "R4", Text: "the release checklist of the operations specification is ticked", Pass: true, Detail: []string{}}
	ops := 0
	for _, id := range sortedKeys(s.Specs) {
		sp := s.Specs[id]
		if sp.Type != "operations" || sp.Status == "deprecated" {
			continue
		}
		ops++
		sec, ok := items.SectionByTitle(sp.Sections, ReleaseChecklistSection)
		lines := 0
		if ok {
			for _, l := range strings.Split(sec.Text, "\n") {
				m := checklistRE.FindStringSubmatch(l)
				if m == nil {
					continue
				}
				lines++
				it := ReleaseItem{Spec: id, Text: m[2], Done: m[1] != " "}
				d.Checklist = append(d.Checklist, it)
				if !it.Done {
					r4.Pass = false
					r4.Detail = append(r4.Detail, id+": "+it.Text)
				}
			}
		}
		if lines == 0 {
			r4.Pass = false
			r4.Detail = append(r4.Detail, id+" has no checklist (\"- [ ] …\" lines) under '"+ReleaseChecklistSection+"'")
		}
	}
	if ops == 0 {
		r4.Pass = false
		r4.Detail = append(r4.Detail, "no operations specification")
		r4.Command = "agentready new spec --type operations --title \"Operations\""
	} else if !r4.Pass {
		r4.Command = "tick each line once its evidence exists, then run 'agentready report dod --level release' again"
	}

	r5 := PhaseCondition{ID: "R5", Text: "no open blocker finding and no open escalation", Pass: true, Detail: []string{}}
	for _, id := range sortedKeys(e.State.Findings) {
		f := e.State.Findings[id]
		if f.Severity == "blocker" && (f.Status == "open" || f.Status == "reopened") {
			r5.Pass = false
			r5.Detail = append(r5.Detail, "blocker finding "+id+" on "+f.Feature)
		}
	}
	for _, id := range sortedKeys(e.State.Escalations) {
		if x := e.State.Escalations[id]; x.Status == "open" {
			r5.Pass = false
			r5.Detail = append(r5.Detail, "escalation "+id+" on "+x.Subject)
		}
	}
	if !r5.Pass {
		r5.Command = "agentready status"
	}

	d.Conditions = []PhaseCondition{r1, r2, r3, r4, r5}
	d.Ready = r1.Pass && r2.Pass && r3.Pass && r4.Pass && r5.Pass
	return d, nil
}

// NotReady is the refusal that lists every unmet release condition.
func (d *ReleaseDoD) NotReady() error {
	var unmet []string
	do := ""
	for _, c := range d.Conditions {
		if c.Pass {
			continue
		}
		unmet = append(unmet, c.ID+" "+c.Text+": "+strings.Join(c.Detail, "; "))
		if do == "" && c.Command != "" {
			do = c.Command
		}
	}
	if strings.HasPrefix(do, "agentready ") {
		do = "run '" + do + "'"
	}
	return core.M("AR-E0983", "{conditions}", strings.Join(unmet, "; "), "{do}", do).With("conditions", unmet)
}
