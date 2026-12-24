package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// phaseGranularity switches the project to approval.granularity: phase, which is integration-branch mode.
func phaseGranularity(t *testing.T) func(dir string) {
	return func(dir string) {
		path := filepath.Join(dir, ".agentready", "config.yaml")
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		re := regexp.MustCompile(`(?m)^(\s+)granularity: feature$`)
		if !re.Match(b) {
			t.Fatal("config.yaml has no approval.granularity: feature")
		}
		if err := os.WriteFile(path, re.ReplaceAll(b, []byte("${1}granularity: phase")), 0o644); err != nil {
			t.Fatal(err)
		}
		testkit.AcceptPolicy(t, dir, nil)
	}
}

func TestAR_AC_08092_AR_AC_09201_FeaturesMergeIntoTheIntegrationBranchAndOneApprovalCoversThePhase(t *testing.T) {
	p := newReviewProject(t, "", phaseGranularity(t))
	main0 := p.git(t, "rev-parse", "main")
	ib := "integration/" + strings.ToLower(p.plan) + "-phase-01"

	// feature start created the phase's integration branch from main and branched the feature from it.
	if at := p.git(t, "rev-parse", ib); at != main0 {
		t.Fatalf("%s is at %s, main at %s", ib, at, main0)
	}
	created := lastEvent(t, p.r, "integration.created")["data"].(map[string]any)
	if created["branch"] != ib || created["from"] != "main" || created["commit"] != main0 {
		t.Fatalf("integration.created: %v", created)
	}

	// A direct commit on the integration branch is refused like one on the protected branch.
	p.git(t, "switch", "-q", ib)
	testkit.WriteFile(t, p.dir, "internal/auth/direct.go", "package auth\n")
	p.git(t, "add", "internal/auth/direct.go")
	if code, out := gitTry(t, p.dir, "commit", "-q", "-m", "feat(auth): straight in"); code == 0 || !strings.Contains(out, "AR-E0956") {
		t.Fatalf("direct commit on %s: %d %s", ib, code, out)
	}
	p.git(t, "reset", "-q", "--hard")
	p.git(t, "clean", "-qfd", "internal/auth")
	p.git(t, "switch", "-q", p.branch)

	// After a PASS review the feature needs no approval of its own: one approval at the phase gate covers it.
	p.passReview(t)
	f4 := prereq(t, p.r, p.feat, "F4")
	if !passes(f4) || !strings.Contains(strings.Join(toStrings(f4["detail"]), " "), "phase gate") {
		t.Fatalf("F4 towards the integration branch: %v", f4)
	}
	if res := p.impl.Run("approval", "request", "--feature", p.feat, "--json"); res.Code == 0 || errCode(t, res) != "AR-E0922" {
		t.Fatalf("a feature approval under phase granularity: %d %s", res.Code, errCode(t, res))
	}
	// The remote has main but not the integration branch, which was made here and never pushed: the merge still runs.
	p.addRemote(t)
	m := data(t, p.impl.Must(t, "merge", p.feat, "--json"))
	if m["target"] != ib {
		t.Fatalf("the feature merged into %v, want %s", m["target"], ib)
	}
	if now := p.git(t, "rev-parse", "main"); now != main0 {
		t.Fatalf("main moved to %s on a feature merge", now)
	}
	merged := p.git(t, "rev-parse", ib)
	if parents := strings.Fields(p.git(t, "rev-list", "--parents", "-n", "1", merged)); len(parents) != 3 {
		t.Fatalf("the feature merge into %s is not a merge commit: %v", ib, parents)
	}
	p.r.Must(t, "vault", "export", filepath.Join(t.TempDir(), "vault.bundle"))
	vaultClean(t, p.dir)

	// The phase profile runs on the integration branch; the gate asks for one approval bound to its head.
	phaseGates(t, p.dir)
	p.git(t, "switch", "-q", ib)
	d, _ := dod(t, p.r)
	if d["target"] != ib || d["into"] != "main" || d["integration"] != ib {
		t.Fatalf("the phase gate: target %v into %v integration %v", d["target"], d["into"], d["integration"])
	}
	phase := d["phase"].(string)
	exitEvidence(t, p.impl, d)
	run := data(t, p.impl.Must(t, "verify", "--profile", "phase", "--json"))
	if run["head"] != merged {
		t.Fatalf("the phase run is at %v, %s at %s", run["head"], ib, merged)
	}
	res := p.impl.Run("phase", "close", phase)
	if res.Code != 5 || !strings.Contains(res.Stderr, "AR-E0942") {
		t.Fatalf("phase gate: exit %d\n%s\n%s", res.Code, res.Stdout, res.Stderr)
	}
	if now := p.git(t, "rev-parse", "main"); now != main0 {
		t.Fatal("main moved before the human approved the phase")
	}
	// approval.phase_gate: auto in config.yaml is a weakening: phase close refuses before it merges into main.
	cfg := vaultFile(t, p.dir, "config.yaml")
	if !strings.Contains(cfg, "phase_gate: human") {
		t.Fatalf("the config has no human phase gate:\n%s", cfg)
	}
	writeVault(t, p.dir, "config.yaml", strings.Replace(cfg, "phase_gate: human", "phase_gate: auto", 1))
	if res := p.impl.Run("phase", "close", phase, "--json"); res.Code != 1 || errCode(t, res) != "AR-E0930" {
		t.Fatalf("phase close with a weaker phase gate: exit %d %s", res.Code, errCode(t, res))
	}
	if now := p.git(t, "rev-parse", "main"); now != main0 {
		t.Fatal("main moved under a weaker policy that no human approved")
	}
	writeVault(t, p.dir, "config.yaml", cfg)
	apr := lastEvent(t, p.r, "approval.requested")["subject"].(map[string]any)["approval"].(string)
	if v := data(t, p.r.Must(t, "approval", "show", apr, "--json")); !strings.Contains(toJSON(v), `"branch":"`+ib+`"`) ||
		!strings.Contains(toJSON(v), `"target":"main"`) {
		t.Fatalf("the phase approval does not bind %s into main: %s", ib, toJSON(v))
	}
	if res := p.human().RunHuman("approve", apr); res.Code != 0 {
		t.Fatalf("approve: %d %s", res.Code, res.Stderr)
	}
	out := data(t, p.impl.Must(t, "phase", "close", phase, "--json"))
	commit, _ := out["merge_commit"].(string)
	if out["closed"] != true || out["integration"] != ib || out["into"] != "main" || commit == "" {
		t.Fatalf("phase close: %v", out)
	}
	// The integration branch went into main with --no-ff; the tag marks the head that passed.
	if at := p.git(t, "rev-parse", "main"); at != commit {
		t.Fatalf("main is at %s, the merge commit is %s", at, commit)
	}
	parents := strings.Fields(p.git(t, "rev-list", "--parents", "-n", "1", commit))
	if len(parents) != 3 || parents[1] != main0 || parents[2] != merged {
		t.Fatalf("the phase merge parents: %v (main %s, %s %s)", parents, main0, ib, merged)
	}
	if at := p.git(t, "rev-parse", "phase-01-done^{commit}"); at != merged {
		t.Fatalf("the phase tag is at %s, want %s", at, merged)
	}
	ev := lastEvent(t, p.r, "phase.closed")["data"].(map[string]any)
	if ev["merge_commit"] != commit || ev["integration"] != ib {
		t.Fatalf("phase.closed: %v", ev)
	}
	// The phase merge is accounted for: the consistency check stays quiet and status works.
	if st := p.r.Run("status"); st.Code != 0 {
		t.Fatalf("status after the phase merge: %d %s", st.Code, st.Stderr)
	}
	if again := data(t, p.impl.Must(t, "phase", "close", phase, "--json")); again["already"] != true {
		t.Fatalf("second close: %v", again)
	}
}

