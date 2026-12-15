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

	"go.yaml.in/yaml/v4"

	"github.com/afterleads/agentready/internal/core"
)

// SchemaVersion is the configuration schema this engine reads and writes.
const SchemaVersion = 1

// Profiles are the presets of `profile`.
var Profiles = []string{"guarded", "phase-gated", "sandbox"}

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
	Evidence      Evidence     `yaml:"evidence" json:"evidence"`
	Guard         Guard        `yaml:"guard" json:"guard"`
	Memory        Memory       `yaml:"memory" json:"memory"`
	Privacy       Privacy      `yaml:"privacy" json:"privacy"`
	Adapters      Adapters     `yaml:"adapters" json:"adapters"`
	Triggers      []string     `yaml:"triggers" json:"triggers"`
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
}

// Tests locates tests and criterion names.
type Tests struct {
	Globs            []string `yaml:"globs" json:"globs"`
	CriterionPattern string   `yaml:"criterion_pattern" json:"criterion_pattern"`
}

// Docs locates documentation.
type Docs struct {
	Globs []string `yaml:"globs" json:"globs"`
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

// Scope is the scope policy.
type Scope struct {
	Enforcement string `yaml:"enforcement" json:"enforcement"`
}

// Builtins are the gate commands the engine runs itself, written in a gate's run.
var Builtins = []string{"builtin:docs-links"}

// Levels are the test levels a gate's tags may name and a phase may require evidence for.
var Levels = []string{"unit", "integration", "e2e", "regression", "security", "performance"}

// Evidence is what a phase needs beyond a passing phase profile.
type Evidence struct {
	Phase PhaseEvidence `yaml:"phase" json:"phase"`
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
}

// Guard is the command-guard policy.
type Guard struct {
	UnknownCommand string   `yaml:"unknown_command" json:"unknown_command"`
	AllowlistOnly  bool     `yaml:"allowlist_only" json:"allowlist_only"`
	Network        string   `yaml:"network" json:"network"`
	ProtectedPaths []string `yaml:"protected_paths" json:"protected_paths"`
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
				HeaderMax: 72, Trailer: "Refs"},
			Remote: "origin",
			Push:   "auto",
			Merge:  Merge{Mode: "local", AfterMerge: "keep"},
			Tags:   Tags{Phase: "phase-{nn}-done", Release: `^v\d+\.\d+\.\d+$`},
		},
		Worktrees:    Worktrees{Location: "inside", Cleanup: "after-merge"},
		Gates:        []Gate{},
		GateProfiles: GateProfiles{Task: []string{}, Feature: []string{}, Merge: []string{}, Phase: []string{}},
		Tests:        Tests{Globs: []string{}, CriterionPattern: `AR[-_]AC[-_][0-9]{4,}`},
		Docs:         Docs{Globs: []string{"docs/**", "README.md", "CHANGELOG.md"}},
		DoD:          DoD{Placeholders: []string{`TODO\(stub\)`, "not implemented", "FIXME"}, ForbidNewSkips: true},
		Env:          Env{Tools: []Tool{}},
		Limits:       Limits{TaskAttempts: 3, ReviewRounds: 3, SameFailureRepeats: 3, LockWaitSeconds: 30, LeaseMinutes: 30, CheckpointMinutes: 10},
		Budgets:      Budgets{Mode: "warn", Minutes: 120, Commands: 200, ChangedFiles: 40, ChangedLines: 1500},
		Approval:     Approval{Granularity: "feature", Channels: []string{"tty"}, ExpiryHours: 72, RequireHumanTest: true, PhaseGate: "human"},
		Review: Review{RequiredLenses: []string{"spec", "tests", "quality", "regression", "git", "docs"},
			SecurityGlobs: []string{"**/auth/**", "**/crypto/**", "**/*secret*", "**/*token*"}, ModelDiversity: "warn"},
		Planning: Planning{MinCompleteness: 85, TaskHorizonPhases: 2, ElaborationApproval: "auto", RequirementStyle: "rfc2119"},
		Scope:    Scope{Enforcement: "warn"},
		Evidence: Evidence{Phase: PhaseEvidence{Levels: []string{}, Environments: []string{}}},
		Deps:     Deps{Preapproved: []string{}, Licences: []string{"MIT", "Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "ISC", "0BSD", "MPL-2.0"}},
		Guard:    Guard{UnknownCommand: "allow", Network: "ask", ProtectedPaths: []string{}},
		Memory:   Memory{Budgets: MemoryBudgets{FileLines: 150, EntryChars: 600, IndexLines: 80}, ContextBudgetLines: 400},
		Privacy:  Privacy{AgentsMD: "auto"},
		Adapters: Adapters{Installed: []string{}},
		Triggers: []string{"approval", "request", "escalation", "integrity", "stop", "environment"},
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
	}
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
		positive("approval.expiry_hours", c.Approval.ExpiryHours),
		positive("memory.context_budget_lines", c.Memory.ContextBudgetLines),
	}
	for _, e := range checks {
		if e != nil {
			return e
		}
	}
	for _, ch := range c.Approval.Channels {
		if err := oneOf("approval.channels", ch, "tty", "prompt-hook", "github-pr", "auto"); err != nil {
			return err
		}
		if ch == "auto" && c.Profile != "sandbox" {
			return core.M("AR-E0201", "{problem}", "approval.channels contains auto", "{where}", "automatic approval is allowed only with profile: sandbox")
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
	}
	for prof, list := range map[string][]string{"task": c.GateProfiles.Task, "feature": c.GateProfiles.Feature, "merge": c.GateProfiles.Merge, "phase": c.GateProfiles.Phase} {
		for _, id := range list {
			if !ids[id] {
				return core.M("AR-E0201", "{problem}", "gate_profiles."+prof+" names the unknown gate "+id, "{where}", "every id in gate_profiles must be the id of an entry in gates")
			}
		}
	}
	return nil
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
