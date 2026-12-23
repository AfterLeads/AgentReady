package core

// Approval messages: the key, approval requests, human decisions and escalation decisions.
func init() {
	register(map[string]Msg{
		"AR-E0403": {CatHuman, "the confirmation code did not match", "the code typed back differs from the one shown, so nothing was recorded", "run the command again in your own terminal and type the code it shows"},
		"AR-E0920": {CatEnv, "the approval key cannot be used: {reason}", "the key at {path} seals every human decision; it must lie outside every repository and be readable by its owner only", "{do}"},
		"AR-E0921": {CatBlocked, "{subject} is not ready for approval", "{conditions}", "{do}"},
		"AR-E0998": {CatBlocked, "{feature} needs no approval of its own: the mandate of {mandate} covers it ({tier}, {decision})", "with profile lazy, a person approves a merge into the phase branch only when the mandate does not cover it", "run 'agentready merge {feature}'"},
		"AR-E0922": {CatBlocked, "this project approves per {granularity}, not per feature", "approval.granularity is {granularity}: one approval covers the whole phase at its gate", "carry on with the next feature; the phase gate asks for the approval ('agentready phase close <phase>')"},
		"AR-E0923": {CatConflict, "{approval} is {status}", "{why}", "{do}"},
		"AR-E0924": {CatBlocked, "{plan} has no PASS plan review of revision {revision}", "{why}", "run 'agentready review request --plan {plan}' and let a separate reviewer session finish it"},
		"AR-E0925": {CatUsage, "approval request needs --feature, --phase or --plan", "an approval is for a feature merge, a phase gate or a plan revision", "pass --feature <feature>, --phase <phase> or --plan <plan>"},
		"AR-E0926": {CatUsage, "{decision} is not a decision for {escalation}", "{why}", "pass --decision with one of: {allowed}"},
		"AR-E0927": {CatConflict, "{escalation} is already resolved", "it was resolved with {decision}", "nothing to do; 'agentready status' shows what is open"},
		"AR-E0928": {CatInvalid, "the seal of {approval} is missing or wrong", "the record was not written by AgentReady with this user's key, or it was changed afterwards; it is ignored", "ask for a new approval with 'agentready approval request …'; 'agentready doctor' lists every unsealed record"},
		"AR-E0929": {CatNotFound, "escalation {escalation} was not found", "no escalation with this identifier was opened in this vault", "run 'agentready status' to see the open escalations"},
	})
}
