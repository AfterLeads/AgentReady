package core

// Warnings: notices printed as "warning AR-W…" on standard error (or in the warnings list of --json). They never
// change the exit code, so their category is ok; the catalog holds them so that 'agentready explain' and the message
// reference cover every code a person sees.
func init() {
	register(map[string]Msg{
		"AR-W0201": {CatOK, "config.yaml does not validate", "config explain lists every key with its default, but cannot read the effective values from a file that does not parse or validate", "run 'agentready config validate' and fix what it names"},
		"AR-W0610": {CatOK, "untriaged notes in the memory inbox", "the session ended while notes it or another session took are neither promoted to memory nor discarded", "run 'agentready memory candidates', then promote or discard each note"},
		"AR-W0830": {CatOK, "a task exceeded a budget", "the task used more files, lines, commands or minutes than budgets.* allows; with budgets.mode warn the work goes on", "split the remaining work into another task, or raise the budget in config.yaml if the estimate was wrong"},
		"AR-W0950": {CatOK, "core.hooksPath points the git hooks elsewhere", "git runs the hooks in that folder, not the shims AgentReady installed, so its checks do not run", "add the lines 'agentready hooks status' prints to the hook manager's hooks"},
		"AR-W0951": {CatOK, "a hook could not record the commit", "a hook that never blocks failed to write its record; the commit itself went through", "run 'agentready doctor' to find the cause; the commit stays in git as it is"},
		"AR-W0967": {CatOK, "an exception of the repository checks has ended", "the checks.exceptions entry's until date has passed, so its findings count again", "fix the findings, or renew the entry with a new until date and reason in config.yaml"},
	})
}
