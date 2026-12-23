package items

import (
	"strings"
	"testing"
)

const specKitSample = `# Feature Specification: Sign in

**Feature Branch**: ` + "`003-sign-in`" + `

## User Scenarios & Testing *(mandatory)*

<!--
  IMPORTANT: User stories should be PRIORITIZED.
-->

### User Story 1 - Sign in with email (Priority: P1)

A returning user signs in with their email and password.

**Why this priority**: nothing works without it.

**Acceptance Scenarios**:

1. **Given** a registered user, **When** they enter the right password, **Then** they see their dashboard
2. **Given** a registered user, **When** they enter a wrong password, **Then** they see an error and keep their email

---

### User Story 2 - Reset a password (Priority: P2)

**Acceptance Scenarios**:

1. **Given** a user who forgot the password, **When** they ask for a reset, **Then** an email arrives

### Edge Cases

- What happens after five wrong passwords?

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: System MUST lock an account after five wrong passwords
- **FR-002**: System MUST keep sessions for [NEEDS CLARIFICATION: session length not specified]

## Success Criteria *(mandatory)*

- **SC-001**: Users can sign in within 10 seconds
`

func TestParseSpecKit(t *testing.T) {
	if f := DetectFormat([]byte(specKitSample)); f != FormatSpecKit {
		t.Fatalf("format %s", f)
	}
	d := ParseSpecKit("specs/003-sign-in/spec.md", []byte(specKitSample))
	var got []string
	for _, r := range d.Rows {
		got = append(got, r.Kind+" "+r.ID+" "+r.Priority+" "+r.Parent+" | "+r.Text)
	}
	want := []string{
		"requirement SK003-US-1 P1  | A returning user signs in with their email and password.",
		"criterion SK003-US-1-AC-1  SK003-US-1 | Given a registered user, When they enter the right password, Then they see their dashboard",
		"criterion SK003-US-1-AC-2  SK003-US-1 | Given a registered user, When they enter a wrong password, Then they see an error and keep their email",
		"requirement SK003-US-2 P2  | Reset a password",
		"criterion SK003-US-2-AC-1  SK003-US-2 | Given a user who forgot the password, When they ask for a reset, Then an email arrives",
		"requirement SK003-FR-001 must  | System MUST lock an account after five wrong passwords",
		"requirement SK003-FR-002 must  | System MUST keep sessions for [NEEDS CLARIFICATION: session length not specified]",
		"requirement SK003-SC-001   | Users can sign in within 10 seconds",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows:\n%s", strings.Join(got, "\n"))
	}
	if len(d.Clarifications) != 1 || !strings.HasPrefix(d.Clarifications[0], "session length not specified") {
		t.Fatalf("clarifications: %v", d.Clarifications)
	}
	if len(d.IDs) != 3 || d.IDs[0].ID != "SK003-FR-001" {
		t.Fatalf("ids: %v", d.IDs)
	}
}

const openSpecSample = "# Delta for billing\n\n## ADDED Requirements\n\n### Requirement: Invoice export\nThe system SHALL export invoices as PDF.\n\n" +
	"#### Scenario: Export one invoice\n- **WHEN** the user clicks Export\n- **THEN** a PDF downloads\n\n#### Scenario: Empty month\n- **WHEN** there are no invoices\n- **THEN** the button is disabled\n\n" +
	"## REMOVED Requirements\n\n### Requirement: Fax invoices\n**Reason**: nobody faxes\n\n" +
	"## MODIFIED Requirements\n\n### Requirement: Currency\nInvoices show the customer's currency.\n"

func TestParseOpenSpec(t *testing.T) {
	if f := DetectFormat([]byte(openSpecSample)); f != FormatOpen {
		t.Fatalf("format %s", f)
	}
	d := ParseOpenSpec("openspec/changes/add-export/specs/billing/spec.md", []byte(openSpecSample))
	var got []string
	for _, r := range d.Rows {
		got = append(got, r.Kind+" "+r.ID+" "+r.Priority+" "+r.Parent+" | "+r.Title+" | "+r.Text)
	}
	want := []string{
		"requirement OS-BILLING-1 must  | Invoice export | The system SHALL export invoices as PDF.",
		"criterion OS-BILLING-1-S-1  OS-BILLING-1 |  | Export one invoice: WHEN the user clicks Export THEN a PDF downloads",
		"criterion OS-BILLING-1-S-2  OS-BILLING-1 |  | Empty month: WHEN there are no invoices THEN the button is disabled",
		"requirement OS-BILLING-2   | Currency | Invoices show the customer's currency.",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows:\n%s", strings.Join(got, "\n"))
	}
	if len(d.Removed) != 1 || d.Removed[0] != "Fax invoices" {
		t.Fatalf("removed: %v", d.Removed)
	}
	if SourceIDPattern.FindString("OS-BILLING-1-S-2") != "OS-BILLING-1-S-2" || SourceIDPattern.FindString("SK003-US-1-AC-2") != "SK003-US-1-AC-2" {
		t.Fatal("the generated identifiers are not source identifiers")
	}
}

func TestDetectFormatKeepsTables(t *testing.T) {
	if f := DetectFormat([]byte("| ID | Requirement |\n|---|---|\n| R-1 | x |\n")); f != FormatTables {
		t.Fatalf("format %s", f)
	}
}
