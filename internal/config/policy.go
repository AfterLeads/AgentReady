package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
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
	Checks            *Checks         `json:"checks,omitempty"`
	Commits           *PolicyCommits  `json:"commits,omitempty"`
	Docs              *PolicyDocs     `json:"docs,omitempty"`
	Lazy              *Lazy           `json:"lazy,omitempty"`
	// MergeMode is "pr" when a merge on GitHub decides instead of a human at the terminal; empty for local merges, so
	// that a local policy hashes as it did before the mode was part of it.
	MergeMode string `json:"merge_mode,omitempty"`
}

// PolicyDocs are the documentation rules builtin:docs applies, in the policy once a gate in a profile runs it.
type PolicyDocs struct {
	Required  []string `json:"required"`
	Coupling  []string `json:"coupling"` // "when → need", sorted
	NotNeeded string   `json:"not_needed_trailer"`
	Changelog []string `json:"changelog"` // "file: type", sorted
	StaleDays int      `json:"stale_days"`
}

// PolicyCommits are the commit rules that guard who commits and how much: present only once one is set, so a
// policy approved before they existed keeps its hash.
type PolicyCommits struct {
	Identity Identity `json:"identity"`
	Atomic   Atomic   `json:"atomic"`
	Signing  string   `json:"signing"`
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
			Merge: sorted(c.GateProfiles.Merge), Phase: sorted(c.GateProfiles.Phase), Release: sorted(c.GateProfiles.Release)},
		Limits:          PolicyLimits{c.Limits.TaskAttempts, c.Limits.ReviewRounds, c.Limits.SameFailureRepeats},
		Budgets:         c.Budgets,
		Approval:        c.Approval,
		Review:          PolicyReview{sorted(c.Review.RequiredLenses), sorted(c.Review.SecurityGlobs), c.Review.ModelDiversity},
		MinCompleteness: c.Planning.MinCompleteness,
		Scope:           c.Scope,
		Deps: Deps{Preapproved: sorted(c.Deps.Preapproved), Licences: sorted(c.Deps.Licences),
			LookalikeProtect: sorted(c.Deps.LookalikeProtect), LookalikeIgnore: sorted(c.Deps.LookalikeIgnore), Advisories: sorted(c.Deps.Advisories),
			VEX: c.Deps.VEX},
		Guard:    c.Guard,
		DoD:      DoD{Placeholders: sorted(c.DoD.Placeholders), ForbidNewSkips: c.DoD.ForbidNewSkips},
		Triggers: sorted(c.Triggers),
	}
	if len(c.Evidence.Phase.Levels)+len(c.Evidence.Phase.Environments) > 0 {
		p.Evidence = &PhaseEvidence{Levels: sorted(c.Evidence.Phase.Levels), Environments: sorted(c.Evidence.Phase.Environments)}
	}
	p.Approval.Channels = sorted(p.Approval.Channels)
	p.Guard.ProtectedPaths = sorted(p.Guard.ProtectedPaths)
	p.Guard.Packs = sorted(p.Guard.Packs)
	used := map[string]bool{}
	for _, ids := range [][]string{p.GateProfiles.Task, p.GateProfiles.Feature, p.GateProfiles.Merge, p.GateProfiles.Phase, p.GateProfiles.Release} {
		for _, id := range ids {
			used[id] = true
		}
	}
	checks, docs := false, false
	for _, g := range c.Gates {
		if used[g.ID] {
			// The environment and the isolation decide the result too: PATH pointing at a stand-in tool, or a gate that
			// reads the untracked files of the working tree, passes what the approved gate would fail. Without either the
			// gate hashes as it did before they were part of the policy.
			var env map[string]string
			if len(g.Env) > 0 {
				env = g.Env
			}
			p.Gates[g.ID] = Gate{ID: g.ID, Run: g.Run, Parser: nonEmpty(g.Parser, "none"), Report: g.Report, Coverage: g.Coverage,
				Paths: sorted(g.Paths), Inputs: sorted(g.Inputs), Env: env, Isolated: g.Isolated}
			checks = checks || hasStr(CheckGates, g.Run)
			docs = docs || g.Run == "builtin:docs"
		}
	}
	if cm := c.Git.Commit; len(cm.Identity.Allowed) > 0 || cm.Atomic.MaxFiles > 0 || cm.Atomic.MaxLines > 0 || cm.Atomic.MatchTypes ||
		(cm.Signing != "" && cm.Signing != "off") {
		p.Commits = &PolicyCommits{Identity: Identity{Allowed: sorted(cm.Identity.Allowed), Committer: cm.Identity.Committer},
			Atomic:  Atomic{MaxFiles: cm.Atomic.MaxFiles, MaxLines: cm.Atomic.MaxLines, Ignore: sorted(cm.Atomic.Ignore), MatchTypes: cm.Atomic.MatchTypes},
			Signing: nonEmpty(cm.Signing, "off")}
	}
	if docs {
		d := &PolicyDocs{Required: sorted(c.Docs.Required), NotNeeded: c.Docs.NotNeeded, StaleDays: c.Docs.StaleDays, Coupling: []string{}, Changelog: []string{}}
		for _, cp := range c.Docs.Coupling {
			d.Coupling = append(d.Coupling, strings.Join(sorted(cp.When), ",")+" → "+strings.Join(sorted(cp.Need), ","))
		}
		for _, t := range c.Docs.Changelog.Types {
			d.Changelog = append(d.Changelog, c.Docs.Changelog.File+": "+t)
		}
		d.Coupling, d.Changelog = sorted(d.Coupling), sorted(d.Changelog)
		p.Docs = d
	}
	if c.Git.Merge.Mode == "pr" {
		p.MergeMode = "pr"
	}
	if c.Profile == "lazy" { // the mandate guards the work only under Lazy mode, so other policies keep their hash
		l := c.Lazy
		p.Lazy = &l
	}
	if checks || len(c.Checks.PreCommit) > 0 { // the check settings decide a result only when a gate or the hook runs a check
		p.Checks = &Checks{Files: CheckFiles{MaxKB: c.Checks.Files.MaxKB, Forbidden: sorted(c.Checks.Files.Forbidden)},
			Text: CheckText{Rules: sorted(c.Checks.Text.Rules)}, Workflows: c.Checks.Workflows, Ignore: sorted(c.Checks.Ignore),
			Exceptions: c.Checks.Exceptions, PreCommit: preCommitChecks(c.Checks.PreCommit)}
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

	weaker("profile", []string{"sandbox", "lazy", "guarded", "phase-gated"}, approved.Profile, next.Profile)
	removed("git.protected_branches", approved.ProtectedBranches, next.ProtectedBranches)
	for _, gp := range []struct {
		name     string
		from, to []string
	}{{"task", approved.GateProfiles.Task, next.GateProfiles.Task}, {"feature", approved.GateProfiles.Feature, next.GateProfiles.Feature},
		{"merge", approved.GateProfiles.Merge, next.GateProfiles.Merge}, {"phase", approved.GateProfiles.Phase, next.GateProfiles.Phase},
		{"release", approved.GateProfiles.Release, next.GateProfiles.Release}} {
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
		if len(g.Paths) > 0 && len(old.Paths) == 0 {
			add("gate %s now runs only when its paths change", id)
		} else if len(old.Paths) > 0 && len(g.Paths) > 0 { // no paths at all runs the gate always
			removed("gate "+id+" paths", old.Paths, g.Paths)
		}
		if old.Coverage.Format != "" && g.Coverage.Format == "" {
			add("gate %s no longer reads coverage", id)
		} else if old.Coverage.Format != "" && (g.Coverage.Format != old.Coverage.Format || g.Coverage.Report != old.Coverage.Report) {
			add("gate %s reads coverage from elsewhere (%s %s)", id, g.Coverage.Format, strconv.Quote(g.Coverage.Report))
		}
		for _, k := range changedEnv(old.Env, g.Env) {
			add("gate %s runs with another %s", id, k)
		}
		flagOff("gate "+id+" isolated", old.Isolated, g.Isolated)
		if len(g.Inputs) > 0 && len(old.Inputs) == 0 {
			add("gate %s now reuses a passing result while its inputs are unchanged", id)
		} else if len(old.Inputs) > 0 && len(g.Inputs) > 0 { // fewer inputs reuse a result more often
			removed("gate "+id+" inputs", old.Inputs, g.Inputs)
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
	if approved.MergeMode != "pr" && next.MergeMode == "pr" {
		add("git.merge.mode changes from local to pr: a merge of the pull request on GitHub decides instead of a human at the terminal")
	}
	if !hasStr(approved.Approval.Channels, "auto") { // after automatic approval every human channel is stricter
		added("approval.channels", approved.Approval.Channels, next.Approval.Channels)
	}
	raised("approval.expiry_hours", approved.Approval.ExpiryHours, next.Approval.ExpiryHours)
	flagOff("approval.require_human_test", approved.Approval.RequireHumanTest, next.Approval.RequireHumanTest)
	weaker("approval.phase_gate", []string{"auto", "human"}, approved.Approval.PhaseGate, next.Approval.PhaseGate)
	flagOff("approval.lazy_at_terminal", approved.Approval.LazyAtTerminal, next.Approval.LazyAtTerminal)
	removed("review.required_lenses", approved.Review.RequiredLenses, next.Review.RequiredLenses)
	removed("review.security_globs", approved.Review.SecurityGlobs, next.Review.SecurityGlobs)
	weaker("review.model_diversity", []string{"off", "warn", "require"}, approved.Review.ModelDiversity, next.Review.ModelDiversity)
	lowered("planning.min_completeness", approved.MinCompleteness, next.MinCompleteness)
	weaker("scope.enforcement", []string{"warn", "block"}, approved.Scope.Enforcement, next.Scope.Enforcement)
	added("deps.preapproved", approved.Deps.Preapproved, next.Deps.Preapproved)
	added("deps.licences", approved.Deps.Licences, next.Deps.Licences)
	removed("deps.lookalike_protect", approved.Deps.LookalikeProtect, next.Deps.LookalikeProtect)
	added("deps.lookalike_ignore", approved.Deps.LookalikeIgnore, next.Deps.LookalikeIgnore)
	removed("deps.advisories", approved.Deps.Advisories, next.Deps.Advisories)
	added("deps.vex", vexKeys(approved.Deps.VEX), vexKeys(next.Deps.VEX))
	weaker("guard.unknown_command", []string{"allow", "ask", "deny"}, approved.Guard.UnknownCommand, next.Guard.UnknownCommand)
	flagOff("guard.allowlist_only", approved.Guard.AllowlistOnly, next.Guard.AllowlistOnly)
	weaker("guard.network", []string{"allow", "ask"}, approved.Guard.Network, next.Guard.Network)
	removed("guard.protected_paths", approved.Guard.ProtectedPaths, next.Guard.ProtectedPaths)
	removed("guard.packs", approved.Guard.Packs, next.Guard.Packs)
	flagOff("guard.require_mcp_pins", approved.Guard.RequireMCPPins, next.Guard.RequireMCPPins)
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
	if approved.Checks != nil {
		next := next.Checks
		if next == nil {
			next = &Checks{}
		}
		budget("checks.files.max_kb", approved.Checks.Files.MaxKB, next.Files.MaxKB)
		removed("checks.files.forbidden", approved.Checks.Files.Forbidden, next.Files.Forbidden)
		removed("checks.text.rules", approved.Checks.Text.Rules, next.Text.Rules)
		added("checks.ignore", approved.Checks.Ignore, next.Ignore)
		flagOff("checks.workflows.pin_actions", approved.Checks.Workflows.PinActions, next.Workflows.PinActions)
		added("checks.exceptions", exceptionKeys(approved.Checks.Exceptions), exceptionKeys(next.Exceptions))
		removed("checks.pre_commit", approved.Checks.PreCommit, next.PreCommit)
	}
	if a := approved.Docs; a != nil {
		n := next.Docs
		if n == nil {
			n = &PolicyDocs{}
		}
		removed("docs.required", a.Required, n.Required)
		removed("docs.coupling", a.Coupling, n.Coupling)
		removed("docs.changelog", a.Changelog, n.Changelog)
		budget("docs.stale_days", a.StaleDays, n.StaleDays)
		if a.NotNeeded != n.NotNeeded && len(a.Coupling) > 0 {
			add("docs.not_needed_trailer changes from %s to %s", a.NotNeeded, n.NotNeeded)
		}
	}
	if a := approved.Commits; a != nil {
		n := next.Commits
		if n == nil {
			n = &PolicyCommits{Signing: "off"}
		}
		if len(a.Identity.Allowed) > 0 && len(n.Identity.Allowed) == 0 {
			add("git.commit.identity.allowed is emptied, so anyone may commit")
		} else if len(a.Identity.Allowed) > 0 {
			added("git.commit.identity.allowed", a.Identity.Allowed, n.Identity.Allowed)
		}
		flagOff("git.commit.identity.committer", a.Identity.Committer, n.Identity.Committer)
		signRank := map[string]int{"off": 0, "any": 1, "ssh": 2, "gpg": 2}
		if signRank[n.Signing] < signRank[a.Signing] || (signRank[a.Signing] == 2 && n.Signing != a.Signing) {
			add("git.commit.signing changes from %s to %s", a.Signing, n.Signing)
		}
		budget("git.commit.atomic.max_files", a.Atomic.MaxFiles, n.Atomic.MaxFiles)
		budget("git.commit.atomic.max_lines", a.Atomic.MaxLines, n.Atomic.MaxLines)
		if a.Atomic.MaxFiles > 0 || a.Atomic.MaxLines > 0 {
			added("git.commit.atomic.ignore", a.Atomic.Ignore, n.Atomic.Ignore)
		}
		flagOff("git.commit.atomic.match_types", a.Atomic.MatchTypes, n.Atomic.MatchTypes)
	}
	if a, n := approved.Lazy, next.Lazy; a != nil && n != nil { // leaving Lazy mode is reported as the profile change
		w = append(w, LazyLooser(*a, *n)...)
	}
	if len(approved.Triggers) > 0 { // a policy approved before triggers were part of it has none to remove
		removed("triggers", approved.Triggers, next.Triggers)
	}
	return w
}

// LazyLooser lists, in plain words, every way the Lazy mode settings n let the engine approve more than a does.
func LazyLooser(a, n Lazy) []string {
	var w []string
	add := func(format string, v ...any) { w = append(w, fmt.Sprintf(format, v...)) }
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
	indep := func(v string) int {
		if v == "auto" { // auto accepts one model, so it ranks as session
			v = "session"
		}
		for i, o := range Independences {
			if o == v {
				return i
			}
		}
		return -1
	}
	if tierRank(n.AutoTier) > tierRank(a.AutoTier) {
		add("lazy.auto_tier changes from %s to %s", a.AutoTier, n.AutoTier)
	}
	if tierRank(n.CheckpointTier) > tierRank(a.CheckpointTier) {
		add("lazy.checkpoint_tier changes from %s to %s", a.CheckpointTier, n.CheckpointTier)
	}
	if indep(n.Independence) < indep(a.Independence) {
		add("lazy.independence changes from %s to %s", a.Independence, n.Independence)
	}
	lowered("lazy.reviewers_t2", a.ReviewersT2, n.ReviewersT2)
	lowered("lazy.mutation_min", a.MutationMin, n.MutationMin)
	raised("lazy.max_unseen_merges", a.MaxUnseenMerges, n.MaxUnseenMerges)
	raised("lazy.tripwires.denials_in_a_row", a.Tripwires.DenialsInARow, n.Tripwires.DenialsInARow)
	raised("lazy.tripwires.denials_total", a.Tripwires.DenialsTotal, n.Tripwires.DenialsTotal)
	return w
}

// changedEnv lists, sorted, the environment variables of a gate that were added, removed or given another value.
func changedEnv(old, next map[string]string) []string {
	var out []string
	for k, v := range next {
		if was, ok := old[k]; !ok || was != v {
			out = append(out, k)
		}
	}
	for k := range old {
		if _, ok := next[k]; !ok {
			out = append(out, k)
		}
	}
	return sorted(out)
}

// exceptionKeys names each check exception with what it excuses and until when: a later date or another path is
// a new exception.
func exceptionKeys(xs []CheckException) []string {
	var out []string
	for _, x := range xs {
		out = append(out, x.Check+" "+x.Rule+" "+strings.Join(sorted(x.Paths), ",")+" until "+x.Until)
	}
	return out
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

// preCommitChecks are checks.pre_commit as gate names, sorted, so that "text" and "builtin:text" compare equal.
func preCommitChecks(names []string) []string {
	var out []string
	for _, n := range names {
		out = append(out, "builtin:"+strings.TrimPrefix(n, "builtin:"))
	}
	return sorted(out)
}

// vexKeys names VEX statements by advisory and package, sorted.
func vexKeys(xs []VEX) []string {
	var out []string
	for _, x := range xs {
		k := x.ID
		if x.Package != "" {
			k += " in " + x.Package
		}
		out = append(out, k)
	}
	return sorted(out)
}
