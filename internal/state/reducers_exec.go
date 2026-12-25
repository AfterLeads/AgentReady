package state

import (
	"encoding/json"

	"github.com/afterleads/agentready/internal/eventlog"
)

// task returns the task's state, creating it on first use.
func (s *Snapshot) task(id, feature string) *Task {
	t := s.Tasks[id]
	if t == nil {
		t = &Task{ID: id, Feature: feature, Work: "todo", Evidence: "none", Docs: "pending", Review: "none"}
		s.Tasks[id] = t
	}
	if t.Feature == "" {
		t.Feature = feature
	}
	return t
}

// plan returns the plan's state, creating it on first use.
func (s *Snapshot) plan(id string) *Plan {
	p := s.Plans[id]
	if p == nil {
		p = &Plan{ID: id, Status: "draft"}
		s.Plans[id] = p
	}
	return p
}

// Reducers of plan revisions, features, tasks, leases, steps, checkpoints and commands.
func init() {
	On("plan.proposed", func(s *Snapshot, e eventlog.Event) {
		p := s.plan(e.Subject["plan"])
		p.Revision = e.Int("revision")
		p.Proposed = p.Revision
		p.ProposedHash = e.Str("hash")
		if p.Status == "draft" || p.Status == "proposed" || p.Status == "" {
			p.Status = "proposed"
		}
	})
	On("plan.status", func(s *Snapshot, e eventlog.Event) {
		p := s.plan(e.Subject["plan"])
		to := e.Str("status")
		switch to {
		case "approved":
			if rev := e.Int("revision"); rev > 0 {
				p.Baseline = rev
			} else {
				p.Baseline = p.Proposed
			}
			if h := e.Str("hash"); h != "" {
				p.Hash = h
			} else {
				p.Hash = p.ProposedHash
			}
			p.Proposed, p.ProposedHash = 0, ""
			if e.Str("approval") != "" { // a person's approval sets the mandate or ends it; an automatic elaboration keeps it
				p.Mandate = e.Str("mandate")
			}
			if p.Status == "active" || p.Status == "paused" {
				return // a later revision replaces the baseline; the plan stays where it was
			}
		case "draft", "rejected":
			p.Proposed, p.ProposedHash = 0, ""
			if p.Baseline > 0 {
				return // a rejected later revision leaves the baseline in force
			}
			to = "draft"
		}
		p.Status = to
	})
	On("lazy.decided", func(s *Snapshot, e eventlog.Event) {
		if d := e.Str("decision"); d == "auto" || d == "checkpoint" {
			s.LazyUnseen = append(s.LazyUnseen, e.Subject["feature"]+" "+e.Str("tier")+" "+d)
		}
	})
	On("lazy.mutation", func(s *Snapshot, e eventlog.Event) {
		f := s.Features[e.Subject["feature"]]
		if f == nil {
			return
		}
		f.Mutation = &Mutation{Head: e.Str("head"), Planted: e.Int("planted"), Caught: e.Int("caught"), Missed: e.Strs("missed"), At: e.TS}
	})
	On("tests.sealed", func(s *Snapshot, e eventlog.Event) {
		// A new seal may add or change a hidden test that the last run never saw: it has to run again at the head.
		if f := s.Features[e.Subject["feature"]]; f != nil {
			f.SealedRun = nil
		}
	})
	On("tests.sealed.ran", func(s *Snapshot, e eventlog.Event) {
		if f := s.Features[e.Subject["feature"]]; f != nil {
			passed, _ := e.Data["passed"].(bool)
			f.SealedRun = &SealedRun{Head: e.Str("head"), Passed: passed, Failed: e.Str("failed")}
		}
	})
	interview := func(s *Snapshot, plan string) *Interview {
		if s.Interview == nil {
			s.Interview = map[string]*Interview{}
		}
		iv := s.Interview[plan]
		if iv == nil {
			iv = &Interview{}
			s.Interview[plan] = iv
		}
		if iv.Project == nil { // a snapshot leaves out empty maps
			iv.Project = map[string]*Settled{}
		}
		if iv.Features == nil {
			iv.Features = map[string]map[string]*Settled{}
		}
		return iv
	}
	On("interview.settled", func(s *Snapshot, e eventlog.Event) {
		iv := interview(s, e.Subject["plan"])
		iv.SettledSinceRound = len(iv.Rounds) > 0
		st := &Settled{By: e.Str("by"), Note: e.Str("note"), At: e.TS}
		if f := e.Subject["feature"]; f != "" {
			if iv.Features[f] == nil {
				iv.Features[f] = map[string]*Settled{}
			}
			iv.Features[f][e.Str("area")] = st
			return
		}
		iv.Project[e.Str("area")] = st
	})
	On("interview.asked", func(s *Snapshot, e eventlog.Event) {
		iv := interview(s, e.Subject["plan"])
		iv.Questions = append(iv.Questions, &Question{N: len(iv.Questions) + 1, Feature: e.Subject["feature"], Topic: e.Str("topic"),
			Text: e.Str("text"), AskedBy: e.Str("asked_by"), At: e.TS})
	})
	On("interview.answered", func(s *Snapshot, e eventlog.Event) {
		iv := interview(s, e.Subject["plan"])
		n := e.Int("n")
		if n < 1 || n > len(iv.Questions) {
			return
		}
		q := iv.Questions[n-1]
		q.Answer, q.AnsweredAt = e.Str("answer"), e.TS
	})
	On("interview.round", func(s *Snapshot, e eventlog.Event) {
		iv := interview(s, e.Subject["plan"])
		iv.Rounds = append(iv.Rounds, e.Int("found"))
		iv.SettledSinceRound = false
	})
	production := func(s *Snapshot) *Production {
		if s.Production == nil {
			s.Production = &Production{}
		}
		p := s.Production
		if p.Data == nil {
			p.Data = map[string]bool{}
		}
		if p.Evidence == nil {
			p.Evidence = map[string]*Settled{}
		}
		if p.Waived == nil {
			p.Waived = map[string]*Settled{}
		}
		return p
	}
	On("production.answers", func(s *Snapshot, e eventlog.Event) {
		p := production(s)
		p.Answered = true
		for k, v := range e.Data {
			if b, ok := v.(bool); ok {
				p.Data[k] = b
			}
		}
	})
	On("production.evidence", func(s *Snapshot, e eventlog.Event) {
		production(s).Evidence[e.Str("item")] = &Settled{By: e.Str("by"), Note: e.Str("note"), At: e.TS}
	})
	On("lazy.rescued", func(s *Snapshot, e eventlog.Event) {
		s.LazyRescue = &LazyRescue{Step: e.Str("step"), Hint: e.Str("hint"), At: e.TS}
	})
	On("production.matrix", func(s *Snapshot, e eventlog.Event) {
		production(s).Matrix = &AccessMatrix{Roles: e.Strs("roles"), Resources: e.Strs("resources"), Actions: e.Strs("actions"), Cells: map[string]*AccessCell{}}
	})
	On("production.cell", func(s *Snapshot, e eventlog.Event) {
		p := production(s)
		if p.Matrix == nil {
			return
		}
		if p.Matrix.Cells == nil {
			p.Matrix.Cells = map[string]*AccessCell{}
		}
		p.Matrix.Cells[e.Str("cell")] = &AccessCell{Expect: e.Str("expect"), Test: e.Str("test"), By: e.Str("by")}
	})
	On("production.waived", func(s *Snapshot, e eventlog.Event) {
		production(s).Waived[e.Str("item")] = &Settled{By: "human", Note: e.Str("reason"), At: e.TS}
	})
	On("mandate.checkpoint", func(s *Snapshot, e eventlog.Event) {
		s.LazyUnseen = Unlooked(s.LazyUnseen, e)
		areas, _ := e.Data["areas"].(map[string]any)
		for id, v := range areas {
			m, _ := v.(map[string]any)
			if m == nil {
				continue
			}
			if s.LazyAreas == nil {
				s.LazyAreas = map[string]*LazyArea{}
			}
			a := &LazyArea{}
			a.Level, _ = m["level"].(string)
			switch n := m["streak"].(type) {
			case float64:
				a.Streak = int(n)
			case int:
				a.Streak = n
			case int64:
				a.Streak = int(n)
			case json.Number:
				x, _ := n.Int64()
				a.Streak = int(x)
			}
			s.LazyAreas[id] = a
		}
	})
	On("lazy.switched", func(s *Snapshot, e eventlog.Event) {
		on, _ := e.Data["on"].(bool)
		restored, _ := e.Data["restored"].(bool)
		switch from, _ := e.Data["from"].(map[string]any); {
		case on && from != nil:
			ev := eventlog.Event{Data: from}
			s.LazyFrom = &LazyFrom{Profile: ev.Str("profile"), Granularity: ev.Str("granularity"), PhaseGate: ev.Str("phase_gate"),
				Scope: ev.Str("scope"), Budgets: ev.Str("budgets"), MinCompleteness: ev.Int("min_completeness")}
		case on: // on already, or completed by hand: what it replaced is known, and nothing is held back any more
			if s.LazyFrom != nil {
				f := *s.LazyFrom
				f.Kept = false
				s.LazyFrom = &f
			}
		case restored:
			s.LazyFrom = nil
		default:
			f := LazyFrom{} // switched on by hand in config.yaml: what it replaced is not known
			if s.LazyFrom != nil {
				f = *s.LazyFrom
			}
			f.Kept = true
			s.LazyFrom = &f
		}
	})
	On("mandate.granted", func(s *Snapshot, e eventlog.Event) {
		p := s.plan(e.Subject["plan"])
		p.Mandate, p.Revoked = e.Subject["approval"], ""
	})
	On("mandate.revoked", func(s *Snapshot, e eventlog.Event) {
		p := s.plan(e.Subject["plan"])
		if a := e.Subject["approval"]; a != "" && p.Mandate == a {
			p.Mandate, p.Revoked = "", a
		}
	})
	On("plan.stage.completed", func(s *Snapshot, e eventlog.Event) {
		p := s.plan(e.Subject["plan"])
		st := e.Str("stage")
		for _, x := range p.Stages {
			if x == st {
				return // a stage completed again keeps its first place
			}
		}
		p.Stages = append(p.Stages, st)
	})
	On("plan.elaborated", func(s *Snapshot, e eventlog.Event) {
		p := s.plan(e.Subject["plan"])
		if p.Elaborated == nil {
			p.Elaborated = map[string]int{}
		}
		p.Elaborated[e.Subject["phase"]] = e.Int("revision")
	})
	On("pcr.opened", func(s *Snapshot, e eventlog.Event) {
		id := e.Subject["pcr"]
		s.Changes[id] = &Change{ID: id, Plan: e.Subject["plan"], Base: e.Int("base_revision"), Reason: e.Str("reason"), Status: "open",
			Files: e.Strs("files"), By: e.Str("by"), OpenedAt: e.TS}
		s.plan(e.Subject["plan"]).Change = id
	})
	On("pcr.proposed", func(s *Snapshot, e eventlog.Event) {
		if c := s.Changes[e.Subject["pcr"]]; c != nil {
			c.Revision, c.Status = e.Int("revision"), "proposed"
		}
	})
	On("pcr.decided", func(s *Snapshot, e eventlog.Event) {
		c := s.Changes[e.Subject["pcr"]]
		if c == nil {
			return
		}
		c.Status, c.DecidedAt, c.Approval = e.Str("outcome"), e.TS, e.Str("approval")
		for _, id := range e.Strs("retired") {
			delete(s.Items, id) // created under the request and removed with its edits: retired, never reused
		}
		if p := s.Plans[c.Plan]; p != nil {
			if p.Change == c.ID {
				p.Change = ""
			}
			// A cancelled request withdraws its proposed revision.
			if c.Status == "cancelled" && c.Revision > 0 && p.Proposed == c.Revision {
				p.Proposed, p.ProposedHash = 0, ""
			}
		}
	})
	On("feature.started", func(s *Snapshot, e eventlog.Event) {
		id := e.Subject["feature"]
		f := s.Features[id]
		if f == nil {
			f = &Feature{ID: id}
			s.Features[id] = f
		}
		f.Status = "started"
		f.Branch, f.Base, f.BaseCommit, f.Worktree = e.Str("branch"), e.Str("base"), e.Str("base_commit"), e.Str("worktree")
		f.StartedAt = e.TS
	})
	On("worktree.added", func(s *Snapshot, e eventlog.Event) {
		if f := s.Features[e.Subject["feature"]]; f != nil {
			f.Worktree = e.Str("path")
		}
	})
	On("worktree.retired", func(s *Snapshot, e eventlog.Event) {
		if f := s.Features[e.Subject["feature"]]; f != nil && f.Worktree == e.Str("path") {
			f.Worktree = ""
		}
	})
	On("task.started", func(s *Snapshot, e eventlog.Event) {
		t := s.task(e.Subject["task"], e.Subject["feature"])
		t.Work = "active"
		if t.StartedAt == "" {
			t.StartedAt = e.TS
		}
	})
	lease := func(s *Snapshot, e eventlog.Event) {
		t := s.task(e.Subject["task"], e.Subject["feature"])
		t.Lease = &Lease{Session: e.Str("session"), Worktree: e.Str("worktree"), Acquired: e.TS, Expires: e.Str("expires")}
	}
	On("lease.acquired", lease)
	On("lease.takeover", lease)
	On("lease.renewed", func(s *Snapshot, e eventlog.Event) {
		if t := s.Tasks[e.Subject["task"]]; t != nil && t.Lease != nil {
			t.Lease.Expires = e.Str("expires")
		}
	})
	free := func(s *Snapshot, e eventlog.Event) {
		if t := s.Tasks[e.Subject["task"]]; t != nil {
			t.Lease = nil
		}
	}
	On("lease.released", free)
	On("lease.expired", free)
	On("task.step.completed", func(s *Snapshot, e eventlog.Event) {
		t := s.task(e.Subject["task"], e.Subject["feature"])
		step := e.Str("step")
		for _, x := range t.Steps {
			if x == step {
				return
			}
		}
		t.Steps = append(t.Steps, step)
		t.Cursor = step
		if r := e.Str("skip_reason"); r != "" {
			if t.Skipped == nil {
				t.Skipped = map[string]string{}
			}
			for _, sk := range e.Strs("skipped") {
				t.Skipped[sk] = r
			}
		}
	})
	On("checkpoint.created", func(*Snapshot, eventlog.Event) {})
	On("cmd.recorded", func(s *Snapshot, e eventlog.Event) {
		if id := e.Subject["task"]; id != "" {
			if t := s.Tasks[id]; t != nil {
				t.LastRun = e.Subject["run"]
			}
		}
	})
	On("run.started", func(*Snapshot, eventlog.Event) {})
	On("flaky.detected", func(*Snapshot, eventlog.Event) {})
	On("run.completed", func(s *Snapshot, e eventlog.Event) {
		if id := e.Subject["task"]; id != "" {
			if t := s.Tasks[id]; t != nil {
				t.LastRun = e.Subject["run"]
			}
		}
		if r := s.Reviews[e.Subject["review"]]; r != nil {
			r.Runs = addOnce(r.Runs, e.Subject["run"])
		}
		if b, _ := e.Data["last_known_good"].(bool); b {
			branch, _ := e.Data["branch"].(string)
			head, _ := e.Data["head"].(string)
			if branch != "" && head != "" {
				s.LastKnownGood[branch], s.LKGRun[branch] = head, e.Subject["run"]
			}
		}
		// A clean run at the head of a protected branch decides the criteria that describe existing behaviour.
		if b, _ := e.Data["protected"].(bool); b {
			if ev, _ := e.Data["evidence"].(bool); ev {
				for _, c := range e.Strs("covered") {
					s.Verified[c] = e.Subject["run"]
				}
				for _, c := range e.Strs("failing_criteria") {
					delete(s.Verified, c)
				}
			}
		}
	})
}

// Unlooked is the list of merges approved under the mandate without the ones a checkpoint event records as looked at. A
// merge that was recorded while the person read the list is not on it, so it stays.
func Unlooked(unseen []string, checkpoint eventlog.Event) []string {
	if _, ok := checkpoint.Data["features"]; !ok {
		return nil
	}
	seen := map[string]bool{}
	for _, f := range checkpoint.Strs("features") {
		seen[f] = true
	}
	var out []string
	for _, u := range unseen {
		if !seen[u] {
			out = append(out, u)
		}
	}
	return out
}
