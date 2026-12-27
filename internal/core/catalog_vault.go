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
		"AR-E0123": {CatConflict, "AgentReady stays for now, because work is under way in: {projects}", "removing it would strand that work, so nothing was changed",
			"in each project, end the sessions (agentready session end), let the leases lapse and finish the work in the worktrees ('agentready worktree list' shows them, 'agentready worktree retire' removes one whose work is merged), then run 'agentready uninstall --global' again"},
		"AR-E0124": {CatEnv, "AgentReady could not be taken out of {path}: {reason}", "the program stays until every project works without it, because its git hooks need it",
			"in that project: {do}. Close the programs that have it open, too. Then run 'agentready uninstall --global' again; it goes on where it stopped"},
		"AR-E0125": {CatCancel, "nothing was removed", "the path of the key was not typed back exactly",
			"run the command again and type the path it shows, or leave out --delete-key to keep the key"},
		"AR-E0126": {CatEnv, "AgentReady is removed, but this could not be deleted: {paths}", "another program uses it, or it needs more rights than you have",
			"delete it yourself, once nothing uses it"},
		"AR-E0127": {CatNotFound, "there is nothing to uninstall in {path}", "AgentReady is not set up in this folder",
			"go to the project and run it there, or run 'agentready uninstall --global' to remove AgentReady from this computer"},
		"AR-E0128": {CatEnv, "nothing was removed, because this ran with administrator rights and AgentReady was set up by {user}", "as administrator it would miss the projects of {user}, or leave files behind that {user} cannot change",
			"run it again as {user}, without sudo; it needs no administrator rights"},
		"AR-E0130": {CatConflict, "nothing was removed, because git would go on refusing commits in {path}", "{reason}", "{do}; then run 'agentready uninstall --global' again"},
		"AR-E0129": {CatConflict, "nothing was removed, because something changed while the question was open", "you said yes to another list than the one it would work through now",
			"run it again and read the new list"},
	})
}
