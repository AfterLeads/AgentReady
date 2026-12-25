package state

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/eventlog"
)

// TestACheckpointClearsOnlyWhatItLists: a merge recorded while the person read the list stays unseen.
func TestACheckpointClearsOnlyWhatItLists(t *testing.T) {
	unseen := []string{"AR-FEAT-0001 T1 approve", "AR-FEAT-0002 T2 checkpoint"}
	for features, want := range map[string]string{"AR-FEAT-0001 T1 approve": "AR-FEAT-0002 T2 checkpoint", "": "AR-FEAT-0001 T1 approve|AR-FEAT-0002 T2 checkpoint"} {
		list := []any{}
		if features != "" {
			list = append(list, features)
		}
		if got := strings.Join(Unlooked(unseen, eventlog.Event{Data: map[string]any{"features": list}}), "|"); got != want {
			t.Errorf("%q: %q, want %q", features, got, want)
		}
	}
	if got := Unlooked(unseen, eventlog.Event{Data: map[string]any{}}); got != nil {
		t.Errorf("an event without a list clears everything: %v", got)
	}
}
