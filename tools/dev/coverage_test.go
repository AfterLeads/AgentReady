package main

import (
	"strings"
	"testing"
)

// AR-AC-00131: the development test command fails below the configured coverage thresholds.
func TestAR_AC_00131_TestCommandFailsBelowCoverageThresholds(t *testing.T) {
	profile := strings.Join([]string{
		"mode: set",
		"github.com/x/repo/internal/a/a.go:1.2,1.5 2 1",
		"github.com/x/repo/internal/a/a.go:3.2,3.5 2 0",
		"github.com/x/repo/internal/b/b.go:1.2,1.5 2 1",
		"github.com/x/repo/internal/b/b.go:2.2,2.5 2 0",
	}, "\n")
	// 8 statements: internal/a 50 %, internal/b 50 %, total 50 %. Threshold keys are import paths,
	// exactly as they appear in the profile.
	below := map[string]int{"total": 85, "github.com/x/repo/internal/a": 90}
	failures, err := coverageCheck(profile, below)
	if err != nil {
		t.Fatalf("well-formed profile must parse: %v", err)
	}
	if len(failures) != 2 || !strings.Contains(failures[0], "total") ||
		!strings.Contains(failures[1], "internal/a") {
		t.Fatalf("below-threshold must fail for total and internal/a, got %v", failures)
	}
	at := map[string]int{"total": 50, "github.com/x/repo/internal/a": 50, "github.com/x/repo/internal/b": 60}
	if failures, _ = coverageCheck(profile, at); len(failures) != 1 || !strings.Contains(failures[0], "internal/b") {
		t.Fatalf("at-threshold must pass except unmet internal/b, got %v", failures)
	}
	empty := strings.Join([]string{"mode: set", "github.com/x/repo/internal/empty/empty.go:1.1,1.2 0 1"}, "\n")
	if failures, _ = coverageCheck(empty, map[string]int{"total": 85, "github.com/x/repo/internal/empty": 90}); len(failures) != 0 {
		t.Fatalf("a package without statements must pass, got %v", failures)
	}
	if _, err := coverageCheck("garbage", map[string]int{"total": 60}); err == nil {
		t.Fatal("a malformed profile must be an error, not a silent pass")
	}
	// The same block reported by two test binaries merges with an OR of its counts, exactly like
	// `go tool cover` treats merged profiles. The denominator proves the statements are counted once:
	// 2 (covered, duplicated) + 6 (uncovered) = 8 statements, 25 %.
	dup := strings.Join([]string{
		"mode: set",
		"github.com/x/repo/internal/a/a.go:1.2,1.5 2 0",
		"github.com/x/repo/internal/a/a.go:1.2,1.5 2 1",
		"github.com/x/repo/internal/a/a.go:2.2,2.5 6 0",
	}, "\n")
	if failures, _ := coverageCheck(dup, map[string]int{"total": 25}); len(failures) != 0 {
		t.Fatalf("a duplicated covered block must merge once (25 %% exactly), got %v", failures)
	}
	if failures, _ := coverageCheck(dup, map[string]int{"total": 26}); len(failures) != 1 {
		t.Fatalf("25 %% must fail a 26 %% threshold, got %v", failures)
	}
}
