package core

// Verification messages: gates, runs and tool versions.
func init() {
	register(map[string]Msg{
		"AR-E0820": {CatNotFound, "{gate} is not a configured gate", "the configured gates are: {gates}", "pass one of them, or add the gate to the gates list in config.yaml"},
		"AR-E0821": {CatBlocked, "the {profile} profile has no gates", "verify runs the gates listed in gate_profiles.{profile} of config.yaml", "add the project's checks to gates and their ids to gate_profiles.{profile} ('agentready detect' proposes them), or pass --gate <id>"},
		"AR-E0822": {CatBlocked, "verification failed: {failed}", "{n} of {total} gates did not pass in {run}", "fix the cause shown for each gate (logs in {dir}), commit, and run 'agentready verify' again"},
		"AR-E0823": {CatUsage, "{profile} is not a gate profile", "the profiles are: task, feature, merge, phase, release", "pass --profile with one of them"},
		"AR-E0824": {CatBlocked, "{n} tools differ from their pinned versions", "{tools}", "install the pinned versions, or change the pins in env.tools of config.yaml"},
	})
}
