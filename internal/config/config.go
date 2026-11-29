package config

// Config mirrors every key of the canonical configuration (03 §2). Omitted keys take their
// Defaults (AR-REQ-0107); decoding is strict and carries file, line and column diagnostics.
type Config struct {
	SchemaVersion int             `yaml:"schema_version"`
	Project       ProjectConfig   `yaml:"project"`
	Profile       string          `yaml:"profile"`
	Git           GitConfig       `yaml:"git"`
	Worktrees     WorktreesConfig `yaml:"worktrees"`
	Gates         []GateConfig    `yaml:"gates"`
	GateProfiles  GateProfiles    `yaml:"gate_profiles"`
	Tests         TestsConfig     `yaml:"tests"`
	Docs          DocsConfig      `yaml:"docs"`
	DoD           DoDConfig       `yaml:"dod"`
	Env           EnvConfig       `yaml:"env"`
	Limits        LimitsConfig    `yaml:"limits"`
	Budgets       BudgetsConfig   `yaml:"budgets"`
	Approval      ApprovalConfig  `yaml:"approval"`
	Review        ReviewConfig    `yaml:"review"`
	Planning      PlanningConfig  `yaml:"planning"`
	Scope         ScopeConfig     `yaml:"scope"`
	Deps          DepsConfig      `yaml:"deps"`
	Guard         GuardConfig     `yaml:"guard"`
	Memory        MemoryConfig    `yaml:"memory"`
	Privacy       PrivacyConfig   `yaml:"privacy"`
	Adapters      AdaptersConfig  `yaml:"adapters"`
	Triggers      []string        `yaml:"triggers"`
}

type ProjectConfig struct {
	Name     string          `yaml:"name"`
	Projects []SubProjectRef `yaml:"projects"`
}

type SubProjectRef struct {
	Key   string   `yaml:"key"`
	Path  string   `yaml:"path"`
	Types []string `yaml:"types"`
}

type GitConfig struct {
	ProtectedBranches []string     `yaml:"protected_branches"`
	BranchPattern     string       `yaml:"branch_pattern"`
	Commit            CommitConfig `yaml:"commit"`
	Remote            string       `yaml:"remote"`
	Push              string       `yaml:"push"`
	Merge             MergeConfig  `yaml:"merge"`
	Tags              TagsConfig   `yaml:"tags"`
}

type CommitConfig struct {
	Style     string   `yaml:"style"`
	Types     []string `yaml:"types"`
	HeaderMax int      `yaml:"header_max"`
	Regex     string   `yaml:"regex"`
	Trailer   string   `yaml:"trailer"`
	Signoff   bool     `yaml:"signoff"`
}

type MergeConfig struct {
	Mode       string `yaml:"mode"`
	AfterMerge string `yaml:"after_merge"`
}

type TagsConfig struct {
	Phase   string `yaml:"phase"`
	Release string `yaml:"release"`
}

type WorktreesConfig struct {
	Location string `yaml:"location"`
	Cleanup  string `yaml:"cleanup"`
}

type GateConfig struct {
	ID             string            `yaml:"id"`
	Run            string            `yaml:"run"`
	Tags           []string          `yaml:"tags"`
	TimeoutSeconds int               `yaml:"timeout_seconds"`
	Parser         string            `yaml:"parser"`
	Report         string            `yaml:"report"`
	Env            map[string]string `yaml:"env"`
	Isolated       bool              `yaml:"isolated"`
	Environment    string            `yaml:"environment"`
	Coverage       CoverageBound     `yaml:"coverage"`
}

type CoverageBound struct {
	Format  string `yaml:"format"`
	Report  string `yaml:"report"`
	Min     int    `yaml:"min"`
	Ratchet bool   `yaml:"ratchet"`
}

type GateProfiles struct {
	Task    []string `yaml:"task"`
	Feature []string `yaml:"feature"`
	Merge   []string `yaml:"merge"`
	Phase   []string `yaml:"phase"`
}

type TestsConfig struct {
	Globs            []string `yaml:"globs"`
	CriterionPattern string   `yaml:"criterion_pattern"`
}

type DocsConfig struct {
	Globs []string `yaml:"globs"`
}

type DoDConfig struct {
	Placeholders   []string `yaml:"placeholders"`
	ForbidNewSkips bool     `yaml:"forbid_new_skips"`
}

type EnvConfig struct {
	Tools []ToolPin `yaml:"tools"`
}

type ToolPin struct {
	Name       string `yaml:"name"`
	VersionCmd string `yaml:"version_cmd"`
	Pin        string `yaml:"pin"`
}

type LimitsConfig struct {
	TaskAttempts       int `yaml:"task_attempts"`
	ReviewRounds       int `yaml:"review_rounds"`
	SameFailureRepeats int `yaml:"same_failure_repeats"`
	LockWaitSeconds    int `yaml:"lock_wait_seconds"`
	LeaseMinutes       int `yaml:"lease_minutes"`
	CheckpointMinutes  int `yaml:"checkpoint_minutes"`
}

type BudgetsConfig struct {
	Mode         string `yaml:"mode"`
	Minutes      int    `yaml:"minutes"`
	Commands     int    `yaml:"commands"`
	ChangedFiles int    `yaml:"changed_files"`
	ChangedLines int    `yaml:"changed_lines"`
}

