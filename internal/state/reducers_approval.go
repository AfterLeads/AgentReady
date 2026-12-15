package state

import "github.com/afterleads/agentready/internal/eventlog"

func init() {
	On("approval.requested", func(s *Snapshot, e eventlog.Event) {
		id := e.Subject["approval"]
		a := &Approval{ID: id, Kind: e.Str("kind"), Status: "pending", Feature: e.Subject["feature"], Plan: e.Subject["plan"],
			Revision: e.Int("revision"), Head: e.Str("head"), Tasks: e.Strs("tasks"), Created: e.TS, Expires: e.Str("expires_at"),
			Request: e.Str("request"), Target: e.Str("target")}
		a.Subject = a.Feature
		if a.Subject == "" {
			a.Subject = e.Subject["phase"]
		}
		if a.Subject == "" {
			a.Subject = a.Plan
		}
		if a.Subject == "" {
			a.Subject = e.Subject["task"]
		}
		s.Approvals[id] = a
	})
	On("approval.decided", func(s *Snapshot, e eventlog.Event) {
		a := s.Approvals[e.Subject["approval"]]
		if a == nil {
			return
		}
		a.Decided, a.Channel = e.TS, e.Str("channel")
		approved, _ := e.Data["approved"].(bool)
		if !approved {
			a.Status = "denied"
			return
		}
		a.Status = "approved"
		if a.Kind == "merge" {
			for _, tid := range a.Tasks {
				t := s.task(tid, a.Feature)
				t.Approved, t.Approval = true, a.ID
			}
		}
	})
	end := func(status string) func(*Snapshot, eventlog.Event) {
		return func(s *Snapshot, e eventlog.Event) {
			a := s.Approvals[e.Subject["approval"]]
			if a == nil {
				return
			}
			a.Status, a.Reason = status, e.Str("reason")
			for _, t := range s.Tasks {
				if t.Approval == a.ID {
					t.Approved = false
				}
			}
		}
	}
	On("approval.invalidated", end("invalidated"))
	On("approval.expired", end("expired"))
	On("approval.cancelled", end("cancelled"))
	On("request.ran", func(s *Snapshot, e eventlog.Event) {
		if a := s.Approvals[e.Subject["approval"]]; a != nil {
			a.Ran = e.TS
		}
	})
	policy := func(s *Snapshot, e eventlog.Event) {
		by := e.Str("by")
		if by == "" {
			by = e.Subject["approval"]
		}
		s.Policy = &Policy{Hash: e.Str("hash"), At: e.TS, By: by}
	}
	On("policy.adopted", policy)
	On("policy.tightened", policy)
	On("policy.approved", policy)
	On("approval.consumed", func(s *Snapshot, e eventlog.Event) {
		if a := s.Approvals[e.Subject["approval"]]; a != nil {
			a.Status = "consumed"
		}
	})
}
