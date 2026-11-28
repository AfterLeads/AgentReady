package main

import (
	"bytes"
	"strings"
	"testing"
)

func testTester(r *fakeRunner, profile string, profErr error) tester {
	r.set("go test", "ok  ./...", nil)
	return tester{
		run:     r,
		profile: func() (string, error) { return profile, profErr },
		thresholds: map[string]int{
			"total": 85,
			"github.com/AfterLeads/AgentReady/internal/brand": 90,
		},
	}
}

const fullProfile = "mode: set\n" +
	"github.com/AfterLeads/AgentReady/internal/brand/brand.go:1.2,1.5 2 1\n" +
	"github.com/AfterLeads/AgentReady/internal/brand/brand.go:2.2,2.5 2 1\n"

func TestTestCommandPassesWhenTestsAndCoverageMeetThresholds(t *testing.T) {
	r := newFakeRunner()
	r.set("go env", "1", nil) // race detector available
	var log bytes.Buffer
	if code := testTester(r, fullProfile, nil).runTest(&log); code != 0 {
		t.Fatalf("green tests with full coverage must exit 0, log:\n%s", log.String())
	}
	if !strings.Contains(log.String(), "coverage thresholds met") {
		t.Fatalf("log lacks the success line:\n%s", log.String())
	}
	if !strings.Contains(log.String(), "-race") {
		t.Fatalf("race detector available must add -race, log:\n%s", log.String())
	}
}

func TestTestCommandFailsWhenATestFails(t *testing.T) {
	r := newFakeRunner()
	r.set("go test", "FAIL internal/x", errBoom)
	var log bytes.Buffer
	if code := testTester(r, fullProfile, nil).runTest(&log); code != 1 || !strings.Contains(log.String(), "FAIL internal/x") {
		t.Fatalf("failing tests must exit 1 with the output, exit=%d log:\n%s", code, log.String())
	}
}

func TestTestCommandFailsBelowThresholds(t *testing.T) {
	r := newFakeRunner()
	profile := "mode: set\n" +
		"github.com/AfterLeads/AgentReady/internal/brand/brand.go:1.2,1.5 4 1\n" +
		"github.com/AfterLeads/AgentReady/internal/brand/brand.go:2.2,2.5 4 0\n" // 4 of 8 statements: 50 %
	var log bytes.Buffer
	if code := testTester(r, profile, nil).runTest(&log); code != 1 ||
		!strings.Contains(log.String(), "internal/brand coverage") || !strings.Contains(log.String(), "total coverage") {
		t.Fatalf("below-threshold coverage must fail naming package and total, exit=%d log:\n%s", code, log.String())
	}
}

func TestTestCommandSkipsRaceWithoutCgo(t *testing.T) {
	r := newFakeRunner()
	r.set("go env", "CGO_ENABLED=0", nil)
	var log bytes.Buffer
	if code := testTester(r, fullProfile, nil).runTest(&log); code != 0 || !strings.Contains(log.String(), "race detector skipped") {
		t.Fatalf("CGO_ENABLED=0 must skip the race detector, exit=%d log:\n%s", code, log.String())
	}
}

func TestTestCommandFailsOnProfileError(t *testing.T) {
	r := newFakeRunner()
	var log bytes.Buffer
	if code := testTester(r, "", errBoom).runTest(&log); code != 1 || !strings.Contains(log.String(), "coverage profile") {
		t.Fatalf("profile error must fail, exit=%d log:\n%s", code, log.String())
	}
}

func TestRunVerifyStepsAggregatesBothResults(t *testing.T) {
	var log bytes.Buffer
	ok := func() int { return 0 }
	bad := func() int { return 1 }
	if code := runVerifySteps(&log, ok, ok); code != 0 || !strings.Contains(log.String(), "verify: ok") {
		t.Fatalf("both green must exit 0, log:\n%s", log.String())
	}
	log.Reset()
	if code := runVerifySteps(&log, ok, bad); code != 1 || !strings.Contains(log.String(), "verify: FAILED") {
		t.Fatalf("any failure must exit 1, log:\n%s", log.String())
	}
}
