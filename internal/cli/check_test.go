package cli_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// TestAR_AC_01332_CheckCommandRunsTheRepositoryChecks: 'agentready check' runs every check (or the named ones) over the
// working tree or, with --staged, over the index; it exits 1 on new findings, writes SARIF for code scanning, and
// refuses a check or a format it does not know.
func TestAR_AC_01332_CheckCommandRunsTheRepositoryChecks(t *testing.T) {
	r, dir := verifyProject(t)
	res := r.Must(t, "check", "--json")
	if d := data(t, res); len(d["checks"].([]any)) != 6 || d["new"] == nil || len(d["new"].([]any)) != 0 {
		t.Fatalf("a clean project: %v", d)
	}
	testkit.WriteFile(t, dir, "src/space.py", "x = 1 \n")
	testkit.WriteFile(t, dir, "src/merge.txt", "a\n<<<<<<< HEAD\nb\n")
	res = r.Run("check")
	if res.Code != 1 || !strings.Contains(res.Stdout, "src/space.py:1: trailing-space") || !strings.Contains(res.Stdout, "src/merge.txt:2") ||
		!strings.Contains(res.Stdout+res.Stderr, "AR-E0967") {
		t.Fatalf("findings: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if res := r.Run("check", "conflicts", "--json"); res.Code != 1 || len(data(t, res)["new"].([]any)) != 1 {
		t.Fatalf("one named check: %d %s", res.Code, res.Stdout)
	}
	res = r.Run("check", "text", "--format", "sarif")
	var sa map[string]any
	if err := json.Unmarshal([]byte(res.Stdout[:strings.LastIndex(res.Stdout, "}")+1]), &sa); err != nil || sa["version"] != "2.1.0" {
		t.Fatalf("sarif: %v %s", err, res.Stdout)
	}
	// Only the staged file counts with --staged.
	testkit.Git(t, dir, "add", "src/merge.txt")
	res = r.Run("check", "--staged", "--json")
	if res.Code != 1 {
		t.Fatalf("staged: %d %s", res.Code, res.Stdout)
	}
	for _, f := range data(t, res)["new"].([]any) {
		if file := f.(map[string]any)["file"]; file != "src/merge.txt" {
			t.Errorf("a finding outside the index: %v", f)
		}
	}
	testkit.WriteFile(t, dir, "src/merge.txt", "fixed in the working tree only\n")
	if res := r.Run("check", "conflicts", "--staged"); res.Code != 1 {
		t.Fatalf("the index still holds the marker: %d %s", res.Code, res.Stdout)
	}
	if res := r.Run("check", "conflicts"); res.Code != 0 {
		t.Fatalf("the working tree is fixed: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if res := r.Run("check", "nosuch"); res.Code != 2 || !strings.Contains(res.Stderr, "portability") {
		t.Fatalf("an unknown check: %d %s", res.Code, res.Stderr)
	}
	if res := r.Run("check", "--format", "pdf"); res.Code != 2 {
		t.Fatalf("an unknown format: %d %s", res.Code, res.Stderr)
	}
}

// TestAR_AC_01333_BaselineAndExceptionsQuietKnownFindings: a human accepts the current findings as the baseline
// (an agent cannot), after which check and the check gates fail only on later findings; an exception covers findings
// until its date and is reported once it has passed.
func TestAR_AC_01333_BaselineAndExceptionsQuietKnownFindings(t *testing.T) {
	r, dir := verifyProject(t)
	setTop(t, dir, "gates", "gates:\n    - {id: text, run: \"builtin:text\"}")
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [text]")
	testkit.WriteFile(t, dir, "src/old.py", "x = 1 \n")
	if res := r.Run("check", "accept", "--reason", "existing whitespace, cleaned up later"); res.Code == 0 {
		t.Fatal("an agent accepted findings")
	}
	if res := r.RunHuman("check", "accept", "--reason", "short"); res.Code != 2 {
		t.Fatalf("a short reason: %d %s", res.Code, res.Stderr)
	}
	if res := r.RunHuman("check", "accept", "--reason", "قصير جدا"); res.Code != 2 { // 8 characters, 15 bytes
		t.Fatalf("a short reason in Arabic: %d %s", res.Code, res.Stderr)
	}
	if res := r.RunHuman("check", "accept", "--reason", "existing whitespace, cleaned up later"); res.Code != 0 || !strings.Contains(res.Stdout, "accepted 1 finding") {
		t.Fatalf("accept: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if res := r.Run("check", "--json"); res.Code != 0 || data(t, res)["known"].(float64) != 1 {
		t.Fatalf("after accepting: %d %s", res.Code, res.Stdout)
	}
	if g := gateResults(t, r.Must(t, "verify", "--json"))["text"]; g["result"] != "pass" || !strings.Contains(g["summary"].(string), "1 in the baseline") {
		t.Fatalf("the gate after accepting: %v", g)
	}
	testkit.WriteFile(t, dir, "src/new.py", "y = 2 \n")
	if g := gateResults(t, r.Run("verify", "--json"))["text"]; g["result"] != "fail" || !strings.Contains(g["summary"].(string), "src/new.py") {
		t.Fatalf("a later finding: %v", g)
	}
	setTop(t, dir, "checks", "checks:\n    exceptions:\n        - {check: \"builtin:text\", rule: trailing-space, paths: [\"src/new.py\"], until: \"2026-12-31\", reason: \"generated, fixed upstream\"}")
	if res := r.Run("check", "--json"); res.Code != 0 || data(t, res)["excepted"].(float64) != 1 {
		t.Fatalf("an active exception: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	setTop(t, dir, "checks", "checks:\n    exceptions:\n        - {check: \"builtin:text\", paths: [\"src/new.py\"], until: \"2026-12-01\", reason: \"generated, fixed upstream\"}")
	res := r.Run("check")
	if res.Code != 1 || !strings.Contains(res.Stdout, "ended on 2026-12-01") {
		t.Fatalf("an expired exception: %d %s", res.Code, res.Stdout)
	}
	setTop(t, dir, "checks", "checks:\n    exceptions:\n        - {check: \"builtin:nosuch\", paths: [\"x\"], until: \"2026-12-31\", reason: \"r\"}")
	if res := r.Run("check"); res.Code == 0 || !strings.Contains(res.Stderr+res.Stdout, "checks.exceptions") {
		t.Fatalf("a bad exception: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
}

// TestAR_AC_01334_GatePathsSkipUnrelatedWork: a gate with paths is skipped, and counts as passed, when nothing the
// branch changed matches them; it runs as soon as a matching file changes, and always on the target branch, where
// what changed is unknown. Narrowing a gate with paths is a weakening of the approved policy.
func TestAR_AC_01334_GatePathsSkipUnrelatedWork(t *testing.T) {
	r, dir := verifyProject(t)
	setTop(t, dir, "gates", "gates:\n    - {id: text, run: \"builtin:text\", paths: [\"src/**\"]}")
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [text]")
	testkit.WriteFile(t, dir, "notes/n.py", "x = 1 \n")
	if g := gateResults(t, r.Run("verify", "--json"))["text"]; g["result"] != "fail" {
		t.Fatalf("on the default branch the gate runs: %v", g)
	}
	testkit.Git(t, dir, "switch", "-q", "-c", "topic")
	testkit.WriteFile(t, dir, "docs/more.md", "# More\n")
	g := gateResults(t, r.Must(t, "verify", "--json"))["text"]
	if g["result"] != "pass" || g["skipped"] != true || !strings.Contains(g["summary"].(string), "src/**") {
		t.Fatalf("unrelated work: %v", g)
	}
	testkit.WriteFile(t, dir, "src/new.go", "package src\n")
	if g := gateResults(t, r.Run("verify", "--json"))["text"]; g["result"] != "fail" || g["skipped"] == true {
		t.Fatalf("a matching change: %v", g)
	}
	setTop(t, dir, "gates", "gates:\n    - {id: text, run: \"builtin:text\", paths: [\"\"]}")
	if res := r.Run("verify"); res.Code == 0 || !strings.Contains(res.Stderr+res.Stdout, "empty glob") {
		t.Fatalf("an empty glob: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
}

// TestAR_AC_01335_PreCommitChecksJudgeTheStagedFiles: checks.pre_commit runs the named checks over exactly what is
// staged; a new finding blocks the commit, the working tree alone does not, and the baseline counts.
func TestAR_AC_01335_PreCommitChecksJudgeTheStagedFiles(t *testing.T) {
	r, dir := verifyProject(t)
	testkit.Git(t, dir, "switch", "-q", "-c", "topic")
	setTop(t, dir, "checks", "checks:\n    pre_commit: [conflicts, \"builtin:files\"]")
	testkit.WriteFile(t, dir, "src/ok.go", "package src\n")
	testkit.Git(t, dir, "add", "src/ok.go")
	if res := r.Run("hook", "pre-commit"); res.Code != 0 {
		t.Fatalf("a clean commit: %d %s", res.Code, res.Stderr)
	}
	testkit.WriteFile(t, dir, "src/merge.txt", "a\n<<<<<<< HEAD\nb\n")
	if res := r.Run("hook", "pre-commit"); res.Code != 0 {
		t.Fatalf("an unstaged finding blocked: %d %s", res.Code, res.Stderr)
	}
	testkit.Git(t, dir, "add", "src/merge.txt")
	res := r.Run("hook", "pre-commit")
	if res.Code == 0 || !strings.Contains(res.Stderr, "AR-E0968") || !strings.Contains(res.Stderr, "src/merge.txt:2") {
		t.Fatalf("a staged finding: %d %s", res.Code, res.Stderr)
	}
	if res := r.RunHuman("check", "accept", "--reason", "an old merge left over, fixed next week"); res.Code != 0 {
		t.Fatalf("accept: %d %s", res.Code, res.Stderr)
	}
	if res := r.Run("hook", "pre-commit"); res.Code != 0 {
		t.Fatalf("an accepted finding: %d %s", res.Code, res.Stderr)
	}
	setTop(t, dir, "checks", "checks:\n    pre_commit: [nosuch]")
	if res := r.Run("check"); res.Code == 0 || !strings.Contains(res.Stderr+res.Stdout, "checks.pre_commit") {
		t.Fatalf("an unknown check: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
}

// TestTheSecretsCheckReadsLargeTextFiles: builtin:secrets reads a text file however large it is, as 'secrets scan
// --project' does, so a key in a 9 MB file is found.
func TestTheSecretsCheckReadsLargeTextFiles(t *testing.T) {
	r, dir := verifyProject(t)
	token := "gh" + "p_" + strings.Repeat("Q7w", 12)
	testkit.WriteFile(t, dir, "data/dump.txt", strings.Repeat("plain line of data\n", 500000)+"token "+token+"\n")
	res := r.Run("check", "secrets", "--json")
	if res.Code != 1 || !strings.Contains(res.Stdout, "data/dump.txt") {
		t.Fatalf("a key at the end of a 9 MB file: %d %s", res.Code, res.Stdout)
	}
}
