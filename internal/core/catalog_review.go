package core

// Review messages: requests, rounds, the role token, checklists, findings and verdicts.
func init() {
	register(map[string]Msg{
		"AR-E0900": {CatBlocked, "{feature} is not ready for review", "{conditions}", "{do}"},
		"AR-E0901": {CatBlocked, "{review} of {subject} is still open (round {round}, {status})", "a subject has one open review at a time", "finish it with 'agentready review submit', then request the next round"},
		"AR-E0902": {CatHuman, "{subject} reached the review round limit of {limit}", "{rounds} rounds ended without PASS; escalation {escalation} is open", "ask the human to decide on {escalation} ('agentready resolve {escalation} --decision extend:<n>|replan|takeover|cancel')"},
		"AR-E0903": {CatBlocked, "{session} cannot review {subject}", "{why}", "start a separate session with 'agentready session start --role reviewer' in its own context"},
		"AR-E0904": {CatBlocked, "the review token is missing or not valid for {review}", "review submit needs the role token that 'agentready review start' printed once in the reviewer's context; a token works once", "pass --token <token>, or start a new reviewer part with 'agentready review start {review}'"},
		"AR-E0905": {CatBlocked, "the verdict {verdict} is refused for {review}", "{failures}", "{do}"},
		"AR-E0917": {CatBlocked, "{session} cannot review {subject}: {why}", "review.model_diversity is require: the reviewer runs on a different model from every session that implemented or proposed the subject (AR-REQ-0710)", "start the reviewer session with another model, recorded with 'agentready session start --role reviewer --model <model>'; or have a human relax review.model_diversity"},
		"AR-E0916": {CatInvalid, "{pair} is not a contradiction candidate of {review}", "the pairs to judge are: {pairs}", "pass one of them as --pair A,B; 'agentready review show {review}' lists them"},
		"AR-E0906": {CatInvalid, "{lens} is not a lens of {review}", "the lenses of this part are: {lenses}", "pass one of them"},
		"AR-E0907": {CatInvalid, "{item} is not an item of the {lens} checklist", "the {lens} checklist has items 1 to {n}", "pass --item <number>; 'agentready review show {review}' lists them"},
		"AR-E0908": {CatUsage, "{flag} must be one of: {values}", "{what}", "pass one of them"},
		"AR-E0909": {CatUsage, "a finding needs {missing}", "every finding has a severity, a lens and a location (a file with an optional line, or a plan item)", "pass {missing}"},
		"AR-E0910": {CatBlocked, "{review} is {status}", "{why}", "{do}"},
		"AR-E0911": {CatBlocked, "this session has no open reviewer part", "checklist answers, findings and the verdict belong to the reviewer session that ran 'agentready review start'", "run 'agentready review start <review>' in this session, or pass --review <review>"},
		"AR-E0912": {CatInvalid, "{finding} cannot go from {from} to {to}", "{why}", "{do}"},
		"AR-E0913": {CatUsage, "the answer to adversarial question {item} is too short", "a written answer names the files, tests or inputs that were checked, in at least one sentence", "pass --note \"<answer>\""},
		"AR-E0914": {CatBlocked, "{plan} has no proposed revision", "a plan review is bound to a proposed revision", "run 'agentready plan propose {plan} --reason \"…\"' first"},
		"AR-E0915": {CatHuman, "{subject} waits on escalation {escalation}", "{cause}; only a human resolves an escalation", "ask the human to decide on {escalation} ('agentready resolve {escalation} --decision …')"},
	})
}
