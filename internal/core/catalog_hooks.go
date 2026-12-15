package core

// Git-hook messages: installation and every refusal a hook prints.
func init() {
	register(map[string]Msg{
		"AR-E0950": {CatBlocked, "{branch} is a protected branch: commits reach it only through 'agentready merge'", "the engine protects {branch} from its protection base on; a direct commit, reset or force move would bypass review and approval",
			"commit on a feature branch ('agentready feature start …') and merge it with 'agentready merge'"},
		"AR-E0951": {CatBlocked, "the commit stages files of the vault ({paths})", "{vault}/ is AgentReady's private record and must never enter the product's history",
			"unstage them: git rm -r --cached -- {vault}"},
		"AR-E0952": {CatBlocked, "the staged changes contain a secret: {findings}", "a credential in the history stays readable forever, even after it is removed; the value is not shown",
			"remove the value (use an environment variable or a secret store); for a false alarm add the marker 'agentready:allow-secret <rule>' on that line, or ask the human to allowlist the hash in kit/overrides/secrets-allow.yaml"},
		"AR-E0953": {CatBlocked, "the commit deletes {paths} without an approved request", "deleting files needs a human's approval",
			"restore them (git restore --staged --worktree -- <path>), or file 'agentready request delete-file <path>… --reason \"…\"' and run it after approval"},
		"AR-E0961": {CatBlocked, "the commit changes {paths} outside the scope of {feature} ({scope})", "scope.enforcement is block, and the guard refuses the same writes",
			"unstage them (git restore --staged -- <path>), or ask for more scope: agentready request scope <pattern>… --reason \"…\" and commit after a human approves it"},
		"AR-E0954": {CatBlocked, "the commit message does not follow git.commit", "{problems}", "reword the message, e.g. 'feat(auth): add sign-in' followed by a blank line and '{trailer}: <task>'"},
		"AR-E0955": {CatBlocked, "the commit on {branch} names no task of {feature} that is in progress or done", "{why}",
			"end the message with the trailer '{trailer}: <task>' naming the task you work on (agentready status shows it)"},
		"AR-E0956": {CatBlocked, "{what} is refused", "{why}", "{do}"},
		"AR-E0957": {CatBlocked, "the push is refused: {what}", "{why}", "{do}"},
		"AR-E0958": {CatEnv, "the hooks directory cannot be used: {path}", "{why}", "{do}"},
		"AR-E0959": {CatInternal, "the {hook} hook could not decide and blocks for safety", "{reason}",
			"fix the cause and retry; a human may bypass once with: git -c core.hooksPath={null} <command> (see docs/limits.md)"},
		"AR-E0962": {CatConflict, "{dep} already has a dependency record", "deps.preapproved or an approved dependency request covers it", "commit the change; no request is needed"},
		"AR-E0963": {CatBlocked, "the commit changes dependencies without a dependency record: {what}", "a manifest or lockfile change needs an entry in deps.preapproved or an approved dependency request (AR-REQ-1007)",
			"file 'agentready request dependency --name <name> --version <version> --licence <licence> --reason \"…\"', or --file <path> for a lockfile refresh or a manifest AgentReady cannot read; commit after the human approves"},
		"AR-E0960": {CatBlocked, "the chained {hook} hook refused (exit {code})", "the hook that was there before AgentReady runs first and its refusal stands",
			"fix what it reports; it lives at {path}"},
	})
}
