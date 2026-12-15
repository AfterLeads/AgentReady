package engine

import (
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/request"
)

// Waived is a gate that a run skipped because an approved waiver request covered it.
type Waived struct {
	Gate    string `json:"gate"`
	Request string `json:"request"`
}

// waiverRequest fills a waiver request: one gate, for one task or one feature, at the head of its branch now. The
// waiver lets exactly one use pass without that gate: the task's `task done`, or the feature's verify that the merge
// then relies on. A new commit on the branch voids it.
func (e *Engine) waiverRequest(q *approval.Request, gate, feature string) (string, error) {
	gate = strings.TrimSpace(gate)
	if gate == "" {
		return "", core.M("AR-E0940", "{kind}", q.Kind, "{need}", "a gate (--gate)", "{why}", "a waiver names the one gate it skips",
			"{do}", "agentready request waiver --gate <gate> --task <task> --reason \"…\"")
	}
	if _, ok := e.Cfg.Gate(gate); !ok {
		return "", core.M("AR-E0820", "{gate}", gate, "{gates}", e.gateIDs())
	}
	s, err := e.LoadItems()
	if err != nil {
		return "", err
	}
	var fid, use string
	if feature != "" {
		f := s.Features[s.Resolve(feature)]
		if f == nil {
			return "", notFound(feature, "feature", "run 'agentready plan show'")
		}
		fid, q.Feature, q.Task = f.ID, f.ID, ""
		use = "the next 'agentready feature verify " + f.ID + "' (which the merge relies on)"
	} else {
		if q.Task == "" {
			return "", core.M("AR-E0940", "{kind}", q.Kind, "{need}", "a task (--task) or a feature (--feature)",
				"{why}", "a waiver is bound to one task or one feature and its head", "{do}", "agentready request waiver --gate "+gate+" --task <task> --reason \"…\"")
		}
		t := s.Tasks[q.Task]
		if t == nil {
			return "", notFound(q.Task, "task", "run 'agentready next'")
		}
		fid = t.Feature
		use = "the next 'agentready task done " + t.ID + "'"
	}
	fs := e.State.Features[fid]
	if fs == nil || fs.Branch == "" {
		return "", core.M("AR-E0939", "{what}", "the branch of "+fid, "{why}", "the feature is not started, so there is no head to bind the waiver to",
			"{do}", "agentready feature start "+fid)
	}
	oid, ok, err := e.Work.RevParse("refs/heads/" + fs.Branch)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", core.M("AR-E0939", "{what}", "branch "+fs.Branch, "{why}", "no such local branch", "{do}", "run 'git branch' to see the branches")
	}
	q.Gate, q.Ref, q.Oid = gate, "refs/heads/"+fs.Branch, oid
	q.Exact = "skip the gate " + gate + " in " + use + " at " + gitx.ShortOid(oid)
	q.Effect = "the gate " + gate + " does not run in " + use + ", once, while " + fs.Branch + " is at " + gitx.ShortOid(oid) +
		"; the run records the waiver, and a new commit voids it"
	q.Risk = request.Risk(q.Kind, false)
	target := q.Task
	if target == "" {
		target = q.Feature
	}
	return gate + " for " + target + "@" + gitx.ShortOid(oid), nil
}

// waiversFor returns the approved, unused waivers that cover a run: of its task (a task run) or of its feature (a
// feature run, without a task), at its head, for gates it would run. Waivers at another head are reported as void.
func (e *Engine) waiversFor(rec *VerifyRecord, gates []string) (use []Waived, void []string) {
	if rec.Dirty || (rec.Task == "" && rec.Feature == "") || rec.Review != "" {
		return nil, nil
	}
	want := map[string]bool{}
	for _, g := range gates {
		want[g] = true
	}
	ids := make([]string, 0)
	for id, a := range e.State.Approvals {
		if a.Kind == approval.KindRequest && a.Status == approval.Approved && a.Ran == "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	seen := map[string]bool{}
	for _, id := range ids {
		r, err := e.readApproval(id)
		if err != nil || r.Request == nil || r.Request.Kind != request.Waiver || !e.sealed(r) || r.Decision == nil || !r.Decision.Approved {
			continue
		}
		q := r.Request
		if q.Feature != "" {
			if rec.Task != "" || q.Feature != rec.Feature {
				continue
			}
		} else if q.Task != rec.Task {
			continue
		}
		if !want[q.Gate] || seen[q.Gate] {
			continue
		}
		if q.Oid != rec.Head {
			void = append(void, id+" waived "+q.Gate+" at "+gitx.ShortOid(q.Oid)+"; the head is now "+gitx.ShortOid(rec.Head)+", so it no longer applies")
			continue
		}
		seen[q.Gate] = true
		use = append(use, Waived{Gate: q.Gate, Request: id})
	}
	return use, void
}

// consumeWaivers uses up the waivers a run applied, for the command that relied on the run.
func (e *Engine) consumeWaivers(tx *Tx, list []Waived, by string) error {
	if len(list) == 0 {
		return nil
	}
	key, err := e.approvalKey(false)
	if err != nil {
		return err
	}
	for _, w := range list {
		r, err := e.readApproval(w.Request)
		if err != nil {
			return err
		}
		if r.Status != approval.Approved {
			continue
		}
		if err := e.markRan(tx, r, "waived the gate "+w.Gate+" for "+by, true); err != nil {
			return err
		}
		if err := e.writeApproval(key, r); err != nil {
			return err
		}
	}
	return nil
}
