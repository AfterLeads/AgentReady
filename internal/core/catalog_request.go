package core

// Request and policy messages: filing, carrying out an approved request once, and policy weakening.
func init() {
	register(map[string]Msg{
		"AR-E0930": {CatBlocked, "config.yaml weakens the approved policy", "{changes}; a weaker policy needs a human's approval before any further work",
			"undo the change, or file 'agentready request policy --reason \"…\"' and ask the human to approve it in their own terminal"},
		"AR-E0931": {CatHuman, "{request} waits for a human decision", "a request runs only after the human approves it in their own terminal",
			"show the card ('agentready request show {request}') and continue with other ready work"},
		"AR-E0932": {CatBlocked, "{request} cannot run: it is {status}", "{why}", "{do}"},
		"AR-E0933": {CatConflict, "the repository no longer matches {request}", "{why}", "file a new request for what is there now"},
		"AR-E0934": {CatUsage, "{kind} requests are not available yet", "{why}", "run 'agentready help request' for the kinds that can be filed"},
		"AR-E0918": {CatInvalid, "{what} needs no dependency record", "{why}", "name a manifest (go.mod, package.json, Cargo.toml, pyproject.toml, requirements.txt, …) or its lockfile"},
		"AR-E0919": {CatBlocked, "the licence {licence} of {dep} is not on the allowlist", "deps.licences allows {allowed}",
			"choose a dependency under an allowed licence, or ask the human to add the licence to deps.licences (a policy change they approve)"},
		"AR-E0935": {CatUsage, "{kind} is not a request kind", "the kinds are {kinds}", "run 'agentready help request'"},
		"AR-E0936": {CatBlocked, "{branch} is a protected branch", "protected branches are never deleted through a request", "remove it from git.protected_branches first (a policy change the human approves)"},
		"AR-E0937": {CatBlocked, "config.yaml does not weaken the approved policy", "a policy request is only needed for a weaker policy; a stricter one is accepted at the next command", "nothing to request"},
		"AR-E0948": {CatConflict, "already inside the scope of {feature}: {paths}", "the scope covers them, so no request is needed", "write the files; 'agentready plan show {feature}' lists the scope"},
		"AR-E0949": {CatInvalid, "{pattern} cannot be added to a scope", "{why}", "name paths or patterns relative to the project root, such as src/report/** or docs/report.md"},
		"AR-E0938": {CatInvalid, "{path} cannot be requested for deletion", "{why}", "name files inside the working tree, outside the vault, one by one"},
		"AR-E0939": {CatNotFound, "{what} was not found", "{why}", "{do}"},
		"AR-E0940": {CatUsage, "request {kind} needs {need}", "{why}", "{do}"},
	})
}
