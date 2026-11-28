// Package brand is the single source of product naming (AR-REQ-0117): the binary name, the vault
// directory, the skill prefix, the environment prefix and the ref namespace all derive from one
// variable, so a rename is a one-file change (GR-23).
package brand

import "strings"

// name is the single source of naming. A rename changes this file — the two variables below change
// with it, always in this same file (GR-23) — or overrides it at build time without touching the
// file:
//
//	go build -ldflags "-X github.com/AfterLeads/AgentReady/internal/brand.name=<name>"
var (
	name        = "agentready"
	displayName = "AgentReady"
)

// Name returns the product name.
func Name() string { return name }

// DisplayName returns the product's display name; it is the name the engine uses in its commit
// identity (02 §5). It lives in the same file as name and changes with a rename.
func DisplayName() string { return displayName }

// Email returns the engine identity's email part ("<name>@localhost"); the fixed identity commits
// the vault repository (AR-REQ-0114, 02 §5).
func Email() string { return name + "@localhost" }

// Binary returns the binary name.
func Binary() string { return name }

// VaultDir returns the private vault directory ("." + name).
func VaultDir() string { return "." + name }

// SkillPrefix returns the prefix of every skill name (name + "-").
func SkillPrefix() string { return name + "-" }

// EnvPrefix returns the prefix of every environment variable (uppercase name + "_").
func EnvPrefix() string { return strings.ToUpper(name) + "_" }

// RefNamespace returns the namespace of every managed ref (name).
func RefNamespace() string { return name }
