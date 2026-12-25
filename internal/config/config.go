// Package config reads, validates and explains config.yaml. Every key has a documented default; unknown keys are
// errors; a profile changes a few defaults and explicit keys always win over the profile.
package config

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/afterleads/agentready/internal/core"
)

// SchemaVersion is the configuration schema this engine reads and writes.
const SchemaVersion = 1

// Profiles are the presets of `profile`.
var Profiles = []string{"guarded", "phase-gated", "sandbox", "lazy"}

// Config mirrors config.yaml.
type Config struct {
	SchemaVersion int          `yaml:"schema_version" json:"schema_version"`
	Project       Project      `yaml:"project" json:"project"`
	Profile       string       `yaml:"profile" json:"profile"`
	Git           Git          `yaml:"git" json:"git"`
	Worktrees     Worktrees    `yaml:"worktrees" json:"worktrees"`
	Gates         []Gate       `yaml:"gates" json:"gates"`
	GateProfiles  GateProfiles `yaml:"gate_profiles" json:"gate_profiles"`
	Tests         Tests        `yaml:"tests" json:"tests"`
	Docs          Docs         `yaml:"docs" json:"docs"`
	DoD           DoD          `yaml:"dod" json:"dod"`
	Env           Env          `yaml:"env" json:"env"`
	Limits        Limits       `yaml:"limits" json:"limits"`
	Budgets       Budgets      `yaml:"budgets" json:"budgets"`
	Approval      Approval     `yaml:"approval" json:"approval"`
	Review        Review       `yaml:"review" json:"review"`
	Planning      Planning     `yaml:"planning" json:"planning"`
	Scope         Scope        `yaml:"scope" json:"scope"`
	Deps          Deps         `yaml:"deps" json:"deps"`
	Checks        Checks       `yaml:"checks" json:"checks"`
	Evidence      Evidence     `yaml:"evidence" json:"evidence"`
	Guard         Guard        `yaml:"guard" json:"guard"`
	Memory        Memory       `yaml:"memory" json:"memory"`
	Privacy       Privacy      `yaml:"privacy" json:"privacy"`
	Adapters      Adapters     `yaml:"adapters" json:"adapters"`
	Triggers      []string     `yaml:"triggers" json:"triggers"`
	Lazy          Lazy         `yaml:"lazy" json:"lazy"`
}

// Project names the project and its packages.
type Project struct {
	Name     string       `yaml:"name" json:"name"`
	Projects []SubProject `yaml:"projects" json:"projects"`
}

// SubProject is one package of a monorepo.
type SubProject struct {
	Key   string   `yaml:"key" json:"key"`
	Path  string   `yaml:"path" json:"path"`
	Types []string `yaml:"types" json:"types"`
}

// Git holds the git policy.
type Git struct {
	ProtectedBranches []string `yaml:"protected_branches" json:"protected_branches"`
	BranchPattern     string   `yaml:"branch_pattern" json:"branch_pattern"`
	Commit            Commit   `yaml:"commit" json:"commit"`
	Remote            string   `yaml:"remote" json:"remote"`
	Push              string   `yaml:"push" json:"push"`
	Merge             Merge    `yaml:"merge" json:"merge"`
	Tags              Tags     `yaml:"tags" json:"tags"`
}

// Commit is the commit-message policy.
type Commit struct {
	Style     string   `yaml:"style" json:"style"`
	Types     []string `yaml:"types" json:"types"`
	HeaderMax int      `yaml:"header_max" json:"header_max"`
	Regex     string   `yaml:"regex" json:"regex"`
	Trailer   string   `yaml:"trailer" json:"trailer"`
	Signoff   bool     `yaml:"signoff" json:"signoff"`
	Identity  Identity `yaml:"identity" json:"identity"`
	Atomic    Atomic   `yaml:"atomic" json:"atomic"`
	Signing   string   `yaml:"signing" json:"signing"`
}

// Identity names who may author commits. Empty: anyone.
type Identity struct {
	Allowed   []string `yaml:"allowed" json:"allowed,omitempty"`     // "Name <email>", "email" or "*@domain"
	Committer bool     `yaml:"committer" json:"committer,omitempty"` // the committer must be allowed too
}

// Atomic keeps a commit small enough to review as one change.
type Atomic struct {
	MaxFiles   int      `yaml:"max_files" json:"max_files,omitempty"`     // 0: no limit
	MaxLines   int      `yaml:"max_lines" json:"max_lines,omitempty"`     // added plus removed lines; 0: no limit
	Ignore     []string `yaml:"ignore" json:"ignore,omitempty"`           // files the limits do not count
	MatchTypes bool     `yaml:"match_types" json:"match_types,omitempty"` // docs and test commits touch only docs and tests
}

// Merge is the merge policy.
type Merge struct {
	Mode       string `yaml:"mode" json:"mode"`
	AfterMerge string `yaml:"after_merge" json:"after_merge"`
}

// Tags are tag name patterns.
type Tags struct {
	Phase   string `yaml:"phase" json:"phase"`
	Release string `yaml:"release" json:"release"`
}

// Worktrees configures product worktrees.
type Worktrees struct {
	Location string `yaml:"location" json:"location"`
	Cleanup  string `yaml:"cleanup" json:"cleanup"`
}

// Gate is one project check.
type Gate struct {
	ID          string            `yaml:"id" json:"id"`
	Run         string            `yaml:"run" json:"run"`
	Tags        []string          `yaml:"tags" json:"tags"`
	Timeout     int               `yaml:"timeout_seconds" json:"timeout_seconds"`
	Parser      string            `yaml:"parser" json:"parser"`
	Report      string            `yaml:"report" json:"report"`
	Env         map[string]string `yaml:"env" json:"env"`
	Isolated    bool              `yaml:"isolated" json:"isolated"`
	Environment string            `yaml:"environment" json:"environment"`
	Coverage    Coverage          `yaml:"coverage" json:"coverage"`
	Confirm     bool              `yaml:"confirm,omitempty" json:"confirm,omitempty"`
	// Paths limits the gate to work that changes a file these globs match; with none it always runs. A gate whose
	// paths match nothing that changed is skipped and counts as passed.
	Paths []string `yaml:"paths,omitempty" json:"paths,omitempty"`
	// Inputs are the files the gate's result depends on. A passing result is reused while every file these globs
	// match, the gate's settings and the engine version are unchanged; failures always run again. With none the
	// gate always runs.
	Inputs []string `yaml:"inputs,omitempty" json:"inputs,omitempty"`
}

