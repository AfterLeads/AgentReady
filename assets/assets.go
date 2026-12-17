// Package assets holds the embedded kit: the five canonical skills and the three agent roles that every vault
// receives under kit/ and that the adapters render for each tool.
package assets

import "embed"

// Kit is the canonical kit. Paths: skills/<name>/SKILL.md, skills/<name>/references/*.md, agents/<role>.md,
// rules/guard.yaml (the guard rule table) and plugins/opencode-v<major>.ts (the OpenCode plugin for each major
// version of OpenCode).
//
//go:embed skills agents rules plugins
var Kit embed.FS
