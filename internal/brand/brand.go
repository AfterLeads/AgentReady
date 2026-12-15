// Package brand holds every product name in one place, so that a rename touches one file.
package brand

const (
	// Product is the human-readable product name.
	Product = "AgentReady"
	// Binary is the command name.
	Binary = "agentready"
	// VaultDir is the name of the private vault directory in a project.
	VaultDir = ".agentready"
	// IDPrefix is the prefix of every identifier the engine allocates.
	IDPrefix = "AR"
	// EngineName and EngineEmail are the fixed identity of commits the engine makes for itself.
	EngineName  = "AgentReady"
	EngineEmail = "agentready@localhost"
	// EnvPrefix is the prefix of every environment variable the engine reads.
	EnvPrefix = "AGENTREADY"
	// MarkerBegin and MarkerEnd delimit the block the engine manages inside a shared file such as AGENTS.md.
	MarkerBegin = "<!-- agentready:begin v1 -->"
	MarkerEnd   = "<!-- agentready:end -->"
	// RefPrefix is the namespace of refs the engine owns (work-in-progress snapshots).
	RefPrefix = "refs/agentready/"
	// Repository is the public source location, shown in help and error reports.
	Repository = "https://github.com/AfterLeads/AgentReady"
)

// Build facts, injected with -ldflags "-X github.com/afterleads/agentready/internal/brand.Version=…".
var (
	Version = "0.1.0-dev"
	Commit  = ""
	Date    = ""
)
