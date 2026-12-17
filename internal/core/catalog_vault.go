package core

// Vault history, transfer, doctor repairs and uninstall.
func init() {
	register(map[string]Msg{
		"AR-E0111": {CatNotFound, "{rev} is not a state of the vault", "the vault repository has no tag or commit of that name",
			"list the tagged states with 'agentready vault log --tags'"},
		"AR-E0112": {CatConflict, "the bundle and this vault have diverged since {base}", "each holds work the other does not have, and merging two worklogs would break the chain",
			"nothing was changed; keep the vault you have, or import the bundle into a fresh clone of the project"},
		"AR-E0113": {CatConflict, "the bundle uses identifiers this vault already uses for other work: {ids}", "the bundle comes from another vault, or both were changed after they parted",
			"nothing was changed; keep the vault you have, or import the bundle into a fresh clone of the project"},
		"AR-E0114": {CatInvalid, "{file} is not a usable vault bundle", "{reason}", "export it again with 'agentready vault export <file>'"},
		"AR-E0115": {CatConflict, "{cmd} is refused: {cause}", "{why}", "{do}"},
		"AR-E0116": {CatCancel, "the vault was not moved", "the vault path was not typed back exactly", "nothing changed; run 'agentready uninstall --purge' again and type the path it shows"},
		"AR-E0117": {CatConflict, "the vault has changes that are not in its repository: {paths}", "a command was interrupted before it committed",
			"run 'agentready doctor --fix', then import again"},
		"AR-E0118": {CatConflict, "{path} already exists", "an export never overwrites a file", "choose another file name or move the old file away"},
		"AR-E0119": {CatNotFound, "{path} does not exist", "there is no file at that path", "check the path of the bundle"},
		"AR-E0120": {CatInvalid, "this engine has no migration from vault format {from} to {to}", "the vault was written by a version of AgentReady whose format this engine cannot upgrade", "install the AgentReady version that matches the vault, or one that lists this migration in its changelog"},
		"AR-E0121": {CatInvalid, "the migration from format {from} ({name}) failed: {reason}", "a step of the upgrade could not complete; the vault before the migration is kept", "restore it with: git -C .agentready checkout {backup} -- . and report the problem"},
		"AR-E0122": {CatInvalid, "{path} cannot be read: {reason}", "AgentReady reads the MCP settings of the project's agent tools to list their servers", "fix or move the file, then run the command again"},
	})
}
