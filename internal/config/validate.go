package config

import (
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Validate checks the semantic constraints the schema cannot express: every enumerated key holds one
// of its documented values, patterns compile, gates are sane. It returns one human-readable problem
// per violation, prefixed with the key; an empty slice means valid.
func Validate(c Config) []string {
	var p []string
	enum := func(key, value string, allowed ...string) {
		for _, a := range allowed {
			if a == value {
				return
			}
		}
		p = append(p, fmt.Sprintf("%s: %q is not one of %s", key, value, strings.Join(allowed, ", ")))
	}
	positive := func(key string, n int) {
		if n <= 0 {
			p = append(p, fmt.Sprintf("%s: %d must be positive", key, n))
		}
	}
	nonNegative := func(key string, n int) {
		if n < 0 {
			p = append(p, fmt.Sprintf("%s: %d must not be negative", key, n))
		}
	}
	regex := func(key, pattern string) {
		if _, err := regexp.Compile(pattern); err != nil {
			p = append(p, fmt.Sprintf("%s: %q does not compile: %v", key, pattern, err))
		}
	}

	enum("profile", c.Profile, "guarded", "phase-gated", "sandbox")
	enum("git.push", c.Git.Push, "auto", "manual", "never")
	enum("git.merge.mode", c.Git.Merge.Mode, "local", "pr")
	enum("git.merge.after_merge", c.Git.Merge.AfterMerge, "keep", "archive")
	enum("git.commit.style", c.Git.Commit.Style, "conventional", "regex")
	positive("git.commit.header_max", c.Git.Commit.HeaderMax)
	regex("git.branch_pattern", c.Git.BranchPattern)
	regex("git.tags.release", c.Git.Tags.Release)
	enum("worktrees.location", c.Worktrees.Location, "inside", "sibling")
	enum("worktrees.cleanup", c.Worktrees.Cleanup, "after-merge", "request")
	positive("limits.lock_wait_seconds", c.Limits.LockWaitSeconds)
	positive("limits.task_attempts", c.Limits.TaskAttempts)
	positive("limits.review_rounds", c.Limits.ReviewRounds)
	nonNegative("budgets.minutes", c.Budgets.Minutes)
	enum("budgets.mode", c.Budgets.Mode, "warn", "block")
	enum("approval.granularity", c.Approval.Granularity, "feature", "phase")
	channels := map[string]bool{"tty": true, "prompt-hook": true, "github-pr": true}
	for _, ch := range c.Approval.Channels {
		if !channels[ch] {
			p = append(p, fmt.Sprintf("approval.channels: %q is not one of tty, prompt-hook, github-pr", ch))
		}
	}
	enum("approval.phase_gate", c.Approval.PhaseGate, "human", "auto")
	enum("review.model_diversity", c.Review.ModelDiversity, "off", "warn", "require")
	enum("planning.elaboration_approval", c.Planning.ElaborationApproval, "auto", "human")
	enum("planning.requirement_style", c.Planning.RequirementStyle, "rfc2119", "ears")
	nonNegative("planning.min_completeness", c.Planning.MinCompleteness)
	enum("scope.enforcement", c.Scope.Enforcement, "warn", "block")
	enum("guard.unknown_command", c.Guard.UnknownCommand, "allow", "ask", "deny")
	enum("guard.network", c.Guard.Network, "allow", "ask")
	enum("privacy.agents_md", c.Privacy.AgentsMd, "auto", "block", "skip")
	parsers := map[string]bool{"none": true, "junit": true, "gotest": true, "tap": true}
	ids := map[string]bool{}
	for _, g := range c.Gates {
		if g.ID == "" {
			p = append(p, "gates: a gate without an id")
			continue
		}
		if ids[g.ID] {
			p = append(p, fmt.Sprintf("gates: the id %q appears twice", g.ID))
		}
		ids[g.ID] = true
		if !parsers[g.Parser] {
			p = append(p, fmt.Sprintf("gates[%s].parser: %q is not one of none, junit, gotest, tap", g.ID, g.Parser))
		}
		if g.TimeoutSeconds <= 0 {
			p = append(p, fmt.Sprintf("gates[%s].timeout_seconds: %d must be positive", g.ID, g.TimeoutSeconds))
		}
	}
	return p
}

// Get renders the effective configuration as canonical YAML — what `config get` prints.
func Get(c Config) (string, error) {
	node := &yaml.Node{}
	if err := node.Encode(c); err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteString("# The effective configuration: every key with its current value.\n")
	if err := node.Encode(map[string]any{}); err != nil {
		return "", err
	}
	if err := yaml.NewEncoder(&out).Encode(c); err != nil {
		return "", err
	}
	return out.String(), nil
}

// Explain renders the effective policy in plain language — what `config explain` prints. The text
// is golden: tests pin it exactly, so a wording change is a deliberate, reviewed change.
func Explain(c Config) string {
	var b strings.Builder
	fmt.Fprintf(&b, "AgentReady configuration — profile %q.\n", c.Profile)
	fmt.Fprintf(&b, "Protected branches: %s (\"auto\" means the default branch, resolved at init).\n",
		strings.Join(c.Git.ProtectedBranches, ", "))
	fmt.Fprintf(&b, "Branches must match %q. Commits are %s with a header of at most %d characters and the trailer %q.\n",
		c.Git.BranchPattern, c.Git.Commit.Style, c.Git.Commit.HeaderMax, c.Git.Commit.Trailer)
	if c.Git.Commit.Signoff {
		b.WriteString("Commits carry a Signed-off-by line.\n")
	} else {
		b.WriteString("Commits carry no sign-off requirement.\n")
	}
	fmt.Fprintf(&b, "Push mode %q to remote %q. Merges: mode %q, %s after the merge; phases are tagged %q.\n",
		c.Git.Push, c.Git.Remote, c.Git.Merge.Mode, c.Git.Merge.AfterMerge, c.Git.Tags.Phase)
	fmt.Fprintf(&b, "Approval is requested per %s through %s, expires after %d hours, and %s.\n",
		c.Approval.Granularity, strings.Join(c.Approval.Channels, " and "), c.Approval.ExpiryHours,
		ternary(c.Approval.RequireHumanTest, "requires the human test", "requires no human test"))
	fmt.Fprintf(&b, "Reviews use the lenses %s; model diversity is %q.\n",
		strings.Join(c.Review.RequiredLenses, ", "), c.Review.ModelDiversity)
	fmt.Fprintf(&b, "Limits: %d task attempts, %d review rounds, a lock wait of %d seconds, leases %d minutes.\n",
		c.Limits.TaskAttempts, c.Limits.ReviewRounds, c.Limits.LockWaitSeconds, c.Limits.LeaseMinutes)
	fmt.Fprintf(&b, "Budgets: mode %q at %d minutes, %d commands, %d changed files, %d changed lines.\n",
		c.Budgets.Mode, c.Budgets.Minutes, c.Budgets.Commands, c.Budgets.ChangedFiles, c.Budgets.ChangedLines)
	fmt.Fprintf(&b, "Scope enforcement %q; the guard answers unknown commands with %q and the network with %q.\n",
		c.Scope.Enforcement, c.Guard.UnknownCommand, c.Guard.Network)
	fmt.Fprintf(&b, "Memory budgets: %d lines per file, %d characters per entry, %d index lines, %d context lines.\n",
		c.Memory.Budgets.FileLines, c.Memory.Budgets.EntryChars, c.Memory.Budgets.IndexLines, c.Memory.ContextBudgetLines)
	fmt.Fprintf(&b, "Dependencies outside the pre-approved list need an approved request; allowed licences: %s.\n",
		strings.Join(c.Deps.Licences, ", "))
	return b.String()
}

func ternary(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
