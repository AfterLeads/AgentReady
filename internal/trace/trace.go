// Package trace builds the traceability graph requirement → criterion → specification → feature → task → commit →
// test → evidence, finds its gaps and renders the matrix view.
package trace

import (
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/state"
)

// Row is one criterion with everything that traces to it.
type Row struct {
	Requirement string   `json:"requirement"`
	Priority    string   `json:"priority"`
	Criterion   string   `json:"criterion,omitempty"`
	Method      string   `json:"method,omitempty"`
	Level       string   `json:"level,omitempty"`
	Specs       []string `json:"specs,omitempty"`
	Features    []string `json:"features,omitempty"`
	Tasks       []string `json:"tasks,omitempty"`
	Commits     []string `json:"commits,omitempty"`
	Tests       []string `json:"tests,omitempty"`
	Runs        []string `json:"runs,omitempty"`
	Status      string   `json:"status"`
}

// Gap is a missing link.
type Gap struct {
	Rule    string `json:"rule"`
	Item    string `json:"item"`
	Message string `json:"message"`
}

// Result is the whole trace.
type Result struct {
	Rows         []Row       `json:"rows"`
	Gaps         []Gap       `json:"gaps"`
	Requirements []ReqStatus `json:"requirements"`
	Drift        []Gap       `json:"drift"`
}

// ReqStatus is the status of a requirement as AgentReady derives it: the least advanced status of its
// criteria. implemented means every feature that verifies it is merged; verified adds passing evidence for every
// criterion, a test at the protected head or, for a criterion not verified by test, a recorded evidence note.
type ReqStatus struct {
	Requirement string `json:"requirement"`
	Status      string `json:"status"`
}

// statusOrder ranks the derived statuses from least to most advanced.
var statusOrder = []string{"no criterion", "unallocated", "planned", "in progress", "done", "implemented", "verified"}

func rank(s string) int {
	for i, x := range statusOrder {
		if x == s {
			return i
		}
	}
	return 0
}

// Evidenced reports whether a criterion has passing evidence: a passing test that names it in a clean run at the
// head of a protected branch, or, when it is not verified by test, an evidence note.
func Evidenced(c *items.Criterion, snap *state.Snapshot) bool {
	if snap.Verified[c.ID] != "" {
		return true
	}
	if c.Verify.Method == "" || c.Verify.Method == "test" {
		return false
	}
	for _, n := range snap.Notes {
		if n.Kind == "criterion" && n.Ref == c.ID {
			return true
		}
	}
	return false
}

// Build traces every requirement of the set. Deprecated requirements and those of priority wont are left out.
func Build(s *items.Set, snap *state.Snapshot) Result {
	var res Result
	featuresOf := map[string][]string{} // criterion → features
	for _, fid := range keys(s.Features) {
		for _, a := range s.Features[fid].Acceptance {
			a = s.Resolve(a)
			featuresOf[a] = append(featuresOf[a], fid)
		}
	}
	tasksOf := map[string][]string{} // criterion → tasks
	tasksOfFeature := map[string]int{}
	for _, tid := range keys(s.Tasks) {
		t := s.Tasks[tid]
		tasksOfFeature[s.Resolve(t.Feature)]++
		for _, a := range t.Acceptance {
			a = s.Resolve(a)
			tasksOf[a] = append(tasksOf[a], tid)
		}
	}
	for _, rid := range keys(s.Requirements) {
		r := s.Requirements[rid]
		if r.Status == "deprecated" || r.Priority == "wont" {
			continue
		}
		if len(r.Acceptance) == 0 {
			res.Rows = append(res.Rows, Row{Requirement: rid, Priority: r.Priority, Specs: r.Links.Specs, Status: "no criterion"})
			if r.Priority == "must" || r.Priority == "should" {
				res.Gaps = append(res.Gaps, Gap{"TRC-01", rid, rid + " has no acceptance criterion"})
			}
			continue
		}
		for i, a := range r.Acceptance {
			row := Row{Requirement: rid, Priority: r.Priority, Criterion: a.ID, Method: a.Verify.Method, Level: a.Verify.Level,
				Specs: r.Links.Specs, Features: featuresOf[a.ID], Tasks: tasksOf[a.ID]}
			for _, tid := range row.Tasks {
				if ts := snap.Tasks[tid]; ts != nil {
					row.Commits = appendNew(row.Commits, ts.Commits...)
					row.Tests = appendNew(row.Tests, ts.Tests[a.ID]...)
					switch {
					case len(ts.Runs) > 0:
						row.Runs = appendNew(row.Runs, ts.Runs...)
					case ts.LastRun != "":
						row.Runs = appendNew(row.Runs, ts.LastRun)
					}
				}
			}
			row.Status = status(row, snap)
			if row.Status == "implemented" && Evidenced(&r.Acceptance[i], snap) {
				row.Status = "verified"
				if run := snap.Verified[a.ID]; run != "" {
					row.Runs = appendNew(row.Runs, run)
				}
			}
			existing := r.Baseline == "existing" || r.Baseline == "partial"
			if run := snap.Verified[a.ID]; len(row.Features) == 0 && existing && run != "" {
				// Existing behaviour shown by a passing test at the protected head.
				row.Status = "verified"
				row.Runs = appendNew(row.Runs, run)
			}
			switch {
			case row.Status == "verified":
			case len(row.Features) == 0 && existing:
				res.Gaps = append(res.Gaps, Gap{"TRC-04", a.ID, a.ID + " describes existing behaviour (" + rid + " baseline " + r.Baseline +
					"): it needs a passing test named after it at the protected head, or a feature"})
			case len(row.Features) == 0:
				res.Gaps = append(res.Gaps, Gap{"TRC-02", a.ID, a.ID + " (" + rid + ") is not verified by any feature"})
			}
			for _, fid := range row.Features {
				if tasksOfFeature[fid] > 0 && !anyTaskOf(s, row.Tasks, fid) {
					res.Gaps = append(res.Gaps, Gap{"TRC-03", a.ID, a.ID + " is a criterion of " + fid + " but none of its tasks covers it"})
				}
			}
			res.Rows = append(res.Rows, row)
		}
	}
	derived := map[string]string{}
	var order []string
	for _, row := range res.Rows {
		cur, seen := derived[row.Requirement]
		if !seen {
			order = append(order, row.Requirement)
		}
		if !seen || rank(row.Status) < rank(cur) {
			derived[row.Requirement] = row.Status
		}
	}
	res.Requirements = []ReqStatus{}
	for _, id := range order {
		res.Requirements = append(res.Requirements, ReqStatus{Requirement: id, Status: derived[id]})
	}
	res.Drift = []Gap{}
	return res
}

