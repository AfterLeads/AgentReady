package cli_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// derived returns the derived status of a requirement from trace --json.
func derived(t *testing.T, r *testkit.Runner, req string) string {
	t.Helper()
	for _, x := range data(t, r.Run("trace", "--json"))["requirements"].([]any) {
		if m := x.(map[string]any); m["requirement"] == req {
			return m["status"].(string)
		}
	}
	t.Fatalf("%s is not traced", req)
	return ""
}

// drift returns the drift lines of trace --json.
func drift(t *testing.T, r *testkit.Runner) string {
	t.Helper()
	b, err := json.Marshal(data(t, r.Run("trace", "--json"))["drift"])
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAR_AC_03181_ImpactListsWhatDependsOnARequirement(t *testing.T) {
	p := newApprovalProject(t, "")
	res := p.r.Must(t, "impact", p.req)
	golden(t, "impact.golden.txt", res.Stdout)
	im := data(t, p.r.Must(t, "impact", p.req, "--json"))
	b, _ := json.Marshal(im)
	for _, want := range []string{p.ac, p.feat, p.task, testName(p.ac), p.review, p.approval} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("impact of %s misses %s: %s", p.req, want, b)
		}
	}
	// A criterion of another requirement of the same feature is not pulled in by the requirement alone.
	if strings.Contains(string(b), p.manual) {
		t.Fatalf("impact of %s reaches %s: %s", p.req, p.manual, b)
	}
	// The task reaches its feature's criteria through its own.
	if b, _ := json.Marshal(data(t, p.r.Must(t, "impact", p.task, "--json"))["criteria"]); !strings.Contains(string(b), p.ac) {
		t.Fatalf("impact of the task: %s", b)
	}
	res = p.r.Run("impact", "AR-REQ-9999", "--json")
	if res.Code != 9 || errCode(t, res) != "AR-E0712" {
		t.Fatalf("unknown identifier: exit %d %s", res.Code, errCode(t, res))
	}
}

func TestAR_AC_03191_DriftReportsUntestedMergedCriteriaAndUnknownIdentifiers(t *testing.T) {
	p := newMergeProject(t)
	p.impl.Must(t, "merge", p.feat)
	p.git(t, "switch", "-q", "main")
	if d := drift(t, p.r); !strings.Contains(d, `"DRF-02"`) || !strings.Contains(d, p.ac+" ("+p.req+") belongs to merged "+p.feat) {
		t.Fatalf("a merged criterion without a passing test at the head is drift: %s", d)
	}
	if d := drift(t, p.r); strings.Contains(d, p.manual) {
		t.Fatalf("a criterion verified by a manual check is not test drift: %s", d)
	}
	old, oldFile := created(t, p.r.Must(t, "new", "req", "--title", "Old export", "--priority", "could",
		"--statement", "The system shall export to the old format.", "--json"))
	fill(t, p.dir, oldFile, "status", "deprecated")
	writeVault(t, p.dir, oldFile, strings.Replace(vaultFile(t, p.dir, oldFile), "status: deprecated\n", "status: deprecated\ndeprecated_reason: replaced by the new format\n", 1))
	testkit.WriteFile(t, p.dir, "internal/auth/legacy_test.go", "package auth\n\n// Covers AR-REQ-9999 and "+old+".\n")
	commit(t, p.dir, "test: legacy", "")
	d := drift(t, p.r)
	for _, want := range []string{"internal/auth/legacy_test.go:3 cites AR-REQ-9999, which the vault does not define",
		"internal/auth/legacy_test.go:3 cites " + old + ", which is deprecated"} {
		if !strings.Contains(d, want) {
			t.Fatalf("missing %q: %s", want, d)
		}
	}
	// The vault itself is never read for citations.
	if strings.Contains(d, ".agentready/") {
		t.Fatalf("the vault was read: %s", d)
	}
	res := p.r.Run("trace")
	if !strings.Contains(res.Stdout, "DRF-03 AR-REQ-9999") {
		t.Fatalf("trace prints the drift:\n%s", res.Stdout)
	}
}

func TestAR_AC_03261_RequirementStatusIsDerivedFromMergesAndEvidence(t *testing.T) {
	p := newMergeProject(t)
	if s := derived(t, p.r, p.req); s == "implemented" || s == "verified" {
		t.Fatalf("before the merge: %s", s)
	}
	p.impl.Must(t, "merge", p.feat)
	p.git(t, "switch", "-q", "main")
	if s := derived(t, p.r, p.req); s != "implemented" {
		t.Fatalf("after the merge: %s", s)
	}
	p.impl.Must(t, "verify")
	if s := derived(t, p.r, p.req); s != "verified" {
		t.Fatalf("after passing evidence at the protected head: %s (drift %s)", s, drift(t, p.r))
	}
	if d := drift(t, p.r); strings.Contains(d, `"DRF-02"`) {
		t.Fatalf("the passing test closes the drift: %s", d)
	}
	if !strings.Contains(vaultFile(t, p.dir, "views/TRACEABILITY.md"), "| "+p.req+" | verified |") {
		t.Fatal("the matrix shows the derived status")
	}
	// A hand-written derived status is a lint error.
	fill(t, p.dir, p.reqFile, "status", "verified")
	res := p.r.Run("lint", "--json")
	if res.Code == 0 || !strings.Contains(res.Stdout+res.Stderr, "REQ-DERIVED") {
		t.Fatalf("hand-written verified: exit %d\n%s", res.Code, res.Stdout)
	}
}
