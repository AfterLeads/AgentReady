package core

// Session, stop and worklog messages.
func init() {
	register(map[string]Msg{
		"AR-E0501": {CatConflict, "this worktree already has a live session {holder}", "one session works in one worktree at a time ({tool}, started {started})", "continue that session with --session {holder}, or end it with 'agentready session end --session {holder}'"},
		"AR-E0502": {CatNotFound, "session {id} was not found", "no session with this identifier was started in this vault", "run 'agentready session list'"},
		"AR-E0503": {CatBlocked, "a {role} may not run {cmd}", "the session's role decides which commands it may run (C-06)", "{do}"},
		"AR-E0504": {CatUsage, "no session is in use", "{cmd} records who did the work, so it needs a session", "start one with 'agentready session start --tool <tool> --model <model> --role implementer' or pass --session <id>"},
		"AR-E0505": {CatInvalid, "session {id} has ended", "an ended session cannot record more work", "start a new session with 'agentready session start'"},
		"AR-E0510": {CatUsage, "work is not stopped", "there is no emergency stop to clear", "nothing to do"},
		"AR-E1002": {CatInvalid, "the snapshot does not match the worklog", "{reason}", "run 'agentready state rebuild'"},
	})
}

func init() {
	register(map[string]Msg{
		"AR-E0601": {CatBlocked, "doctor found {n}", "see the lines marked FAIL above", "do what each failing line says, or run 'agentready doctor --fix' for the repairable ones"},
	})
}
