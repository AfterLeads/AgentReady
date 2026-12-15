package state

import "github.com/afterleads/agentready/internal/eventlog"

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
