package config

import (
	"encoding/json"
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

// TestAR_AC_01306_RemovingAGuardPackWeakens: taking a pack out of guard.packs is a weakening; adding one is not, and
// a policy without packs hashes as it did before the setting existed.
func TestAR_AC_01306_RemovingAGuardPackWeakens(t *testing.T) {
	base := Defaults()
	on := Defaults()
	on.Guard.Packs = []string{"database", "cloud"}
	if w := Weakenings(PolicyOf(base), PolicyOf(on)); len(w) != 0 {
		t.Fatalf("adding packs weakened: %v", w)
	}
	off := Defaults()
	off.Guard.Packs = []string{"cloud"}
	w := Weakenings(PolicyOf(on), PolicyOf(off))
	if len(w) != 1 || w[0] != "guard.packs no longer contains database" {
		t.Fatalf("weakenings = %v", w)
	}
	if b, err := json.Marshal(PolicyOf(base)); err != nil || strings.Contains(string(b), "packs") {
		t.Fatalf("an empty guard.packs shows in the policy: %s", b)
	}
	bad := Defaults()
	bad.Guard.Packs = []string{"space"}
	if bad.Validate() == nil {
		t.Fatal("an unknown pack was accepted")
	}
}

// TestAR_AC_01309_LookalikeSettingsInThePolicy: ignoring a name or no longer protecting one is a weakening, and a
// policy without either setting hashes as it did before they existed.
func TestAR_AC_01309_LookalikeSettingsInThePolicy(t *testing.T) {
	base := Defaults()
	if b, err := json.Marshal(PolicyOf(base)); err != nil || strings.Contains(string(b), "lookalike") {
		t.Fatalf("empty look-alike settings show in the policy: %s", b)
	}
	next := Defaults()
	next.Deps.LookalikeProtect = []string{"acme-ui"}
	if w := Weakenings(PolicyOf(base), PolicyOf(next)); len(w) != 0 {
		t.Fatalf("protecting a name weakened: %v", w)
	}
	weaker := Defaults()
	weaker.Deps.LookalikeIgnore = []string{"reqeusts"}
	if w := Weakenings(PolicyOf(next), PolicyOf(weaker)); len(w) != 2 {
		t.Fatalf("weakenings = %v", w)
	}
}

// TestAR_AC_01312_TurningMCPPinsOffWeakens: switching guard.require_mcp_pins off is a weakening, and a policy with it
// off hashes as it did before the setting existed.
func TestAR_AC_01312_TurningMCPPinsOffWeakens(t *testing.T) {
	off := Defaults()
	if b, _ := json.Marshal(PolicyOf(off)); strings.Contains(string(b), "mcp") {
		t.Fatalf("the setting shows in the policy while off: %s", b)
	}
	on := Defaults()
	on.Guard.RequireMCPPins = true
	if w := Weakenings(PolicyOf(off), PolicyOf(on)); len(w) != 0 {
		t.Fatalf("turning it on weakened: %v", w)
	}
	if w := Weakenings(PolicyOf(on), PolicyOf(off)); len(w) != 1 {
		t.Fatalf("weakenings = %v", w)
	}
}

// TestAR_AC_01320_CheckSettingsArePolicyOnlyWhenAGateRunsACheck: the check settings join the policy only when a gate
// in a profile runs a repository check, and loosening them then is a weakening.
func TestAR_AC_01320_CheckSettingsArePolicyOnlyWhenAGateRunsACheck(t *testing.T) {
	plain := Defaults()
	if PolicyOf(plain).Checks != nil {
		t.Fatal("the check settings are in the policy with no check gate")
	}
	strict := Defaults()
	strict.Gates = append(strict.Gates, Gate{ID: "hygiene", Run: "builtin:text"})
	strict.GateProfiles.Merge = append(strict.GateProfiles.Merge, "hygiene")
	if PolicyOf(strict).Checks == nil {
		t.Fatal("the check settings are missing from the policy")
	}
	loose := strict
	loose.Checks.Files.MaxKB = 0
	loose.Checks.Text.Rules = []string{"bom"}
	loose.Checks.Ignore = append(append([]string{}, strict.Checks.Ignore...), "src/**")
	loose.Checks.Files.Forbidden = strict.Checks.Files.Forbidden[1:]
	loose.Checks.Exceptions = []CheckException{{Check: "builtin:text", Paths: []string{"gen/**"}, Until: "2027-01-31", Reason: "generated"}}
	w := Weakenings(PolicyOf(strict), PolicyOf(loose))
	if got := strings.Join(w, "\n"); !strings.Contains(got, "checks.files.max_kb limit is removed") ||
		!strings.Contains(got, "checks.text.rules no longer contains") || !strings.Contains(got, "checks.ignore now contains src/**") ||
		!strings.Contains(got, "checks.files.forbidden no longer contains") || !strings.Contains(got, "checks.exceptions now contains") {
		t.Fatalf("weakenings = %v", w)
	}
	if w := Weakenings(PolicyOf(loose), PolicyOf(strict)); len(w) != 0 {
		t.Fatalf("tightening weakened: %v", w)
	}
}

// TestAR_AC_01326_CommitRulesArePolicy: the commit rules join the policy once one is set; loosening them is a
// weakening and a policy without them keeps its hash.
func TestAR_AC_01326_CommitRulesArePolicy(t *testing.T) {
	if b, _ := json.Marshal(PolicyOf(Defaults())); strings.Contains(string(b), "commits") {
		t.Fatalf("unset commit rules show in the policy: %s", b)
	}
	strict := Defaults()
	strict.Git.Commit.Identity = Identity{Allowed: []string{"*@team.example"}, Committer: true}
	strict.Git.Commit.Atomic.MaxFiles, strict.Git.Commit.Atomic.MatchTypes = 20, true
	strict.Git.Commit.Signing = "ssh"
	loose := strict
	loose.Git.Commit.Identity = Identity{Allowed: []string{"*@team.example", "*@other.example"}}
	loose.Git.Commit.Atomic = Atomic{MaxFiles: 0, Ignore: append([]string{"src/**"}, strict.Git.Commit.Atomic.Ignore...)}
	loose.Git.Commit.Signing = "any"
	w := strings.Join(Weakenings(PolicyOf(strict), PolicyOf(loose)), "\n")
	for _, want := range []string{"identity.allowed now contains *@other.example", "identity.committer is switched off",
		"signing changes from ssh to any", "max_files limit is removed", "atomic.ignore now contains src/**", "match_types is switched off"} {
		if !strings.Contains(w, want) {
			t.Errorf("missing %q in:\n%s", want, w)
		}
	}
	if w := Weakenings(PolicyOf(loose), PolicyOf(strict)); len(w) != 0 {
		t.Fatalf("tightening weakened: %v", w)
	}
	none := Defaults()
	if w := Weakenings(PolicyOf(strict), PolicyOf(none)); !strings.Contains(strings.Join(w, "\n"), "emptied") {
		t.Fatalf("dropping every rule: %v", w)
	}
}

// TestAR_AC_01330_DocsRulesArePolicyWithADocsGate: the documentation rules join the policy when a profile gate runs
// builtin:docs, and dropping one is a weakening.
func TestAR_AC_01330_DocsRulesArePolicyWithADocsGate(t *testing.T) {
	c := Defaults()
	if PolicyOf(c).Docs != nil {
		t.Fatal("docs rules in the policy with no docs gate")
	}
	c.Gates = append(c.Gates, Gate{ID: "docs", Run: "builtin:docs"})
	c.GateProfiles.Merge = append(c.GateProfiles.Merge, "docs")
	c.Docs.Coupling = []Coupling{{When: []string{"src/**"}, Need: []string{"docs/**"}}}
	c.Docs.Changelog.Types = []string{"feat"}
	loose := c
	loose.Docs.Coupling, loose.Docs.Changelog.Types, loose.Docs.Required = nil, nil, nil
	w := strings.Join(Weakenings(PolicyOf(c), PolicyOf(loose)), "\n")
	for _, want := range []string{"docs.required no longer contains README.md", "docs.coupling no longer contains src/** → docs/**", "docs.changelog no longer contains CHANGELOG.md: feat"} {
		if !strings.Contains(w, want) {
			t.Errorf("missing %q in\n%s", want, w)
		}
	}
}

// TestAR_AC_01334_GatePathsAndPreCommitChecksArePolicy: limiting a gate to paths, or dropping one of its globs, and
// taking a check out of checks.pre_commit are weakenings; widening them is not.
func TestAR_AC_01334_GatePathsAndPreCommitChecksArePolicy(t *testing.T) {
	strict := Defaults()
	strict.Gates = append(strict.Gates, Gate{ID: "unit", Run: "go test ./..."})
	strict.GateProfiles.Task = append(strict.GateProfiles.Task, "unit")
	strict.Checks.PreCommit = []string{"secrets", "builtin:conflicts"}
	scoped := strict
	scoped.Gates = []Gate{{ID: "unit", Run: "go test ./...", Paths: []string{"src/**", "go.mod"}}}
	scoped.Checks.PreCommit = []string{"builtin:secrets"}
	got := strings.Join(Weakenings(PolicyOf(strict), PolicyOf(scoped)), "\n")
	if !strings.Contains(got, "gate unit now runs only when its paths change") || !strings.Contains(got, "checks.pre_commit no longer contains builtin:conflicts") {
		t.Fatalf("weakenings = %s", got)
	}
	narrower := scoped
	narrower.Gates = []Gate{{ID: "unit", Run: "go test ./...", Paths: []string{"src/**"}}}
	if got := strings.Join(Weakenings(PolicyOf(scoped), PolicyOf(narrower)), "\n"); !strings.Contains(got, "gate unit paths no longer contains go.mod") {
		t.Fatalf("a dropped glob: %s", got)
	}
	if w := Weakenings(PolicyOf(narrower), PolicyOf(strict)); len(w) != 0 {
		t.Fatalf("widening weakened: %v", w)
	}
	if b, _ := json.Marshal(PolicyOf(Defaults())); strings.Contains(string(b), `"paths"`) || strings.Contains(string(b), "pre_commit") {
		t.Fatalf("a policy without paths changed shape: %s", b)
	}
}

// TestAR_AC_01343_AdvisoryDatabasesArePolicy: the default policy keeps its shape (no advisory database, no VEX), and
// dropping an advisory database or adding a VEX statement is a weakening, while adding a database is not.
func TestAR_AC_01343_AdvisoryDatabasesArePolicy(t *testing.T) {
	if b, _ := json.Marshal(PolicyOf(Defaults())); strings.Contains(string(b), "advisories") || strings.Contains(string(b), "vex") {
		t.Fatalf("the default policy changed shape: %s", b)
	}
	with := Defaults()
	with.Deps.Advisories = []string{"osv/npm.zip", "osv/go"}
	less := with
	less.Deps.Advisories = []string{"osv/go"}
	less.Deps.VEX = []VEX{{ID: "GHSA-1", Status: "not_affected", Reason: "never called"}}
	got := strings.Join(Weakenings(PolicyOf(with), PolicyOf(less)), "\n")
	if !strings.Contains(got, "deps.advisories") || !strings.Contains(got, "osv/npm.zip") || !strings.Contains(got, "deps.vex now contains GHSA-1") {
		t.Fatalf("weakenings = %s", got)
	}
	if w := Weakenings(PolicyOf(Defaults()), PolicyOf(with)); len(w) != 0 {
		t.Fatalf("adding a database weakened: %v", w)
	}
	bad := Defaults()
	bad.Deps.VEX = []VEX{{ID: "GHSA-1", Status: "ignored", Reason: "x"}}
	if err := bad.Validate(); err == nil {
		t.Fatal("a VEX status that is not allowed")
	}
	bad = Defaults()
	bad.Deps.Advisories = []string{" "}
	if err := bad.Validate(); err == nil {
		t.Fatal("an empty advisory database entry")
	}
}

// TestAR_AC_01355_GateInputsArePolicy: giving a gate inputs, or fewer inputs, lets it reuse a result more often and
// is a weakening; an empty glob and inputs on an isolated gate are refused.
func TestAR_AC_01355_GateInputsArePolicy(t *testing.T) {
	base := Defaults()
	base.Gates = []Gate{{ID: "unit", Run: "go test ./..."}}
	base.GateProfiles.Task = []string{"unit"}
	if b, _ := json.Marshal(PolicyOf(base)); strings.Contains(string(b), "inputs") {
		t.Fatalf("the policy changed shape: %s", b)
	}
	with := base
	with.Gates = []Gate{{ID: "unit", Run: "go test ./...", Inputs: []string{"**/*.go", "go.sum"}}}
	if got := strings.Join(Weakenings(PolicyOf(base), PolicyOf(with)), "\n"); !strings.Contains(got, "gate unit now reuses a passing result") {
		t.Fatalf("adding inputs: %s", got)
	}
	fewer := base
	fewer.Gates = []Gate{{ID: "unit", Run: "go test ./...", Inputs: []string{"**/*.go"}}}
	if got := strings.Join(Weakenings(PolicyOf(with), PolicyOf(fewer)), "\n"); !strings.Contains(got, "go.sum") {
		t.Fatalf("fewer inputs: %s", got)
	}
	if w := Weakenings(PolicyOf(with), PolicyOf(base)); len(w) != 0 {
		t.Fatalf("dropping inputs weakened: %v", w)
	}
	for _, g := range []Gate{{ID: "unit", Run: "x", Inputs: []string{" "}}, {ID: "unit", Run: "x", Inputs: []string{"a"}, Isolated: true}} {
		bad := base
		bad.Gates = []Gate{g}
		if err := bad.Validate(); err == nil {
			t.Fatalf("accepted %+v", g)
		}
	}
}

// TestGateEnvironmentIsolationAndCoverageSourceArePolicy: a profiled gate's environment, its isolation and where it
// reads coverage decide its result, so changing them weakens the policy; a gate without environment variables hashes
// as it did before they were part of the policy, and isolating a gate tightens it.
func TestGateEnvironmentIsolationAndCoverageSourceArePolicy(t *testing.T) {
	base := Defaults()
	base.Gates = []Gate{{ID: "unit", Run: "go test ./...", Parser: "gotest", Env: map[string]string{}, Isolated: true,
		Coverage: Coverage{Format: "gocover", Report: "coverage.out", Min: 80}}}
	base.GateProfiles = GateProfiles{Task: []string{"unit"}}
	approved := PolicyOf(base)
	before := base
	before.Gates = []Gate{base.Gates[0]}
	before.Gates[0].Env, before.Gates[0].Isolated = nil, false
	b, _ := json.Marshal(PolicyOf(before).Gates["unit"])
	if !strings.Contains(string(b), `"env":null`) || strings.Contains(string(b), `"isolated":true`) {
		t.Fatalf("a gate without environment variables or isolation hashes as before: %s", b)
	}
	if w := Weakenings(PolicyOf(before), approved); len(w) != 0 {
		t.Fatalf("isolating a gate tightens: %v", w)
	}
	for _, tc := range []struct {
		name string
		edit func(g *Gate)
		want string
	}{
		{"a variable is added", func(g *Gate) { g.Env = map[string]string{"PATH": "/tmp/fake"} }, "gate unit runs with another PATH"},
		{"isolation is switched off", func(g *Gate) { g.Isolated = false }, "gate unit isolated is switched off"},
		{"coverage comes from another file", func(g *Gate) { g.Coverage.Report = "fake/coverage.out" }, `gate unit reads coverage from elsewhere (gocover "fake/coverage.out")`},
		{"coverage is read in another format", func(g *Gate) { g.Coverage.Format = "lcov" }, "gate unit reads coverage from elsewhere"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			c.Gates = []Gate{base.Gates[0]}
			tc.edit(&c.Gates[0])
			if w := strings.Join(Weakenings(approved, PolicyOf(c)), "; "); !strings.Contains(w, tc.want) {
				t.Fatalf("want %q in %q", tc.want, w)
			}
		})
	}
	withEnv := base
	withEnv.Gates = []Gate{base.Gates[0]}
	withEnv.Gates[0].Env = map[string]string{"GOFLAGS": "-race"}
	if w := strings.Join(Weakenings(PolicyOf(withEnv), approved), "; "); !strings.Contains(w, "gate unit runs with another GOFLAGS") {
		t.Fatalf("removing a variable weakens: %q", w)
	}
}

