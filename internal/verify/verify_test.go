package verify_test

import (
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

const tap = `TAP version 14
1..5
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
