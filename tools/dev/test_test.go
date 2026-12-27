package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

func TestTheTestCommandNamesTestkitsVariables(t *testing.T) {
	if shardEnv != testkit.ShardEnv || coverDirEnv != testkit.CoverDirEnv {
		t.Fatalf("%s and %s are not testkit's %s and %s", shardEnv, coverDirEnv, testkit.ShardEnv, testkit.CoverDirEnv)
	}
}

// Every package runs exactly once, and the slow one in all of its parts.
func TestAFullRunCoversEveryPackageAndEveryPart(t *testing.T) {
	other := []string{module + "/internal/a", module + "/internal/climate", module + "/test/arch"}
	first, split := planTests([]string{other[0], splitPackage, other[1], other[2]}, 3)
	if !slices.Equal(first.pkgs, other) || first.shard != "" {
		t.Fatalf("first: %+v", first)
	}
	var shards []string
	for _, r := range split {
		if !slices.Equal(r.pkgs, []string{splitPackage}) {
			t.Fatalf("part: %+v", r)
		}
		shards = append(shards, r.shard)
	}
	if !slices.Equal(shards, []string{"1/3", "2/3", "3/3"}) {
		t.Fatalf("parts: %v", shards)
	}
}

func TestTheNumberOfPartsCanBeSet(t *testing.T) {
	t.Setenv(partsEnv, "")
	if n, err := testParts(); err != nil || n < 1 || n > maxParts {
		t.Fatalf("default: %d %v", n, err)
	}
	t.Setenv(partsEnv, "7")
	if n, err := testParts(); err != nil || n != 7 {
		t.Fatalf("set to 7: %d %v", n, err)
	}
	for _, v := range []string{"0", "-1", "many"} {
		t.Setenv(partsEnv, v)
		if _, err := testParts(); err == nil {
			t.Fatalf("%q is refused", v)
		}
	}
}

func TestTheSummaryCountsWhatThisRunDecided(t *testing.T) {
	events := `{"Action":"run","Package":"p","Test":"TestGood"}
{"Action":"output","Package":"p","Test":"TestGood","Output":"--- PASS\n"}
{"Action":"pass","Package":"p","Test":"TestGood"}
{"Action":"run","Package":"p","Test":"TestElsewhere"}
{"Action":"output","Package":"p","Test":"TestElsewhere","Output":"another part of a split test run (` + testkit.ShardEnv + `) runs this test\n"}
{"Action":"skip","Package":"p","Test":"TestElsewhere"}
{"Action":"run","Package":"p","Test":"TestUnixOnly"}
{"Action":"output","Package":"p","Test":"TestUnixOnly","Output":"needs a POSIX shell\n"}
{"Action":"skip","Package":"p","Test":"TestUnixOnly"}
{"Action":"run","Package":"p","Test":"TestBad"}
{"Action":"output","Package":"p","Test":"TestBad","Output":"got 1, want 2\n"}
{"Action":"fail","Package":"p","Test":"TestBad"}
{"Action":"output","Package":"p","Output":"FAIL\n"}
{"Action":"fail","Package":"p"}
`
	s, report := summarise(strings.NewReader(events))
	if s.count("pass") != 1 || s.count("fail") != 1 || s.count("skip") != 1 {
		t.Fatalf("outcomes: %v", s.tests)
	}
	if !slices.Equal(s.failed, []string{"p TestBad", "p (package)"}) || !strings.Contains(s.detail, "got 1, want 2") {
		t.Fatalf("failed %v:\n%s", s.failed, s.detail)
	}
	// The report holds every other event as it came, and a test only from the part that ran it.
	if r := string(report); strings.Contains(r, "TestElsewhere") || strings.Count(r, "\n") != strings.Count(events, "\n")-3 {
		t.Fatalf("report:\n%s", r)
	}
}

