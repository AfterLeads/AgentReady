package engine_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// A cell's test name is searched for in the code as one fixed string; a line break in it would turn it into several
// patterns, so a name that exists nowhere would count as found through the other line.
func TestProductionCellRefusesATestNameWithALineBreak(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	r.Must(t, "production", "matrix", "--roles", "member", "--resources", "invoice", "--actions", "read")
	res := r.Run("production", "cell", "member:invoice:read", "--expect", "deny", "--test", "TestNoSuchTest\nfunc")
	if res.Code == 0 {
		t.Fatalf("a test name with a line break was accepted:\n%s", res.Stdout)
	}
	if !strings.Contains(res.Stderr+res.Stdout, "--test") {
		t.Fatalf("the refusal does not name --test:\n%s\n%s", res.Stdout, res.Stderr)
	}
	r.Must(t, "production", "cell", "member:invoice:read", "--expect", "deny", "--test", "TestNoSuchTest")
	out := r.Must(t, "production", "matrix").Stdout
	if !strings.Contains(out, "test not found in the code: member:invoice:read (TestNoSuchTest)") {
		t.Fatalf("a missing test is not reported:\n%s", out)
	}
}
