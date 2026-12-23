package guard

import (
	"strings"
	"testing"
)

// TestLazyCommandsByRole: the reviewer runs the question hunt and seals tests, the implementer cannot; the person's
// steps (answers, waivers, the checkpoint, a rescue hint) are no agent's; reading the run is anyone's.
func TestLazyCommandsByRole(t *testing.T) {
	cases := []struct {
		cmd                   string
		implementer, reviewer bool
	}{
		{"interview status", true, true},
		{"interview ask --topic money Q", true, true},
		{"interview round --found 0", false, true},
		{"interview settle money --by answer --note x", true, false},
		{"tests seal --feature F --hidden t.go", false, true},
		{"tests run-sealed F", true, true},
		{"production bar", true, true},
		{"production evidence PB-CI --note x", true, false},
		{"lazy next", true, true},
		{"lazy report", true, true},
		{"lazy rescue", true, true},
		{"feature mutate F", true, true},
		{"mandate show", true, true},
	}
	for _, c := range cases {
		s := Segment{Program: "agentready", Args: strings.Fields(c.cmd)}
		if _, ok := engineRole(Implementer, s); ok != c.implementer {
			t.Errorf("implementer %q: allowed %v, want %v", c.cmd, ok, c.implementer)
		}
		if _, ok := engineRole(Reviewer, s); ok != c.reviewer {
			t.Errorf("reviewer %q: allowed %v, want %v", c.cmd, ok, c.reviewer)
		}
	}
	for _, cmd := range []string{"interview answer 1 yes", "production waive PB-CI --reason x", "mandate checkpoint", "lazy rescue --hint x"} {
		if c := engineClass(Segment{Program: "agentready", Args: strings.Fields(cmd)}); c != classHuman {
			t.Errorf("%q is %s, want the person's", cmd, c)
		}
	}
}