// A run stopped at its time limit fails no test, so the package's failure has to say what happened and in which test.
func TestTheSummarySaysWhyAStoppedRunFailed(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"Action":"run","Package":"p","Test":"TestHangs"}
{"Action":"output","Package":"p","Test":"TestHangs","Output":"=== RUN   TestHangs\n"}
{"Action":"output","Package":"p","Test":"TestHangs","Output":"panic: test timed out after 1h30m0s\n"}
{"Action":"output","Package":"p","Test":"TestHangs","Output":"\trunning tests:\n"}
{"Action":"output","Package":"p","Test":"TestHangs","Output":"\t\tTestHangs (1h29m2s)\n"}
`)
	for range 5000 {
		b.WriteString(`{"Action":"output","Package":"p","Test":"TestHangs","Output":"goroutine 1 [running]\n"}` + "\n")
	}
	b.WriteString(`{"Action":"output","Package":"p","Output":"FAIL\tp\t5400.1s\n"}
{"Action":"fail","Package":"p"}
`)
	s, report := summarise(strings.NewReader(b.String()))
	if !slices.Equal(s.failed, []string{"p (package)"}) {
		t.Fatalf("failed: %v", s.failed)
	}
	if !strings.HasPrefix(s.detail, "      panic: test timed out after 1h30m0s\n") || !strings.Contains(s.detail, "TestHangs (1h29m2s)") {
		t.Fatalf("the detail does not open with the reason:\n%.400s", s.detail)
	}
	if n := strings.Count(s.detail, "\n"); n != maxDetail+1 || !strings.Contains(s.detail, "more lines in the report") {
		t.Fatalf("%d lines of detail", n)
	}
	if n := strings.Count(string(report), "goroutine 1"); n != 5000 {
		t.Fatalf("the report keeps %d of 5000 lines", n)
	}
}

// What the compiler says comes without a package's name, and it is the reason of the failure.
func TestTheSummaryShowsWhyAPackageDoesNotBuild(t *testing.T) {
	events := `{"ImportPath":"p [p.test]","Action":"build-output","Output":"# p [p.test]\n"}
{"ImportPath":"p [p.test]","Action":"build-output","Output":"p/a_test.go:3:2: undefined: nothing\n"}
{"ImportPath":"p [p.test]","Action":"build-fail"}
{"Action":"start","Package":"p"}
{"Action":"output","Package":"p","Output":"FAIL\tp [build failed]\n"}
{"Action":"fail","Package":"p","FailedBuild":"p [p.test]"}
`
	s, report := summarise(strings.NewReader(events))
	if !slices.Equal(s.failed, []string{"p (package)"}) || !strings.Contains(s.detail, "undefined: nothing") || string(report) != events {
		t.Fatalf("failed %v, detail:\n%s\nreport:\n%s", s.failed, s.detail, report)
	}
}

// A go test process that is killed ends no package. Its tests may not count as done.
func TestTheSummaryNamesAPackageThatNeverEnded(t *testing.T) {
	events := `{"Action":"start","Package":"p"}
{"Action":"run","Package":"p","Test":"TestCut"}
{"Action":"output","Package":"p","Test":"TestCut","Output":"half way\n"}
`
	s, report := summarise(strings.NewReader(events))
	if !slices.Equal(s.failed, []string{"p (stopped before its end)"}) || !strings.Contains(s.detail, "half way") || len(s.tests) != 0 {
		t.Fatalf("failed %v, tests %v, detail:\n%s", s.failed, s.tests, s.detail)
	}
	if !strings.Contains(string(report), "TestCut") {
		t.Fatalf("report:\n%s", report)
	}
}

// A program that gives up says why in its last lines.
func TestTheDetailWithoutAPanicIsTheEnd(t *testing.T) {
	lines := make([]string, 100, 101)
	for i := range lines {
		lines[i] = "log\n"
	}
	if d := failureDetail(append(lines, "the reason\n")); !strings.Contains(d, "the reason") || strings.Count(d, "\n") != maxDetail+1 {
		t.Fatalf("detail:\n%s", d)
	}
}

// Every part runs the tests that do not depend on the parts; they count once, and a failure in any part counts.
func TestPartsAddUpWithoutCountingATestTwice(t *testing.T) {
	var all testSummary
	all.add(testSummary{tests: map[string]string{"p A": "pass", "p B": "fail"}, failed: []string{"p B", "p (package)"}, detail: "1"})
	all.add(testSummary{tests: map[string]string{"p A": "pass", "p B": "pass", "p C": "pass"}, detail: "2"})
	all.add(testSummary{tests: map[string]string{"p B": "fail"}, failed: []string{"p B", "p (package)"}})
	if all.count("pass") != 2 || all.count("fail") != 1 || !slices.Equal(all.failed, []string{"p B", "p (package)"}) || all.detail != "12" {
		t.Fatalf("%+v", all)
	}
}

func TestEveryStepRunsAndEveryFailureIsReturned(t *testing.T) {
	var ran []string
	step := func(name string, err error) named {
		return named{name, func() error { ran = append(ran, name); return err }}
	}
	var said strings.Builder // not on the test's own output, where it reads like a failure of the test
	err := everyTo(&said, []named{step("a", errors.New("first")), step("b", nil), step("c", errors.New("last"))})
	if said.String() != "   FAILED a: first\n   FAILED c: last\n" {
		t.Errorf("said %q", said.String())
	}
	if !slices.Equal(ran, []string{"a", "b", "c"}) || err == nil || !strings.Contains(err.Error(), "a: first") || !strings.Contains(err.Error(), "c: last") {
		t.Fatalf("ran %v, error %v", ran, err)
	}
	if err := every([]named{step("d", nil)}); err != nil {
		t.Fatal(err)
	}
}

func TestTheProfilesOfAllPartsCountTogether(t *testing.T) {
	dir := t.TempDir()
	block := module + "/internal/state/a.go:"
	files := map[string]string{
		"1.out": "mode: atomic\n" + block + "1.1,2.2 3 1\n" + block + "3.1,4.2 1 0\n",
		"2.out": "mode: atomic\n" + block + "1.1,2.2 3 0\n" + block + "3.1,4.2 1 5\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(dir, "all.out")
	if err := mergeCoverage([]string{filepath.Join(dir, "1.out"), filepath.Join(dir, "2.out")}, filepath.Join(dir, "none"), out); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := parseCoverage(string(b)); got["internal/state"] != 100 {
		t.Fatalf("each part covers what the other does not: %v\n%s", got, b)
	}
	if err := mergeCoverage([]string{filepath.Join(dir, "missing.out")}, dir, out); err == nil {
		t.Fatal("a part without a profile is an error, not less coverage")
	}
}

// The vulnerability scan needs a database on the network: a scan that cannot run is tried again, a finding is not.
func TestTheVulnerabilityScanIsTriedAgainOnlyWhenItCannotRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for govulncheck is a shell script")
	}
	for name, c := range map[string]struct {
		exits string // of the first scan, the second, …
		runs  int
		ok    bool
	}{
		"clean":                {"0", 1, true},
		"a finding":            {"3 0", 1, false},
		"unreachable once":     {"1 0", 2, true},
		"unreachable, finding": {"1 3 0", 2, false},
		"unreachable":          {"1 1 1 0", 3, false},
	} {
		dir := t.TempDir()
		script := "#!/bin/sh\necho run >> " + filepath.Join(dir, "runs") + "\nset -- " + c.exits + "\nshift $(($(wc -l < " + filepath.Join(dir, "runs") + ") - 1))\nexit $1\n"
		if err := os.WriteFile(filepath.Join(dir, "govulncheck"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		err := govulncheck(0)
		b, _ := os.ReadFile(filepath.Join(dir, "runs"))
		if runs := strings.Count(string(b), "run"); (err == nil) != c.ok || runs != c.runs {
			t.Errorf("%s: %d scans, %v; want %d", name, runs, err, c.runs)
		}
	}
}
