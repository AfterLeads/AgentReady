package core

import (
	"crypto/rand"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Exit codes of the engine (04 §4): the codes this package carries constants for are the ones the
// core types speak about; the CLI maps its errors onto the table.
const (
	ExitConfigInvalid = 3 // vault or configuration invalid, unsupported version, migration required
	ExitLockHeld      = 7 // a live lock survived the bounded wait
)

// Error is the engine's error type: an operation, a message and the exit code the CLI maps it to,
// with an optional file location for diagnostics (AR-REQ-0107).
type Error struct {
	Code int
	Op   string
	Msg  string
	File string
	Line int
	Col  int
}

func (e *Error) Error() string {
	loc := ""
	if e.File != "" {
		loc = fmt.Sprintf("%s:%d:%d: ", e.File, e.Line, e.Col)
	}
	return loc + e.Op + ": " + e.Msg
}

// ExitCode returns the engine exit code this error maps to.
func (e *Error) ExitCode() int { return e.Code }

// Clock reads time. No other package reads the clock directly (02 §3); tests inject fakes.
type Clock interface {
	Now() time.Time
}

// SystemClock is the production clock: UTC, monotonic wall time.
type SystemClock struct{}

// Now returns the current time in UTC.
func (SystemClock) Now() time.Time { return time.Now().UTC() }

// Random supplies randomness. No other package reads randomness directly (02 §3); tests inject fakes.
type Random interface {
	// Bytes returns n bytes nothing outside the source can predict.
	Bytes(n int) []byte
}

// SystemRandom is the production source: the operating system's cryptographic generator.
type SystemRandom struct{}

// Bytes returns n cryptographically secure random bytes — none asked for, none given.
// crypto/rand.Read fills them entirely or terminates the program; it returns no error to handle.
func (SystemRandom) Bytes(n int) []byte {
	if n < 0 {
		n = 0
	}
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// Kinds are the identifier kinds of 03 §8, in their canonical order.
var Kinds = []string{
	"REQ", "NFR", "AC", "SPEC", "ADR", "ASM", "Q", "RISK", "PLAN", "PHASE", "EPIC", "FEAT", "TASK",
	"PCR", "REV", "FND", "APR", "RQ", "ESC", "SES", "CKP", "RUN", "MEM", "HO",
}

var kindSet = func() map[string]bool {
	m := map[string]bool{}
	for _, k := range Kinds {
		m[k] = true
	}
	return m
}()

var idPattern = regexp.MustCompile(`^AR-([A-Z][A-Z0-9]*)-([0-9]{4,})$`)

// ValidKind reports whether s is one of the identifier kinds.
func ValidKind(s string) error {
	if kindSet[s] {
		return nil
	}
	return fmt.Errorf("%q is not an identifier kind (03 §8: %s)", s, strings.Join(Kinds, ", "))
}

// Format renders kind and number as a stable identifier; the width is at least four digits.
func Format(kind string, n int) string {
	return fmt.Sprintf("AR-%s-%04d", kind, n)
}

// Parse splits a well-formed identifier into kind and number. Numbers are opaque: nothing parses
// meaning out of them beyond the kind and the value.
func Parse(id string) (string, int, error) {
	m := idPattern.FindStringSubmatch(id)
	if m == nil {
		return "", 0, fmt.Errorf("%q is not a well-formed identifier AR-<KIND>-<number>", id)
	}
	if err := ValidKind(m[1]); err != nil {
		return "", 0, err
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0, err
	}
	return m[1], n, nil
}

// ResolveAlias maps an identifier through an alias index (AR-REQ-0109): an alias resolves to its
// item, a canonical identifier resolves to itself, anything else is not found. The index maps alias
// → canonical identifier and is built by the items feature from the frontmatter `aliases` key
// (AR-REQ-0213); the mechanism lives here because it is pure.
func ResolveAlias(aliases map[string]string, id string) (string, bool) {
	if canonical, ok := aliases[id]; ok {
		return canonical, true
	}
	for _, canonical := range aliases {
		if canonical == id {
			return id, true
		}
	}
	return "", false
}