type ApprovalConfig struct {
	Granularity      string   `yaml:"granularity"`
	Channels         []string `yaml:"channels"`
	ExpiryHours      int      `yaml:"expiry_hours"`
	RequireHumanTest bool     `yaml:"require_human_test"`
	PhaseGate        string   `yaml:"phase_gate"`
}

type ReviewConfig struct {
	RequiredLenses []string `yaml:"required_lenses"`
	SecurityGlobs  []string `yaml:"security_globs"`
	Model          string   `yaml:"model"`
	ModelDiversity string   `yaml:"model_diversity"`
}

type PlanningConfig struct {
	MinCompleteness     int    `yaml:"min_completeness"`
	TaskHorizonPhases   int    `yaml:"task_horizon_phases"`
	ElaborationApproval string `yaml:"elaboration_approval"`
	RequirementStyle    string `yaml:"requirement_style"`
}

type ScopeConfig struct {
	Enforcement string `yaml:"enforcement"`
}

type DepsConfig struct {
	Preapproved []string `yaml:"preapproved"`
	Licences    []string `yaml:"licences"`
}

type GuardConfig struct {
	UnknownCommand string   `yaml:"unknown_command"`
	AllowlistOnly  bool     `yaml:"allowlist_only"`
	Network        string   `yaml:"network"`
	ProtectedPaths []string `yaml:"protected_paths"`
}

type MemoryConfig struct {
	Budgets            MemoryBudgets `yaml:"budgets"`
	ContextBudgetLines int           `yaml:"context_budget_lines"`
}

type MemoryBudgets struct {
	FileLines  int `yaml:"file_lines"`
	EntryChars int `yaml:"entry_chars"`
	IndexLines int `yaml:"index_lines"`
}

type PrivacyConfig struct {
	PublicTitles bool   `yaml:"public_titles"`
	AgentsMd     string `yaml:"agents_md"`
}

type AdaptersConfig struct {
	Installed []string `yaml:"installed"`
}

// Defaults returns the configuration with every key at its documented default (03 §2).
func Defaults() Config {
	return Config{
		SchemaVersion: 1,
		Project: ProjectConfig{
			Projects: []SubProjectRef{{Key: "main", Path: ".", Types: nil}},
		},
		Profile: "guarded",
		Git: GitConfig{
			ProtectedBranches: []string{"auto"},
			BranchPattern:     "^(feat|fix|chore|refactor|docs|test|perf|build|ci|release)/[a-z0-9][a-z0-9._-]*$",
			Commit: CommitConfig{
				Style:     "conventional",
				Types:     []string{"feat", "fix", "docs", "style", "refactor", "perf", "test", "build", "ci", "chore", "revert"},
				HeaderMax: 72,
				Trailer:   "Refs",
			},
			Remote: "origin",
			Push:   "auto",
			Merge:  MergeConfig{Mode: "local", AfterMerge: "keep"},
			Tags:   TagsConfig{Phase: "phase-{nn}-done", Release: `^v\d+\.\d+\.\d+$`},
		},
		Worktrees: WorktreesConfig{Location: "inside", Cleanup: "after-merge"},
		Gates:     []GateConfig{{ID: "build", TimeoutSeconds: 600, Parser: "none", Tags: []string{"build"}}},
		Tests:     TestsConfig{CriterionPattern: `AR[-_]AC[-_][0-9]{4,}`},
		Docs:      DocsConfig{Globs: []string{"docs/**", "README.md", "CHANGELOG.md"}},
		DoD:       DoDConfig{Placeholders: []string{`TODO\(stub\)`, "not implemented", "FIXME"}, ForbidNewSkips: true},
		Limits: LimitsConfig{TaskAttempts: 3, ReviewRounds: 3, SameFailureRepeats: 3,
			LockWaitSeconds: 30, LeaseMinutes: 30, CheckpointMinutes: 10},
		Budgets: BudgetsConfig{Mode: "warn", Minutes: 120, Commands: 200, ChangedFiles: 40, ChangedLines: 1500},
		Approval: ApprovalConfig{Granularity: "feature", Channels: []string{"tty"},
			ExpiryHours: 72, RequireHumanTest: true, PhaseGate: "human"},
		Review: ReviewConfig{
			RequiredLenses: []string{"spec", "tests", "quality", "regression", "git", "docs"},
			SecurityGlobs:  []string{`**/auth/**`, `**/crypto/**`, `**/*secret*`, `**/*token*`},
			ModelDiversity: "warn",
		},
		Planning: PlanningConfig{MinCompleteness: 85, TaskHorizonPhases: 2, ElaborationApproval: "auto",
			RequirementStyle: "rfc2119"},
		Scope:    ScopeConfig{Enforcement: "warn"},
		Deps:     DepsConfig{Licences: []string{"MIT", "Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "ISC", "0BSD", "MPL-2.0"}},
		Guard:    GuardConfig{UnknownCommand: "allow", Network: "ask"},
		Memory:   MemoryConfig{Budgets: MemoryBudgets{FileLines: 150, EntryChars: 600, IndexLines: 80}, ContextBudgetLines: 400},
		Privacy:  PrivacyConfig{AgentsMd: "auto"},
		Triggers: []string{"approval", "request", "escalation", "integrity", "stop", "environment"},
	}
}
