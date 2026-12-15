package cli_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// The fixture task keeps the template's "<implement>" step, a placeholder: the plan scores below 100. With the
// minimum raised to 100, plan propose is refused and lists the defect; spec score says the same.
func TestAR_AC_03201_ProposeIsRefusedBelowTheMinimumCompletenessAndListsTheDefects(t *testing.T) {
	p := newProject(t, false)
	v := data(t, p.r.Must(t, "spec", "score", "--json"))
	if v["pass"] != true || v["min"].(float64) != 85 || v["score"].(float64) >= 100 || v["plan"] != p.plan {
		t.Fatalf("the plan passes the default minimum: %v", v)
	}
	cfg := vaultFile(t, p.dir, "config.yaml")
	if !strings.Contains(cfg, "min_completeness: 85") {
		t.Fatal("the config has no min_completeness")
	}
	writeVault(t, p.dir, "config.yaml", strings.Replace(cfg, "min_completeness: 85", "min_completeness: 100", 1))
	testkit.AcceptPolicy(t, p.dir, p.clock)

	res := p.r.Run("plan", "propose", "--reason", "first complete plan")
	if code, msg := errOf(t, p.r.Run("plan", "propose", "--reason", "first complete plan", "--json")); code != "AR-E0710" || !strings.Contains(msg, "below the minimum of 100") {
		t.Fatalf("refused below the minimum: %s %s", code, msg)
	}
	if res.Code != 1 || !strings.Contains(res.Stdout, "CMP-06") || !strings.Contains(res.Stdout, p.task) || !strings.Contains(res.Stdout, "<implement>") {
		t.Fatalf("the refusal lists each defect with its item: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	if st := data(t, p.r.Must(t, "plan", "status", p.plan, "--json")); st["proposed"] != nil && st["proposed"].(float64) != 0 {
		t.Fatalf("no revision was recorded: %v", st)
	}
	sc := p.r.Run("spec", "score")
	if sc.Code != 1 || !strings.Contains(sc.Stdout, "is below the minimum of 100") || !strings.Contains(sc.Stdout, "CMP-06 −10") {
		t.Fatalf("spec score shows the item and the verdict: %d\n%s", sc.Code, sc.Stdout)
	}

	task := strings.Replace(vaultFile(t, p.dir, p.taskFile), "<instructions and notes>", "Keep the session code small.", 1)
	writeVault(t, p.dir, p.taskFile, strings.Replace(task, `"<implement>"`, `"Start the session."`, 1))
	writeVault(t, p.dir, p.featFile, strings.Replace(vaultFile(t, p.dir, p.featFile), "<what this feature delivers, as a vertical slice a human can try>", "Sign in with a session.", 1))
	if out := p.r.Must(t, "spec", "score").Stdout; !strings.Contains(out, "completeness 100") {
		t.Fatalf("a fixed plan scores 100:\n%s", out)
	}
	out := p.r.Must(t, "plan", "propose", "--reason", "first complete plan").Stdout
	if !strings.Contains(out, "completeness 100 (minimum 100)") {
		t.Fatalf("the proposal reports its score:\n%s", out)
	}
}

func TestSpecCheckReportsSyntaxAndGlossary(t *testing.T) {
	p := newProject(t, false)
	if res := p.r.Must(t, "spec", "check"); !strings.Contains(res.Stdout, "spec check: 0 errors") {
		t.Fatalf("the fixture is clean:\n%s", res.Stdout)
	}
	fill(t, p.dir, p.reqFile, "statement", `"The Gateway starts a session."`)
	writeVault(t, p.dir, "specs/registers/glossary.yaml", "- term: Session\n  definition: A signed-in period.\n- term: session\n  definition: A browser tab.\n")
	res := p.r.Run("spec", "check")
	for _, want := range []string{"SYN-01", `"Gateway"`, "conflicting definitions", "spec check: 1 error"} {
		if !strings.Contains(res.Stdout, want) {
			t.Fatalf("missing %q (exit %d):\n%s", want, res.Code, res.Stdout)
		}
	}
	if res.Code != 1 {
		t.Fatalf("a conflict fails: %d", res.Code)
	}
	if code, _ := errOf(t, p.r.Run("plan", "propose", "--reason", "x", "--json")); code != "AR-E0701" {
		t.Fatalf("lint already refuses the proposal on a glossary conflict: %s", code)
	}
}
