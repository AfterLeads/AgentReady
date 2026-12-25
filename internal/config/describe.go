package config

// descriptions says what each configuration key does, in one line. The reference generator and `config explain`
// read it, and a test fails when a key has none.
var descriptions = map[string]string{
	"adapters.installed":              "the agent tools whose adapters init or adapter install wrote; kept by the engine",
	"approval.channels":               "where a human may approve: tty, prompt-hook, github-pr, auto (sandbox only), or mandate (lazy only: the engine approves within the mandate)",
	"approval.expiry_hours":           "how long an approval request stays valid",
	"approval.granularity":            "what one approval covers: a feature, or a whole phase on an integration branch",
	"approval.lazy_at_terminal":       "true: Lazy mode is switched on only at the terminal or in the settings page, not by typing /agentready-lazy on in the agent tool",
	"approval.phase_gate":             "whether closing a phase needs a human approval (human) or not (auto)",
	"approval.require_human_test":     "a feature needs human test steps, or a reason why there are none",
	"budgets.changed_files":           "files a task may change before its budget is exceeded",
	"budgets.changed_lines":           "changed lines a task may have before its budget is exceeded",
	"budgets.commands":                "recorded commands and gate runs a task may use",
	"budgets.minutes":                 "minutes a task may take from its start",
	"budgets.mode":                    "what an exceeded budget does: warn, or block the task",
	"deps.licences":                   "licences a new dependency may carry without a request",
	"deps.lookalike_ignore":           "package names that resemble a popular package on purpose and are not stopped for it",
	"deps.lookalike_protect":          "the project's own package names, protected like the popular ones from look-alike new packages",
	"deps.advisories":                 "local copies of the OSV advisory database (folders of OSV records or OSV all.zip files) that 'deps check' matches the locked packages against; never downloaded by AgentReady",
	"deps.min_release_days":           "how many days 'deps settings' expects each package manager to wait before it installs a newly published version; 0 checks nothing",
	"deps.vex":                        "statements that an advisory does not affect the project: {id, package, status: not_affected or fixed, reason}",
	"deps.preapproved":                "dependencies that may be added without a request",
	"checks.files.max_kb":             "the largest file builtin:files accepts, in KB (0: no limit)",
	"checks.files.forbidden":          "file names or globs builtin:files refuses, such as private keys and .env files",
	"checks.text.rules":               "the rules builtin:text applies: line-endings, bom, trailing-space, final-newline, mixed-indent",
	"checks.workflows.pin_actions":    "builtin:workflows asks for every action pinned to a full commit hash",
	"checks.exceptions":               "findings excused until a date: {check, rule, paths, until: YYYY-MM-DD, reason}",
	"checks.pre_commit":               "the checks the pre-commit hook runs over the staged files; a new finding blocks the commit",
	"checks.ignore":                   "globs the repository checks skip, such as vendored and generated files",
	"git.commit.identity.allowed":     "who may author commits: 'Name <email>', 'email' or '*@domain' (empty: anyone)",
	"git.commit.identity.committer":   "the committer must be in git.commit.identity.allowed too, not only the author",
	"git.commit.atomic.max_files":     "the most files one commit may change (0: no limit)",
	"git.commit.atomic.max_lines":     "the most added plus removed lines one commit may have (0: no limit)",
	"git.commit.atomic.ignore":        "files the commit size limits do not count, such as lockfiles",
	"git.commit.atomic.match_types":   "a docs commit changes only documentation and a test commit only tests",
	"git.commit.signing":              "whether commits must be signed: off, any, ssh or gpg",
	"docs.required":                   "files builtin:docs requires, each with at least 50 characters of content",
	"docs.coupling":                   "pairs {when, need}: work that changes a file of when must change a file of need (builtin:docs)",
	"docs.not_needed_trailer":         "the commit trailer that excuses a change from docs.coupling, with a reason of 10 or more characters",
	"docs.changelog.file":             "the changelog builtin:docs expects an entry in",
	"docs.changelog.types":            "commit types that need a changelog entry; breaking for a breaking change (empty: none)",
	"docs.stale_days":                 "days after its review date (docs.stale_key) that a document counts as stale (0: not checked)",
	"docs.stale_key":                  "the front-matter key that holds a document's last review date, as YYYY-MM-DD",
	"docs.globs":                      "the files that count as documentation for the Definition of Done",
	"dod.forbid_new_skips":            "a task may not add a skipped test",
	"dod.placeholders":                "patterns that mark unfinished code; a task's changes may not add them",
	"env.tools":                       "tools pinned to a version: name, version_cmd and pin, checked by env check",
	"evidence.phase.environments":     "environments that each need a passing gate before a phase closes",
	"evidence.phase.levels":           "test levels that each need a passing gate before a phase closes",
	"evidence.sign":                   "sign each merge's evidence note (refs/notes/agentready-evidence) with the key 'agentready evidence key' makes",
	"evidence.trace_notes":            "write a note under refs/notes/agentready on each commit made in an agent session (session, tool, model, task)",
	"gate_profiles.feature":           "gate ids that feature verify runs",
	"gate_profiles.merge":             "gate ids that run before a merge",
	"gate_profiles.release":           "gate ids that must pass, in a run of the release profile at the commit, before release tag tags it",
	"gate_profiles.phase":             "gate ids that must pass before a phase closes",
	"gate_profiles.stop":              "gate ids the agent hooks run when the agent ends its turn; failures go back to the agent as feedback",
	"gate_profiles.task":              "gate ids that task done runs",
	"gates":                           "the project's checks: id, run, tags, timeout, parser, report, coverage, paths, inputs and more",
	"git.branch_pattern":              "the regular expression every feature branch name must match",
	"git.commit.header_max":           "the longest allowed first line of a commit message",
	"git.commit.regex":                "the pattern of the first line when git.commit.style is regex",
	"git.commit.signoff":              "commits need a Signed-off-by line",
	"git.commit.style":                "the commit message rule: conventional commits, or git.commit.regex",
	"git.commit.trailer":              "the trailer that links a commit to its task, such as Refs: AR-TASK-0001",
	"git.commit.types":                "the conventional commit types allowed",
	"git.merge.after_merge":           "what happens to a merged branch: keep it, or archive it with a tag and a delete request",
	"git.merge.mode":                  "how features merge: locally with --no-ff, or through a pull request",
	"git.protected_branches":          "branches no agent may commit to directly; auto means the default branch",
	"git.push":                        "when branches are pushed: after task done and a merge (auto), only by 'agentready push' (manual), or never",
	"git.remote":                      "the remote that push and fetch use",
	"git.tags.phase":                  "the name of the tag that marks a closed phase; {nn}, {phase} and {plan} are filled in",
	"git.tags.release":                "the pattern a release tag name must match",
	"guard.allowlist_only":            "only commands an allow rule names may run",
	"guard.network":                   "whether a command that reaches the network runs (allow) or asks first (ask)",
	"guard.require_mcp_pins":          "deny tool calls to an MCP server that is not pinned with 'agentready mcp pin', or changed since",
	"guard.packs":                     "opt-in rule groups for destructive commands: cloud, containers and database",
	"guard.protected_paths":           "extra paths agents may not write, in addition to the engine's own",
	"guard.unknown_command":           "what a command no rule names does: allow, ask or deny",
	"limits.checkpoint_minutes":       "minutes after which the agent hooks record an automatic checkpoint",
	"limits.lease_minutes":            "how long a task's lease lasts without activity before another session may take it",
	"limits.lock_wait_seconds":        "how long a command waits for the vault lock",
	"limits.review_rounds":            "review rounds without a pass before an escalation",
	"limits.stop_rounds":              "end-of-turn feedback rounds in a row, without the user writing, before the agent is left to stop",
	"limits.same_failure_repeats":     "repeats of the same failing gate before an escalation",
	"limits.task_attempts":            "refused task done attempts before an escalation",
	"memory.budgets.entry_chars":      "the longest memory entry",
	"memory.budgets.file_lines":       "the most lines one memory file may hold",
	"memory.budgets.index_lines":      "the most lines the memory index may hold",
	"lazy.auto_tier":                  "Lazy mode: the highest risk tier the engine approves without listing it: T0, T1 or T2",
	"lazy.checkpoint_tier":            "Lazy mode: the highest risk tier approved and listed at the next checkpoint: T1 or T2; above it a person decides",
	"lazy.independence":               "Lazy mode: the least separated review accepted: family, model, session, or auto (one-model safeguards below family)",
	"lazy.max_unseen_merges":          "Lazy mode: approvals under the mandate that may pile up before the run waits for a checkpoint",
	"lazy.mutation_min":               "Lazy mode: the percent of planted faults the tests must catch; 0 turns the check off",
	"lazy.reviewers_t2":               "Lazy mode: independent reviewer sessions a T2 change needs",
	"lazy.tripwires.denials_in_a_row": "Lazy mode: guard denials in a row that stop the run for a person",
	"lazy.tripwires.denials_total":    "Lazy mode: guard denials in one run that stop it for a person",
	"memory.context_budget_lines":     "the most lines context prints for a session start",
	"planning.ambiguous_terms":        "words added to the built-in list of vague terms the completeness score counts",
	"planning.elaboration_approval":   "whether accepting the tasks of a later phase needs a human (human) or not (auto)",
	"planning.min_completeness":       "the specification completeness score a plan needs before it is proposed",
	"planning.requirement_style":      "how requirements are written: rfc2119 keywords or ears patterns",
	"planning.task_horizon_phases":    "how many phases ahead must be planned down to tasks",
	"privacy.agents_md":               "whether init writes its block in AGENTS.md: auto (not when git tracks it), block or skip",
	"privacy.public_titles":           "item titles may appear in commit messages, tags and pull requests",
	"profile":                         "the preset: guarded, phase-gated, sandbox or lazy; explicit keys win over it",
	"project.name":                    "the project's name; empty means the folder name",
	"project.projects":                "the packages of a monorepo: key, path and types",
	"review.model":                    "the model the generated reviewer agent uses, when the tool lets one be chosen",
	"review.model_diversity":          "whether the reviewer must use another model than the implementer: off, warn or require",
	"review.required_lenses":          "the lenses every review round must cover",
	"review.security_globs":           "paths whose change adds the security lens to a review",
	"schema_version":                  "the version of this file's format",
	"scope.enforcement":               "what a change outside a task's declared scope does: warn, or block",
	"tests.criterion_pattern":         "the pattern that finds acceptance criterion identifiers in test names",
	"tests.globs":                     "the files that count as tests",
	"triggers":                        "what puts a pending item in front of the human in status",
	"worktrees.cleanup":               "what happens to a feature worktree after its merge: retired at once, or on request",
	"worktrees.location":              "where feature worktrees go: inside the vault (inside), or beside the repository (sibling)",
}

// Describe returns what a configuration key does.
func Describe(key string) (string, bool) {
	d, ok := descriptions[key]
	return d, ok
}

// Undocumented lists the keys without a description and the descriptions of keys that no longer exist.
func Undocumented() (missing, stale []string) {
	keys := map[string]bool{}
	for _, k := range Keys() {
		keys[k] = true
		if _, ok := descriptions[k]; !ok {
			missing = append(missing, k)
		}
	}
	for k := range descriptions {
		if !keys[k] {
			stale = append(stale, k)
		}
	}
	return missing, stale
}
