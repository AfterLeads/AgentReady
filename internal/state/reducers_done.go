package state

import (
	"strings"

	"github.com/afterleads/agentready/internal/eventlog"
)

func addOnce(list []string, xs ...string) []string {
	for _, x := range xs {
		found := false
		for _, y := range list {
			if y == x {
				found = true
				break
			}
		}
		if !found && x != "" {
			list = append(list, x)
		}
	}
	return list
}

// Reducers of task completion, blocks, commit links, budgets, evidence notes, escalations and feature verification.
func init() {
	On("task.blocked", func(s *Snapshot, e eventlog.Event) {
		t := s.task(e.Subject["task"], e.Subject["feature"])
		if t.Work != "blocked" {
			t.BlockedFrom = t.Work
		}
		t.Work, t.Blocked, t.BlockKind, t.BlockUntil = "blocked", e.Str("reason"), e.Str("kind"), e.Str("until")
		if esc := e.Subject["escalation"]; esc != "" {
			t.Escalation = esc
		}
	})
	On("task.unblocked", func(s *Snapshot, e eventlog.Event) {
		t := s.task(e.Subject["task"], e.Subject["feature"])
		t.Work = t.BlockedFrom
		if t.Work == "" || t.Work == "blocked" {
			t.Work = "todo"
		}
		t.Blocked, t.BlockKind, t.BlockUntil, t.BlockedFrom, t.Escalation = "", "", "", "", ""
		if e.Str("reset_attempts") == "yes" {
			t.Attempts, t.Failure, t.Repeats = 0, "", 0
		}
		if e.Str("reset_repeats") == "yes" {
			t.Failure, t.Repeats = "", 0
		}
	})
	On("task.done.refused", func(s *Snapshot, e eventlog.Event) {
		t := s.task(e.Subject["task"], e.Subject["feature"])
		t.Refusals++
		if b, _ := e.Data["counted"].(bool); b {
			t.Attempts++
			sig := e.Str("signature")
			if sig != "" && sig == t.Failure {
				t.Repeats++
			} else {
				t.Failure, t.Repeats = sig, 1
			}
		}
		if run := e.Str("run"); run != "" {
			t.LastRun = run
		}
	})
	On("task.done", func(s *Snapshot, e eventlog.Event) {
		t := s.task(e.Subject["task"], e.Subject["feature"])
		t.Work, t.Evidence, t.DoneAt, t.Lease = "done", "passing", e.TS, nil
		t.Docs = "done"
		if e.Str("docs") == "waived" {
			t.Docs = "waived"
		}
		t.Runs = e.Strs("runs")
		// The commits linked at done replace the ones linked along the way: a commit since reset away is not part of the task.
		if c := e.Strs("commits"); len(c) > 0 {
			t.Commits = c
		}
		if len(t.Runs) > 0 {
			t.LastRun = t.Runs[len(t.Runs)-1]
		}
		switch m := e.Data["tests"].(type) {
		case map[string][]string:
			t.Tests = map[string][]string{}
			for k, v := range m {
				t.Tests[k] = append([]string(nil), v...)
			}
		case map[string]any:
			t.Tests = map[string][]string{}
			for k, v := range m {
				if list, ok := v.([]any); ok {
					for _, x := range list {
						if str, ok := x.(string); ok {
							t.Tests[k] = append(t.Tests[k], str)
						}
					}
				}
			}
		}
	})
	On("task.facet.reverted", func(s *Snapshot, e eventlog.Event) {
		t := s.task(e.Subject["task"], e.Subject["feature"])
		if e.Str("facet") == "implementation" {
			t.Work, t.Evidence, t.DoneAt = "active", "none", ""
		}
	})
	On("commit.linked", func(s *Snapshot, e eventlog.Event) {
		t := s.task(e.Subject["task"], e.Subject["feature"])
		t.Commits = addOnce(t.Commits, e.Str("commit"))
	})
	On("budget.exceeded", func(s *Snapshot, e eventlog.Event) {
		t := s.task(e.Subject["task"], e.Subject["feature"])
		t.Exceeded = addOnce(t.Exceeded, e.Str("budget"))
	})
	On("budget.accepted", func(s *Snapshot, e eventlog.Event) {
		t := s.task(e.Subject["task"], e.Subject["feature"])
		for _, b := range strings.Split(e.Str("budgets"), ",") {
			if b != "" {
				t.Accepted = addOnce(t.Accepted, b)
			}
		}
	})
	On("evidence.added", func(s *Snapshot, e eventlog.Event) {
		s.Notes = append(s.Notes, Note{Kind: e.Str("kind"), Ref: e.Str("ref"), Text: e.Str("text"), Source: e.Str("source"),
			Task: e.Subject["task"], By: actor(e), At: e.TS, Seq: e.Seq})
	})
	On("evidence.imported", func(*Snapshot, eventlog.Event) {})
	On("escalation.opened", func(s *Snapshot, e eventlog.Event) {
		id := e.Subject["escalation"]
		subject := e.Subject["task"]
		if subject == "" {
			subject = e.Subject["feature"]
		}
		if subject == "" {
			subject = e.Subject["plan"]
		}
		s.Escalations[id] = &Escalation{ID: id, Cause: e.Str("cause"), Subject: subject, Status: "open", Detail: e.Str("detail"), Opened: e.TS,
			Kind: e.Str("kind"), Feature: e.Subject["feature"], Key: e.Str("key")}
	})
	On("escalation.resolved", func(s *Snapshot, e eventlog.Event) {
		if x := s.Escalations[e.Subject["escalation"]]; x != nil {
			x.Status, x.Decision, x.Extra = "resolved", e.Str("decision"), e.Int("extra")
			x.Waiting = x.Decision == "replan" || x.Decision == "cancel"
		}
	})
	On("escalation.settled", func(s *Snapshot, e eventlog.Event) {
		if x := s.Escalations[e.Subject["escalation"]]; x != nil {
			x.Waiting = false
		}
	})
	On("feature.verified", func(s *Snapshot, e eventlog.Event) {
		id := e.Subject["feature"]
		f := s.Features[id]
		if f == nil {
			f = &Feature{ID: id, Status: "planned"}
			s.Features[id] = f
		}
		f.Runs = addOnce(f.Runs, e.Subject["run"])
		f.VerifiedAt, f.VerifyRun = e.Str("head"), e.Subject["run"]
		f.VerifyOK = e.Str("result") == "pass"
		if f.VerifyOK && f.Status != "integrated" {
			f.Status = "verified"
		}
	})
}

func actor(e eventlog.Event) string {
	if e.Actor.Session != "" {
		return e.Actor.Session
	}
	return e.Actor.Role
}
