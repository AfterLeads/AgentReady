// Package core holds the types every other package shares: identifiers, the error type with its stable codes and
// categories, and the clock and randomness interfaces. It performs no input or output.
package core

import (
	"errors"
	"sort"
	"strings"
)

// Category classifies a failure and decides the exit code.
type Category string

// Categories and their exit codes (docs/reference/exit-codes.md).
const (
	CatOK       Category = "ok"
	CatBlocked  Category = "blocked"
	CatUsage    Category = "usage"
	CatInvalid  Category = "invalid"
	CatEnv      Category = "environment"
	CatHuman    Category = "human"
	CatNetwork  Category = "network"
	CatConflict Category = "conflict"
	CatCancel   Category = "cancelled"
	CatNotFound Category = "not_found"
	CatInternal Category = "internal"
)

var exitCodes = map[Category]int{
	CatOK: 0, CatBlocked: 1, CatUsage: 2, CatInvalid: 3, CatEnv: 4, CatHuman: 5,
	CatNetwork: 6, CatConflict: 7, CatCancel: 8, CatNotFound: 9, CatInternal: 10,
}

// ExitCode returns the process exit code of a category.
func (c Category) ExitCode() int {
	if n, ok := exitCodes[c]; ok {
		return n
	}
	return 10
}

// Categories lists every category in exit-code order.
func Categories() []Category {
	out := make([]Category, 0, len(exitCodes))
	for c := range exitCodes {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ExitCode() < out[j].ExitCode() })
	return out
}

// Error is the only error type that crosses a package boundary towards the command line. Every refusal carries
// What happened, Why, and what to Do next.
type Error struct {
	Code     string         `json:"code"`
	Category Category       `json:"category"`
	What     string         `json:"what"`
	Why      string         `json:"why"`
	Do       string         `json:"do"`
	Details  map[string]any `json:"details,omitempty"`
	cause    error
}

// Error implements error.
func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(e.Code)
	b.WriteString(": ")
	b.WriteString(e.What)
	if e.Why != "" {
		b.WriteString(" (")
		b.WriteString(e.Why)
		b.WriteString(")")
	}
	return b.String()
}

// Unwrap returns the underlying cause.
func (e *Error) Unwrap() error { return e.cause }

// With returns a copy of e with a detail added.
func (e *Error) With(key string, value any) *Error {
	c := *e
	c.Details = make(map[string]any, len(e.Details)+1)
	for k, v := range e.Details {
		c.Details[k] = v
	}
	c.Details[key] = value
	return &c
}

// Wrap returns a copy of e that records cause.
func (e *Error) Wrap(cause error) *Error {
	c := *e
	c.cause = cause
	return &c
}

// E builds an error from a catalog code with formatted What, Why and Do texts.
func E(code string, cat Category, what, why, do string) *Error {
	return &Error{Code: code, Category: cat, What: what, Why: why, Do: do}
}

// Internal wraps an unexpected failure as an internal error with the cause in Why.
func Internal(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return &Error{
		Code: "AR-E9999", Category: CatInternal,
		What:    "an unexpected internal error occurred",
		Why:     err.Error(),
		Do:      "run the command again with -v and report the output as an issue of the project",
		Details: map[string]any{"reason": err.Error()},
		cause:   err,
	}
}

// As converts any error into *Error (wrapping unknown errors as internal).
func As(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return Internal(err)
}

// Warning is a non-fatal notice; it never changes the exit code.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
