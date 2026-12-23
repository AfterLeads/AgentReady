package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

const adoptRequirements = `# Product requirements

Old notes mention PRD-9, which was never written down as a row.

| ID | Requirement | Priority |
|----|-------------|----------|
| PRD-1 | The user can export a report as CSV | Must |
| PRD-2 | The export finishes within 5 seconds for 10k rows | High |
| PRD-3 | The user can schedule a weekly export | Could |

` + "```" + `
| PRD-77 | inside a code fence, not a row |
` + "```" + `
`

const adoptCriteria = `# Acceptance

| ID | Requirement | Criterion |
|----|-------------|-----------|
| AC-1 | PRD-1 | Given a report, when the user exports it, then a CSV file downloads |
| AC-2 | PRD-1 | Given an empty report, when the user exports it, then the CSV has only the header |
| AC-3 | PRD-2 | Given 10k rows, when the user exports, then the file is ready within 5 seconds |
`

func TestAR_AC_02131_AdoptImportsTablesWithAliasesAndChecksLoss(t *testing.T) {
	p := newProject(t, false)
	testkit.WriteFile(t, p.dir, "docs/requirements.md", adoptRequirements)
	testkit.WriteFile(t, p.dir, "docs/acceptance.md", adoptCriteria)

	dryRes := p.r.Run("adopt", "import", "docs/requirements.md", "docs/acceptance.md", "--dry-run", "--json")
	dry := data(t, dryRes)
	if dry == nil {
		t.Fatalf("dry run: %s", dryRes.Stdout)
	}
	if got := len(dry["created"].([]any)); got != 6 {
		t.Fatalf("dry run plans %d items, want 6: %v", got, dry["created"])
	}
	if _, err := os.Stat(filepath.Join(p.dir, ".agentready", "analysis", "adoption.json")); err == nil {
		t.Fatal("a dry run must change nothing")
	}

	res := p.r.Run("adopt", "import", "docs/requirements.md", "docs/acceptance.md", "--json")
	if code, _ := errOf(t, res); code != "AR-E0851" || res.Code != 1 {
		t.Fatalf("an unmapped identifier fails the loss check with exit 1, got %s exit %d\n%s", code, res.Code, res.Stdout)
	}
	d := data(t, res)
	counts := d["counts"].(map[string]any)
	for k, want := range map[string]float64{"source_requirements": 3, "requirements": 3, "source_criteria": 3, "criteria": 3, "mapped": 6} {
		if counts[k] != want {
			t.Errorf("counts[%s] = %v, want %v (%v)", k, counts[k], want, counts)
		}
	}
	unmapped := d["unmapped"].([]any)
	if len(unmapped) != 1 || unmapped[0].(map[string]any)["id"] != "PRD-9" || unmapped[0].(map[string]any)["line"] != float64(3) {
		t.Fatalf("the loss check lists PRD-9 at docs/requirements.md:3, got %v", unmapped)
	}
	byID := map[string]map[string]any{}
	for _, x := range d["created"].([]any) {
		m := x.(map[string]any)
		byID[m["source"].(string)] = m
	}
	req := byID["PRD-1"]
	text := vaultFile(t, p.dir, req["file"].(string))
	for _, want := range []string{"aliases: [PRD-1]", "aliases: [AC-1]", "aliases: [AC-2]", "priority: must", "type: doc", "docs/requirements.md:7", "a CSV file downloads"} {
		if !strings.Contains(text, want) {
			t.Errorf("%s lacks %q:\n%s", req["file"], want, text)
		}
	}
	if !strings.Contains(vaultFile(t, p.dir, byID["PRD-2"]["file"].(string)), "priority: must") {
		t.Error("High maps to must")
	}
	if !strings.Contains(vaultFile(t, p.dir, "analysis/adoption.md"), "PRD-9 (docs/requirements.md:3)") {
		t.Error("the adoption report lists the unmapped identifier")
	}
	p.r.Must(t, "lint")

	// Repeating the import adds nothing; dropping the stray identifier passes the check.
	again := data(t, p.r.Run("adopt", "import", "docs/requirements.md", "docs/acceptance.md", "--json"))
	if len(again["created"].([]any)) != 0 {
		t.Fatalf("a repeated import creates nothing, got %v", again["created"])
	}
	if res := p.r.Run("adopt", "drop", "PRD-9", "--json"); res.Code != 2 {
		t.Fatalf("a drop needs a reason, exit %d", res.Code)
	}
	d = data(t, p.r.Must(t, "adopt", "drop", "PRD-9", "--reason", "folded into PRD-1", "--json"))
	if len(d["unmapped"].([]any)) != 0 || d["dropped"].(map[string]any)["PRD-9"] != "folded into PRD-1" {
		t.Fatalf("after the drop nothing is unmapped: %v", d)
	}
	d = data(t, p.r.Must(t, "adopt", "check", "--json"))
	if src := d["sources"].([]any); len(src) != 2 || src[0] != filepath.ToSlash("docs/acceptance.md") {
		t.Fatalf("the check reads the adopted sources by default: %v", src)
	}
}

