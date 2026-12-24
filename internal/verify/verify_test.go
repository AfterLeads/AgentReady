package verify_test

import (
	"math"
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/verify"
)

var pattern = regexp.MustCompile(`AR[-_]AC[-_][0-9]{4,}`)

const junit = `<?xml version="1.0" encoding="UTF-8"?>
<testsuites>
  <testsuite name="auth">
    <testcase classname="auth.Login" name="test_AR_AC_0001_signs_in" time="0.1"/>
    <testcase classname="auth.Login" name="test_AR-AC-0002_rejects_bad_password"><failure message="boom">trace</failure></testcase>
    <testcase classname="auth.Login" name="test_AR_AC_0003_later"><skipped/></testcase>
    <testsuite name="nested">
      <testcase classname="auth.Logout" name="AR_AC_0002_also_passes"/>
      <testcase classname="auth.Logout" name="test_AR_AC_0004_error"><error message="x"/></testcase>
    </testsuite>
  </testsuite>
</testsuites>`

const gotest = `{"Action":"start","Package":"example.com/auth"}
{"Action":"run","Package":"example.com/auth","Test":"TestAR_AC_0001_SignsIn"}
{"Action":"output","Package":"example.com/auth","Test":"TestAR_AC_0001_SignsIn","Output":"=== RUN\n"}
{"Action":"pass","Package":"example.com/auth","Test":"TestAR_AC_0001_SignsIn","Elapsed":0.01}
{"Action":"fail","Package":"example.com/auth","Test":"TestAR_AC_0002_Rejects/bad_password","Elapsed":0.01}
{"Action":"skip","Package":"example.com/auth","Test":"TestAR_AC_0003_Later"}
# example.com/broken
broken/x.go:3:1: syntax error
{"Action":"fail","Package":"example.com/auth","Elapsed":0.02}`

// The plan counts the four top-level tests; the indented line is a subtest.
const tap = `TAP version 14
1..4
ok 1 - AR-AC-0001 signs in
not ok 2 - AR-AC-0002 rejects a bad password
ok 3 - AR-AC-0003 later # SKIP not yet
not ok 4 - AR-AC-0004 flaky thing # TODO known
    ok 1 - AR_AC_0005 subtest
`

func TestAR_AC_04211_ParsersMapCriteriaFromPassingTests(t *testing.T) {
	for _, c := range []struct {
		parser, data      string
		covered, failing  string
		passed, failed, n int
	}{
		{"junit", junit, "AR-AC-0001", "AR-AC-0002,AR-AC-0004", 2, 2, 5},
		{"gotest", gotest, "AR-AC-0001", "AR-AC-0002", 1, 1, 3},
		{"tap", tap, "AR-AC-0001,AR-AC-0005", "AR-AC-0002", 2, 1, 5},
	} {
		rs, err := verify.Parse(c.parser, []byte(c.data))
		if err != nil {
			t.Fatalf("%s: %v", c.parser, err)
		}
		if len(rs) != c.n {
			t.Fatalf("%s: %d results: %+v", c.parser, len(rs), rs)
		}
		n := verify.Count(rs)
		if n.Passed != c.passed || n.Failed != c.failed {
			t.Fatalf("%s: counts %+v", c.parser, n)
		}
		got := verify.MapCriteria(rs, pattern)
		// A criterion with a failing test is not covered, even when another test naming it passed (junit 0002).
		if strings.Join(got.Covered, ",") != c.covered || strings.Join(got.Failing, ",") != c.failing {
			t.Fatalf("%s: covered %v failing %v", c.parser, got.Covered, got.Failing)
		}
	}
	// The fallback scan finds identifiers in test files, in either spelling.
	files := map[string][]byte{"a_test.go": []byte("// AR_AC_0007\nfunc TestX() {} // ar-ac-0008 is not matched"), "b.spec.ts": []byte("it('AR-AC-0009 works')")}
	if got := strings.Join(verify.ScanFiles(files, pattern), ","); got != "AR-AC-0007,AR-AC-0009" {
		t.Fatal(got)
	}
	m := verify.Merge(verify.Criteria{Covered: []string{"AR-AC-0001", "AR-AC-0002"}}, verify.Criteria{Failing: []string{"AR-AC-0002"}})
	if strings.Join(m.Covered, ",") != "AR-AC-0001" || strings.Join(m.Failing, ",") != "AR-AC-0002" {
		t.Fatalf("merge: %+v", m)
	}
	for _, bad := range []struct{ parser, data string }{{"junit", "not xml"}, {"gotest", "plain text"}, {"tap", "nothing here"}, {"xml", ""}} {
		if _, err := verify.Parse(bad.parser, []byte(bad.data)); err == nil {
			t.Fatalf("%s accepted %q", bad.parser, bad.data)
		}
	}
	if rs, err := verify.Parse("none", []byte("x")); err != nil || rs != nil {
		t.Fatal("none parses nothing")
	}
}

