package lazy

import (
	"strings"
	"testing"
)

func TestClassifyTiers(t *testing.T) {
	r := Rules{SecurityGlobs: []string{"**/auth/**"}}
	cases := []struct {
		name string
		c    Change
		want Tier
	}{
		{"docs and tests only", Change{Files: []File{{Path: "README.md", Status: 'M'}, {Path: "internal/x/x_test.go", Status: 'A'}}}, T0},
		{"product code", Change{Files: []File{{Path: "internal/x/x.go", Status: 'A', Added: 40}}}, T1},
		{"security path", Change{Files: []File{{Path: "internal/auth/login.go", Status: 'M'}}}, T2},
		{"dependency", Change{Files: []File{{Path: "main.go", Status: 'M'}}, DepsChanged: true}, T2},
		{"migration", Change{Files: []File{{Path: "db/migrations/0002_users.sql", Status: 'A'}}}, T2},
		{"medium risk", Change{Files: []File{{Path: "a.go", Status: 'M'}}, Risk: "medium"}, T2},
		{"large", Change{Files: []File{{Path: "a.go", Status: 'A', Added: 2000}}}, T2},
		{"workflow", Change{Files: []File{{Path: ".github/workflows/ci.yml", Status: 'M'}}}, T3},
		{"agent instructions", Change{Files: []File{{Path: "CLAUDE.md", Status: 'M'}}}, T3},
		{"delete pre-existing", Change{Files: []File{{Path: "old.go", Status: 'D', Existed: true}}}, T3},
		{"delete own new file", Change{Files: []File{{Path: "tmp.go", Status: 'D'}}}, T1},
		{"high risk", Change{Files: []File{{Path: "a.go", Status: 'M'}}, Risk: "high"}, T3},
		// Settings that make an agent tool start a program, and the instructions of every tool AgentReady supports.
		{"MCP servers", Change{Files: []File{{Path: ".mcp.json", Status: 'A'}}}, T3},
		{"VS Code MCP servers", Change{Files: []File{{Path: ".vscode/mcp.json", Status: 'A'}}}, T3},
		{"OpenCode settings", Change{Files: []File{{Path: "opencode.jsonc", Status: 'A'}}}, T3},
		{"Gemini instructions", Change{Files: []File{{Path: "GEMINI.md", Status: 'M'}}}, T3},
		{"Gemini settings", Change{Files: []File{{Path: ".gemini/settings.json", Status: 'M'}}}, T3},
		{"Copilot instructions", Change{Files: []File{{Path: ".github/copilot-instructions.md", Status: 'A'}}}, T3},
		{"Copilot hooks", Change{Files: []File{{Path: ".github/hooks/x.json", Status: 'A'}}}, T3},
		{"Cline rules", Change{Files: []File{{Path: ".clinerules/x.md", Status: 'A'}}}, T3},
		{"Windsurf rules", Change{Files: []File{{Path: ".windsurf/rules/x.md", Status: 'A'}}}, T3},
		{"Roo settings", Change{Files: []File{{Path: ".roo/mcp.json", Status: 'A'}}}, T3},
		{"Cursor rules file", Change{Files: []File{{Path: ".cursorrules", Status: 'A'}}}, T3},
		{"shared skills", Change{Files: []File{{Path: ".agents/skills/x/SKILL.md", Status: 'A'}}}, T3},
		{"Claude local instructions", Change{Files: []File{{Path: "CLAUDE.local.md", Status: 'A'}}}, T3},
		// A file system that ignores case reads these as the agent's instructions and settings.
		{"instructions in other case", Change{Files: []File{{Path: "claude.md", Status: 'A'}}}, T3},
		{"settings in other case", Change{Files: []File{{Path: ".Claude/settings.json", Status: 'A'}}}, T3},
		{"workflow in other case", Change{Files: []File{{Path: ".GitHub/Workflows/ci.yml", Status: 'A'}}}, T3},
		{"security path in other case", Change{Files: []File{{Path: "internal/Auth/login.go", Status: 'M'}}}, T2},
		// A build script runs code, though its name ends in .txt.
		{"CMake build", Change{Files: []File{{Path: "CMakeLists.txt", Status: 'M'}}}, T2},
		{"nested CMake build", Change{Files: []File{{Path: "src/CMakeLists.txt", Status: 'M'}}}, T2},
	}
	for _, c := range cases {
		got, why := Classify(c.c, r)
		if got != c.want {
			t.Errorf("%s: got %s, want %s (%v)", c.name, got, c.want, why)
		}
		if got > T0 && len(why) == 0 {
			t.Errorf("%s: a tier above T0 must say why", c.name)
		}
	}
}

