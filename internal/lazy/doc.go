// Package lazy holds the decisions behind Lazy mode: the risk tier of a change, the integrity of its tests and the
// assurance verdict that decides, from evidence the engine can check, whether a feature may merge into the phase's
// staging branch without a person, must wait for the person's checkpoint, needs the person now, or stops the run.
//
// The engine gathers the evidence and applies these rules (internal/engine/lazy.go). Every function here is pure, so
// the rules can be tested and replayed over real history.
package lazy
