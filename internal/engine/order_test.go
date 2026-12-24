package engine

import (
	"strings"
	"testing"
)

// TestNewestFirstOrdersByNumber: run folders are listed newest first by their number, past four digits too, so the
// latest run of a gate is the one the progress view and the flaky comparison read.
func TestNewestFirstOrdersByNumber(t *testing.T) {
	ids := []string{"AR-RUN-9999", "AR-RUN-0002", "AR-RUN-10000", "AR-RUN-0010", "AR-RUN-10001"}
	newestFirst(ids)
	if got := strings.Join(ids, " "); got != "AR-RUN-10001 AR-RUN-10000 AR-RUN-9999 AR-RUN-0010 AR-RUN-0002" {
		t.Fatal(got)
	}
}

// TestSkipPatternsFindSkippedTests: the D7 patterns find the usual ways a framework skips a test, table-driven and
// with a reason included, and leave ordinary code alone.
func TestSkipPatternsFindSkippedTests(t *testing.T) {
	for _, line := range []string{`t.Skip("later")`, `t.SkipNow()`, `@pytest.mark.skipif(True, reason="x")`, `it.skip("works", () => {})`,
		"it.skip.each([[1]])('adds %i', (a) => {})", "test.skip.each`a`('x', () => {})", `xit("works")`, `xtest.each([1])("x", f)`,
		`this.skip()`, `#[ignore = "slow"]`, `#[ignore]`, `[Ignore("flaky")]`, `[Fact(Skip = "x")]`, `@Disabled("x")`} {
		if !skipPatterns.MatchString(line) {
			t.Errorf("not seen as a skipped test: %s", line)
		}
	}
	for _, line := range []string{`skipWhitespace(r)`, `it("skips nothing", () => {})`, `exit(0)`, `#[test]`} {
		if skipPatterns.MatchString(line) {
			t.Errorf("seen as a skipped test: %s", line)
		}
	}
}

// TestRefusalSignatureIsStableAcrossAttempts: the same D6 or D7 failure judged in another run, or found again in a
// later commit, has the same signature, so a repeated failure is counted as one.
func TestRefusalSignatureIsStableAcrossAttempts(t *testing.T) {
	a := refusalSignature(6, []string{"AR-AC-0001 has no passing test named after it in AR-RUN-0004: name a test after it"}, "AR-RUN-0004")
	b := refusalSignature(6, []string{"AR-AC-0001 has no passing test named after it in AR-RUN-0007: name a test after it"}, "AR-RUN-0007")
	if a != b {
		t.Fatalf("D6: %q != %q", a, b)
	}
	c := refusalSignature(7, []string{`x.go:3 adds the placeholder "TODO" (3f2a91c)`}, "AR-RUN-0004")
	d := refusalSignature(7, []string{`x.go:3 adds the placeholder "TODO" (9b0c1d2)`}, "AR-RUN-0007")
	if c != d || a == c {
		t.Fatalf("D7: %q, %q", c, d)
	}
}
