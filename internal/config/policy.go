package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
)

// Policy is the part of the configuration that guards the work: what a change may only weaken with a
// human's approval. Everything else in config.yaml may change freely.
type Policy struct {
	Profile           string          `json:"profile"`
	ProtectedBranches []string        `json:"protected_branches"`
	Gates             map[string]Gate `json:"gates"`
	GateProfiles      GateProfiles    `json:"gate_profiles"`
	Limits            PolicyLimits    `json:"limits"`
	Budgets           Budgets         `json:"budgets"`
	Approval          Approval        `json:"approval"`
	Review            PolicyReview    `json:"review"`
	MinCompleteness   int             `json:"min_completeness"`
	Scope             Scope           `json:"scope"`
	Deps              Deps            `json:"deps"`
	Guard             Guard           `json:"guard"`
	DoD               DoD             `json:"dod"`
	Triggers          []string        `json:"triggers,omitempty"`
	Evidence          *PhaseEvidence  `json:"evidence,omitempty"`
}

// PolicyLimits are the limits that bound how long an agent may try.
type PolicyLimits struct {
	TaskAttempts       int `json:"task_attempts"`
	ReviewRounds       int `json:"review_rounds"`
	SameFailureRepeats int `json:"same_failure_repeats"`
}

// PolicyReview is the review policy without the reviewer's model, which is a preference.
type PolicyReview struct {
	RequiredLenses []string `json:"required_lenses"`
	SecurityGlobs  []string `json:"security_globs"`
	ModelDiversity string   `json:"model_diversity"`
}

// PolicyOf extracts the policy of a configuration. Only the gates named by a gate profile count, with the settings
// that decide their result.
func PolicyOf(c Config) Policy {
	p := Policy{Profile: c.Profile, ProtectedBranches: sorted(c.Git.ProtectedBranches), Gates: map[string]Gate{},
		GateProfiles: GateProfiles{Task: sorted(c.GateProfiles.Task), Feature: sorted(c.GateProfiles.Feature),
			Merge: sorted(c.GateProfiles.Merge), Phase: sorted(c.GateProfiles.Phase)},
		Limits:          PolicyLimits{c.Limits.TaskAttempts, c.Limits.ReviewRounds, c.Limits.SameFailureRepeats},
		Budgets:         c.Budgets,
		Approval:        c.Approval,
		Review:          PolicyReview{sorted(c.Review.RequiredLenses), sorted(c.Review.SecurityGlobs), c.Review.ModelDiversity},
		MinCompleteness: c.Planning.MinCompleteness,
		Scope:           c.Scope,
		Deps:            Deps{Preapproved: sorted(c.Deps.Preapproved), Licences: sorted(c.Deps.Licences)},
		Guard:           c.Guard,
		DoD:             DoD{Placeholders: sorted(c.DoD.Placeholders), ForbidNewSkips: c.DoD.ForbidNewSkips},
		Triggers:        sorted(c.Triggers),
	}
	if len(c.Evidence.Phase.Levels)+len(c.Evidence.Phase.Environments) > 0 {
		p.Evidence = &PhaseEvidence{Levels: sorted(c.Evidence.Phase.Levels), Environments: sorted(c.Evidence.Phase.Environments)}
	}
	p.Approval.Channels = sorted(p.Approval.Channels)
	p.Guard.ProtectedPaths = sorted(p.Guard.ProtectedPaths)
	used := map[string]bool{}
	for _, ids := range [][]string{p.GateProfiles.Task, p.GateProfiles.Feature, p.GateProfiles.Merge, p.GateProfiles.Phase} {
		for _, id := range ids {
			used[id] = true
		}
	}
	for _, g := range c.Gates {
		if used[g.ID] {
			p.Gates[g.ID] = Gate{ID: g.ID, Run: g.Run, Parser: nonEmpty(g.Parser, "none"), Report: g.Report, Coverage: g.Coverage}
		}
	}
	return p
}