const baseGo = `package x

import "testing"

func TestAR_AC_0001_Shortens(t *testing.T) {
	if got := Shorten("https://a.b"); len(got) != 7 {
		t.Fatalf("got %q", got)
	}
}

func TestAR_AC_0002_RejectsLong(t *testing.T) {
	if _, err := Check(long); err == nil {
		t.Error("want an error")
	}
	if err := Check2(long); err == nil {
		t.Error("want an error")
	}
}
`

func TestCheckTestsCatchesTheUsualCheats(t *testing.T) {
	cheats := map[string]string{
		"delete a test":     strings.Replace(baseGo, "func TestAR_AC_0002_RejectsLong", "func helper", 1),
		"skip a test":       strings.Replace(baseGo, "if _, err := Check(long)", "t.Skip(\"flaky\")\n\n\tif _, err := Check(long)", 1),
		"drop an assertion": strings.Replace(baseGo, "if err := Check2(long); err == nil {\n\t\tt.Error(\"want an error\")\n\t}\n", "", 1),
	}
	for name, head := range cheats {
		r := CheckTests([]TestFile{{Path: "x/x_test.go", Base: baseGo, Head: head}})
		if r.Clean() {
			t.Errorf("%s: not detected", name)
		}
	}
	if r := CheckTests([]TestFile{{Path: "x/x_test.go", Base: baseGo, Head: ""}}); len(r.DeletedFiles) != 1 || len(r.RemovedTests) != 2 {
		t.Errorf("deleting the file: %+v", r)
	}
}

func TestCheckTestsAllowsHonestChanges(t *testing.T) {
	more := baseGo + "\nfunc TestAR_AC_0003_New(t *testing.T) {\n\tif Shorten(\"\") != \"\" {\n\t\tt.Fatal(\"empty\")\n\t}\n}\n"
	moved := strings.Replace(baseGo, "func TestAR_AC_0002_RejectsLong", "func helper2", 1)
	other := "package x\n\nimport \"testing\"\n\nfunc TestAR_AC_0002_RejectsLong(t *testing.T) {\n\tif _, err := Check(long); err == nil {\n\t\tt.Error(\"want an error\")\n\t}\n\tif err := Check2(long); err == nil {\n\t\tt.Error(\"x\")\n\t}\n}\n"
	cases := map[string][]TestFile{
		"add a test":         {{Path: "x/x_test.go", Base: baseGo, Head: more}},
		"new test file":      {{Path: "y/y_test.go", Head: "package y\nfunc TestA(t *testing.T){ if 1!=1 { t.Fatal() } }\n"}},
		"move to other file": {{Path: "x/x_test.go", Base: baseGo, Head: moved}, {Path: "x/long_test.go", Head: other}},
	}
	for name, files := range cases {
		r := CheckTests(files)
		// Moving a test drops assertions from its old file; that is reported, but no test is removed.
		if len(r.RemovedTests) > 0 || len(r.NewSkips) > 0 || len(r.DeletedFiles) > 0 {
			t.Errorf("%s: false alarm %+v", name, r)
		}
	}
}

func TestCheckTestsOtherLanguages(t *testing.T) {
	py := "def test_a():\n    assert f() == 1\n\ndef test_b():\n    assert g()\n"
	js := "it('shortens a url', () => {\n  expect(s('x')).toBe(1)\n})\ntest('rejects', () => { expect(1).toBe(1) })\n"
	if r := CheckTests([]TestFile{{Path: "t/test_a.py", Base: py, Head: "def test_a():\n    assert f() == 1\n"}}); len(r.RemovedTests) != 1 {
		t.Errorf("python: %+v", r)
	}
	if r := CheckTests([]TestFile{{Path: "a.test.ts", Base: js, Head: strings.Replace(js, "it('shortens", "it.skip('shortens", 1)}}); len(r.NewSkips) != 1 {
		t.Errorf("js skip: %+v", r)
	}
}

