// Package brand is the single source of product naming (AR-REQ-0117): the binary name, the vault
// directory, the skill prefix, the environment prefix and the ref namespace all derive from one
// variable, so a rename is a one-file change (GR-23).
package brand

import "strings"

// name is the single source of naming. A rename changes this one line, or overrides it at build
// time without touching the file:
//
//	go build -ldflags "-X github.com/AfterLeads/AgentReady/internal/brand.name=<name>"
var name = "agentready"

// Name returns the product name.
func Name() string { return name }

// DisplayName returns the product name with a capitalised first letter ("AgentReady"); it is the
// name the engine uses in its commit identity (02 §5).
func DisplayName() string {
	return strings.ToUpper(name[:1]) + name[1:]
}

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
