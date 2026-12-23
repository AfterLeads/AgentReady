// Package lazy holds the decisions behind Lazy mode: the risk tier of a change, the integrity of its tests and the
// assurance verdict that decides, from evidence the engine can check, whether a feature may merge into the phase's
// staging branch without a person, must wait for the person's checkpoint, needs the person now, or stops the run.
//
// Prototype: nothing here is wired into the engine yet. Every function is pure, so the rules can be tested and
// replayed over real history before they decide anything.
package lazy
