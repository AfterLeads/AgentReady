package core

// The phase gate.
func init() {
	register(map[string]Msg{
		"AR-E0983": {CatBlocked, "the release is not ready", "{conditions}", "{do}"},
		"AR-E0941": {CatBlocked, "{phase} is not ready to close", "{conditions}", "{do}"},
		"AR-E0942": {CatHuman, "closing {phase} waits for the human's approval {approval}",
			"approval.phase_gate is human: a phase closes only with a phase-gate approval bound to {target} @ {head}",
			"show the card to the human; after they approve in their own terminal, run 'agentready phase close {phase}' again"},
		"AR-E0943": {CatConflict, "the tag {tag} already exists at {commit}", "a phase tag is never moved, and {phase} passed its gate at {head}",
			"give git.tags.phase a placeholder for the plan or the phase identifier so that each phase gets its own tag (docs/phases.md), or delete the old tag through 'agentready request delete-tag {tag}'"},
		"AR-E0944": {CatInvalid, "git.tags.phase gives {tag}, which is not a valid tag name", "a tag name follows git's rules for references",
			"change git.tags.phase in config.yaml; it may use {nn}, {phase} and {plan}"},
		"AR-E0945": {CatUsage, "{ref} is not an exit criterion", "{why}", "pass --exit <phase>#<n>, where n counts the exit criteria of the phase from 1 ('agentready report dod --phase <phase>' lists them)"},
		"AR-E0946": {CatConflict, "{phase} is already closed", "it was closed at {at} with the tag {tag}", "nothing to approve; carry on with the next phase"},
		"AR-E0947": {CatUsage, "approval.phase_gate is auto", "this project closes a phase without a human approval", "run 'agentready phase close {phase}'"},
	})
}
