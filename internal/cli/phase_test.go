package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// dod evaluates the Definition of Done of the project's only phase and returns it with its conditions by id.
func dod(t *testing.T, r *testkit.Runner) (map[string]any, map[string]map[string]any) {
	t.Helper()
	d := data(t, r.Must(t, "report", "dod", "--json"))
	conds := map[string]map[string]any{}
	for _, c := range d["conditions"].([]any) {
		m := c.(map[string]any)
		conds[m["id"].(string)] = m
	}
	return d, conds
}

func passes(c map[string]any) bool { b, _ := c["pass"].(bool); return b }

// phaseGates gives the phase profile a unit gate and a smoke gate that fails while the file red exists, and returns
// that file.
func phaseGates(t *testing.T, dir string) string {
	t.Helper()
	red := filepath.Join(t.TempDir(), "red")
	setTop(t, dir, "gates", `gates:
    - {id: unit, run: "sh internal/auth/check.sh", parser: tap, tags: [unit]}
    - {id: smoke, run: 'test ! -f "$RED"', tags: [smoke], env: {RED: "`+filepath.ToSlash(red)+`"}}`)
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [unit]\n    feature: [unit]\n    phase: [unit, smoke]")
	return red
}

// exitEvidence records a note for every exit criterion of the phase.
func exitEvidence(t *testing.T, r *testkit.Runner, d map[string]any) {
	t.Helper()
	for _, x := range d["exit_criteria"].([]any) {
		ref := x.(map[string]any)["ref"].(string)
		r.Must(t, "evidence", "add", "--exit", ref, "--note", "checked for "+ref)
	}
}

func TestAR_AC_03053_ThePhaseDefinitionOfDoneIsEvaluatedFromEvidence(t *testing.T) {
	p := newApprovalProject(t, "")
	// An unmerged feature and an open blocker each keep the phase open.
	if res := p.human().RunHuman("deny", p.approval, "--note", "the session never expires"); res.Code != 0 {
		t.Fatalf("deny: %d %s", res.Code, res.Stderr)
	}
	d, c := dod(t, p.r)
	if d["status"] != "open" || d["ready"] != false {
		t.Fatalf("the phase is %v, ready %v", d["status"], d["ready"])
	}
	if passes(c["P1"]) || !strings.Contains(strings.Join(toStrings(c["P1"]["detail"]), " "), p.feat) {
		t.Fatalf("P1 does not name the unmerged feature: %v", c["P1"])
	}
	if passes(c["P4"]) || !strings.Contains(strings.Join(toStrings(c["P4"]["detail"]), " "), "blocker finding") {
		t.Fatalf("P4 does not name the open blocker: %v", c["P4"])
	}
	if passes(c["P2"]) || passes(c["P3"]) {
		t.Fatalf("no phase run and no exit evidence yet: P2 %v P3 %v", c["P2"], c["P3"])
	}

	// A red phase profile keeps it open; a green one at the head of main passes P2.
	m := newMergeProject(t)
	m.impl.Must(t, "merge", m.feat)
	// The merge rewrote the views after its commit; an export commits them and goes ahead.
	m.r.Must(t, "vault", "export", filepath.Join(t.TempDir(), "vault.bundle"))
	vaultClean(t, m.dir)
	red := phaseGates(t, m.dir)
	m.git(t, "switch", "-q", "main")
	testkit.WriteFile(t, filepath.Dir(red), "red", "x")
	if res := m.impl.Run("verify", "--profile", "phase"); res.Code == 0 {
		t.Fatalf("the red phase profile passed:\n%s", res.Stdout)
	}
	_, c = dod(t, m.r)
	if !passes(c["P1"]) || passes(c["P2"]) || !strings.Contains(strings.Join(toStrings(c["P2"]["detail"]), " "), "FAIL") {
		t.Fatalf("after a red run: P1 %v P2 %v", c["P1"], c["P2"])
	}
	if err := os.Remove(red); err != nil {
		t.Fatal(err)
	}
	m.impl.Must(t, "verify", "--profile", "phase")
	d, c = dod(t, m.r)
	if !passes(c["P2"]) || d["run"] == "" {
		t.Fatalf("after a green run: P2 %v run %v", c["P2"], d["run"])
	}
	// Exit criteria need evidence, each of them.
	if passes(c["P3"]) || len(toStrings(c["P3"]["detail"])) != len(d["exit_criteria"].([]any)) {
		t.Fatalf("P3 should list every exit criterion: %v", c["P3"])
	}
	if res := m.impl.Run("evidence", "add", "--exit", d["phase"].(string)+"#9", "--note", "x"); res.Code != 2 {
		t.Fatalf("an unknown exit criterion: exit %d %s", res.Code, res.Stderr)
	}
	exitEvidence(t, m.impl, d)
	d, c = dod(t, m.r)
	if !passes(c["P3"]) || !passes(c["P4"]) || d["ready"] != true {
		t.Fatalf("with evidence: %v", c)
	}
	// The human gate is the only condition left.
	if passes(c["P5"]) || d["closable"] != false {
		t.Fatalf("P5 holds without an approval: %v", c["P5"])
	}
}

