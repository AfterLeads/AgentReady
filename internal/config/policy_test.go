package config

import (
	"strings"
	"testing"
)

func TestWeakeningsNameEachRelaxationAndIgnoreTightening(t *testing.T) {
	base := Defaults()
	base.Gates = []Gate{{ID: "unit", Run: "go test ./...", Parser: "gotest", Tags: []string{"unit"}, Coverage: Coverage{Format: "go", Report: "cover.out", Min: 80}}}
	base.GateProfiles = GateProfiles{Task: []string{"unit"}, Feature: []string{"unit"}}
	base.Evidence = Evidence{Phase: PhaseEvidence{Levels: []string{"unit", "e2e"}, Environments: []string{"linux", "windows"}}}
	approved := PolicyOf(base)
	if w := Weakenings(approved, PolicyOf(base)); len(w) != 0 {
		t.Fatalf("the same configuration weakens nothing: %v", w)
	}
	if approved.Hash() != PolicyOf(base).Hash() || !strings.HasPrefix(approved.Hash(), "sha256:") {
		t.Fatal("the hash is stable")
	}
	cases := []struct {
		name string
		edit func(c *Config)
		want string
	}{
		{"gate removed from a profile", func(c *Config) { c.GateProfiles.Feature = nil }, "gate_profiles.feature no longer contains unit"},
		{"gate command changed", func(c *Config) { c.Gates[0].Run = "true" }, "gate unit runs differently"},
		{"coverage lowered", func(c *Config) { c.Gates[0].Coverage.Min = 50 }, "coverage"},
		{"attempts raised", func(c *Config) { c.Limits.TaskAttempts += 5 }, "task_attempts"},
		{"weaker profile", func(c *Config) { c.Profile = "sandbox" }, "profile"},
		{"protected branch dropped", func(c *Config) { c.Git.ProtectedBranches = nil }, "protected_branches"},
		{"required level dropped", func(c *Config) { c.Evidence.Phase.Levels = []string{"unit"} }, "evidence.phase.levels no longer contains e2e"},
		{"required environments dropped", func(c *Config) { c.Evidence = Evidence{} }, "evidence.phase.environments no longer contains windows"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			c.Gates = append([]Gate{}, base.Gates...)
			tc.edit(&c)
			w := strings.Join(Weakenings(approved, PolicyOf(c)), "; ")
			if !strings.Contains(w, tc.want) {
				t.Fatalf("want %q in %q", tc.want, w)
			}
		})
	}
	tighter := base
	tighter.GateProfiles.Merge = []string{"unit"}
	tighter.Limits.TaskAttempts = 1
	tighter.Evidence.Phase.Levels = []string{"unit", "e2e", "security"}
	if w := Weakenings(approved, PolicyOf(tighter)); len(w) != 0 {
		t.Fatalf("tightening weakens nothing: %v", w)
	}
	// A policy approved before evidence was part of it hashes as before.
	if PolicyOf(Defaults()).Evidence != nil {
		t.Fatal("an empty evidence section is left out of the policy")
	}
}
