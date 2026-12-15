package state

import (
	"strings"

	"github.com/afterleads/agentready/internal/eventlog"
)

// setTaskReview sets the review facet of every task of a review.
func (s *Snapshot) setTaskReview(r *Review, status string) {
	for _, id := range r.Tasks {
		s.task(id, r.Feature).Review = status
	}
}

// Reducers of reviews and findings.
func init() {
	On("review.requested", func(s *Snapshot, e eventlog.Event) {
		id := e.Subject["review"]
		r := &Review{ID: id, Kind: e.Str("kind"), Feature: e.Subject["feature"], Plan: e.Subject["plan"], Round: e.Int("round"),
			Previous: e.Str("previous"), Branch: e.Str("branch"), Base: e.Str("merge_base"), Head: e.Str("head"), Files: e.Strs("files"),
			Delta: e.Strs("delta"), Tasks: e.Strs("tasks"), Requirements: e.Strs("requirements"), Criteria: e.Strs("criteria"),
			PlanRevision: e.Int("plan_revision"), Lenses: e.Strs("lenses"), Why: map[string]string{}, Carried: e.Strs("carried"),
			Revision: e.Int("revision"), RevisionHash: e.Str("revision_hash"), Status: "requested", Answers: map[string]map[string]*Answer{},
			RequestedBy: e.Actor.Session, RequestedAt: e.TS, Pairs: e.Strs("pairs"), Change: e.Str("change_request")}
		for _, w := range e.Strs("why") {
			if l, reason, ok := strings.Cut(w, "\t"); ok {
				r.Why[l] = reason
			}
		}
		s.Reviews[id] = r
		s.setTaskReview(r, "requested")
	})
	On("review.stale", func(s *Snapshot, e eventlog.Event) {
		r := s.Reviews[e.Subject["review"]]
		if r == nil {
			return
		}
		if r.Verdict == "pass" {
			s.setTaskReview(r, "stale")
		}
		r.Status, r.StaleAt = "stale", e.TS
	})
	On("review.started", func(s *Snapshot, e eventlog.Event) {
		r := s.Reviews[e.Subject["review"]]
		if r == nil {
			return
		}
		r.Parts = append(r.Parts, &ReviewPart{Session: e.Actor.Session, Tool: e.Str("tool"), Model: e.Str("model"), Lenses: e.Strs("lenses"),
			Token: e.Str("token_hash"), Head: e.Str("head"), Started: e.TS})
		r.Status = "started"
		if r.Reviewer == "" {
			r.Reviewer = e.Actor.Session
		}
	})
	On("review.checklist.answered", func(s *Snapshot, e eventlog.Event) {
		r := s.Reviews[e.Subject["review"]]
		if r == nil {
			return
		}
		if r.Answers == nil {
			r.Answers = map[string]map[string]*Answer{}
		}
		lens := e.Str("lens")
		if r.Answers[lens] == nil {
			r.Answers[lens] = map[string]*Answer{}
		}
		r.Answers[lens][e.Str("item")] = &Answer{Result: e.Str("result"), Note: e.Str("note"), By: e.Actor.Session, At: e.TS}
	})
	On("review.pair.judged", func(s *Snapshot, e eventlog.Event) {
		r := s.Reviews[e.Subject["review"]]
		if r == nil {
			return
		}
		if r.Judgements == nil {
			r.Judgements = map[string]*Judgement{}
		}
		r.Judgements[e.Str("pair")] = &Judgement{Judgement: e.Str("judgement"), Note: e.Str("note"), By: e.Actor.Session, At: e.TS}
	})
	On("review.finding.added", func(s *Snapshot, e eventlog.Event) {
		id := e.Subject["finding"]
		f := &Finding{ID: id, Review: e.Subject["review"], Round: e.Int("round"), Feature: e.Subject["feature"], Plan: e.Subject["plan"],
			Severity: e.Str("severity"), Lens: e.Str("lens"), File: e.Str("file"), Line: e.Int("line"), Item: e.Str("item"),
			Criterion: e.Str("criterion"), Text: e.Str("text"), Fix: e.Str("fix"), Evidence: e.Str("evidence"), Status: "open",
			By: e.Actor.Session, At: e.TS}
		f.History = []FindingEvent{{Status: "open", Review: f.Review, By: f.By, At: e.TS}}
		s.Findings[id] = f
		if r := s.Reviews[f.Review]; r != nil {
			r.Findings = addOnce(r.Findings, id)
		}
	})
	On("review.finding.updated", func(s *Snapshot, e eventlog.Event) {
		f := s.Findings[e.Subject["finding"]]
		if f == nil {
			return
		}
		if st := e.Str("status"); st != "" {
			f.Status = st
		}
		if v := e.Str("severity"); v != "" {
			f.Severity = v
		}
		if c := e.Str("commit"); c != "" {
			f.Commit = c
		}
		f.History = append(f.History, FindingEvent{Status: f.Status, Note: e.Str("note"), Commit: e.Str("commit"), Review: e.Subject["review"],
			By: e.Actor.Session, At: e.TS})
		if r := s.Reviews[e.Subject["review"]]; r != nil {
			r.Findings = addOnce(r.Findings, f.ID)
		}
	})
	On("review.submitted", func(s *Snapshot, e eventlog.Event) {
		r := s.Reviews[e.Subject["review"]]
		if r == nil {
			return
		}
		for _, p := range r.Parts {
			if p.Session == e.Actor.Session && p.Submitted == "" {
				p.Verdict, p.Summary, p.Submitted, p.Token = e.Str("verdict"), e.Str("summary"), e.TS, ""
				break
			}
		}
		if v := e.Str("review_verdict"); v != "" {
			r.Status, r.Verdict, r.SubmittedAt, r.Summary = "submitted", v, e.TS, e.Str("summary")
			if esc := e.Subject["escalation"]; esc != "" {
				r.Escalation = esc
			}
			switch v {
			case "pass":
				s.setTaskReview(r, "passed")
			case "request_changes":
				s.setTaskReview(r, "changes")
			case "blocked":
				s.setTaskReview(r, "blocked")
			}
		}
	})
}