// Coverage is a gate's coverage reading.
type Coverage struct {
	Format  string `yaml:"format" json:"format"`
	Report  string `yaml:"report" json:"report"`
	Min     int    `yaml:"min" json:"min"`
	Ratchet bool   `yaml:"ratchet" json:"ratchet"`
}

// GateProfiles lists gate ids per profile.
type GateProfiles struct {
	Task    []string `yaml:"task" json:"task"`
	Feature []string `yaml:"feature" json:"feature"`
	Merge   []string `yaml:"merge" json:"merge"`
	Phase   []string `yaml:"phase" json:"phase"`
	// Stop are the gates an agent hook runs when the agent ends its turn; a failure goes back to the agent as
	// feedback, at most limits.stop_rounds times in a row. They give feedback and decide nothing.
	Stop []string `yaml:"stop" json:"stop,omitempty"`
	// Release are the gates that must pass, in a run of the release profile at the commit, before 'release tag'
	// tags it; empty tags without a release run.
	Release []string `yaml:"release" json:"release,omitempty"`
}

// Tests locates tests and criterion names.
type Tests struct {
	Globs            []string `yaml:"globs" json:"globs"`
	CriterionPattern string   `yaml:"criterion_pattern" json:"criterion_pattern"`
}

// Docs locates documentation.
type Docs struct {
	Globs     []string      `yaml:"globs" json:"globs"`
	Required  []string      `yaml:"required" json:"required"`
	Coupling  []Coupling    `yaml:"coupling" json:"coupling"`
	NotNeeded string        `yaml:"not_needed_trailer" json:"not_needed_trailer"`
	Changelog DocsChangelog `yaml:"changelog" json:"changelog"`
	StaleDays int           `yaml:"stale_days" json:"stale_days"`
	StaleKey  string        `yaml:"stale_key" json:"stale_key"`
}

// Coupling says that work changing a file of When must change a file of Need too (builtin:docs).
type Coupling struct {
	When []string `yaml:"when" json:"when"`
	Need []string `yaml:"need" json:"need"`
}

// DocsChangelog is the changelog builtin:docs expects an entry in, for commits of the named types.
type DocsChangelog struct {
	File  string   `yaml:"file" json:"file"`
	Types []string `yaml:"types" json:"types"`
}

// Checks are the settings of the built-in repository checks (builtin:files, conflicts, portability, text).
type Checks struct {
	Files      CheckFiles       `yaml:"files" json:"files"`
	Text       CheckText        `yaml:"text" json:"text"`
	Workflows  CheckWorkflows   `yaml:"workflows" json:"workflows"`
	Ignore     []string         `yaml:"ignore" json:"ignore"`
	Exceptions []CheckException `yaml:"exceptions" json:"exceptions"`
	// PreCommit are the checks the pre-commit hook runs over the staged files; a new finding blocks the commit.
	PreCommit []string `yaml:"pre_commit" json:"pre_commit"`
}

// CheckException excuses the findings of one check (and rule) in some files until a date, for a stated reason.
type CheckException struct {
	Check  string   `yaml:"check" json:"check"`
	Rule   string   `yaml:"rule,omitempty" json:"rule,omitempty"`
	Paths  []string `yaml:"paths" json:"paths"`
	Until  string   `yaml:"until" json:"until"` // YYYY-MM-DD, the last day it applies
	Reason string   `yaml:"reason" json:"reason"`
}

// CheckWorkflows is builtin:workflows.
type CheckWorkflows struct {
	PinActions bool `yaml:"pin_actions" json:"pin_actions"`
}

// CheckFiles is builtin:files: the largest file and the files that must not be in the repository.
type CheckFiles struct {
	MaxKB     int      `yaml:"max_kb" json:"max_kb"`
	Forbidden []string `yaml:"forbidden" json:"forbidden"`
}

// CheckText is builtin:text: the rules it applies.
type CheckText struct {
	Rules []string `yaml:"rules" json:"rules"`
}

// DoD holds definition-of-done checks.
type DoD struct {
	Placeholders   []string `yaml:"placeholders" json:"placeholders"`
	ForbidNewSkips bool     `yaml:"forbid_new_skips" json:"forbid_new_skips"`
}

// Env lists tool pins.
type Env struct {
	Tools []Tool `yaml:"tools" json:"tools"`
}

// Tool is one pinned tool.
type Tool struct {
	Name       string `yaml:"name" json:"name"`
	VersionCmd string `yaml:"version_cmd" json:"version_cmd"`
	Pin        string `yaml:"pin" json:"pin"`
}

// Limits bound loops and waits.
type Limits struct {
	TaskAttempts       int `yaml:"task_attempts" json:"task_attempts"`
	ReviewRounds       int `yaml:"review_rounds" json:"review_rounds"`
	SameFailureRepeats int `yaml:"same_failure_repeats" json:"same_failure_repeats"`
	LockWaitSeconds    int `yaml:"lock_wait_seconds" json:"lock_wait_seconds"`
	LeaseMinutes       int `yaml:"lease_minutes" json:"lease_minutes"`
	CheckpointMinutes  int `yaml:"checkpoint_minutes" json:"checkpoint_minutes"`
	StopRounds         int `yaml:"stop_rounds" json:"stop_rounds"`
}

