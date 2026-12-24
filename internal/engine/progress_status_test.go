package engine

import (
	"testing"

	"github.com/afterleads/agentready/internal/state"
)

// An approved task counts as approved in the progress views, as 'task show' reports it; the status was listed but
// never counted.
func TestTaskSummaryCountsApprovedTasks(t *testing.T) {
	cases := []struct {
		ts   *state.Task
		fs   *state.Feature
		want string
	}{
		{nil, nil, "planned"},
		{&state.Task{Work: "done", Review: "passed"}, nil, "reviewed"},
		{&state.Task{Work: "done", Review: "passed", Approved: true, Approval: "AR-APR-0001"}, nil, "approved"},
		{&state.Task{Work: "done", Review: "passed", Approved: true}, &state.Feature{MergedAt: "2026-01-01T00:00:00Z"}, "merged"},
	}
	for _, c := range cases {
		if got := TaskSummary(c.ts, c.fs); got != c.want {
			t.Errorf("TaskSummary(%+v) = %q, want %q", c.ts, got, c.want)
		}
	}
}
