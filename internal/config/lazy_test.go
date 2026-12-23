package config

import (
	"strings"
	"testing"
)

// TestLazyProfilePreset: profile lazy turns on phase approval with the mandate channel, and holds the agent tighter
// than guarded: changes outside a task's scope and over budget are blocked, and plans need a higher completeness.
func TestLazyProfilePreset(t *testing.T) {
	c, err := Parse([]byte("profile: lazy\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Approval.Granularity != "phase" || strings.Join(c.Approval.Channels, ",") != "tty,mandate" || c.Approval.PhaseGate != "human" {
		t.Fatalf("approval: %+v", c.Approval)
	}
	if c.Scope.Enforcement != "block" || c.Budgets.Mode != "block" || c.Planning.MinCompleteness != 95 {
		t.Fatalf("scope %s, budgets %s, completeness %d", c.Scope.Enforcement, c.Budgets.Mode, c.Planning.MinCompleteness)
	}
	if !c.Approval.RequireHumanTest || c.Git.Push != "auto" || c.Guard.Network != "ask" {
		t.Fatalf("lazy changed a setting it should keep: %+v %s %s", c.Approval, c.Git.Push, c.Guard.Network)
	}
	want := Lazy{AutoTier: "T1", CheckpointTier: "T2", Independence: "auto", ReviewersT2: 2, MutationMin: 80, MaxUnseenMerges: 8,
		Tripwires: LazyTripwires{DenialsInARow: 3, DenialsTotal: 15}}
	if c.Lazy != want {
		t.Fatalf("lazy defaults %+v", c.Lazy)
	}
	// Explicit keys still win over the preset.
	c, err = Parse([]byte("profile: lazy\nscope:\n  enforcement: warn\nlazy:\n  auto_tier: T0\n  independence: session\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Scope.Enforcement != "warn" || c.Lazy.AutoTier != "T0" || c.Lazy.Independence != "session" || c.Lazy.CheckpointTier != "T2" {
		t.Fatalf("explicit keys: %s %+v", c.Scope.Enforcement, c.Lazy)
	}
}

// TestLazySettingsAreValidated: the mandate channel needs profile lazy, the tiers must be in order, and every count is
// in range.
func TestLazySettingsAreValidated(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*Config)
	}{
		{"approval.channels contains mandate", func(c *Config) { c.Approval.Channels = []string{"tty", "mandate"} }},
		{"lazy.auto_tier", func(c *Config) { c.Lazy.AutoTier = "T3" }},
		{"lazy.checkpoint_tier", func(c *Config) { c.Lazy.CheckpointTier = "T0" }},
		{"lazy.auto_tier is above", func(c *Config) { c.Lazy.AutoTier, c.Lazy.CheckpointTier = "T2", "T1" }},
		{"lazy.independence", func(c *Config) { c.Lazy.Independence = "none" }},
		{"lazy.reviewers_t2", func(c *Config) { c.Lazy.ReviewersT2 = 0 }},
		{"lazy.mutation_min", func(c *Config) { c.Lazy.MutationMin = 101 }},
		{"lazy.mutation_min", func(c *Config) { c.Lazy.MutationMin = -1 }},
		{"lazy.max_unseen_merges", func(c *Config) { c.Lazy.MaxUnseenMerges = 0 }},
		{"lazy.tripwires.denials_in_a_row", func(c *Config) { c.Lazy.Tripwires.DenialsInARow = 0 }},
		{"denials_in_a_row is above", func(c *Config) { c.Lazy.Tripwires.DenialsInARow, c.Lazy.Tripwires.DenialsTotal = 5, 4 }},
	} {
		cfg := Defaults()
		c.edit(&cfg)
		err := cfg.Validate()
		if code(err) != "AR-E0201" || !strings.Contains(err.Error(), c.name) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	lazy, err := Parse([]byte("profile: lazy\nlazy:\n  mutation_min: 0\n"))
	if err != nil || lazy.Lazy.MutationMin != 0 {
		t.Fatalf("mutation_min 0 turns the check off: %v", err)
	}
	// A lazy section under another profile is kept and does nothing, so a file can switch profiles freely.
	if _, err := Parse([]byte("profile: guarded\nlazy:\n  auto_tier: T2\n")); err != nil {
		t.Fatal(err)
	}
}

// TestLazyMandateIsPolicy: under profile lazy the mandate guards the work, so loosening it needs a human, while
// tightening it does not; other profiles keep the hash they had before Lazy mode existed.
func TestLazyMandateIsPolicy(t *testing.T) {
	g, _ := Parse([]byte("profile: guarded\n"))
	gl, _ := Parse([]byte("profile: guarded\nlazy:\n  auto_tier: T2\n"))
	if PolicyOf(g).Lazy != nil || PolicyOf(g).Hash() != PolicyOf(gl).Hash() {
		t.Fatal("the lazy section changes the policy of another profile")
	}
	base, _ := Parse([]byte("profile: lazy\nlazy:\n  independence: family\n"))
	loose, err := Parse([]byte("profile: lazy\nlazy:\n  auto_tier: T2\n  independence: auto\n  reviewers_t2: 1\n  mutation_min: 50\n" +
		"  max_unseen_merges: 20\n  tripwires: {denials_in_a_row: 5, denials_total: 30}\n"))
	if err != nil {
		t.Fatal(err)
	}
	w := strings.Join(Weakenings(PolicyOf(base), PolicyOf(loose)), "\n")
	for _, want := range []string{"lazy.auto_tier changes from T1 to T2", "lazy.independence changes from family to auto",
		"lazy.reviewers_t2 falls from 2 to 1", "lazy.mutation_min falls from 80 to 50", "lazy.max_unseen_merges rises from 8 to 20",
		"lazy.tripwires.denials_in_a_row rises from 3 to 5", "lazy.tripwires.denials_total rises from 15 to 30"} {
		if !strings.Contains(w, want) {
			t.Errorf("missing %q in:\n%s", want, w)
		}
	}
	if w := Weakenings(PolicyOf(loose), PolicyOf(base)); len(w) != 0 {
		t.Fatalf("tightening the mandate: %v", w)
	}
	// Strictness: sandbox < lazy < guarded < phase-gated. Entering Lazy mode from guarded needs a human. Leaving it for
	// guarded is no weaker a profile, though guarded's looser scope, budgets and completeness still are. From sandbox
	// only the wider approval of a phase is, as it is for phase-gated.
	s, _ := Parse([]byte("profile: sandbox\n"))
	l, _ := Parse([]byte("profile: lazy\n"))
	if w := strings.Join(Weakenings(PolicyOf(g), PolicyOf(l)), "\n"); !strings.Contains(w, "profile changes from guarded to lazy") ||
		!strings.Contains(w, "approval.channels now contains mandate") {
		t.Fatalf("guarded to lazy: %s", w)
	}
	if w := strings.Join(Weakenings(PolicyOf(l), PolicyOf(g)), "\n"); w != "budgets.mode changes from block to warn\n"+
		"planning.min_completeness falls from 95 to 85\nscope.enforcement changes from block to warn" {
		t.Fatalf("lazy to guarded: %s", w)
	}
	if w := strings.Join(Weakenings(PolicyOf(s), PolicyOf(l)), "\n"); w != "approval.granularity changes from feature to phase" {
		t.Fatalf("sandbox to lazy: %s", w)
	}
}