func TestAR_AC_04221_CoverageParsersThresholdAndRatchet(t *testing.T) {
	gocover := "mode: set\nexample.com/a/a.go:3.1,5.2 3 1\nexample.com/a/a.go:6.1,8.2 1 0\nexample.com/a/a.go:6.1,8.2 1 1\nexample.com/a/b.go:1.1,2.2 4 0\n"
	lcov := "TN:\nSF:a.js\nDA:1,1\nDA:2,0\nLF:2\nLH:1\nend_of_record\nSF:b.js\nDA:1,3\nDA:2,1\nDA:3,0\nend_of_record\n"
	cob := `<?xml version="1.0"?><!DOCTYPE coverage SYSTEM "x"><coverage line-rate="0.5" lines-covered="3" lines-valid="4" version="1"><packages/></coverage>`
	for _, c := range []struct {
		format, data string
		want         float64
	}{{"gocover", gocover, 50}, {"lcov", lcov, 60}, {"cobertura", cob, 75}, {"cobertura", `<coverage line-rate="0.825">`, 82.5}} {
		got, err := verify.ParseCoverage(c.format, []byte(c.data))
		if err != nil || verify.Round2(got) != c.want {
			t.Fatalf("%s: %v %v, want %v", c.format, got, err, c.want)
		}
	}
	for _, bad := range []struct{ format, data string }{{"gocover", "a.go:1.1,2.2 1 1"}, {"gocover", "mode: set\nbad line"}, {"lcov", "nothing"}, {"cobertura", "<x/>"}, {"jacoco", ""}} {
		if _, err := verify.ParseCoverage(bad.format, []byte(bad.data)); err == nil {
			t.Fatalf("%s accepted %q", bad.format, bad.data)
		}
	}
	base := 80.0
	if why := verify.CheckCoverage(79.99, 80, false, nil); !strings.Contains(why, "below the minimum 80%") {
		t.Fatal(why)
	}
	if why := verify.CheckCoverage(80, 80, true, &base); why != "" {
		t.Fatal(why)
	}
	if why := verify.CheckCoverage(85, 0, true, ptr(85.5)); !strings.Contains(why, "below 85.5% at the target branch") {
		t.Fatal(why)
	}
	if why := verify.CheckCoverage(10, 0, true, nil); why != "" {
		t.Fatal("no baseline, no ratchet failure")
	}
}

