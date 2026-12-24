package cli_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

func control(t *testing.T, d map[string]any, id string) map[string]any {
	t.Helper()
	for _, c := range d["controls"].([]any) {
		if m := c.(map[string]any); m["id"] == id {
			return m
		}
	}
	t.Fatalf("no control %s in %v", id, d)
	return nil
}

// TestAR_AC_01374_TheBaselineReportAndTheReleaseGates: report baseline evaluates the OSPS Baseline Level 1 controls
// from the repository, and release tag refuses a commit until a run of gate_profiles.release passed there.
func TestAR_AC_01374_TheBaselineReportAndTheReleaseGates(t *testing.T) {
	r, dir := verifyProject(t)
	r.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer")
	d := data(t, r.Must(t, "report", "baseline", "--json"))
	if d["version"] != "2025-10-10" || d["level"] != float64(1) || len(d["controls"].([]any)) < 20 {
		t.Fatalf("baseline: %v", d)
	}
	if c := control(t, d, "OSPS-AC-03.01"); c["status"] != "met" {
		t.Fatalf("main is protected by the hooks: %v", c)
	}
	if c := control(t, d, "OSPS-AC-01.01"); c["status"] != "manual" {
		t.Fatalf("multi-factor sign-in is checked by hand: %v", c)
	}
	if c := control(t, d, "OSPS-VM-02.01"); c["status"] != "not met" {
		t.Fatalf("no SECURITY file: %v", c)
	}
	if c := control(t, d, "OSPS-LE-03.01"); c["status"] != "not met" {
		t.Fatalf("no license file: %v", c)
	}
	// The release gates: with gate_profiles.release set, a tag needs a passing release run at the commit.
	setTop(t, dir, "gates", "gates:\n    - {id: build, run: \"true\"}")
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: []\n    release: [build]")
	testkit.AcceptPolicy(t, dir, nil)
	res := r.Run("release", "tag", "v1.0.0", "--json")
	if c := errCodeOf(t, res); c != "AR-E0997" || res.Code != 1 || !strings.Contains(res.Stdout, "no run of the release profile yet") {
		t.Fatalf("a tag without the release run: %d %s\n%s", res.Code, c, res.Stdout)
	}
	run := data(t, r.Must(t, "verify", "--profile", "release", "--json"))
	out := data(t, r.Must(t, "release", "tag", "v1.0.0", "--json"))
	if out["run"] != run["id"] || out["run"] == nil {
		t.Fatalf("the tag names the release run %v: %v", run["id"], out)
	}
}

// TestBaselineFindsALargeCompiledProgram: a compiled program is often larger than a megabyte; its header is read
// however large it is, so QA-05.01 is not reported met with one committed.
func TestBaselineFindsALargeCompiledProgram(t *testing.T) {
	r, dir := verifyProject(t)
	testkit.WriteFile(t, dir, "bin/tool", "\x7fELF"+strings.Repeat("\x00", 2<<20))
	commit(t, dir, "chore: add a tool", "")
	d := data(t, r.Must(t, "report", "baseline", "--json"))
	if c := control(t, d, "OSPS-QA-05.01"); c["status"] != "not met" || !strings.Contains(toJSON(c["files"]), "bin/tool") {
		t.Fatalf("a 2 MB compiled program: %v", c)
	}
}