// Budgets bound a task's effort.
type Budgets struct {
	Mode         string `yaml:"mode" json:"mode"`
	Minutes      int    `yaml:"minutes" json:"minutes"`
	Commands     int    `yaml:"commands" json:"commands"`
	ChangedFiles int    `yaml:"changed_files" json:"changed_files"`
	ChangedLines int    `yaml:"changed_lines" json:"changed_lines"`
}

// Approval is the approval policy.
type Approval struct {
	Granularity      string   `yaml:"granularity" json:"granularity"`
	Channels         []string `yaml:"channels" json:"channels"`
	ExpiryHours      int      `yaml:"expiry_hours" json:"expiry_hours"`
	RequireHumanTest bool     `yaml:"require_human_test" json:"require_human_test"`
	PhaseGate        string   `yaml:"phase_gate" json:"phase_gate"`
	// LazyAtTerminal keeps switching Lazy mode on to the terminal and the settings page. Without it, typing
	// /agentready-lazy on in the agent tool does it too. Off is left out of the policy's JSON form, so a policy approved
	// before the key existed keeps its hash.
	LazyAtTerminal bool `yaml:"lazy_at_terminal" json:"lazy_at_terminal,omitempty"`
}

// Review is the review policy.
type Review struct {
	RequiredLenses []string `yaml:"required_lenses" json:"required_lenses"`
	SecurityGlobs  []string `yaml:"security_globs" json:"security_globs"`
	Model          string   `yaml:"model" json:"model"`
	ModelDiversity string   `yaml:"model_diversity" json:"model_diversity"`
}

// Planning holds planning thresholds.
type Planning struct {
	MinCompleteness     int    `yaml:"min_completeness" json:"min_completeness"`
	TaskHorizonPhases   int    `yaml:"task_horizon_phases" json:"task_horizon_phases"`
	ElaborationApproval string `yaml:"elaboration_approval" json:"elaboration_approval"`
	RequirementStyle    string `yaml:"requirement_style" json:"requirement_style"`
	// AmbiguousTerms are added to the default ambiguous-term list of the completeness score.
	AmbiguousTerms []string `yaml:"ambiguous_terms" json:"ambiguous_terms"`
}

// Lazy is the mandate Lazy mode works under: what the engine may approve on the person's behalf once they approved
// the plan. It applies only with profile: lazy; under another profile it is kept and ignored.
type Lazy struct {
	// AutoTier is the highest risk tier the engine approves without listing it (T0, T1 or T2).
	AutoTier string `yaml:"auto_tier" json:"auto_tier"`
	// CheckpointTier is the highest risk tier the engine approves and lists at the next checkpoint (T1 or T2). A
	// change above it, and every T3 change, waits for the person.
	CheckpointTier string `yaml:"checkpoint_tier" json:"checkpoint_tier"`
	// Independence is the least separated review setup accepted: family (another model family), model (another
	// model of the same family), session (the same model in fresh sessions), or auto (whatever is set up, with the
	// one-model safeguards when it is less than family).
	Independence string `yaml:"independence" json:"independence"`
	// ReviewersT2 is how many independent reviewer sessions a T2 change needs.
	ReviewersT2 int `yaml:"reviewers_t2" json:"reviewers_t2"`
	// MutationMin is the share of planted faults, in percent, the tests must catch; 0 turns the check off.
	MutationMin int `yaml:"mutation_min" json:"mutation_min"`
	// MaxUnseenMerges is how many approvals under the mandate may pile up before the run waits for a checkpoint.
	MaxUnseenMerges int `yaml:"max_unseen_merges" json:"max_unseen_merges"`
	// Tripwires stop the run outright, for a person to clear.
	Tripwires LazyTripwires `yaml:"tripwires" json:"tripwires"`
}

// LazyTripwires are the counts of guard denials that stop a Lazy mode run.
type LazyTripwires struct {
	DenialsInARow int `yaml:"denials_in_a_row" json:"denials_in_a_row"`
	DenialsTotal  int `yaml:"denials_total" json:"denials_total"`
}

// Tiers are the risk tiers of Lazy mode, lowest first.
var Tiers = []string{"T0", "T1", "T2", "T3"}

// Independences are the values of lazy.independence, least separated first; auto counts as session when policies
// are compared, because it accepts a single model.
var Independences = []string{"session", "model", "family"}

// Scope is the scope policy.
type Scope struct {
	Enforcement string `yaml:"enforcement" json:"enforcement"`
}

// CheckGates are the built-in gates that report findings: the repository checks, the secrets scan and the
// documentation check. agentready check runs them, and the baseline and exceptions apply to them.
var CheckGates = []string{"builtin:files", "builtin:conflicts", "builtin:portability", "builtin:text", "builtin:workflows",
	"builtin:secrets", "builtin:docs"}

// TextRules are the rules builtin:text knows.
var TextRules = []string{"line-endings", "bom", "trailing-space", "final-newline", "mixed-indent"}

// Builtins are the gate commands the engine runs itself, written in a gate's run.
var Builtins = []string{"builtin:docs-links", "builtin:files", "builtin:conflicts", "builtin:portability", "builtin:text", "builtin:workflows", "builtin:secrets", "builtin:docs"}

// Levels are the test levels a gate's tags may name and a phase may require evidence for.
var Levels = []string{"unit", "integration", "e2e", "regression", "security", "performance"}

// Evidence is what a phase needs beyond a passing phase profile.
type Evidence struct {
	Phase PhaseEvidence `yaml:"phase" json:"phase"`
	// TraceNotes writes a note under refs/notes/agentready on each commit made in an agent session.
	TraceNotes bool `yaml:"trace_notes" json:"trace_notes"`
	// Sign signs the evidence note of each merge with the key 'agentready evidence key' made; left out of the
	// policy's JSON when off.
	Sign bool `yaml:"sign" json:"sign,omitempty"`
}

// PhaseEvidence lists the test levels and the environments that each need a passing gate at the head a phase
// closes on: from a run of the gates or from a result file brought in with evidence import.
type PhaseEvidence struct {
	Levels       []string `yaml:"levels" json:"levels"`
	Environments []string `yaml:"environments" json:"environments"`
}