// TestPullRequestModeIsAWeakerApproval: with git.merge.mode: pr a merge on GitHub decides instead of a human at the
// terminal, so switching to it weakens the policy and switching back tightens it; a local policy hashes as before.
func TestPullRequestModeIsAWeakerApproval(t *testing.T) {
	local := Defaults()
	pr := Defaults()
	pr.Git.Merge.Mode = "pr"
	if b, _ := json.Marshal(PolicyOf(local)); strings.Contains(string(b), "merge_mode") {
		t.Fatalf("a local policy carries the merge mode: %s", b)
	}
	if w := strings.Join(Weakenings(PolicyOf(local), PolicyOf(pr)), "; "); !strings.Contains(w, "git.merge.mode changes from local to pr") {
		t.Fatalf("switching to pull requests: %q", w)
	}
	if w := Weakenings(PolicyOf(pr), PolicyOf(local)); len(w) != 0 {
		t.Fatalf("switching back to local merges tightens: %v", w)
	}
}

// TestTheReleaseProfileIsPolicy: the release gates decide whether 'release tag' may tag a commit, so taking a gate
// out of gate_profiles.release, or changing its command, weakens the policy; without release gates the policy hashes
// as it did before they were part of it.
func TestTheReleaseProfileIsPolicy(t *testing.T) {
	base := Defaults()
	base.Gates = []Gate{{ID: "unit", Run: "go test ./..."}, {ID: "e2e", Run: "make e2e"}}
	base.GateProfiles = GateProfiles{Task: []string{"unit"}}
	if b, _ := json.Marshal(PolicyOf(base)); strings.Contains(string(b), "release") {
		t.Fatalf("the policy changed shape without release gates: %s", b)
	}
	with := base
	with.GateProfiles = GateProfiles{Task: []string{"unit"}, Release: []string{"e2e"}}
	if w := Weakenings(PolicyOf(base), PolicyOf(with)); len(w) != 0 {
		t.Fatalf("adding a release gate weakened: %v", w)
	}
	if got := strings.Join(Weakenings(PolicyOf(with), PolicyOf(base)), "\n"); !strings.Contains(got, "gate_profiles.release no longer contains e2e") {
		t.Fatalf("removing the release gate: %q", got)
	}
	changed := with
	changed.Gates = []Gate{{ID: "unit", Run: "go test ./..."}, {ID: "e2e", Run: "true"}}
	if got := strings.Join(Weakenings(PolicyOf(with), PolicyOf(changed)), "\n"); !strings.Contains(got, "gate e2e runs differently") {
		t.Fatalf("changing the release gate's command: %q", got)
	}
}
