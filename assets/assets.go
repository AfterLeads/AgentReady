// Package assets holds the embedded kit: the five canonical skills and the three agent roles that every vault
// receives under kit/ and that the adapters render for each tool.
package assets

import "embed"

// Kit is the canonical kit. Paths: skills/<name>/SKILL.md, skills/<name>/references/*.md, agents/<role>.md and
// rules/guard.yaml (the guard rule table).
//
//go:embed skills agents rules
var Kit embed.FS