// Deps is the dependency policy.
type Deps struct {
	Preapproved []string `yaml:"preapproved" json:"preapproved"`
	Licences    []string `yaml:"licences" json:"licences"`
	// LookalikeProtect adds the project's own package names to the popular ones a new package must not imitate.
	LookalikeProtect []string `yaml:"lookalike_protect" json:"lookalike_protect,omitempty"`
	// LookalikeIgnore lists names that resemble a popular package on purpose.
	LookalikeIgnore []string `yaml:"lookalike_ignore" json:"lookalike_ignore,omitempty"`
	// Advisories are local copies of the OSV advisory database (folders of OSV records, or the all.zip files OSV
	// publishes per ecosystem) that 'deps check' matches the locked packages against. AgentReady never downloads them.
	Advisories []string `yaml:"advisories" json:"advisories,omitempty"`
	// MinReleaseDays is how long 'deps settings' expects each package manager to wait before it installs a newly
	// published version; 0 checks nothing.
	MinReleaseDays int `yaml:"min_release_days" json:"min_release_days,omitempty"`
	// VEX are statements that an advisory does not affect the project.
	VEX []VEX `yaml:"vex" json:"vex,omitempty"`
}

// VEX states that an advisory does not affect the project (in one package, when Package is set), and why.
type VEX struct {
	ID      string `yaml:"id" json:"id"`
	Package string `yaml:"package,omitempty" json:"package,omitempty"`
	Status  string `yaml:"status" json:"status"`
	Reason  string `yaml:"reason" json:"reason"`
}

// VEXStatuses are the statuses of a VEX statement that silence an advisory.
var VEXStatuses = []string{"not_affected", "fixed"}

// Guard is the command-guard policy.
type Guard struct {
	UnknownCommand string   `yaml:"unknown_command" json:"unknown_command"`
	AllowlistOnly  bool     `yaml:"allowlist_only" json:"allowlist_only"`
	Network        string   `yaml:"network" json:"network"`
	ProtectedPaths []string `yaml:"protected_paths" json:"protected_paths"`
	// Packs turns on opt-in rule groups (cloud, containers, database); empty in the policy's JSON when none is on.
	Packs []string `yaml:"packs" json:"packs,omitempty"`
	// RequireMCPPins denies tool calls to MCP servers a human has not pinned; left out of the policy's JSON when off.
	RequireMCPPins bool `yaml:"require_mcp_pins" json:"require_mcp_pins,omitempty"`
}

// Memory holds memory budgets.
type Memory struct {
	Budgets            MemoryBudgets `yaml:"budgets" json:"budgets"`
	ContextBudgetLines int           `yaml:"context_budget_lines" json:"context_budget_lines"`
}

// MemoryBudgets bound memory files.
type MemoryBudgets struct {
	FileLines  int `yaml:"file_lines" json:"file_lines"`
	EntryChars int `yaml:"entry_chars" json:"entry_chars"`
	IndexLines int `yaml:"index_lines" json:"index_lines"`
}

// Privacy holds privacy settings.
type Privacy struct {
	PublicTitles bool   `yaml:"public_titles" json:"public_titles"`
	AgentsMD     string `yaml:"agents_md" json:"agents_md"`
}

// Adapters lists installed adapters.
type Adapters struct {
	Installed []string `yaml:"installed" json:"installed"`
}

