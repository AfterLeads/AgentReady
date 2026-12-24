package cli_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// tagFeature adds tags to the feature that newDoneProject plans.
func tagFeature(t *testing.T, tags string) func(dir string) {
	return func(dir string) {
		t.Helper()
		found := 0
		_ = filepath.WalkDir(filepath.Join(dir, ".agentready"), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(p, ".md") {
				return nil
			}
			b, _ := os.ReadFile(p)
			const marker = "\nhuman_test: {none: \"covered by the integration test\"}\n"
			if !strings.Contains(string(b), marker) {
				return nil
			}
			found++
			return os.WriteFile(p, []byte(regexp.MustCompile(`(?m)^tags: .*$`).ReplaceAllString(string(b), "tags: "+tags)), 0o644)
		})
		if found != 1 {
			t.Fatalf("found %d feature files", found)
		}
	}
}

func TestAR_AC_04291_AMigrationFeatureIsNotMergeEligibleWithoutRollbackEvidence(t *testing.T) {
	p := newReviewProject(t, "", tagFeature(t, "[migration]"))
	f7 := prereq(t, p.impl, p.feat, "F7")
	if f7["pass"] != false || !strings.Contains(strings.Join(toStrings(f7["detail"]), " "), "tag migration") ||
		!strings.Contains(f7["command"].(string), "--note \"rollback:") {
		t.Fatalf("F7 without rollback evidence: %v", f7)
	}
	// A note that is not rollback or migration evidence does not count.
	p.impl.Must(t, "evidence", "add", "--task", p.task, "--note", "ran the migration once")
	if prereq(t, p.impl, p.feat, "F7")["pass"] != false {
		t.Fatal("a note without the rollback: prefix satisfied F7")
	}
	p.passReview(t)
	if st := data(t, p.impl.Run("feature", "status", p.feat, "--json")); st["eligible"] != false {
		t.Fatalf("reviewed but without rollback evidence, the feature is eligible: %v", st)
	}
	// Approval is not even asked for while F7 fails, so neither a merge.
	res := p.impl.Run("approval", "request", "--feature", p.feat, "--json")
	if res.Code == 0 || errCodeOf(t, res) != "AR-E0921" || !strings.Contains(res.Stdout, "F7") {
		t.Fatalf("approval request without rollback evidence: %d\n%s", res.Code, res.Stdout)
	}
	if res := p.impl.Run("merge", p.feat); res.Code == 0 {
		t.Fatalf("the merge went ahead without rollback evidence:\n%s", res.Stdout)
	}
	p.impl.Must(t, "evidence", "add", "--task", p.task, "--note", "rollback: revert the merge commit; tried on a copy of main")
	if f7 := prereq(t, p.impl, p.feat, "F7"); f7["pass"] != true {
		t.Fatalf("F7 with rollback evidence: %v", f7)
	}
	approval := data(t, p.impl.Must(t, "approval", "request", "--feature", p.feat, "--json"))["id"].(string)
	if res := p.human().RunHuman("approve", approval); res.Code != 0 {
		t.Fatalf("approve: %d %s", res.Code, res.Stderr)
	}
	if st := data(t, p.impl.Run("feature", "status", p.feat, "--json")); st["eligible"] != true {
		t.Fatalf("with rollback evidence the feature is not eligible: %v", st["prerequisites"])
	}
}

func TestAR_AC_04271_AnIsolatedGateRunsOnAPristineCheckoutOfTheHead(t *testing.T) {
	r, dir := verifyProject(t)
	setTop(t, dir, "gates", `gates:
    - {id: pristine, run: 'test ! -e stray.txt && test -f reports/pass.json && test "$(cat reports/pass.json | head -c 1)" = "{"', isolated: true}
    - {id: plain, run: 'test ! -e stray.txt'}`)
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [pristine, plain]")
	// An untracked file and a changed tracked file in the main working tree.
	testkit.WriteFile(t, dir, "stray.txt", "x\n")
	testkit.WriteFile(t, dir, "reports/pass.json", "changed, not JSON\n")
	res := r.Run("verify", "--json")
	results, isolated := map[string]string{}, map[string]bool{}
	for _, g := range data(t, res)["gates"].([]any) {
		m := g.(map[string]any)
		results[m["id"].(string)] = m["result"].(string)
		isolated[m["id"].(string)], _ = m["isolated"].(bool)
	}
	if results["pristine"] != "pass" || !isolated["pristine"] || results["plain"] != "fail" || isolated["plain"] {
		t.Fatalf("results %v isolated %v", results, isolated)
	}
	if list := strings.TrimSpace(testkit.Git(t, dir, "worktree", "list")); strings.Count(list, "\n") != 0 {
		t.Fatalf("the isolated working tree was left behind:\n%s", list)
	}
}

