package cli

import (
	"fmt"
	"strings"
	"testing"
)

// TestCapOrientation: a long status keeps its head, says how much it left out and always ends with the next
// command and the file to read.
func TestCapOrientation(t *testing.T) {
	var lines []string
	for i := range 60 {
		lines = append(lines, fmt.Sprintf("Pending  : item %d", i))
	}
	lines = append(lines, "Next     : agentready next", "Read     : .agentready/AGENTREADY.md")
	got := capOrientation(lines)
	if len(got) != MaxOrientationLines {
		t.Fatalf("%d lines, want %d", len(got), MaxOrientationLines)
	}
	if got[len(got)-2] != "Next     : agentready next" || !strings.HasPrefix(got[len(got)-1], "Read") {
		t.Errorf("tail: %q", got[len(got)-2:])
	}
	if want := "More     : 23 more lines in 'agentready status'"; got[len(got)-3] != want {
		t.Errorf("more line: %q", got[len(got)-3])
	}
	if short := capOrientation(lines[:5]); len(short) != 5 {
		t.Errorf("a short status changed: %d", len(short))
	}
}
