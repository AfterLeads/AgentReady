package core

// Recovery messages.
func init() {
	register(map[string]Msg{
		"AR-E0981": {CatHuman, "{cmd} waits for a human: the integrity escalation {escalation} is open", "{cause}",
			"a human inspects what 'agentready resume --check' names, then restores the repository (the next 'agentready resume --check' closes {escalation}) or accepts the state with 'agentready resolve {escalation} --decision accept'"},
		"AR-E0982": {CatHuman, "{cmd} is refused: {cause}", "history reached a branch that AgentReady did not record; escalation {escalation} is open and nothing starts or merges until a human decides",
			"a human inspects the commit, then restores the branch (the next 'agentready resume --check' closes {escalation}) or accepts it with 'agentready resolve {escalation} --decision accept'"},
	})
}