func appendNew(list []string, xs ...string) []string {
	for _, x := range xs {
		found := false
		for _, y := range list {
			if y == x {
				found = true
				break
			}
		}
		if !found {
			list = append(list, x)
		}
	}
	return list
}

func anyTaskOf(s *items.Set, tasks []string, feature string) bool {
	for _, t := range tasks {
		if s.Resolve(s.Tasks[t].Feature) == feature {
			return true
		}
	}
	return false
}

func status(r Row, snap *state.Snapshot) string {
	if len(r.Features) == 0 {
		return "unallocated"
	}
	merged := true
	for _, f := range r.Features {
		if fs := snap.Features[f]; fs == nil || fs.MergedAt == "" {
			merged = false
		}
	}
	if merged {
		return "implemented"
	}
	if len(r.Tasks) == 0 {
		return "planned"
	}
	done := 0
	for _, t := range r.Tasks {
		if ts := snap.Tasks[t]; ts != nil && ts.Work == "done" {
			done++
		}
	}
	switch {
	case done == len(r.Tasks):
		return "done"
	case done > 0:
		return "in progress"
	}
	return "planned"
}

// Matrix renders the result as the Markdown view views/TRACEABILITY.md.
func Matrix(res Result) string {
	var b strings.Builder
	b.WriteString("# Traceability\n\nGenerated by `agentready trace`; do not edit.\n\n")
	if len(res.Gaps) == 0 {
		b.WriteString("No gaps.\n\n")
	} else {
		b.WriteString("## Gaps\n\n")
		for _, g := range res.Gaps {
			b.WriteString("- " + g.Rule + " " + g.Message + "\n")
		}
		b.WriteString("\n")
	}
	if len(res.Drift) > 0 {
		b.WriteString("## Drift\n\n")
		for _, g := range res.Drift {
			b.WriteString("- " + g.Rule + " " + g.Message + "\n")
		}
		b.WriteString("\n")
	}
	if len(res.Requirements) > 0 {
		b.WriteString("## Requirements\n\n| Requirement | Status |\n|---|---|\n")
		for _, r := range res.Requirements {
			b.WriteString("| " + r.Requirement + " | " + r.Status + " |\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("## Matrix\n\n| Requirement | Criterion | Verification | Specifications | Features | Tasks | Commits | Tests | Runs | Status |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|\n")
	for _, r := range res.Rows {
		v := r.Method
		if r.Level != "" {
			v += " (" + r.Level + ")"
		}
		b.WriteString("| " + strings.Join([]string{r.Requirement, dash(r.Criterion), dash(v), list(r.Specs), list(r.Features), list(r.Tasks),
			list(short(r.Commits)), list(r.Tests), list(r.Runs), r.Status}, " | ") + " |\n")
	}
	return b.String()
}

func short(c []string) []string {
	out := make([]string, len(c))
	for i, x := range c {
		if len(x) > 12 {
			x = x[:12]
		}
		out[i] = x
	}
	return out
}

func list(l []string) string {
	if len(l) == 0 {
		return "—"
	}
	return strings.Join(l, ", ")
}

func dash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
