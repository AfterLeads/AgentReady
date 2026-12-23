package config

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/core"
	"go.yaml.in/yaml/v4"
)

func TestDefaultsAreValidAndRoundTrip(t *testing.T) {
	d := Defaults()
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	b, err := yaml.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if c.Limits != d.Limits || c.Git.Push != d.Git.Push {
		t.Fatal("round trip changed values")
	}
}

func TestEmptyFileMeansDefaults(t *testing.T) {
	c, err := Parse(nil)
	if err != nil || c.Profile != "guarded" || c.Limits.TaskAttempts != 3 {
		t.Fatalf("%+v %v", c.Limits, err)
	}
}

func TestProfilePresetAndExplicitKeysWin(t *testing.T) {
	c, err := Parse([]byte("profile: sandbox\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Git.Push != "never" || c.Approval.Channels[0] != "auto" {
		t.Fatalf("sandbox preset not applied: %+v", c.Approval)
	}
	c, err = Parse([]byte("profile: sandbox\ngit:\n  push: manual\n"))
	if err != nil || c.Git.Push != "manual" {
		t.Fatalf("explicit key must win over the preset: %q %v", c.Git.Push, err)
	}
	c, _ = Parse([]byte("profile: phase-gated\n"))
	if c.Approval.Granularity != "phase" {
		t.Fatal("phase-gated preset not applied")
	}
}

func code(err error) string {
	if e := core.As(err); e != nil {
		return e.Code
	}
	return ""
}

func TestUnknownKeysAndBadValuesAreRefused(t *testing.T) {
	cases := map[string]string{
		"git:\n  pushh: auto\n":                              "AR-E0202",
		"profile: yolo\n":                                    "AR-E0201",
		"limits:\n  task_attempts: 0\n":                      "AR-E0201",
		"approval:\n  channels: [auto]\n":                    "AR-E0201", // auto only in sandbox
		"git:\n  branch_pattern: \"(\"\n":                    "AR-E0201",
		"gate_profiles:\n  task: [nope]\n":                   "AR-E0201",
		"gates:\n  - {id: Build, run: make}\n":               "AR-E0201",
		"gates:\n  - {id: a, run: x}\n  - {id: a, run: x}\n": "AR-E0201",
		"gates:\n  - {id: a, run: x, parser: xml}\n":         "AR-E0201",
		"schema_version: 2\n":                                "AR-E0201",
		"git: [unclosed\n":                                   "AR-E0201",
		"gates:\n  - {id: a, run: \"builtin:nope\"}\n":       "AR-E0201",
		"evidence:\n  phase: {levels: [smoke]}\n":            "AR-E0201",
		"evidence:\n  phase: {environments: [\"\"]}\n":       "AR-E0201",
	}
	for in, want := range cases {
		_, err := Parse([]byte(in))
		if code(err) != want {
			t.Errorf("%q: got %v, want %s", in, err, want)
		}
	}
}

func TestGetAndKeys(t *testing.T) {
	c := Defaults()
	if v, ok := c.Get("git.push"); !ok || v != "auto" {
		t.Fatalf("git.push = %v", v)
	}
	if _, ok := c.Get("git.nope"); ok {
		t.Fatal("unknown key found")
	}
	keys := strings.Join(Keys(), " ")
	for _, k := range []string{"git.merge.mode", "limits.lease_minutes", "memory.budgets.entry_chars", "triggers"} {
		if !strings.Contains(keys, k) {
			t.Errorf("Keys misses %s", k)
		}
	}
	if g, ok := (Config{Gates: []Gate{{ID: "unit"}}}).Gate("unit"); !ok || g.ID != "unit" {
		t.Fatal("Gate lookup")
	}
}

func TestAR_AC_04201_GatesComeFromTheConfiguration(t *testing.T) {
	c, err := Parse([]byte("gates:\n  - {id: unit, run: \"go test -json ./...\", parser: gotest, timeout_seconds: 300}\n" +
		"  - {id: lint, run: golangci-lint run}\ngate_profiles: {task: [unit, lint]}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if g, ok := c.Gate("unit"); !ok || g.Parser != "gotest" || g.Timeout != 300 {
		t.Fatalf("unit gate: %+v", g)
	}
	if ids, ok := c.ProfileGates("task"); !ok || strings.Join(ids, ",") != "unit,lint" {
		t.Fatalf("task profile: %v", ids)
	}
	for in, why := range map[string]string{
		"gates:\n  - {id: unit, run: x, parser: xunit}\n":              "parser",
		"gates:\n  - {id: unit, parser: gotest}\n":                     "no command",
		"gates:\n  - {id: unit, run: \"  \"}\n":                        "no command",
		"gates:\n  - {id: unit, run: x, coverage: {format: jacoco}}\n": "coverage.format",
	} {
		_, err := Parse([]byte(in))
		if code(err) != "AR-E0201" || !strings.Contains(err.Error(), why) {
			t.Errorf("%q: %v", in, err)
		}
	}
}

// TestAR_AC_10011_EachProfileYieldsItsDocumentedEffectivePolicy checks the profile table as docs/limits.md
// and docs/approval.md publish it: what each profile decides, after the preset and before any explicit key.
func TestAR_AC_10011_EachProfileYieldsItsDocumentedEffectivePolicy(t *testing.T) {
	var got []string
	for _, prof := range Profiles {
		c, err := Parse([]byte("profile: " + prof + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		p := PolicyOf(c)
		got = append(got, prof+": granularity="+p.Approval.Granularity+" channels="+strings.Join(p.Approval.Channels, ",")+
			" phase_gate="+p.Approval.PhaseGate+" push="+c.Git.Push+" scope="+p.Scope.Enforcement+" network="+c.Guard.Network+" triggers="+strings.Join(p.Triggers, ","))
	}
	want := `guarded: granularity=feature channels=tty phase_gate=human push=auto scope=warn network=ask triggers=approval,environment,escalation,integrity,request,stop
phase-gated: granularity=phase channels=tty phase_gate=human push=auto scope=warn network=ask triggers=approval,environment,escalation,integrity,request,stop
sandbox: granularity=feature channels=auto phase_gate=auto push=never scope=warn network=allow triggers=approval,environment,escalation,integrity,request,stop
lazy: granularity=phase channels=mandate,tty phase_gate=human push=auto scope=block network=ask triggers=approval,environment,escalation,integrity,request,stop`
	if strings.Join(got, "\n") != want {
		t.Fatalf("effective policies:\n%s\nwant:\n%s", strings.Join(got, "\n"), want)
	}
	// Moving to a laxer profile is a weakening the human approves; a stricter one is not.
	g, _ := Parse([]byte("profile: guarded\n"))
	s, _ := Parse([]byte("profile: sandbox\n"))
	if w := Weakenings(PolicyOf(g), PolicyOf(s)); len(w) == 0 || !strings.Contains(strings.Join(w, "\n"), "profile") {
		t.Fatalf("guarded to sandbox: %v", w)
	}
	if w := Weakenings(PolicyOf(s), PolicyOf(g)); len(w) != 0 {
		t.Fatalf("sandbox to guarded: %v", w)
	}
	// Dropping a human intervention trigger is a weakening too, and an unknown trigger is refused.
	fewer, err := Parse([]byte("triggers: [approval, request, escalation, integrity, stop]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if w := Weakenings(PolicyOf(g), PolicyOf(fewer)); strings.Join(w, "\n") != "triggers no longer contains environment" {
		t.Fatalf("a dropped trigger: %v", w)
	}
	if _, err := Parse([]byte("triggers: [approval, mood]\n")); code(err) != "AR-E0201" {
		t.Fatalf("an unknown trigger: %v", err)
	}
}

// TestAR_AC_10061_TheProfileTurnsTheNetworkTagIntoAllowOrAsk: guard.network follows the profile unless it is written.
func TestAR_AC_10061_TheProfileTurnsTheNetworkTagIntoAllowOrAsk(t *testing.T) {
	for body, want := range map[string]string{
		"profile: guarded\n":                         "ask",
		"profile: phase-gated\n":                     "ask",
		"profile: sandbox\n":                         "allow",
		"profile: sandbox\nguard:\n  network: ask\n": "ask",
		"guard:\n  network: allow\n":                 "allow",
	} {
		c, err := Parse([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		if c.Guard.Network != want {
			t.Errorf("%q: guard.network %s, want %s", body, c.Guard.Network, want)
		}
	}
	if _, err := Parse([]byte("guard:\n  network: deny\n")); err == nil {
		t.Fatal("guard.network is allow or ask")
	}
}
