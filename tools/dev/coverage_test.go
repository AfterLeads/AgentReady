package main

import (
	"strings"
	"testing"
)

const sampleProfile = `mode: atomic
github.com/afterleads/agentready/internal/state/a.go:1.1,2.2 3 1
github.com/afterleads/agentready/internal/state/a.go:3.1,4.2 1 0
github.com/afterleads/agentready/internal/vault/b.go:1.1,2.2 4 2
github.com/afterleads/agentready/internal/testkit/t.go:1.1,2.2 9 0
`

func TestAR_AC_00131_TheTestCommandFailsBelowTheCoverageThresholds(t *testing.T) {
	got := parseCoverage(sampleProfile)
	if got["internal/state"] != 75 || got["internal/vault"] != 100 || got[""] != 87.5 {
		t.Fatalf("parsed %v", got)
	}
	if _, ok := got["internal/testkit"]; ok {
		t.Fatal("test support counted as product code")
	}
	if p := judgeCoverage(got, map[string]float64{"": 85, "internal/vault": 90}, nil); len(p) != 0 {
		t.Fatalf("met thresholds refused: %v", p)
	}
	p := judgeCoverage(got, map[string]float64{"": 90, "internal/state": 90}, nil)
	if len(p) != 2 || !strings.Contains(p[0], "total 87.5% < 90%") || !strings.Contains(p[1], "internal/state 75.0% < 90%") {
		t.Fatalf("problems %v", p)
	}
}

func TestAR_AC_00132_FinalThresholdsAreMetAndTheBaselineIsRecorded(t *testing.T) {
	t.Chdir("../..")
	base, err := readBaseline(baselineFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(base) == 0 {
		t.Fatalf("%s is missing or empty; run 'go run ./tools/dev test -record'", baselineFile)
	}
	if thresholds[""] < 85 {
		t.Errorf("the overall threshold is %.0f%%, the final target is 85%%", thresholds[""])
	}
	for pkg, min := range thresholds {
		b, ok := base[pkg]
		if !ok {
			t.Errorf("no baseline for %q", or(pkg, "total"))
			continue
		}
		if b < min {
			t.Errorf("%s baseline %.1f%% is below its threshold %.0f%%", or(pkg, "total"), b, min)
		}
	}
	for _, pkg := range critical {
		if thresholds["internal/"+pkg] < 90 {
			t.Errorf("internal/%s has no 90%% threshold", pkg)
		}
	}
	// The ratchet: a fall beyond the slack fails, a fall within it does not.
	got := map[string]float64{"internal/state": 92.0}
	if p := judgeCoverage(got, nil, map[string]float64{"internal/state": 92.4}); len(p) != 0 {
		t.Fatalf("within the slack refused: %v", p)
	}
	if p := judgeCoverage(got, nil, map[string]float64{"internal/state": 93.0}); len(p) != 1 || !strings.Contains(p[0], "fell below its baseline") {
		t.Fatalf("ratchet not enforced: %v", p)
	}
}
