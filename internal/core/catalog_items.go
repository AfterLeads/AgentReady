package core

// Item, register and plan messages.
func init() {
	register(map[string]Msg{
		"AR-E0701": {CatInvalid, "lint found {n}", "items that break the schema, a reference or the file format cannot be planned or traced", "fix each line marked error above and run 'agentready lint' again"},
		"AR-E0702": {CatNotFound, "{id} was not found", "no {what} with this identifier or alias exists in the vault", "{do}"},
		"AR-E0703": {CatUsage, "{value} is not a valid {what}", "allowed: {allowed}", "pass one of the allowed values"},
		"AR-E0704": {CatConflict, "{file} already exists", "an item file is never overwritten", "choose another title, or edit the existing file"},
		"AR-E0705": {CatBlocked, "plan check found {n} problems", "a plan with these problems cannot be proposed or worked on safely", "fix each line marked error above; warnings do not block"},
		"AR-E0706": {CatBlocked, "trace found {n} gaps", "every requirement must reach criteria, features, tasks and evidence", "close each gap listed above, or deprecate the requirement with a reason"},
		"AR-E0707": {CatInvalid, "{file} cannot be changed", "{reason}", "fix the file by hand (agentready lint shows where), then run the command again"},
		"AR-E0708": {CatInvalid, "{id} is already {status}", "{why}", "{do}"},
		"AR-E0710": {CatBlocked, "{plan} scores {score} for completeness, below the minimum of {min}", "{n} defects lower the score: missing criteria or fields, ambiguous or compound statements, undecidable criteria and placeholders", "fix the defects listed above, worst item first ('agentready spec score' shows each item), then propose again"},
		"AR-E0711": {CatBlocked, "spec check found {n} errors", "a specification with conflicting definitions cannot be proposed", "fix each line marked error above and run 'agentready spec check' again"},
		"AR-E0713": {CatBlocked, "the interview of {plan} is not finished: {n}", "{why}", "ask the person about each open area and record it with 'agentready interview settle'; then a fresh reviewer session hunts for questions nobody asked and records the round with 'agentready interview round --found <n>', until a round finds none"},
		"AR-E0715": {CatUsage, "{workflow} starts no plan of its own", "{why}", "{do}"},
		"AR-E0716": {CatBlocked, "the workflow of {plan} changes only through a change request", "the approval sealed the workflow with the rest of the plan", "open one with 'agentready pcr open', switch the workflow, then 'agentready pcr propose'"},
		"AR-E0717": {CatUsage, "a workflow needs its reason", "the approval card shows the person why this workflow fits their request: one line of at most {max} characters", "pass --reason \"…\" with one line"},
		"AR-E0714": {CatBlocked, "{item} cannot be met by a note: {n}", "{why}", "set out the matrix with 'agentready production matrix', give each cell its outcome and test with 'agentready production cell', then record the evidence"},
		"AR-E0718": {CatHuman, "Lazy mode cannot be switched {way} from here", "{why}", "run 'agentready lazy {way}' in your own terminal; it shows every change first and asks for a code"},
		"AR-E0719": {CatConflict, "{plan} takes no mandate", "{why}", "{do}"},
		"AR-E0712": {CatNotFound, "the vault defines no item {ids}", "impact follows identifiers of requirements, criteria, specifications, decisions, features and tasks", "check the spelling of each identifier (an alias also works), then run 'agentready impact' again"},
		"AR-E0841": {CatBlocked, "{plan} has an approved baseline (revision {rev}); a new revision needs a change request", "after approval a plan changes only through a change request, which carries the diff, the checks and the impact (AR-REQ-0207)", "{do}"},
		"AR-E0842": {CatBlocked, "{unit} rests on items under change in {pcr}", "{files} changed under the open change request; work on them waits for its decision", "wait for the decision ('agentready pcr show {pcr}'), or work on a task that does not depend on them ('agentready next')"},
		"AR-E0843": {CatConflict, "{plan} already has an open change request, {pcr}", "one change request per plan is open at a time", "propose it with 'agentready pcr propose {pcr}', or cancel it with 'agentready pcr cancel {pcr} --reason …'"},
		"AR-E0844": {CatBlocked, "{plan} has no approved baseline", "a change request changes an approved revision; before the first approval the plan changes freely", "run 'agentready plan propose {plan} --reason …'"},
		"AR-E0845": {CatBlocked, "{pcr} changes nothing", "the files of {plan} match its base revision {rev}", "edit the items the request is for, or cancel it with 'agentready pcr cancel {pcr} --reason …'"},
		"AR-E0846": {CatNotFound, "{plan} has no open change request", "change requests are opened on an approved plan with 'agentready pcr open'", "run 'agentready pcr open --plan {plan} --reason …'"},
		"AR-E0847": {CatBlocked, "{pcr} is {status}", "only an open or proposed change request can be proposed or cancelled", "open a new one with 'agentready pcr open --plan <plan> --reason …'"},
		"AR-E0849": {CatBlocked, "{plan} has nothing to elaborate", "its files match the baseline revision {rev}", "write the tasks of the phase's features under plans/, then run 'agentready plan elaborate {phase}' again"},
		"AR-E0850": {CatUsage, "{stage} is not a planning stage", "the stages are {stages}", "run 'agentready plan stage <stage> --plan <plan>' with one of them"},
		"AR-E0851": {CatBlocked, "{n} source identifiers are not adopted", "the loss check found identifiers that no item carries as an alias and that were not dropped; the list is in {report}", "import them ('agentready adopt import'), add them as aliases, or drop each with 'agentready adopt drop <ID> --reason …'"},
		"AR-E0863": {CatInvalid, "the record of revision {rev} of {plan} is not the one AgentReady wrote", "{file} does not match the hash the worklog recorded for that revision; drift, change requests and approvals are measured against it", "restore the file from the vault tag {tag} ('agentready vault log' shows its history); a person investigates who changed it"},
		"AR-E0848": {CatInternal, "{file} cannot be restored from {tag}", "the vault tag of the base revision does not hold the file", "run 'agentready doctor' and restore the file by hand from the vault history ('agentready vault log')"},
		"AR-E0709": {CatUsage, "{what} needs {need}", "{why}", "{do}"},
	})
}