func TestAR_AC_09232_ReleaseTagMarksAProtectedBranchWithAnAnnotatedTag(t *testing.T) {
	p := newProject(t, true)
	p.session(t)
	head := strings.TrimSpace(testkit.Git(t, p.dir, "rev-parse", "main"))
	out := data(t, p.r.Must(t, "release", "tag", "v1.0.0", "--json"))
	if out["tag"] != "v1.0.0" || out["branch"] != "main" || out["commit"] != head || out["already"] != false {
		t.Fatalf("release tag: %v", out)
	}
	if typ := strings.TrimSpace(testkit.Git(t, p.dir, "cat-file", "-t", "v1.0.0")); typ != "tag" {
		t.Fatalf("v1.0.0 is a %s, not an annotated tag", typ)
	}
	if ev := lastEvent(t, p.r, "release.tagged")["data"].(map[string]any); ev["tag"] != "v1.0.0" || ev["commit"] != head {
		t.Fatalf("release.tagged: %v", ev)
	}
	if again := data(t, p.r.Must(t, "release", "tag", "v1.0.0", "--json")); again["already"] != true {
		t.Fatalf("tagging the same commit again: %v", again)
	}
	// A name outside git.tags.release is refused.
	for _, name := range []string{"1.0.1", "v1.0", "release-1", "v1.0.1-rc1"} {
		if res := p.r.Run("release", "tag", name, "--json"); res.Code == 0 || errCode(t, res) != "AR-E0819" {
			t.Fatalf("%s: exit %d %s", name, res.Code, errCode(t, res))
		}
	}
	// A branch that is not protected is refused.
	testkit.Git(t, p.dir, "switch", "-q", "-c", "feat/side")
	testkit.WriteFile(t, p.dir, "side.txt", "side\n")
	commit(t, p.dir, "feat: side", "")
	side := strings.TrimSpace(testkit.Git(t, p.dir, "rev-parse", "HEAD"))
	if res := p.r.Run("release", "tag", "v1.1.0", "--branch", "feat/side", "--json"); res.Code == 0 || errCode(t, res) != "AR-E0829" {
		t.Fatalf("a feature branch: exit %d %s", res.Code, errCode(t, res))
	}
	if strings.TrimSpace(testkit.Git(t, p.dir, "tag", "--list", "v1.1.0")) != "" {
		t.Fatal("v1.1.0 was created")
	}
	// A tag of that name elsewhere is never moved.
	testkit.Git(t, p.dir, "tag", "-a", "-m", "elsewhere", "v2.0.0", side)
	if res := p.r.Run("release", "tag", "v2.0.0", "--json"); res.Code == 0 || errCode(t, res) != "AR-E0852" {
		t.Fatalf("an existing tag elsewhere: exit %d %s", res.Code, errCode(t, res))
	}
	if at := strings.TrimSpace(testkit.Git(t, p.dir, "rev-parse", "v2.0.0^{commit}")); at != side {
		t.Fatalf("v2.0.0 moved to %s", at)
	}
}
