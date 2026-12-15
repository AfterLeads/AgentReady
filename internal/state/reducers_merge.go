package state

import (
	"strconv"

	"github.com/afterleads/agentready/internal/eventlog"
)

// Reducers of the merge flow: an engine merge integrates the feature, and feature update makes an earlier
// feature verification no longer current.
func init() {
	On("merge.completed", func(s *Snapshot, e eventlog.Event) {
		id := e.Subject["feature"]
		f := s.Features[id]
		if f == nil {
			f = &Feature{ID: id}
			s.Features[id] = f
		}
		f.Status = "integrated"
		f.Target = e.Str("target")
		f.MergedAt = e.TS
		f.MergeCommit = e.Str("commit")
	})
	On("pr.created", func(s *Snapshot, e eventlog.Event) {
		if f := s.Features[e.Subject["feature"]]; f != nil {
			f.PR, f.PRURL, f.PRHead, f.PRState = e.Int("number"), e.Str("url"), e.Str("head"), "open"
		}
	})
	On("pr.closed", func(s *Snapshot, e eventlog.Event) {
		if f := s.Features[e.Subject["feature"]]; f != nil {
			f.PRState = "closed"
		}
	})
	// A pull request a human merged on GitHub is the approval (channel github-pr) and the merge of the feature.
	On("pr.merged", func(s *Snapshot, e eventlog.Event) {
		id := e.Subject["feature"]
		f := s.Features[id]
		if f == nil {
			f = &Feature{ID: id}
			s.Features[id] = f
		}
		f.Status, f.PRState = "integrated", "merged"
		f.Target = e.Str("target")
		f.MergedAt = e.TS
		f.MergeCommit = e.Str("commit")
		for _, t := range s.Tasks {
			if t.Feature == id {
				t.Approved, t.Approval = true, "github-pr#"+strconv.Itoa(e.Int("number"))
			}
		}
	})
	On("feature.updated", func(s *Snapshot, e eventlog.Event) {
		f := s.Features[e.Subject["feature"]]
		if f == nil || f.Status == "integrated" {
			return
		}
		if t := e.Str("target"); t != "" {
			f.Target = t
		}
		if f.Status == "verified" {
			f.Status = "started"
		}
	})
}
