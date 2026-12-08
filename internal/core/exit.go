package core

// Row is one row of the exit-code table (04 §4).
type Row struct {
	Exit     int    // the code a command exits with
	Category string // its class, as the JSON envelope names it; empty for success
	Meaning  string // the row of the table, in its words
}

// The exit codes of the engine, as constants of the table below.
const (
	ExitOK            = 0
	ExitBlocked       = 1
	ExitUsage         = 2
	ExitConfigInvalid = 3
	ExitEnvironment   = 4
	ExitHuman         = 5
	ExitNetwork       = 6
	ExitConflict      = 7
	ExitCancelled     = 8
	ExitNotFound      = 9
	ExitInternal      = 10
)

// ExitLockHeld is the conflict of a lock that a bounded wait could not get (AR-REQ-0508).
const ExitLockHeld = ExitConflict

// ExitTable is the exit-code table of 04 §4, in the order of the document. Success has no
// category: no failure exits 0.
var ExitTable = []Row{
	{ExitOK, "", "Success"},
	{ExitBlocked, "blocked", "Blocked by a gate, guard, rule or failed check"},
	{ExitUsage, "usage", "Usage error (bad arguments, missing input)"},
	{ExitConfigInvalid, "invalid", "Vault or configuration invalid, unsupported version, migration required"},
	{ExitEnvironment, "environment", "Environment problem (not a repository, git missing or too old, tool missing, permission denied)"},
	{ExitHuman, "human", "Human required (human-only command, pending approval, escalation)"},
	{ExitNetwork, "network", "Network required but unavailable"},
	{ExitConflict, "conflict", "Conflict (lock or lease held, dirty tree, merge conflict, stale approval, duplicate identifiers)"},
	{ExitCancelled, "cancelled", "Cancelled by the user"},
	{ExitNotFound, "notfound", "Not found (unknown identifier or path)"},
	{ExitInternal, "internal", "Internal error (bug) — the message says how to report it"},
}

// Category returns the category of an exit code (02 §9): the name of its row in the table. Success
// and every code outside the table have none.
func Category(exit int) string {
	for _, row := range ExitTable {
		if row.Exit == exit {
			return row.Category
		}
	}
	return ""
}

// ExitOf returns the exit code a category names, and whether the table knows it.
func ExitOf(category string) (int, bool) {
	for _, row := range ExitTable {
		if row.Category != "" && row.Category == category {
			return row.Exit, true
		}
	}
	return 0, false
}

// Fail builds the failure of an operation. The exit code names the category of the failure — a
// code outside the table is a defect, so that failure is the internal one; id is its stable code
// in the message catalog (AR-E and four digits), which the CLI reads the three parts of the message
// from; op and msg say what was attempted and what went wrong. The details are kept as given —
// none, and the failure carries an empty map, never one a message cannot read.
func Fail(exit int, id, op, msg string, details map[string]any) *Error {
	if Category(exit) == "" {
		exit = ExitInternal
	}
	if details == nil {
		details = map[string]any{}
	}
	return &Error{Code: exit, ID: id, Op: op, Msg: msg, Details: details}
}

// Category returns the category of the failure: the row of the exit-code table its code names.
func (e *Error) Category() string { return Category(e.Code) }

// Describe gives the failure the three parts of its message (02 §9): what went wrong, why, and
// what to do. They are read from the message catalog and written from the details.
func (e *Error) Describe(what, why, todo string) {
	e.What, e.Why, e.Todo = what, why, todo
}

// Failure is a failure as it leaves the engine with the JSON envelope (04 §5): six fields and
// nothing of the operation.
type Failure struct {
	Code     string         `json:"code"`
	Category string         `json:"category"`
	What     string         `json:"what"`
	Why      string         `json:"why"`
	Do       string         `json:"do"`
	Details  map[string]any `json:"details"`
}

// Failure returns the failure in the shape of the JSON envelope. Details are an object, never null.
func (e *Error) Failure() Failure {
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	return Failure{Code: e.ID, Category: e.Category(), What: e.What, Why: e.Why, Do: e.Todo, Details: details}
}
