package core

// Base catalog: usage, vault, configuration and environment messages.
func init() {
	register(map[string]Msg{
		"AR-E0001": {CatUsage, "unknown command {cmd}", "{cmd} is not a command of agentready", "run 'agentready help' to see the commands"},
		"AR-E0002": {CatUsage, "missing argument {arg}", "the command {cmd} needs {arg}", "run 'agentready {cmd} --help' for an example"},
		"AR-E0003": {CatUsage, "invalid flag: {flag}", "{reason}", "run 'agentready {cmd} --help' to see the flags"},
		"AR-E0004": {CatUsage, "unexpected argument {arg}", "the command {cmd} takes no more arguments", "run 'agentready {cmd} --help'"},
		"AR-E0005": {CatUsage, "invalid value {value} for {name}", "{reason}", "use one of: {allowed}"},
		"AR-E0006": {CatNotFound, "{id} was not found", "no item or record with this identifier exists in the vault", "run 'agentready status' or 'agentready plan show' to see the identifiers in use"},

		"AR-E9998": {CatInternal, "unknown message code {code}", "the message catalog has no entry for this code", "report this as a bug"},
		"AR-E9999": {CatInternal, "an unexpected internal error occurred", "{reason}", "run the command again with -v and report the output as an issue of the project"},

		"AR-E0101": {CatInvalid, "no vault found", "no {vault} directory was found for {path}", "run 'agentready init' in the project folder, or pass --vault <path>"},
		"AR-E0102": {CatInvalid, "the vault is incomplete: {missing} is missing", "the vault layout is damaged or was created by an interrupted command", "run 'agentready init' again (it continues where it stopped, and brings a lost config.yaml back) or 'agentready doctor'"},
		"AR-E0103": {CatInvalid, "vault version {found} is newer than this engine supports ({supported})", "a newer AgentReady wrote this vault", "install the newer AgentReady version"},
		"AR-E0104": {CatInvalid, "vault version {found} needs a migration to {supported}", "an older AgentReady wrote this vault", "run 'agentready migrate'"},
		"AR-E0105": {CatConflict, "the vault is locked by {holder}", "another command is changing the vault and did not finish within {seconds} seconds", "wait for it to finish, then run the command again; 'agentready doctor' shows the lock"},
		"AR-E0106": {CatEnv, "cannot write {path}", "{reason}", "check the permissions of the folder and the free disk space"},
		"AR-E0107": {CatBlocked, "work is stopped: {reason}", "an emergency stop was set by {by} at {at}", "a human may clear it with 'agentready stop --clear' in their own terminal"},

		"AR-E0201": {CatInvalid, "config.yaml is invalid: {problem}", "{where}", "fix the file; 'agentready config explain' shows every key with its default"},
		"AR-E0202": {CatInvalid, "unknown configuration key {key}{at}", "config.yaml may contain only the documented keys", "remove or correct the key; 'agentready config explain' lists them"},

		"AR-E0301": {CatEnv, "git was not found", "AgentReady needs git {min} or newer on the search path", "install git and run the command again"},
		"AR-E0302": {CatEnv, "git {found} is too old", "AgentReady needs git {min} or newer", "update git"},
		"AR-E0303": {CatEnv, "this folder is not inside a git repository", "the command needs a git repository", "run it inside your project, or run 'agentready init' to create one"},
		"AR-E0304": {CatEnv, "git failed: {cmd}", "{reason}", "fix the git problem named above and run the command again"},
		"AR-E0305": {CatEnv, "git has no identity for the first commit", "the root commit of a new project uses your git identity", "run: git config --global user.name \"Your Name\" and git config --global user.email you@example.com"},
		"AR-E0306": {CatHuman, "the folder has files but no commit yet", "AgentReady never commits your own files", "make the first commit yourself: 'git init' first if the folder is not a repository yet, look with 'git status' whether anything is in the list that does not belong to the project, then git add -A && git commit -m \"initial commit\"; then run 'agentready init' again"},
		"AR-E0310": {CatUsage, "{path} is {what}, not a project folder", "a project's folder becomes a git repository, and this one would take in everything you keep there, private files too", "make a folder for the project and set AgentReady up in there, with these commands one after the other: {steps}"},
		"AR-E0311": {CatUsage, "this folder is part of a git repository that is {what} ({path})", "AgentReady would take all of {path} for the project; a project needs a repository of its own", "in the project's folder run 'git init', then 'agentready init' again; the other repository stays as it is"},
		"AR-E0312": {CatUsage, "{path} is {what}, not a project folder", "it is a git repository, but as a project AgentReady would take in everything you keep there, private files too", "make a folder for the project and set AgentReady up in there, with these commands one after the other: {steps}. If this repository is the project, as one of your settings files can be, run 'agentready init --mode existing'"},
		"AR-E0307": {CatUsage, "the project looks {detected}, not {asked}", "--mode asserts the expected mode and detection disagrees", "run 'agentready init' without --mode, or with --mode {detected}"},
		"AR-E0308": {CatUsage, "no branch to protect could be determined", "the head is detached and none of the usual branches exists", "check out the branch to protect (for example: git switch main), then run the command again"},
		"AR-E0309": {CatConflict, "the working tree has uncommitted changes", "{reason}", "commit or stash them first (git status shows them)"},

		"AR-E0401": {CatHuman, "this command needs a human at an interactive terminal", "{cmd} is a human decision; agents and scripts cannot make it", "ask the human to run in their own terminal: agentready {cmd}"},
		"AR-E0404": {CatHuman, "this window is not seen as an interactive terminal", "{cmd} is a human decision made at a terminal, and Git Bash's own window (MinTTY) does not look like one to Windows programs", "run it in PowerShell or Windows Terminal, or in Git Bash as: winpty agentready {cmd}"},
		"AR-E0402": {CatCancel, "cancelled", "the confirmation code did not match", "run the command again and type the code shown"},

		"AR-E1001": {CatInvalid, "the worklog is broken at event {seq}", "{reason}", "run 'agentready log verify' for details; a human decides how to proceed"},
	})
}