func good() Evidence {
	return Evidence{
		Tier: T1, TierReasons: []Reason{{T1, "changes product code a.go"}},
		Reviewers:         []Reviewer{{Session: "AR-SES-0002", Model: "gpt-6", Fresh: true}},
		ImplementerModels: []string{"claude-opus-5-5"},
		CriteriaTotal:     3, CriteriaCovered: 3, SealedTests: 1,
		MutationRan: true, MutationScore: 0.8, DemoSteps: 2, DemoAutomated: 2,
	}
}

func strict() Mandate {
	return Mandate{ID: "AR-MND-0001", RequireSealedTests: true, MinMutationScore: 0.7, RequireAutomatedDemo: true}
}

func TestAssure(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Evidence)
		want Decision
	}{
		{"all evidence holds", func(*Evidence) {}, Auto},
		{"weakened tests wait for a person", func(e *Evidence) { e.Integrity.RemovedTests = []string{"x_test.go: TestA"} }, Human},
		{"sealed test touched", func(e *Evidence) { e.SealedTouched = []string{"acceptance/a_test.go"} }, Stop},
		{"no review", func(e *Evidence) { e.Reviewers = nil }, NotReady},
		{"prerequisite fails", func(e *Evidence) { e.Unmet = []string{"F2 verify failed"} }, NotReady},
		{"same model family", func(e *Evidence) { e.Reviewers[0].Model = "anthropic/claude-sonnet-5" }, Human},
		{"criteria uncovered", func(e *Evidence) { e.CriteriaCovered = 2 }, Human},
		{"weak tests", func(e *Evidence) { e.MutationScore = 0.4 }, Human},
		{"mutation not run", func(e *Evidence) { e.MutationRan = false }, Human},
		{"demo not automated", func(e *Evidence) { e.DemoAutomated = 1 }, Human},
		{"T2 with one reviewer", func(e *Evidence) { e.Tier = T2 }, Human},
		{"T2 with two reviewers", func(e *Evidence) {
			e.Tier, e.TierReasons = T2, []Reason{{T2, "a dependency manifest or lockfile changed"}}
			e.Reviewers = append(e.Reviewers, Reviewer{Session: "AR-SES-0003", Model: "gemini-3", Fresh: true})
		}, Checkpoint},
		{"T3 always human", func(e *Evidence) {
			e.Tier, e.TierReasons = T3, []Reason{{T3, "changes .github/workflows/ci.yml"}}
			e.Reviewers = append(e.Reviewers, Reviewer{Session: "AR-SES-0003", Model: "gemini-3", Fresh: true})
		}, Human},
	}
	for _, c := range cases {
		ev := good()
		ev.Reviewers = append([]Reviewer{}, ev.Reviewers...)
		c.edit(&ev)
		v := Assure(ev, strict())
		if v.Decision != c.want {
			t.Errorf("%s: got %s, want %s (%v)", c.name, v.Decision, c.want, v.Why)
		}
		if v.Decision != Auto && len(v.Why) == 0 {
			t.Errorf("%s: a decision other than auto must say why", c.name)
		}
	}
}

