package core

// The kit: skills, agent roles and adapters.
func init() {
	register(map[string]Msg{
		"AR-E1101": {CatBlocked, "the vault's kit differs from this engine's kit in {n} files: {paths}", "kit/ holds the engine's skills and roles; edits there are lost on the next export",
			"run 'agentready kit export' to restore it; put project rules in memory, not in the kit"},
		"AR-E1102": {CatInvalid, "the {where} has {n} problems", "the problems are listed above with their rule, file and line",
			"fix each one; 'agentready kit export' restores the canonical kit"},
	})
}
