package core

// Merge, feature update and push messages.
func init() {
	register(map[string]Msg{
		"AR-E0970": {CatHuman, "{feature} is not approved for a merge at its head: {n} conditions are not met", "{conditions}",
			"a PASS review at the current head and a valid human approval come first; 'agentready feature status {feature}' shows what each needs"},
		"AR-E0971": {CatBlocked, "{feature} is not ready to merge: {n} conditions are not met", "{conditions}",
			"meet each condition listed above ('agentready feature status {feature}' gives the command for each), then run 'agentready merge {feature}' again"},
		"AR-E0972": {CatConflict, "merging {feature} into {target} conflicts in {files}", "the merge was aborted; {branch} and {target} are unchanged",
			"run 'agentready feature update {feature}' to merge {target} into {branch}, resolve the conflicts there, and take the feature through verification, review and approval again"},
		"AR-E0973": {CatBlocked, "the merged tree of {feature} and {target} fails the merge profile: {failed}", "the merge was aborted and {target} is unchanged; the gates ran in {run}",
			"run 'agentready feature update {feature}', fix the cause on {branch} (logs in {dir}), and take the feature through verification, review and approval again"},
		"AR-E0974": {CatHuman, "{feature} was already merged into {target} by {commit}", "a merge consumes its approval; {approval} is consumed",
			"a further change goes on a new branch (a new feature or a fix/ branch) with its own review and approval"},
		"AR-E0975": {CatBlocked, "git.merge.mode is pr: features reach {target} through pull requests", "in pull-request mode the human approves by merging on the hosting service",
			"push the branch ('agentready push') and open the pull request there, or set git.merge.mode to local"},
		"AR-E0976": {CatConflict, "merging {target} into {branch} conflicts in {files}", "feature update left the merge in progress on {branch} for you to resolve",
			"resolve the conflicts, stage the files, finish with 'git commit --no-edit', then run 'agentready feature verify {feature}' (or 'git merge --abort' to give up)"},
		"AR-E0977": {CatBlocked, "nothing is pushed: git.push is never", "this project keeps its branches local",
			"set git.push to manual or auto in config.yaml if the branches should reach {remote}"},
		"AR-E0978": {CatEnv, "the remote {remote} is not configured", "push sends branches to git.remote, which this repository does not have",
			"add the remote ('git remote add {remote} <url>', a human's change), or set git.remote in config.yaml"},
		"AR-E0979": {CatNetwork, "pushing {branch} to {remote} failed", "{reason}",
			"check the network and the remote; a refusal by the remote (a non-fast-forward) is never forced: run 'agentready feature update' or sync {branch} first"},
	})
}
