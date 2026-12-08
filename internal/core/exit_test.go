package core

import (
	"errors"
	"strings"
	"testing"
)

// The exit-code table of 04 §4 as the engine names it: every code from 0 to 10 has its row, a
// category leads back to its code, success has no category, and a code outside the table is none.
func TestExitCodesAndCategoriesFormOneTable(t *testing.T) {
	want := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	if len(ExitTable) != len(want) {
		t.Fatalf("the table has eleven rows, got %d", len(ExitTable))
	}
	seen := map[string]bool{}
	for i, row := range ExitTable {
		if row.Exit != want[i] {
			t.Errorf("row %d is exit %d, got %d", i, want[i], row.Exit)
		}
		if row.Meaning == "" {
			t.Errorf("exit %d: the meaning of the row is missing", row.Exit)
		}
		if row.Category == "" {
			if row.Exit != ExitOK {
				t.Errorf("exit %d: every failure has a category", row.Exit)
			}
			continue
		}
		if seen[row.Category] {
			t.Errorf("exit %d: the category %q is already the name of another row", row.Exit, row.Category)
		}
		seen[row.Category] = true
		if got := Category(row.Exit); got != row.Category {
			t.Errorf("exit %d is the category %q, got %q", row.Exit, row.Category, got)
		}
		if exit, ok := ExitOf(row.Category); !ok || exit != row.Exit {
			t.Errorf("the category %q leads back to exit %d, got %d (%v)", row.Category, row.Exit, exit, ok)
		}
	}
	if Category(ExitOK) != "" {
		t.Errorf("success has no category, got %q", Category(ExitOK))
	}
	for _, outside := range []int{-1, 11, 100} {
		if got := Category(outside); got != "" {
			t.Errorf("exit %d is outside the table and names no category, got %q", outside, got)
		}
	}
	if _, ok := ExitOf("blocked "); ok {
		t.Error("a category is matched exactly, never trimmed")
	}
	if ExitLockHeld != 7 || ExitConflict != 7 {
		t.Errorf("a lock that stayed held is the conflict of the table, got %d and %d", ExitLockHeld, ExitConflict)
	}
}

// Fail builds the failure of an operation under its three names: the exit code says the category,
// the id is the stable code of the message catalog, and operation and message say what was
// attempted and what went wrong. The details are the caller's, not a copy that could drift.
func TestFailNamesTheCategoryAndKeepsOperationAndMessage(t *testing.T) {
	details := map[string]any{"files": 3}
	err := Fail(ExitHuman, "AR-E5002", "initialise the project", "the folder holds files and no commit", details)
	if err.ExitCode() != ExitHuman || err.Category() != "human" || err.ID != "AR-E5002" {
		t.Fatalf("exit %d, category %q and id %q", err.ExitCode(), err.Category(), err.ID)
	}
	if err.Op != "initialise the project" || err.Msg != "the folder holds files and no commit" {
		t.Fatalf("operation %q and message %q", err.Op, err.Msg)
	}
	if len(err.Details) != 1 || err.Details["files"] != 3 {
		t.Fatalf("the details are the caller's, got %v", err.Details)
	}
	if err.Error() != "initialise the project: the folder holds files and no commit" {
		t.Fatalf("the message of the error names the operation and what went wrong, got %q", err.Error())
	}
	var ce *Error
	if !errors.As(error(err), &ce) || ce != err {
		t.Fatal("the failure is found as a core error")
	}
	// Without details a failure carries an empty map, never a nil one a message could not read.
	if bare := Fail(ExitInternal, "AR-E0001", "run", "bug", nil); bare.Details == nil {
		t.Fatal("no details given, the failure carries an empty map")
	}
	// An exit code outside the table cannot be a category: the failure is the internal one.
	if lost := Fail(42, "AR-E0001", "run", "bug", nil); lost.Code != ExitInternal {
		t.Fatalf("an exit code outside the table is the internal error, got %d", lost.Code)
	}
}

// A failure leaves the engine with the six fields of 04 §5: the stable code, its category, the
// three parts of the message and the details — and nothing of the operation.
func TestFailureCarriesTheSixFieldsOfTheEnvelope(t *testing.T) {
	err := Fail(ExitConflict, "AR-E7001", "start a session", "the worktree has a live session",
		map[string]any{"session": "AR-SES-0007"})
	err.Describe("This worktree already has a live session: {session}.", "One session owns a worktree at a time.", "Run agentready session show {session}.")
	f := err.Failure()
	if f.Code != "AR-E7001" || f.Category != "conflict" || f.Details["session"] != "AR-SES-0007" {
		t.Fatalf("code %q, category %q, details %v", f.Code, f.Category, f.Details)
	}
	if !strings.HasPrefix(f.What, "This worktree already has a live session") || f.Why == "" || f.Do == "" {
		t.Fatalf("the three parts must survive, got %q / %q / %q", f.What, f.Why, f.Do)
	}
	if err.What != f.What || err.Todo != f.Do {
		t.Fatalf("the error carries the three parts: %q / %q / %q", err.What, err.Why, err.Todo)
	}
	// A failure that was described with no details still carries a map: the envelope's details
	// are an object.
	bare := Fail(ExitUsage, "AR-E2001", "run", "unknown command", nil)
	bare.Describe("a", "b", "c")
	if bare.Failure().Details == nil {
		t.Fatal("details are an object, never null")
	}
}