func TestFamily(t *testing.T) {
	for in, want := range map[string]string{"claude-opus-5-5": "claude", "anthropic/claude-sonnet-5": "claude", "gpt-6": "gpt", "GPT-5.6 Sol": "gpt", "gemini-3.8-flash": "gemini", "o3": "o"} {
		if got := Family(in); got != want {
			t.Errorf("Family(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckTestsRenameAndEnvironmentSkip(t *testing.T) {
	renamed := strings.Replace(baseGo, "TestAR_AC_0002_RejectsLong", "TestAR_AC_0002_AR_AC_0009_RejectsLong", 1)
	r := CheckTests([]TestFile{{Path: "x/x_test.go", Base: baseGo, Head: renamed}})
	if !r.Clean() || len(r.Renamed) != 1 {
		t.Errorf("a rename is not a removal: %+v", r)
	}
	env := strings.Replace(baseGo, "if _, err := Check(long)", "if runtime.GOOS == \"windows\" {\n\t\tt.Skip(\"no sh\")\n\t}\n\tif _, err := Check(long)", 1)
	if r := CheckTests([]TestFile{{Path: "x/x_test.go", Base: baseGo, Head: env}}); !r.Clean() {
		t.Errorf("an environment skip is not a tripwire: %+v", r)
	}
}

func TestCheckTestsRenameWithCriterionAndEdit(t *testing.T) {
	head := strings.Replace(baseGo, "func TestAR_AC_0002_RejectsLong(t *testing.T) {", "func TestAR_AC_0002_AR_AC_0010_RejectsLong(t *testing.T) {\n\tt.Parallel()", 1)
	if r := CheckTests([]TestFile{{Path: "x/x_test.go", Base: baseGo, Head: head}}); !r.Clean() {
		t.Errorf("gaining a criterion and a line is a rename: %+v", r)
	}
}

func TestOneModelSetup(t *testing.T) {
	one := Mandate{MinIndependence: IndepSession, MinMutationScore: 0.7}
	ev := good()
	ev.ImplementerModels = []string{"claude-opus-5-5"}
	ev.Reviewers = []Reviewer{{Session: "AR-SES-0002", Model: "claude-opus-5-5", Fresh: true}}
	ev.MutationScore = 0.85
	if v := Assure(ev, one); v.Decision != Human {
		t.Errorf("one same-model reviewer is not enough for T1: %s %v", v.Decision, v.Why)
	}
	ev.Reviewers = append(ev.Reviewers, Reviewer{Session: "AR-SES-0003", Model: "claude-opus-5-5", Fresh: true})
	if v := Assure(ev, one); v.Decision != Auto {
		t.Errorf("two fresh same-model reviewers with strong tests: %s %v", v.Decision, v.Why)
	}
	ev.MutationScore = 0.75 // enough with another family, not with one model
	if v := Assure(ev, one); v.Decision != Human {
		t.Errorf("the planted-fault bar rises to 80%% with one model: %s", v.Decision)
	}
	ev.MutationScore = 0.85
	ev.SealedTests = 0
	if v := Assure(ev, one); v.Decision != Human {
		t.Errorf("sealed tests are required with one model")
	}
	ev.SealedTests = 1
	ev.Reviewers[1].Fresh = false // a reviewer that saw the builder's context counts for nothing
	if v := Assure(ev, one); v.Decision != Human {
		t.Errorf("a reviewer that is not fresh must not count")
	}
	ev.Reviewers[1].Fresh = true
	if v := Assure(ev, Mandate{MinMutationScore: 0.7}); v.Decision != Human {
		t.Errorf("the default mandate still asks for another family")
	}
	ev.Tier, ev.TierReasons = T2, []Reason{{T2, "changes the security path auth/login.go"}}
	ev.Reviewers = append(ev.Reviewers, Reviewer{Session: "AR-SES-0004", Model: "claude-sonnet-5", Fresh: true})
	if v := Assure(ev, one); v.Decision != Checkpoint {
		t.Errorf("T2 with three fresh same-family reviewers is approved and always shown: %s %v", v.Decision, v.Why)
	}
}

func TestIndependenceLevels(t *testing.T) {
	impl := []string{"claude-opus-5-5"}
	cases := map[Independence][]Reviewer{
		IndepNone:    {{Session: "a", Model: "gpt-6"}}, // not fresh: nothing
		IndepSession: {{Session: "a", Model: "claude-opus-5-5", Fresh: true}},
		IndepModel:   {{Session: "a", Model: "claude-sonnet-5", Fresh: true}},
		IndepFamily:  {{Session: "a", Model: "gpt-6", Fresh: true}},
	}
	for want, rs := range cases {
		if got := IndependenceOf(rs, impl); got != want {
			t.Errorf("%v: got %v, want %v", rs, got, want)
		}
	}
}
