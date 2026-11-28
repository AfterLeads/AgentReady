package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// tester runs the `test` steps: all tests with the race detector where available, then the coverage
// thresholds (AR-NFR-0013). profile supplies the coverage profile; the real profile comes from a
// `go test -coverprofile` run.
type tester struct {
	run        runner
	profile    func() (string, error)
	thresholds map[string]int
}

func (t tester) runTest(log io.Writer) int {
	args := []string{"test", "./..."}
	if raceAvailable(t.run) {
		args = append(args, "-race")
	} else {
		fmt.Fprintln(log, "test: race detector skipped (CGO is disabled on this platform)")
	}
	fmt.Fprintf(log, "test: go %s\n", strings.Join(args, " "))
	if out, err := t.run.Run("go", args...); err != nil {
		fmt.Fprintf(log, "FAIL: tests failed:\n%s\n", out)
		return 1
	}
	profile, err := t.profile()
	if err != nil {
		fmt.Fprintf(log, "FAIL: coverage profile: %v\n", err)
		return 1
	}
	failures, err := coverageCheck(profile, t.thresholds)
	if err != nil {
		fmt.Fprintf(log, "FAIL: coverage: %v\n", err)
		return 1
	}
	if len(failures) > 0 {
		fmt.Fprintf(log, "FAIL: coverage thresholds:\n  - %s\n", strings.Join(failures, "\n  - "))
		return 1
	}
	fmt.Fprintln(log, "test: all tests pass; coverage thresholds met")
	return 0
}

// liveProfile runs `go test ./... -coverpkg=./... -coverprofile=<file>` and returns the profile body.
// The full package set is instrumented (-coverpkg=./...) so the totals match the bootstrap gate.
func liveProfile() (string, error) {
	f, err := os.CreateTemp(".", "coverage-*.out")
	if err != nil {
		return "", err
	}
	name := f.Name()
	defer func() { _ = os.Remove(name) }() // the profile is transient; removal failure is harmless
	if err := f.Close(); err != nil {
		return "", err
	}
	if out, err := exec.Command("go", "test", "./...", "-count=1", "-coverpkg=./...", "-coverprofile="+name).CombinedOutput(); err != nil {
		return "", fmt.Errorf("coverage run failed: %v\n%s", err, out)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func raceAvailable(r runner) bool {
	out, err := r.Run("go", "env", "CGO_ENABLED")
	return err == nil && strings.TrimSpace(out) == "1"
}