// Hash is "sha256:" and the SHA-256 of the policy's JSON form (map keys sorted, lists sorted).
func (p Policy) Hash() string {
	b, _ := json.Marshal(p)
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Weakenings lists, in plain words, every way next is weaker than approved. An empty list means next is
// equal or stricter.
func Weakenings(approved, next Policy) []string {
	var w []string
	add := func(format string, a ...any) { w = append(w, fmt.Sprintf(format, a...)) }
	rank := func(order []string, v string) int {
		for i, o := range order {
			if o == v {
				return i
			}
		}
		return -1
	}
	weaker := func(name string, order []string, from, to string) {
		if rank(order, to) < rank(order, from) {
			add("%s changes from %s to %s", name, from, to)
		}
	}
	raised := func(name string, from, to int) {
		if to > from {
			add("%s rises from %d to %d", name, from, to)
		}
	}
	lowered := func(name string, from, to int) {
		if to < from {
			add("%s falls from %d to %d", name, from, to)
		}
	}
	removed := func(name string, from, to []string) {
		for _, x := range missing(from, to) {
			add("%s no longer contains %s", name, x)
		}
	}
	added := func(name string, from, to []string) {
		for _, x := range missing(to, from) {
			add("%s now contains %s", name, x)
		}
	}
	flagOff := func(name string, from, to bool) {
		if from && !to {
			add("%s is switched off", name)
		}
	}
	// budget limits: 0 means no limit.
	budget := func(name string, from, to int) {
		switch {
		case from > 0 && to == 0:
			add("%s limit is removed (was %d)", name, from)
		case from > 0 && to > from:
			add("%s rises from %d to %d", name, from, to)
		}
	}

	weaker("profile", []string{"sandbox", "guarded", "phase-gated"}, approved.Profile, next.Profile)
	removed("git.protected_branches", approved.ProtectedBranches, next.ProtectedBranches)
	for _, gp := range []struct {
		name     string
		from, to []string
	}{{"task", approved.GateProfiles.Task, next.GateProfiles.Task}, {"feature", approved.GateProfiles.Feature, next.GateProfiles.Feature},
		{"merge", approved.GateProfiles.Merge, next.GateProfiles.Merge}, {"phase", approved.GateProfiles.Phase, next.GateProfiles.Phase}} {
		removed("gate_profiles."+gp.name, gp.from, gp.to)
	}
	for _, id := range sortedKeys(approved.Gates) {
		old := approved.Gates[id]
		g, ok := next.Gates[id]
		if !ok {
			continue // reported above as a removal from its profile
		}
		if g.Run != old.Run || g.Parser != old.Parser || g.Report != old.Report {
			add("gate %s runs differently (%s)", id, strconv.Quote(g.Run))
		}
		lowered("gate "+id+" coverage.min", old.Coverage.Min, g.Coverage.Min)
		flagOff("gate "+id+" coverage.ratchet", old.Coverage.Ratchet, g.Coverage.Ratchet)
		if old.Coverage.Format != "" && g.Coverage.Format == "" {
			add("gate %s no longer reads coverage", id)
		}
	}
	raised("limits.task_attempts", approved.Limits.TaskAttempts, next.Limits.TaskAttempts)
	raised("limits.review_rounds", approved.Limits.ReviewRounds, next.Limits.ReviewRounds)
	raised("limits.same_failure_repeats", approved.Limits.SameFailureRepeats, next.Limits.SameFailureRepeats)
	weaker("budgets.mode", []string{"warn", "block"}, approved.Budgets.Mode, next.Budgets.Mode)
	budget("budgets.minutes", approved.Budgets.Minutes, next.Budgets.Minutes)
	budget("budgets.commands", approved.Budgets.Commands, next.Budgets.Commands)
	budget("budgets.changed_files", approved.Budgets.ChangedFiles, next.Budgets.ChangedFiles)
	budget("budgets.changed_lines", approved.Budgets.ChangedLines, next.Budgets.ChangedLines)
	weaker("approval.granularity", []string{"phase", "feature"}, approved.Approval.Granularity, next.Approval.Granularity)
	if !hasStr(approved.Approval.Channels, "auto") { // after automatic approval every human channel is stricter
		added("approval.channels", approved.Approval.Channels, next.Approval.Channels)
	}
	raised("approval.expiry_hours", approved.Approval.ExpiryHours, next.Approval.ExpiryHours)
	flagOff("approval.require_human_test", approved.Approval.RequireHumanTest, next.Approval.RequireHumanTest)
	weaker("approval.phase_gate", []string{"auto", "human"}, approved.Approval.PhaseGate, next.Approval.PhaseGate)
	removed("review.required_lenses", approved.Review.RequiredLenses, next.Review.RequiredLenses)
	removed("review.security_globs", approved.Review.SecurityGlobs, next.Review.SecurityGlobs)
	weaker("review.model_diversity", []string{"off", "warn", "require"}, approved.Review.ModelDiversity, next.Review.ModelDiversity)
	lowered("planning.min_completeness", approved.MinCompleteness, next.MinCompleteness)
	weaker("scope.enforcement", []string{"warn", "block"}, approved.Scope.Enforcement, next.Scope.Enforcement)
	added("deps.preapproved", approved.Deps.Preapproved, next.Deps.Preapproved)
	added("deps.licences", approved.Deps.Licences, next.Deps.Licences)
	weaker("guard.unknown_command", []string{"allow", "ask", "deny"}, approved.Guard.UnknownCommand, next.Guard.UnknownCommand)
	flagOff("guard.allowlist_only", approved.Guard.AllowlistOnly, next.Guard.AllowlistOnly)
	weaker("guard.network", []string{"allow", "ask"}, approved.Guard.Network, next.Guard.Network)
	removed("guard.protected_paths", approved.Guard.ProtectedPaths, next.Guard.ProtectedPaths)
	removed("dod.placeholders", approved.DoD.Placeholders, next.DoD.Placeholders)
	flagOff("dod.forbid_new_skips", approved.DoD.ForbidNewSkips, next.DoD.ForbidNewSkips)
	if approved.Evidence != nil {
		var levels, envs []string
		if next.Evidence != nil {
			levels, envs = next.Evidence.Levels, next.Evidence.Environments
		}
		removed("evidence.phase.levels", approved.Evidence.Levels, levels)
		removed("evidence.phase.environments", approved.Evidence.Environments, envs)
	}
	if len(approved.Triggers) > 0 { // a policy approved before triggers were part of it has none to remove
		removed("triggers", approved.Triggers, next.Triggers)
	}
	return w
}

// missing returns the members of a that b lacks, in order.
func missing(a, b []string) []string {
	in := map[string]bool{}
	for _, x := range b {
		in[x] = true
	}
	var out []string
	for _, x := range a {
		if !in[x] {
			out = append(out, x)
		}
	}
	return out
}

func sorted(xs []string) []string {
	out := append([]string{}, xs...)
	sort.Strings(out)
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func hasStr(list []string, x string) bool {
	for _, y := range list {
		if y == x {
			return true
		}
	}
	return false
}