func TestAR_AC_04281_APhaseNeedsEvidenceForEachRequiredLevelAndEnvironment(t *testing.T) {
	m := newMergeProject(t)
	m.impl.Must(t, "merge", m.feat)
	m.r.Must(t, "vault", "export", filepath.Join(t.TempDir(), "vault.bundle"))
	vaultClean(t, m.dir)
	setTop(t, m.dir, "gates", `gates:
    - {id: unit, run: "sh internal/auth/check.sh", parser: tap, tags: [unit], environment: linux}`)
	setTop(t, m.dir, "gate_profiles", "gate_profiles:\n    task: [unit]\n    feature: [unit]\n    phase: [unit]")
	setTop(t, m.dir, "evidence", "evidence:\n    phase: {levels: [e2e], environments: [linux, windows]}")
	m.git(t, "switch", "-q", "main")
	m.impl.Must(t, "verify", "--profile", "phase")
	_, c := dod(t, m.r)
	detail := strings.Join(toStrings(c["P2"]["detail"]), " | ")
	if passes(c["P2"]) || !strings.Contains(detail, "level e2e") || !strings.Contains(detail, "environment windows") ||
		strings.Contains(detail, "environment linux") || !strings.Contains(c["P2"]["command"].(string), "evidence import") {
		t.Fatalf("P2 with a passing phase run only: %v", c["P2"])
	}
	junit := filepath.Join(t.TempDir(), "e2e.xml")
	if err := os.WriteFile(junit, []byte(`<testsuite name="e2e" tests="1" failures="0"><testcase name="TestSignIn" classname="e2e"/></testsuite>`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Evidence for an older commit, or for one environment without the level, keeps the phase red.
	first := m.git(t, "rev-list", "--max-parents=0", "HEAD")
	m.impl.Must(t, "evidence", "import", junit, "--environment", "windows", "--level", "e2e", "--head", first)
	m.impl.Must(t, "evidence", "import", junit, "--environment", "windows")
	_, c = dod(t, m.r)
	if detail := strings.Join(toStrings(c["P2"]["detail"]), " | "); passes(c["P2"]) || !strings.Contains(detail, "level e2e") || strings.Contains(detail, "environment windows") {
		t.Fatalf("P2 with windows evidence but no e2e level at the head: %v", c["P2"])
	}
	if res := m.impl.Run("evidence", "import", junit, "--level", "smoke"); res.Code != 2 {
		t.Fatalf("an unknown level: %d %s", res.Code, res.Stderr)
	}
	// A report in which no test ran, or one read by no parser, shows nothing and is not stored as evidence.
	empty := filepath.Join(t.TempDir(), "empty.xml")
	if err := os.WriteFile(empty, []byte(`<testsuite name="e2e"><testcase name="TestLater"><skipped/></testcase></testsuite>`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{empty}, {junit, "--parser", "none"}} {
		if res := m.impl.Run(append(append([]string{"evidence", "import"}, args...), "--environment", "windows", "--level", "e2e", "--head", "main")...); res.Code == 0 ||
			!strings.Contains(res.Stderr, "AR-E0839") {
			t.Fatalf("%v is refused: %d %s", args, res.Code, res.Stderr)
		}
	}
	if _, c = dod(t, m.r); passes(c["P2"]) {
		t.Fatalf("P2 with an empty report: %v", c["P2"])
	}
	m.impl.Must(t, "evidence", "import", junit, "--environment", "windows", "--level", "e2e", "--head", "main")
	if _, c = dod(t, m.r); !passes(c["P2"]) {
		t.Fatalf("P2 with every level and environment: %v", c["P2"])
	}
}

func TestTheBuiltInDocumentationGateChecksTheProjectsLinks(t *testing.T) {
	r, dir := verifyProject(t)
	setTop(t, dir, "gates", `gates:
    - {id: docs, run: "builtin:docs-links", tags: [docs]}`)
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [docs]")
	testkit.WriteFile(t, dir, "docs/guide.md", "# Guide\n\n## Install\n\nSee [usage](usage.md#run-it) and [install](#install).\n")
	testkit.WriteFile(t, dir, "docs/usage.md", "# Usage\n\n## Run\n")
	res := r.Run("verify", "--json")
	g := data(t, res)["gates"].([]any)[0].(map[string]any)
	if res.Code != 1 || g["result"] != "fail" || !strings.Contains(g["summary"].(string), "usage.md#run-it") {
		t.Fatalf("a missing anchor: %d %v", res.Code, g)
	}
	testkit.WriteFile(t, dir, "docs/usage.md", "# Usage\n\n## Run it\n")
	if g := data(t, r.Must(t, "verify", "--json"))["gates"].([]any)[0].(map[string]any); g["result"] != "pass" {
		t.Fatalf("every link resolves: %v", g)
	}
}
