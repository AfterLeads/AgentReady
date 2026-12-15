package config

// descriptions says what each configuration key does, in one line. The reference generator and `config explain`
// read it, and a test fails when a key has none.
var descriptions = map[string]string{
	"adapters.installed":            "the agent tools whose adapters init or adapter install wrote; kept by the engine",
	"approval.channels":             "where a human may approve: tty, prompt-hook, github-pr, or auto (sandbox only)",
	"approval.expiry_hours":         "how long an approval request stays valid",
	"approval.granularity":          "what one approval covers: a feature, or a whole phase on an integration branch",
	"approval.phase_gate":           "whether closing a phase needs a human approval (human) or not (auto)",
	"approval.require_human_test":   "a feature needs human test steps, or a reason why there are none",
	"budgets.changed_files":         "files a task may change before its budget is exceeded",
	"budgets.changed_lines":         "changed lines a task may have before its budget is exceeded",
	"budgets.commands":              "recorded commands and gate runs a task may use",
	"budgets.minutes":               "minutes a task may take from its start",
	"budgets.mode":                  "what an exceeded budget does: warn, or block the task",
	"deps.licences":                 "licences a new dependency may carry without a request",
	"deps.preapproved":              "dependencies that may be added without a request",
	"docs.globs":                    "the files that count as documentation for the Definition of Done",
	"dod.forbid_new_skips":          "a task may not add a skipped test",
	"dod.placeholders":              "patterns that mark unfinished code; a task's changes may not add them",
	"env.tools":                     "tools pinned to a version: name, version_cmd and pin, checked by env check",
	"evidence.phase.environments":   "environments that each need a passing gate before a phase closes",
	"evidence.phase.levels":         "test levels that each need a passing gate before a phase closes",
	"gate_profiles.feature":         "gate ids that feature verify runs",
	"gate_profiles.merge":           "gate ids that run before a merge",
	"gate_profiles.phase":           "gate ids that must pass before a phase closes",
	"gate_profiles.task":            "gate ids that task done runs",
	"gates":                         "the project's checks: id, run, tags, timeout, parser, report, coverage and more",
	"git.branch_pattern":            "the regular expression every feature branch name must match",
	"git.commit.header_max":         "the longest allowed first line of a commit message",
	"git.commit.regex":              "the pattern of the first line when git.commit.style is regex",
	"git.commit.signoff":            "commits need a Signed-off-by line",
	"git.commit.style":              "the commit message rule: conventional commits, or git.commit.regex",
	"git.commit.trailer":            "the trailer that links a commit to its task, such as Refs: AR-TASK-0001",
	"git.commit.types":              "the conventional commit types allowed",
	"git.merge.after_merge":         "what happens to a merged branch: keep it, or archive it with a tag and a delete request",
	"git.merge.mode":                "how features merge: locally with --no-ff, or through a pull request",
	"git.protected_branches":        "branches no agent may commit to directly; auto means the default branch",
	"git.push":                      "whether push runs (auto), waits for a human (manual) or never runs",
	"git.remote":                    "the remote that push and fetch use",
	"git.tags.phase":                "the name of the tag that marks a closed phase; {nn}, {phase} and {plan} are filled in",
	"git.tags.release":              "the pattern a release tag name must match",
	"guard.allowlist_only":          "only commands an allow rule names may run",
	"guard.network":                 "whether a command that reaches the network runs (allow) or asks first (ask)",
	"guard.protected_paths":         "extra paths agents may not write, in addition to the engine's own",
	"guard.unknown_command":         "what a command no rule names does: allow, ask or deny",
	"limits.checkpoint_minutes":     "minutes after which the agent hooks record an automatic checkpoint",
	"limits.lease_minutes":          "how long a task's lease lasts without activity before another session may take it",
	"limits.lock_wait_seconds":      "how long a command waits for the vault lock",
	"limits.review_rounds":          "review rounds without a pass before an escalation",
	"limits.same_failure_repeats":   "repeats of the same failing gate before an escalation",
	"limits.task_attempts":          "refused task done attempts before an escalation",
	"memory.budgets.entry_chars":    "the longest memory entry",
	"memory.budgets.file_lines":     "the most lines one memory file may hold",
	"memory.budgets.index_lines":    "the most lines the memory index may hold",
	"memory.context_budget_lines":   "the most lines context prints for a session start",
	"planning.ambiguous_terms":      "words added to the built-in list of vague terms the completeness score counts",
	"planning.elaboration_approval": "whether accepting the tasks of a later phase needs a human (human) or not (auto)",
	"planning.min_completeness":     "the specification completeness score a plan needs before it is proposed",
	"planning.requirement_style":    "how requirements are written: rfc2119 keywords or ears patterns",
	"planning.task_horizon_phases":  "how many phases ahead must be planned down to tasks",
	"privacy.agents_md":             "whether init writes its block in AGENTS.md: auto (not when git tracks it), block or skip",
	"privacy.public_titles":         "item titles may appear in commit messages, tags and pull requests",
	"profile":                       "the preset: guarded, phase-gated or sandbox; explicit keys win over it",
	"project.name":                  "the project's name; empty means the folder name",
	"project.projects":              "the packages of a monorepo: key, path and types",
	"review.model":                  "the model the generated reviewer agent uses, when the tool lets one be chosen",
	"review.model_diversity":        "whether the reviewer must use another model than the implementer: off, warn or require",
	"review.required_lenses":        "the lenses every review round must cover",
	"review.security_globs":         "paths whose change adds the security lens to a review",
	"schema_version":                "the version of this file's format",
	"scope.enforcement":             "what a change outside a task's declared scope does: warn, or block",
	"tests.criterion_pattern":       "the pattern that finds acceptance criterion identifiers in test names",
	"tests.globs":                   "the files that count as tests",
	"triggers":                      "what puts a pending item in front of the human in status",
	"worktrees.cleanup":             "what happens to a feature worktree after its merge: retired at once, or on request",
	"worktrees.location":            "where feature worktrees go: inside the vault (inside), or beside the repository (sibling)",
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