// Defaults returns the configuration with every documented default (profile guarded).
func Defaults() Config {
	return Config{
		SchemaVersion: SchemaVersion,
		Project:       Project{Projects: []SubProject{{Key: "main", Path: ".", Types: []string{}}}},
		Profile:       "guarded",
		Git: Git{
			ProtectedBranches: []string{"auto"},
			BranchPattern:     `^(feat|fix|chore|refactor|docs|test|perf|build|ci|release)/[a-z0-9][a-z0-9._-]*$`,
			Commit: Commit{Style: "conventional", Types: []string{"feat", "fix", "docs", "style", "refactor", "perf", "test", "build", "ci", "chore", "revert"},
				HeaderMax: 72, Trailer: "Refs", Signing: "off",
				Atomic: Atomic{Ignore: []string{"**/*.lock", "**/package-lock.json", "**/pnpm-lock.yaml", "**/go.sum", "**/*.snap"}}},
			Remote: "origin",
			Push:   "auto",
			Merge:  Merge{Mode: "local", AfterMerge: "keep"},
			Tags:   Tags{Phase: "phase-{nn}-done", Release: `^v\d+\.\d+\.\d+$`},
		},
		Worktrees:    Worktrees{Location: "inside", Cleanup: "after-merge"},
		Gates:        []Gate{},
		GateProfiles: GateProfiles{Task: []string{}, Feature: []string{}, Merge: []string{}, Phase: []string{}, Stop: []string{}, Release: []string{}},
		Tests:        Tests{Globs: []string{}, CriterionPattern: `AR[-_]AC[-_][0-9]{4,}`},
		Docs: Docs{Globs: []string{"docs/**", "README.md", "CHANGELOG.md"}, Required: []string{"README.md"}, Coupling: []Coupling{},
			NotNeeded: "Docs-Not-Needed", Changelog: DocsChangelog{File: "CHANGELOG.md", Types: []string{}}, StaleKey: "last_reviewed"},
		Checks: Checks{
			Files: CheckFiles{MaxKB: 1024, Forbidden: []string{".env", ".env.local", ".env.*.local", "*.pem", "*.key", "*.p12", "*.pfx",
				"id_rsa", "id_ecdsa", "id_ed25519", "*.kdbx", "*.keystore", "*.jks"}},
			Text:      CheckText{Rules: []string{"line-endings", "bom", "trailing-space", "final-newline", "mixed-indent"}},
			Workflows: CheckWorkflows{PinActions: true},
			Ignore:    []string{"vendor/**", "node_modules/**", "**/testdata/**", "**/*.min.js", "**/*.min.css"},
		},
		DoD:      DoD{Placeholders: []string{`TODO\(stub\)`, "not implemented", "FIXME"}, ForbidNewSkips: true},
		Env:      Env{Tools: []Tool{}},
		Limits:   Limits{TaskAttempts: 3, ReviewRounds: 3, SameFailureRepeats: 3, LockWaitSeconds: 30, LeaseMinutes: 30, CheckpointMinutes: 10, StopRounds: 3},
		Budgets:  Budgets{Mode: "warn", Minutes: 120, Commands: 200, ChangedFiles: 40, ChangedLines: 1500},
		Approval: Approval{Granularity: "feature", Channels: []string{"tty"}, ExpiryHours: 72, RequireHumanTest: true, PhaseGate: "human"},
		Review: Review{RequiredLenses: []string{"spec", "tests", "quality", "regression", "git", "docs"},
			SecurityGlobs: []string{"**/auth/**", "**/crypto/**", "**/*secret*", "**/*token*"}, ModelDiversity: "warn"},
		Planning: Planning{MinCompleteness: 85, TaskHorizonPhases: 2, ElaborationApproval: "auto", RequirementStyle: "rfc2119"},
		Scope:    Scope{Enforcement: "warn"},
		Evidence: Evidence{Phase: PhaseEvidence{Levels: []string{}, Environments: []string{}}, TraceNotes: true},
		Deps: Deps{Preapproved: []string{}, LookalikeProtect: []string{}, LookalikeIgnore: []string{}, Licences: []string{"MIT", "Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "ISC", "0BSD", "MPL-2.0"},
			Advisories: []string{}, MinReleaseDays: 7, VEX: []VEX{}},
		Guard:    Guard{UnknownCommand: "allow", Network: "ask", ProtectedPaths: []string{}, Packs: []string{}},
		Memory:   Memory{Budgets: MemoryBudgets{FileLines: 150, EntryChars: 600, IndexLines: 80}, ContextBudgetLines: 400},
		Privacy:  Privacy{AgentsMD: "auto"},
		Adapters: Adapters{Installed: []string{}},
		Triggers: []string{"approval", "request", "escalation", "integrity", "stop", "environment"},
		Lazy: Lazy{AutoTier: "T1", CheckpointTier: "T2", Independence: "auto", ReviewersT2: 2, MutationMin: 80, MaxUnseenMerges: 8,
			Tripwires: LazyTripwires{DenialsInARow: 3, DenialsTotal: 15}},
	}
}

// applyProfile changes the defaults marked ◆ for a profile.
func applyProfile(c *Config, profile string) {
	switch profile {
	case "phase-gated":
		c.Approval.Granularity = "phase"
	case "sandbox":
		c.Git.Push = "never"
		c.Approval.Channels = []string{"auto"}
		c.Approval.PhaseGate = "auto"
		c.Scope.Enforcement = "warn"
		c.Guard.Network = "allow"
	case "lazy":
		// One approval covers a phase on its integration branch; inside it the mandate decides by risk tier, and the
		// person keeps the terminal for everything above it. What the agent may change is held tighter instead.
		c.Approval.Granularity = "phase"
		c.Approval.Channels = []string{"tty", "mandate"}
		c.Scope.Enforcement = "block"
		c.Budgets.Mode = "block"
		c.Planning.MinCompleteness = LazyMinCompleteness
	}
}

// LazyMinCompleteness is the completeness a plan needs under the lazy profile's preset.
const LazyMinCompleteness = 95

// WithLazy is c with Lazy mode switched on: the profile and every setting its preset gives, over whatever c says. A
// file that init wrote names every key, so the profile alone would change nothing but its own name. The person's other
// channels stay, a stricter completeness stays, and so does everything the preset does not name.
func (c Config) WithLazy() Config {
	channels := []string{}
	for _, ch := range c.Approval.Channels {
		if ch != "auto" && ch != "mandate" {
			channels = append(channels, ch)
		}
	}
	if len(channels) == 0 {
		channels = append(channels, "tty")
	}
	if c.Profile == "sandbox" && c.Guard.Network == "allow" { // sandbox's own preset, not a choice for Lazy mode
		c.Guard.Network = "ask"
	}
	c.Profile = "lazy"
	c.Approval.Granularity, c.Approval.PhaseGate = "phase", "human"
	c.Approval.Channels = append(channels, "mandate")
	c.Scope.Enforcement, c.Budgets.Mode = "block", "block"
	c.Planning.MinCompleteness = max(c.Planning.MinCompleteness, LazyMinCompleteness)
	return c
}

// LazyGaps says, in plain words, why profile lazy approves nothing with this configuration: a setting written in the
// file wins over the profile, so naming the profile alone leaves Lazy mode half on. Empty means it is fully on, or
// that the profile is another one.
func (c Config) LazyGaps() []string {
	var out []string
	if c.Profile != "lazy" {
		return out
	}
	if c.Approval.Granularity != "phase" {
		out = append(out, "approval.granularity is "+c.Approval.Granularity+", not phase")
	}
	mandate := false
	for _, ch := range c.Approval.Channels {
		mandate = mandate || ch == "mandate"
	}
	if !mandate {
		out = append(out, "approval.channels does not list mandate")
	}
	return out
}

// Parse reads config.yaml bytes: defaults, then the profile preset, then the explicit keys.
func Parse(data []byte) (Config, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		c := Defaults()
		return c, c.Validate()
	}
	var probe struct {
		Profile string `yaml:"profile"`
	}
	if err := yaml.Load(data, &probe); err != nil {
		return Config{}, problem(err, data)
	}
	c := Defaults()
	if probe.Profile != "" {
		applyProfile(&c, probe.Profile)
	}
	if err := yaml.Load(data, &c, yaml.WithKnownFields()); err != nil {
		return Config{}, problem(err, data)
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

var (
	unknownKeyRE = regexp.MustCompile(`field (\S+) not found`)
	lineColRE    = regexp.MustCompile(`L(\d+)\.C(\d+)`)
	lineRE       = regexp.MustCompile(`line (\d+)`)
)

// problem turns a YAML error into a catalog message that names the file, the line and the column.
// The parser gives a column for syntax errors; for a key it gives the line, and the column is
// where the key starts on that line.
func problem(err error, data []byte) error {
	msg := err.Error()
	if m := unknownKeyRE.FindStringSubmatch(msg); m != nil {
		key := strings.Trim(m[1], `"`)
		return core.M("AR-E0202", "{key}", key, "{at}", " at "+position(msg, data, key))
	}
	return core.M("AR-E0201", "{problem}", "it is not valid YAML at "+position(msg, data, ""), "{where}", msg)
}

// position renders "config.yaml:line:column" from a parser message.
func position(msg string, data []byte, key string) string {
	if m := lineColRE.FindStringSubmatch(msg); m != nil {
		return "config.yaml:" + m[1] + ":" + m[2]
	}
	m := lineRE.FindStringSubmatch(msg)
	if m == nil {
		return "config.yaml"
	}
	n, _ := strconv.Atoi(m[1])
	col := 1
	if lines := strings.Split(string(data), "\n"); n >= 1 && n <= len(lines) {
		text := lines[n-1]
		if i := strings.Index(text, key+":"); key != "" && i >= 0 {
			col = i + 1
		} else {
			col = len(text) - len(strings.TrimLeft(text, " \t")) + 1
		}
	}
	return "config.yaml:" + m[1] + ":" + strconv.Itoa(col)
}

func oneOf(name, value string, allowed ...string) error {
	for _, a := range allowed {
		if value == a {
			return nil
		}
	}
	return core.M("AR-E0201", "{problem}", fmt.Sprintf("%s is %q", name, value), "{where}", "allowed values: "+strings.Join(allowed, ", "))
}

// identitiesValid checks git.commit.identity.allowed: "Name <email>", "email" or "*@domain".
func identitiesValid(ids []string) error {
	for _, id := range ids {
		email := id
		if lt := strings.IndexByte(id, '<'); lt >= 0 {
			if !strings.HasSuffix(id, ">") || strings.TrimSpace(id[:lt]) == "" {
				email = ""
			} else {
				email = id[lt+1 : len(id)-1]
			}
		}
		if at := strings.IndexByte(email, '@'); at <= 0 && !strings.HasPrefix(email, "*@") || strings.ContainsAny(email, " <>") ||
			strings.Count(email, "@") != 1 || strings.HasSuffix(email, "@") {
			return core.M("AR-E0201", "{problem}", "git.commit.identity.allowed has "+strconv.Quote(id), "{where}",
				"write each entry as 'Name <email>', 'email' or '*@domain'")
		}
	}
	return nil
}

func positive(name string, v int) error {
	if v <= 0 {
		return core.M("AR-E0201", "{problem}", fmt.Sprintf("%s is %d", name, v), "{where}", "the value must be a positive whole number")
	}
	return nil
}

// Validate checks value ranges, enumerations, patterns and gate references.
func (c Config) Validate() error {
	if c.SchemaVersion != SchemaVersion {
		return core.M("AR-E0201", "{problem}", fmt.Sprintf("schema_version is %d", c.SchemaVersion), "{where}", fmt.Sprintf("this engine reads schema_version %d", SchemaVersion))
	}
	checks := []error{
		oneOf("profile", c.Profile, Profiles...),
		oneOf("git.commit.style", c.Git.Commit.Style, "conventional", "regex"),
		oneOf("git.commit.signing", c.Git.Commit.Signing, "off", "any", "ssh", "gpg"),
		identitiesValid(c.Git.Commit.Identity.Allowed),
		oneOf("git.push", c.Git.Push, "auto", "manual", "never"),
		oneOf("git.merge.mode", c.Git.Merge.Mode, "local", "pr"),
		triggersValid(c.Triggers),
		oneOf("git.merge.after_merge", c.Git.Merge.AfterMerge, "keep", "archive"),
		oneOf("worktrees.location", c.Worktrees.Location, "inside", "sibling"),
		oneOf("worktrees.cleanup", c.Worktrees.Cleanup, "after-merge", "request"),
		oneOf("budgets.mode", c.Budgets.Mode, "warn", "block"),
		oneOf("approval.granularity", c.Approval.Granularity, "feature", "phase"),
		oneOf("approval.phase_gate", c.Approval.PhaseGate, "human", "auto"),
		oneOf("review.model_diversity", c.Review.ModelDiversity, "off", "warn", "require"),
		oneOf("planning.elaboration_approval", c.Planning.ElaborationApproval, "auto", "human"),
		oneOf("planning.requirement_style", c.Planning.RequirementStyle, "rfc2119", "ears"),
		oneOf("scope.enforcement", c.Scope.Enforcement, "warn", "block"),
		oneOf("guard.unknown_command", c.Guard.UnknownCommand, "allow", "ask", "deny"),
		oneOf("guard.network", c.Guard.Network, "allow", "ask"),
		oneOf("privacy.agents_md", c.Privacy.AgentsMD, "auto", "block", "skip"),
		positive("git.commit.header_max", c.Git.Commit.HeaderMax),
		positive("limits.task_attempts", c.Limits.TaskAttempts),
		positive("limits.review_rounds", c.Limits.ReviewRounds),
		positive("limits.same_failure_repeats", c.Limits.SameFailureRepeats),
		positive("limits.lock_wait_seconds", c.Limits.LockWaitSeconds),
		positive("limits.lease_minutes", c.Limits.LeaseMinutes),
		positive("limits.checkpoint_minutes", c.Limits.CheckpointMinutes),
		positive("limits.stop_rounds", c.Limits.StopRounds),
		positive("approval.expiry_hours", c.Approval.ExpiryHours),
		positive("memory.context_budget_lines", c.Memory.ContextBudgetLines),
		oneOf("lazy.auto_tier", c.Lazy.AutoTier, "T0", "T1", "T2"),
		oneOf("lazy.checkpoint_tier", c.Lazy.CheckpointTier, "T1", "T2"),
		oneOf("lazy.independence", c.Lazy.Independence, "auto", "family", "model", "session"),
		positive("lazy.reviewers_t2", c.Lazy.ReviewersT2),
		positive("lazy.max_unseen_merges", c.Lazy.MaxUnseenMerges),
		positive("lazy.tripwires.denials_in_a_row", c.Lazy.Tripwires.DenialsInARow),
		positive("lazy.tripwires.denials_total", c.Lazy.Tripwires.DenialsTotal),
	}
	for _, e := range checks {
		if e != nil {
			return e
		}
	}
	for _, ch := range c.Approval.Channels {
		if err := oneOf("approval.channels", ch, "tty", "prompt-hook", "github-pr", "auto", "mandate"); err != nil {
			return err
		}
		if ch == "auto" && c.Profile != "sandbox" {
			return core.M("AR-E0201", "{problem}", "approval.channels contains auto", "{where}", "automatic approval is allowed only with profile: sandbox")
		}
		if ch == "mandate" && c.Profile != "lazy" {
			return core.M("AR-E0201", "{problem}", "approval.channels contains mandate", "{where}", "approval under a mandate is allowed only with profile: lazy")
		}
	}
	for _, p := range c.Guard.Packs {
		if err := oneOf("guard.packs", p, "cloud", "containers", "database"); err != nil {
			return err
		}
	}
	for _, l := range c.Evidence.Phase.Levels {
		if err := oneOf("evidence.phase.levels", l, Levels...); err != nil {
			return err
		}
	}
	for _, env := range c.Evidence.Phase.Environments {
		if strings.TrimSpace(env) == "" {
			return core.M("AR-E0201", "{problem}", "evidence.phase.environments has an empty name", "{where}", "name each environment as the gates and imports label it, for example linux")
		}
	}
	if tierRank(c.Lazy.AutoTier) > tierRank(c.Lazy.CheckpointTier) {
		return core.M("AR-E0201", "{problem}", "lazy.auto_tier is above lazy.checkpoint_tier", "{where}",
			"every tier approved without a listing is also approved at a checkpoint: set auto_tier at or below checkpoint_tier")
	}
	if c.Lazy.MutationMin < 0 || c.Lazy.MutationMin > 100 {
		return core.M("AR-E0201", "{problem}", "lazy.mutation_min is out of range", "{where}", "the value must be between 0 and 100, or 0 to turn the check off")
	}
	if c.Lazy.Tripwires.DenialsInARow > c.Lazy.Tripwires.DenialsTotal {
		return core.M("AR-E0201", "{problem}", "lazy.tripwires.denials_in_a_row is above denials_total", "{where}", "the total would stop the run before the run in a row could; raise denials_total")
	}
	if c.Planning.MinCompleteness < 0 || c.Planning.MinCompleteness > 100 {
		return core.M("AR-E0201", "{problem}", "planning.min_completeness is out of range", "{where}", "the value must be between 0 and 100")
	}
	for name, re := range map[string]string{"git.branch_pattern": c.Git.BranchPattern, "git.commit.regex": c.Git.Commit.Regex,
		"git.tags.release": c.Git.Tags.Release, "tests.criterion_pattern": c.Tests.CriterionPattern} {
		if re == "" {
			continue
		}
		if _, err := regexp.Compile(re); err != nil {
			return core.M("AR-E0201", "{problem}", name+" is not a valid regular expression", "{where}", err.Error())
		}
	}
	if c.Git.Commit.Atomic.MaxFiles < 0 || c.Git.Commit.Atomic.MaxLines < 0 {
		return core.M("AR-E0201", "{problem}", "git.commit.atomic has a negative limit", "{where}", "give a number, or 0 for no limit")
	}
	if c.Docs.StaleDays < 0 {
		return core.M("AR-E0201", "{problem}", "docs.stale_days is negative", "{where}", "give a number of days, or 0 to check no review dates")
	}
	for i, cp := range c.Docs.Coupling {
		if len(cp.When) == 0 || len(cp.Need) == 0 {
			return core.M("AR-E0201", "{problem}", fmt.Sprintf("docs.coupling[%d] needs both when and need", i), "{where}", "e.g. {when: [\"src/api/**\"], need: [\"docs/api.md\"]}")
		}
	}
	for i, x := range c.Checks.Exceptions {
		where := fmt.Sprintf("checks.exceptions[%d]", i)
		if err := oneOf(where+".check", x.Check, CheckGates...); err != nil {
			return err
		}
		if _, err := time.Parse("2006-01-02", x.Until); err != nil {
			return core.M("AR-E0201", "{problem}", where+".until is not a date", "{where}", "write the last day it applies as YYYY-MM-DD")
		}
		if len(x.Paths) == 0 || strings.TrimSpace(x.Reason) == "" {
			return core.M("AR-E0201", "{problem}", where+" needs paths and a reason", "{where}", "name the files it excuses and say why")
		}
	}
	if c.Deps.MinReleaseDays < 0 {
		return core.M("AR-E0201", "{problem}", "deps.min_release_days is negative", "{where}", "give a number of days, or 0 to check nothing")
	}
	for _, a := range c.Deps.Advisories {
		if strings.TrimSpace(a) == "" {
			return core.M("AR-E0201", "{problem}", "deps.advisories has an empty entry", "{where}", "name a folder of OSV records or an OSV all.zip file")
		}
	}
	for i, x := range c.Deps.VEX {
		where := fmt.Sprintf("deps.vex[%d]", i)
		if err := oneOf(where+".status", x.Status, VEXStatuses...); err != nil {
			return err
		}
		if strings.TrimSpace(x.ID) == "" || strings.TrimSpace(x.Reason) == "" {
			return core.M("AR-E0201", "{problem}", where+" needs an id and a reason", "{where}", "name the advisory (e.g. GHSA-…) and say why it does not affect the project")
		}
	}
	for _, n := range c.Checks.PreCommit {
		if err := oneOf("checks.pre_commit", "builtin:"+strings.TrimPrefix(n, "builtin:"), CheckGates...); err != nil {
			return err
		}
	}
	if c.Checks.Files.MaxKB < 0 {
		return core.M("AR-E0201", "{problem}", "checks.files.max_kb is negative", "{where}", "give a size in KB, or 0 to skip the size check")
	}
	for _, r := range c.Checks.Text.Rules {
		if err := oneOf("checks.text.rules", r, TextRules...); err != nil {
			return err
		}
	}
	for _, p := range c.DoD.Placeholders {
		if _, err := regexp.Compile(p); err != nil {
			return core.M("AR-E0201", "{problem}", "dod.placeholders has an invalid pattern", "{where}", err.Error())
		}
	}
	if c.Git.Commit.Style == "regex" && c.Git.Commit.Regex == "" {
		return core.M("AR-E0201", "{problem}", "git.commit.style is regex but git.commit.regex is empty", "{where}", "give the pattern every commit header must match")
	}
	ids := map[string]bool{}
	idRE := regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	for i, g := range c.Gates {
		where := fmt.Sprintf("gates[%d]", i)
		if !idRE.MatchString(g.ID) {
			return core.M("AR-E0201", "{problem}", where+".id is missing or not lower-case", "{where}", "use a short name such as build, unit or lint")
		}
		if ids[g.ID] {
			return core.M("AR-E0201", "{problem}", "gate id "+g.ID+" is used twice", "{where}", where)
		}
		ids[g.ID] = true
		if strings.TrimSpace(g.Run) == "" {
			return core.M("AR-E0201", "{problem}", "gate "+g.ID+" has no command", "{where}", where+".run: give the command line the gate runs, for example \"go test ./...\"")
		}
		if strings.HasPrefix(g.Run, "builtin:") {
			if err := oneOf(where+".run", g.Run, Builtins...); err != nil {
				return err
			}
		}
		if err := oneOf(where+".parser", nonEmpty(g.Parser, "none"), "none", "junit", "gotest", "tap"); err != nil {
			return err
		}
		if err := oneOf(where+".coverage.format", g.Coverage.Format, "", "gocover", "lcov", "cobertura"); err != nil {
			return err
		}
		if g.Timeout < 0 {
			return core.M("AR-E0201", "{problem}", where+".timeout_seconds is negative", "{where}", "use a positive number of seconds")
		}
		for _, p := range g.Paths {
			if strings.TrimSpace(p) == "" {
				return core.M("AR-E0201", "{problem}", where+".paths has an empty glob", "{where}", "give globs such as \"src/**\", or leave paths out to always run the gate")
			}
		}
		for _, p := range g.Inputs {
			if strings.TrimSpace(p) == "" {
				return core.M("AR-E0201", "{problem}", where+".inputs has an empty glob", "{where}", "give globs such as \"src/**\", or leave inputs out to always run the gate")
			}
		}
		if len(g.Inputs) > 0 && g.Isolated {
			return core.M("AR-E0201", "{problem}", where+" has inputs and isolated", "{where}", "an isolated gate runs on a fresh checkout every time; remove inputs or isolated")
		}
	}
	for prof, list := range map[string][]string{"task": c.GateProfiles.Task, "feature": c.GateProfiles.Feature, "merge": c.GateProfiles.Merge, "phase": c.GateProfiles.Phase, "stop": c.GateProfiles.Stop, "release": c.GateProfiles.Release} {
		for _, id := range list {
			if !ids[id] {
				return core.M("AR-E0201", "{problem}", "gate_profiles."+prof+" names the unknown gate "+id, "{where}", "every id in gate_profiles must be the id of an entry in gates")
			}
		}
	}
	return nil
}

// tierRank is the place of a risk tier in Tiers, or -1.
func tierRank(t string) int {
	for i, x := range Tiers {
		if x == t {
			return i
		}
	}
	return -1
}

func nonEmpty(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// Gate returns the gate with the id.
func (c Config) Gate(id string) (Gate, bool) {
	for _, g := range c.Gates {
		if g.ID == id {
			return g, true
		}
	}
	return Gate{}, false
}

// Profile returns the gate ids of a gate profile.
func (c Config) ProfileGates(name string) ([]string, bool) {
	switch name {
	case "task":
		return c.GateProfiles.Task, true
	case "feature":
		return c.GateProfiles.Feature, true
	case "merge":
		return c.GateProfiles.Merge, true
	case "phase":
		return c.GateProfiles.Phase, true
	case "release":
		return c.GateProfiles.Release, true
	}
	return nil, false
}

// Get returns the value at a dotted key ("git.push"), using the YAML names.
func (c Config) Get(key string) (any, bool) {
	var m map[string]any
	b, err := yaml.Marshal(c)
	if err != nil {
		return nil, false
	}
	if err := yaml.Unmarshal(b, &m); err != nil {
		return nil, false
	}
	var cur any = m
	for _, part := range strings.Split(key, ".") {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = mm[part]; !ok {
			return nil, false
		}
	}
	return cur, true
}

// Keys lists every leaf key of the configuration in dotted form, sorted.
func Keys() []string {
	var m map[string]any
	b, _ := yaml.Marshal(Defaults())
	_ = yaml.Unmarshal(b, &m)
	var out []string
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		if mm, ok := v.(map[string]any); ok && len(mm) > 0 {
			for k, vv := range mm {
				p := k
				if prefix != "" {
					p = prefix + "." + k
				}
				walk(p, vv)
			}
			return
		}
		out = append(out, prefix)
	}
	walk("", m)
	sort.Strings(out)
	return out
}

// triggersValid checks the human intervention triggers.
func triggersValid(list []string) error {
	for _, t := range list {
		if err := oneOf("triggers", t, "approval", "request", "escalation", "integrity", "stop", "environment"); err != nil {
			return err
		}
	}
	return nil
}