func TestAR_AC_02121_AR_AC_09231_AR_AC_01142_PhaseCloseNeedsItsGateTagsTheHeadOnceAndTagsTheVault(t *testing.T) {
	p := newMergeProject(t)
	d, _ := dod(t, p.r)
	phase := d["phase"].(string)
	// Refused while a feature is unmerged.
	res := p.impl.Run("phase", "close", phase, "--json")
	if res.Code != 1 || errCode(t, res) != "AR-E0941" {
		t.Fatalf("unmerged feature: exit %d %s\n%s", res.Code, errCode(t, res), res.Stderr)
	}
	p.impl.Must(t, "merge", p.feat)
	red := phaseGates(t, p.dir)
	p.git(t, "switch", "-q", "main")
	exitEvidence(t, p.impl, d)
	// Refused while the phase profile is red.
	testkit.WriteFile(t, filepath.Dir(red), "red", "x")
	_ = p.impl.Run("verify", "--profile", "phase")
	if res := p.impl.Run("phase", "close", phase, "--json"); res.Code != 1 || errCode(t, res) != "AR-E0941" {
		t.Fatalf("red profile: exit %d %s", res.Code, errCode(t, res))
	}
	if err := os.Remove(red); err != nil {
		t.Fatal(err)
	}
	run := data(t, p.impl.Must(t, "verify", "--profile", "phase", "--json"))
	head := p.git(t, "rev-parse", "main")
	if run["head"] != head {
		t.Fatalf("the run is at %v, main at %s", run["head"], head)
	}
	// A tag name that starts with a dash would be read by git tag as an option: refused before anything is asked.
	cfg := vaultFile(t, p.dir, "config.yaml")
	writeVault(t, p.dir, "config.yaml", strings.Replace(cfg, "phase: phase-{nn}-done", "phase: -f{nn}", 1))
	if res := p.impl.Run("phase", "close", phase, "--json"); errCode(t, res) != "AR-E0944" {
		t.Fatalf("a tag that starts with a dash: exit %d %s", res.Code, errCode(t, res))
	}
	writeVault(t, p.dir, "config.yaml", cfg)
	// With the human policy the first call asks for the approval and prints the card.
	res = p.impl.Run("phase", "close", phase)
	if res.Code != 5 || !strings.Contains(res.Stdout, "close phase "+phase) || !strings.Contains(res.Stderr, "AR-E0942") {
		t.Fatalf("human gate: exit %d\n%s\n%s", res.Code, res.Stdout, res.Stderr)
	}
	if eventCount(t, p.r, "phase.closed") != 0 || p.git(t, "tag", "--list") != "" {
		t.Fatal("the phase closed without the human")
	}
	apr := lastEvent(t, p.r, "approval.requested")["subject"].(map[string]any)["approval"].(string)
	if res := p.impl.Run("approve", apr); res.Code != 5 {
		t.Fatalf("an agent approved: %d", res.Code)
	}
	if res := p.human().RunHuman("approve", apr); res.Code != 0 {
		t.Fatalf("approve: %d %s", res.Code, res.Stderr)
	}
	out := data(t, p.impl.Must(t, "phase", "close", phase, "--json"))
	tag := "phase-01-done"
	if out["tag"] != tag || out["closed"] != true || out["already"] != false || out["approval"] != apr {
		t.Fatalf("phase close: %v", out)
	}
	if !strings.Contains(out["next"].(string), "vault export") {
		t.Fatalf("no backup reminder: %v", out["next"])
	}
	// The tag is annotated and points at the head that passed the phase profile.
	if typ := p.git(t, "cat-file", "-t", tag); typ != "tag" {
		t.Fatalf("%s is a %s, not an annotated tag", tag, typ)
	}
	if at := p.git(t, "rev-parse", tag+"^{commit}"); at != head {
		t.Fatalf("%s points at %s, the phase run passed at %s", tag, at, head)
	}
	ev := lastEvent(t, p.r, "phase.closed")
	if ev["data"].(map[string]any)["tag"] != tag || ev["data"].(map[string]any)["head"] != head || ev["data"].(map[string]any)["run"] != run["id"] {
		t.Fatalf("phase.closed: %v", ev)
	}
	if st := data(t, p.r.Must(t, "approval", "show", apr, "--json")); st["status"] != "consumed" {
		t.Fatalf("the approval is %v, want consumed", st["status"])
	}
	// The vault has an annotated tag for the closure and nothing left uncommitted.
	if typ := strings.TrimSpace(vaultGit(t, p.dir, "cat-file", "-t", "phase/"+phase)); typ != "tag" {
		t.Fatalf("the vault tag is a %s", typ)
	}
	vaultClean(t, p.dir)
	// The views and status show the closed phase.
	if v := readFile(t, filepath.Join(p.dir, ".agentready", "views", "PROGRESS.md")); !strings.Contains(v, "closed at "+tag) {
		t.Fatalf("PROGRESS.md does not show the closed phase:\n%s", v)
	}
	if st := p.r.Must(t, "status"); !strings.Contains(st.Stdout, phase) || !strings.Contains(st.Stdout, "closed at "+tag) {
		t.Fatalf("status:\n%s", st.Stdout)
	}
	// Closing again changes nothing.
	vaultHead := strings.TrimSpace(vaultGit(t, p.dir, "rev-parse", "HEAD"))
	again := data(t, p.impl.Must(t, "phase", "close", phase, "--json"))
	if again["already"] != true || again["tag"] != tag {
		t.Fatalf("second close: %v", again)
	}
	if eventCount(t, p.r, "phase.closed") != 1 || strings.TrimSpace(vaultGit(t, p.dir, "rev-parse", "HEAD")) != vaultHead {
		t.Fatal("closing a closed phase changed something")
	}
	if p.git(t, "tag", "--list") != tag {
		t.Fatalf("tags: %s", p.git(t, "tag", "--list"))
	}
}
