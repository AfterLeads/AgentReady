package cli_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/afterleads/agentready/assets"
	"github.com/afterleads/agentready/internal/adapter"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/testkit"
)

// kitCopy returns an editable copy of the kit built into the engine.
func kitCopy(t *testing.T) fstest.MapFS {
	t.Helper()
	m := fstest.MapFS{}
	err := fs.WalkDir(assets.Kit, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(assets.Kit, p)
		m[p] = &fstest.MapFile{Data: b}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// edit replaces old with new in one kit file; the old text must be there.
func edit(t *testing.T, m fstest.MapFS, file, old, new string) {
	t.Helper()
	s := string(m[file].Data)
	if !strings.Contains(s, old) {
		t.Fatalf("%s does not contain %q", file, old)
	}
	m[file] = &fstest.MapFile{Data: []byte(strings.Replace(s, old, new, 1))}
}

// rules lints a kit and returns the rule identifiers it reports, each once.
func rules(m fs.FS) map[string]bool {
	out := map[string]bool{}
	for _, p := range adapter.Lint(m, engine.CommandTree()) {
		out[p.Rule] = true
	}
	return out
}

// mustBreak checks that a change to a clean kit makes lint report the rule.
func mustBreak(t *testing.T, rule string, change func(m fstest.MapFS)) {
	t.Helper()
	m := kitCopy(t)
	change(m)
	if got := rules(m); !got[rule] {
		t.Fatalf("lint did not report %s; it reported %v", rule, got)
	}
}

const (
	ctxSkill    = "skills/agentready-context/SKILL.md"
	planSkill   = "skills/agentready-plan/SKILL.md"
	startSkill  = "skills/agentready-start/SKILL.md"
	resumeSkill = "skills/agentready-resume/SKILL.md"
)

func TestEmbeddedKitIsClean(t *testing.T) {
	if ps := adapter.Lint(assets.Kit, engine.CommandTree()); len(ps) > 0 {
		t.Fatalf("the embedded kit has problems: %+v", ps)
	}
}

func TestAR_AC_11011_ExactlyTheFiveCanonicalSkills(t *testing.T) {
	k, ps := adapter.Load(assets.Kit)
	if len(ps) > 0 {
		t.Fatal(ps)
	}
	var names []string
	for _, s := range k.Skills {
		names = append(names, s.Name)
	}
	if strings.Join(names, " ") != strings.Join(adapter.SkillNames, " ") {
		t.Fatalf("skills %v, want %v", names, adapter.SkillNames)
	}
	mustBreak(t, "KIT-SET", func(m fstest.MapFS) {
		m["skills/agentready-extra/SKILL.md"] = &fstest.MapFile{Data: m[ctxSkill].Data}
	})
	mustBreak(t, "KIT-SET", func(m fstest.MapFS) { delete(m, resumeSkill) })
}

func TestAR_AC_11021_ContextSkillIsReadOnly(t *testing.T) {
	mustBreak(t, "KIT-CONTEXT-READONLY", func(m fstest.MapFS) {
		edit(t, m, ctxSkill, "4. Tell the user", "4. Run `agentready task start` for the next task.\n5. Tell the user")
	})
	mustBreak(t, "KIT-CONTEXT-READONLY", func(m fstest.MapFS) {
		edit(t, m, ctxSkill, "allowed-tools: Read ", "allowed-tools: Read Edit ")
	})
	mustBreak(t, "KIT-CONTEXT-READONLY", func(m fstest.MapFS) {
		edit(t, m, ctxSkill, "## Where things are", "Then implement the next feature.\n\n## Where things are")
	})
	mustBreak(t, "KIT-CONTEXT-READONLY", func(m fstest.MapFS) { edit(t, m, ctxSkill, "## Prohibitions", "## Notes") })
}

func TestAR_AC_11041_LintEnforcesLimitsAndReferences(t *testing.T) {
	mustBreak(t, "KIT-NAME", func(m fstest.MapFS) {
		edit(t, m, ctxSkill, "name: agentready-context", "name: "+strings.Repeat("a", 65))
	})
	mustBreak(t, "KIT-NAME", func(m fstest.MapFS) {
		edit(t, m, ctxSkill, "name: agentready-context", "name: Agentready--Context")
	})
	mustBreak(t, "KIT-DESCRIPTION", func(m fstest.MapFS) {
		edit(t, m, ctxSkill, "description: Understand", "description: "+strings.Repeat("x", 1025)+" Understand")
	})
	mustBreak(t, "KIT-BODY", func(m fstest.MapFS) {
		edit(t, m, ctxSkill, "## Prohibitions", strings.Repeat("filler line\n", 500)+"## Prohibitions")
	})
	mustBreak(t, "KIT-REFERENCE", func(m fstest.MapFS) { delete(m, "skills/agentready-plan/references/stages.md") })
	mustBreak(t, "KIT-REFERENCE", func(m fstest.MapFS) {
		m["skills/agentready-plan/references/unused.md"] = &fstest.MapFile{Data: []byte("# Unused\n")}
	})
	mustBreak(t, "KIT-COMMAND", func(m fstest.MapFS) {
		edit(t, m, ctxSkill, "4. Tell the user", "4. Run `agentready teleport`.\n5. Tell the user")
	})
	mustBreak(t, "KIT-PREFLIGHT", func(m fstest.MapFS) { edit(t, m, resumeSkill, "`agentready version`", "the version") })
}

func TestAR_AC_11151_StartSkillStatesDelegationAndParallelWork(t *testing.T) {
	mustBreak(t, "KIT-START-RULES", func(m fstest.MapFS) { edit(t, m, startSkill, "Never delegated", "Kept") })
	mustBreak(t, "KIT-START-RULES", func(m fstest.MapFS) { edit(t, m, startSkill, "May be delegated", "Shared") })
	mustBreak(t, "KIT-START-RULES", func(m fstest.MapFS) {
		edit(t, m, startSkill, "agentready next --parallel", "agentready next")
	})
}

func TestAR_AC_11181_PlanSkillHasTheNineStagesAndItsRules(t *testing.T) {
	mustBreak(t, "KIT-PLAN-STAGES", func(m fstest.MapFS) {
		edit(t, m, planSkill, "**Research.**", "**Look around.**")
	})
	mustBreak(t, "KIT-PLAN-STAGES", func(m fstest.MapFS) {
		s := string(m[planSkill].Data)
		s = strings.Replace(s, "**Clarify.**", "@@", 1)
		s = strings.Replace(s, "**Research.**", "**Clarify.**", 1)
		m[planSkill] = &fstest.MapFile{Data: []byte(strings.Replace(s, "@@", "**Research.**", 1))}
	})
	mustBreak(t, "KIT-PLAN-RULES", func(m fstest.MapFS) {
		edit(t, m, planSkill, "- Ask in batches of at most five questions", "- Ask as many questions as you like")
	})
	mustBreak(t, "KIT-PLAN-RULES", func(m fstest.MapFS) { edit(t, m, planSkill, "- Never implement", "- Feel free to implement") })
}

func TestAR_AC_11191_StartSkillLoopOrderAndHumanGates(t *testing.T) {
	mustBreak(t, "KIT-START-RULES", func(m fstest.MapFS) { edit(t, m, startSkill, "Stop at every human gate", "Carry on") })
	mustBreak(t, "KIT-START-LOOP", func(m fstest.MapFS) {
		s := string(m[startSkill].Data)
		s = strings.Replace(s, "`agentready task done", "@@", 1)
		s = strings.Replace(s, "`agentready step done", "`agentready task done", 1)
		m[startSkill] = &fstest.MapFile{Data: []byte(strings.Replace(s, "@@", "`agentready step done", 1))}
	})
}

func TestAR_AC_11201_ResumeStartsWithRecoveryAndReconciles(t *testing.T) {
	mustBreak(t, "KIT-RESUME-RULES", func(m fstest.MapFS) { edit(t, m, resumeSkill, "No new work before", "Some work before") })
	mustBreak(t, "KIT-RESUME-ORDER", func(m fstest.MapFS) {
		s := string(m[resumeSkill].Data)
		i := strings.Index(s, "`agentready resume`")
		j := strings.Index(s, "Reconcile")
		if i < 0 || j < 0 {
			t.Fatal("the resume skill has no recovery report or reconciliation")
		}
		m[resumeSkill] = &fstest.MapFile{Data: []byte(strings.ReplaceAll(s, "`agentready resume`", "the report"))}
	})
}

func TestAR_AC_00162_SkillAndRootFileLengths(t *testing.T) {
	k, _ := adapter.Load(assets.Kit)
	for _, s := range k.Skills {
		b, _ := fs.ReadFile(assets.Kit, "skills/"+s.Dir+"/SKILL.md")
		if n := strings.Count(string(b), "\n"); n > 500 {
			t.Errorf("%s has %d lines", s.Name, n)
		}
	}
	if n := strings.Count(string(engine.RootFile()), "\n"); n > 60 {
		t.Errorf("the root file has %d lines", n)
	}
}

func TestAR_AC_01032_RootFileListsSkillsAndReadingOrder(t *testing.T) {
	p := newProject(t, true)
	root := vaultFile(t, p.dir, "AGENTREADY.md")
	for _, n := range adapter.SkillNames {
		if !strings.Contains(root, "`"+n+"`") {
			t.Errorf("the root file does not list %s", n)
		}
	}
	for _, w := range []string{"## Reading order", "Implementer:", "Reviewer:", "Anyone new:"} {
		if !strings.Contains(root, w) {
			t.Errorf("the root file lacks %q", w)
		}
	}
	if root != string(engine.RootFile()) {
		t.Fatal("the vault's root file differs from the generator's")
	}
	p.r.Must(t, "init")
	if vaultFile(t, p.dir, "AGENTREADY.md") != root {
		t.Fatal("regenerating the root file is not byte-identical")
	}
}

func TestAR_AC_11031_SkillIndexNamesEveryCanonicalPath(t *testing.T) {
	p := newProject(t, true)
	index := vaultFile(t, p.dir, "kit/"+adapter.IndexPath)
	golden(t, "kit-index.golden.md", index)
	for _, pl := range adapter.Places {
		if !strings.Contains(index, "`"+pl[1]+"`") {
			t.Errorf("the index does not name %s", pl[1])
		}
	}
	for _, n := range adapter.SkillNames {
		if !strings.Contains(index, "kit/skills/"+n+"/SKILL.md") {
			t.Errorf("the index does not give the path of %s", n)
		}
	}
}

func TestAR_AC_11171_KitExportEqualsTheEmbeddedKit(t *testing.T) {
	p := newProject(t, true)
	want, err := adapter.Files(assets.Kit, engine.CommandTree(), ".agentready")
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range adapter.SortedPaths(want) {
		if got := vaultFile(t, p.dir, "kit/"+rel); got != string(want[rel]) {
			t.Fatalf("kit/%s differs from the embedded kit", rel)
		}
	}
	p.r.Must(t, "kit", "export", "--check")
	p.r.Must(t, "kit", "lint")

	writeVault(t, p.dir, "kit/"+startSkill, "changed by hand\n")
	writeVault(t, p.dir, "kit/skills/agentready-old/SKILL.md", "an old skill\n")
	writeVault(t, p.dir, "kit/overrides/local.md", "the team's own notes\n")
	if code, _ := errOf(t, p.r.Run("kit", "export", "--check", "--json")); code != "AR-E1101" {
		t.Fatalf("export --check reports the drift: %s", code)
	}
	if code, _ := errOf(t, p.r.Run("kit", "lint", "--json")); code != "AR-E1102" {
		t.Fatalf("lint reports the broken copy: %s", code)
	}
	if doc := p.r.Run("doctor").Stdout; !strings.Contains(doc, "agentready kit export") {
		t.Fatalf("doctor suggests the export:\n%s", doc)
	}
	d := data(t, p.r.Must(t, "kit", "export", "--json"))
	if len(d["removed"].([]any)) != 1 {
		t.Fatalf("the old skill is removed: %v", d)
	}
	if got := vaultFile(t, p.dir, "kit/"+startSkill); got != string(want[startSkill]) {
		t.Fatal("the export restores the start skill")
	}
	if vaultFile(t, p.dir, "kit/overrides/local.md") != "the team's own notes\n" {
		t.Fatal("kit/overrides is never touched")
	}
	if _, err := os.Stat(filepath.Join(p.dir, ".agentready", "kit", "skills", "agentready-old")); err == nil {
		if _, err := os.Stat(filepath.Join(p.dir, ".agentready", "kit", "skills", "agentready-old", "SKILL.md")); err == nil {
			t.Fatal("the old skill file is gone")
		}
	}
	p.r.Must(t, "kit", "export", "--check")
	testkit.Git(t, p.dir, "diff", "--quiet", "HEAD", "--", ".agentready/kit")
}

// kit lint --embedded checks the engine's own kit, so it needs no project or vault.
func TestKitLintEmbeddedRunsOutsideAProject(t *testing.T) {
	r := &testkit.Runner{Dir: t.TempDir()}
	if res := r.Run("kit", "lint", "--embedded"); res.Code != 0 || !strings.Contains(res.Stdout, "The embedded kit is clean") {
		t.Fatalf("%d\n%s\n%s", res.Code, res.Stdout, res.Stderr)
	}
}