// TestAdoptReadsSpecKitAndOpenSpec: plans written with Spec Kit and OpenSpec are read as their lists, with
// identifiers that keep features and capabilities apart, the open questions listed and removed requirements left out.
func TestAdoptReadsSpecKitAndOpenSpec(t *testing.T) {
	p := newProject(t, false)
	testkit.WriteFile(t, p.dir, "specs/003-sign-in/spec.md", "# Feature Specification: Sign in\n\n## User Scenarios & Testing\n\n"+
		"### User Story 1 - Sign in with email (Priority: P1)\n\nA returning user signs in.\n\n**Acceptance Scenarios**:\n\n"+
		"1. **Given** a registered user, **When** they enter the right password, **Then** they see their dashboard\n\n"+
		"## Requirements\n\n### Functional Requirements\n\n- **FR-001**: System MUST lock an account after five wrong passwords\n"+
		"- **FR-002**: System MUST keep sessions for [NEEDS CLARIFICATION: session length not specified]\n")
	testkit.WriteFile(t, p.dir, "openspec/specs/billing/spec.md", "# billing\n\n### Requirement: Invoice export\nThe system SHALL export invoices as PDF.\n\n"+
		"#### Scenario: Export one invoice\n- **WHEN** the user clicks Export\n- **THEN** a PDF downloads\n\n"+
		"## REMOVED Requirements\n\n### Requirement: Fax invoices\nNobody faxes.\n")
	res := p.r.Run("adopt", "import", "specs/003-sign-in/spec.md", "openspec/specs/billing/spec.md", "--json")
	if res.Code != 0 {
		t.Fatalf("adopt import: %d %s", res.Code, res.Stdout)
	}
	d := data(t, res)
	var sources []string
	for _, x := range d["created"].([]any) {
		sources = append(sources, x.(map[string]any)["source"].(string))
	}
	if got := strings.Join(sources, " "); got != "SK003-US-1 SK003-US-1-AC-1 SK003-FR-001 SK003-FR-002 OS-BILLING-1 OS-BILLING-1-S-1" {
		t.Fatalf("created: %s", got)
	}
	if toJSON(d["formats"]) != `{"openspec/specs/billing/spec.md":"openspec","specs/003-sign-in/spec.md":"spec-kit"}` {
		t.Fatalf("formats: %v", d["formats"])
	}
	if q := toJSON(d["clarifications"]); !strings.Contains(q, "session length not specified") || !strings.Contains(toJSON(d["removed"]), "Fax invoices") {
		t.Fatalf("questions %s, removed %v", q, d["removed"])
	}
	out := p.r.Must(t, "adopt", "import", "specs/003-sign-in/spec.md", "openspec/specs/billing/spec.md").Stdout
	if !strings.Contains(out, "Imported 0 requirements") || !strings.Contains(out, "read as spec-kit") || !strings.Contains(out, "open question: specs/003-sign-in/spec.md: session length") {
		t.Fatalf("a second import:\n%s", out)
	}
	if chk := p.r.Must(t, "adopt", "check").Stdout; !strings.Contains(chk, "0 unmapped") {
		t.Fatalf("the loss check:\n%s", chk)
	}
}