// A failure the exit code may hide (the gate pipes its output) still fails the parsed results: a go package that
// failed without a failing test, a TAP "Bail out!", and a TAP run that reports fewer tests than its plan.
func TestParsersCountFailuresOutsideTests(t *testing.T) {
	for _, c := range []struct{ parser, data, failing string }{
		{"gotest", `{"Action":"run","Package":"example.com/a","Test":"TestA"}
{"Action":"pass","Package":"example.com/a","Test":"TestA"}
{"Action":"pass","Package":"example.com/a"}
{"Action":"output","Package":"example.com/b","Output":"panic: boom\n"}
{"Action":"fail","Package":"example.com/b"}`, "example.com/b.(package)"},
		{"tap", "1..3\nok 1 - a\nBail out! database is down\n", "Bail out! database is down,plan 1..3 but 1 tests reported"},
		{"tap", "TAP version 14\n1..3\nok 1 - a\nok 2 - b\n", "plan 1..3 but 2 tests reported"},
	} {
		rs, err := verify.Parse(c.parser, []byte(c.data))
		if err != nil {
			t.Fatalf("%s: %v", c.parser, err)
		}
		if got := strings.Join(verify.Failing(rs), ","); got != c.failing {
			t.Errorf("%s: failing %q, want %q (%+v)", c.parser, got, c.failing, rs)
		}
	}
	// A package whose failure a failing test already explains adds nothing, and a complete plan adds nothing.
	for _, c := range []struct{ parser, data string }{
		{"gotest", gotest},
		{"tap", "1..2\nok 1 - a\n    1..1\n    ok 1 - sub\nok 2 - b\n"},
		{"tap", "1..0 # SKIP nothing to do\n"},
	} {
		rs, err := verify.Parse(c.parser, []byte(c.data))
		if err != nil {
			t.Fatalf("%s: %v", c.parser, err)
		}
		for _, f := range verify.Failing(rs) {
			if strings.Contains(f, "(package)") || strings.HasPrefix(f, "plan ") {
				t.Errorf("%s: unexpected failure %q", c.parser, f)
			}
		}
	}
}

// A coverage report whose value is not a percentage (NaN, an infinity, a rate above 1, more lines hit than found,
// negative counts) is refused instead of passing every threshold.
func TestCoverageRejectsImpossibleValues(t *testing.T) {
	for _, bad := range []struct{ format, data string }{
		{"cobertura", `<coverage line-rate="NaN">`},
		{"cobertura", `<coverage line-rate="+Inf">`},
		{"cobertura", `<coverage line-rate="85">`},
		{"cobertura", `<coverage line-rate="-0.5">`},
		{"cobertura", `<coverage lines-covered="9" lines-valid="4">`},
		{"lcov", "SF:a.js\nLF:2\nLH:9\nend_of_record\n"},
		{"lcov", "SF:a.js\nLF:-2\nLH:-1\nend_of_record\n"},
		{"gocover", "mode: set\na.go:1.1,2.2 -5 1\na.go:3.1,4.2 10 0\n"},
	} {
		if v, err := verify.ParseCoverage(bad.format, []byte(bad.data)); err == nil {
			t.Errorf("%s accepted %q as %v", bad.format, bad.data, v)
		}
	}
	if why := verify.CheckCoverage(math.NaN(), 80, false, nil); why == "" {
		t.Fatal("NaN coverage passed the minimum")
	}
}

func TestFlakyComparisonAndVersions(t *testing.T) {
	a := []verify.TestResult{{Name: "A", Status: verify.Pass}, {Name: "B", Status: verify.Fail}, {Name: "C", Status: verify.Pass}}
	b := []verify.TestResult{{Name: "A", Status: verify.Pass}, {Name: "B", Status: verify.Pass}, {Name: "D", Status: verify.Pass}}
	if got := strings.Join(verify.Differing(a, b), ","); got != "B,C,D" {
		t.Fatal(got)
	}
	for out, want := range map[string]string{"go version go1.27.5 linux/amd64": "1.27.5", "v22.11.0\n": "22.11.0", "golangci-lint has version 2.15.0 built": "2.15.0", "custom": "custom"} {
		if got := verify.ExtractVersion(out); got != want {
			t.Fatalf("%q: %q", out, got)
		}
	}
	for _, c := range []struct {
		v, pin string
		ok     bool
	}{{"1.27.5", "1.27.5", true}, {"1.27.5", "1.27", true}, {"1.270.1", "1.27", false}, {"1.28.0", "v1.27", false}, {"2.0.0", "", true}} {
		if verify.PinMatches(c.v, c.pin) != c.ok {
			t.Errorf("%s vs %s", c.v, c.pin)
		}
	}
	if verify.Pct(83.3333) != "83.33%" {
		t.Fatal(verify.Pct(83.3333))
	}
}

func ptr(f float64) *float64 { return &f }
