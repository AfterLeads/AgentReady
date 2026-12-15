package core

// Completion messages: the task Definition of Done, blocks, evidence notes, attribution and feature verification.
func init() {
	register(map[string]Msg{
		"AR-E0830": {CatBlocked, "{task} is not done: {condition}", "{failures}", "{do}"},
		"AR-E0831": {CatBlocked, "{task} is blocked: {reason}", "kind {kind}; it is unblocked when {until}", "{do}"},
		"AR-E0832": {CatUsage, "{kind} is not a block kind", "the kinds are: {kinds}", "pass --kind with one of them"},
		"AR-E0833": {CatInvalid, "{task} is not blocked", "task unblock restores a blocked task", "nothing to do; 'agentready task show {task}' shows its status"},
		"AR-E0834": {CatHuman, "{task} waits on escalation {escalation}", "{cause}; only a human resolves an escalation", "ask the human to decide on {escalation} ('agentready resolve {escalation} --decision …')"},
		"AR-E0835": {CatUsage, "evidence add needs exactly one of --criterion, --fact, --exception or --note alone", "{why}", "pass one of them with --note \"<what shows it>\""},
		"AR-E0836": {CatBlocked, "{criterion} is verified by a test", "a criterion with method test is covered only by a passing test named after it", "write or fix a test whose name contains {criterion}, then run 'agentready verify'"},
		"AR-E0837": {CatBlocked, "the working tree is on {current}, not on {branch}", "{cmd} runs on the feature branch", "switch with 'git switch {branch}', then run the command again"},
		"AR-E0838": {CatInvalid, "{commit} is not a commit of {branch}", "a task can only be given commits made on its feature branch after {base}", "pass a commit listed by 'git log {base}..{branch}'"},
		"AR-E0839": {CatInvalid, "{file} could not be read as {parser}", "{reason}", "check the file and pass the parser that wrote it (--parser junit, go-test-json or tap)"},
		"AR-E0840": {CatUsage, "{what} needs {need}", "{why}", "{do}"},
	})
}
