package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/testkit"
)

// setTop replaces a top-level key of the project's config.yaml with the given YAML block.
func setTop(t *testing.T, dir, key, block string) {
	t.Helper()
	p := filepath.Join(dir, ".agentready", "config.yaml")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?ms)^` + regexp.QuoteMeta(key) + `:.*?(^\S|\z)`)
	loc := re.FindSubmatchIndex(b)
	if loc == nil {
		t.Fatalf("config.yaml has no %s", key)
	}
	out := string(b[:loc[0]]) + strings.TrimRight(block, "\n") + "\n" + string(b[loc[2]:])
	if err := os.WriteFile(p, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	testkit.AcceptPolicy(t, dir, nil)
}

func verifyProject(t *testing.T) (*testkit.Runner, string) {
	t.Helper()
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)}}
	testkit.WriteFile(t, dir, "reports/pass.json", `{"Action":"pass","Package":"demo","Test":"TestAR_AC_0001_SignIn"}
{"Action":"pass","Package":"demo","Test":"TestOther"}
`)
	testkit.WriteFile(t, dir, "reports/fail.json", `{"Action":"pass","Package":"demo","Test":"TestAR_AC_0001_SignIn"}
{"Action":"fail","Package":"demo","Test":"TestOther"}
`)
	testkit.WriteFile(t, dir, "reports/cover-50.out", "mode: set\ndemo/a.go:1.1,2.2 1 1\ndemo/a.go:3.1,4.2 1 0\n")
	testkit.WriteFile(t, dir, "reports/cover-25.out", "mode: set\ndemo/a.go:1.1,2.2 1 1\ndemo/a.go:3.1,4.2 3 0\n")
	testkit.WriteFile(t, dir, "auth_test.sh", "# AR-AC-0002 is checked by this script\n")
	testkit.Git(t, dir, "add", "-A")
	testkit.Git(t, dir, "commit", "-q", "-m", "test: reports")
	// The reports are committed before init: afterwards main is protected and takes commits only by merge.
	r.Must(t, "init")
	// The gates detection proposed for the sample project are replaced by each test.
	setTop(t, dir, "gates", "gates: []")
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: []")
	return r, dir
}

func TestAR_AC_04101_VerifyRunsGatesWithTimeoutsAndStoresTheRun(t *testing.T) {
	r, dir := verifyProject(t)
	if res := r.Run("verify"); res.Code != 1 || !strings.Contains(res.Stderr, "the task profile has no gates") {
		t.Fatalf("no gates: %d %s", res.Code, res.Stderr)
	}
	setTop(t, dir, "gates", `gates:
    - {id: unit, run: "cat reports/pass.json", parser: gotest, tags: [unit]}
    - {id: slow, run: "sleep 60", timeout_seconds: 1}
    - {id: env, run: 'test "$AGENTREADY" = 1 && test -n "$AGENTREADY_RUN" && test -d "$AGENTREADY_REPORT_DIR" && test "$GREETING" = hi', env: {GREETING: hi}}`)
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [unit, slow, env]\n    feature: [unit]")
	start := time.Now()
	res := r.Run("verify", "--json")
	if time.Since(start) > 45*time.Second {
		t.Fatal("the timeout did not stop the slow gate")
	}
	if res.Code != 1 || errCodeOf(t, res) != "AR-E0822" {
		t.Fatalf("a failing gate exits 1: %d\n%s", res.Code, res.Stdout)
	}
	rec := data(t, res)
	gates := rec["gates"].([]any)
	results := map[string]string{}
	for _, g := range gates {
		m := g.(map[string]any)
		results[m["id"].(string)] = m["result"].(string)
	}
	if results["unit"] != "pass" || results["slow"] != "timeout" || results["env"] != "pass" {
		t.Fatalf("gate results: %v", results)
	}
	if rec["dirty"] != false || rec["evidence"] != true || rec["head"] == "" || rec["tree"] == "" {
		t.Fatalf("a clean run: %v", rec)
	}
	if cov := rec["criteria"].(map[string]any)["covered"].([]any); len(cov) != 1 || cov[0] != "AR-AC-0001" {
		t.Fatalf("criteria: %v", rec["criteria"])
	}
	id := rec["id"].(string)
	for _, f := range []string{"run.json", "unit.log", "slow.log"} {
		if _, err := os.Stat(filepath.Join(dir, ".agentready", "state", "runs", id, f)); err != nil {
			t.Fatalf("run file %s: %v", f, err)
		}
	}
	// A dirty tree: recorded, marked, not evidence.
	testkit.WriteFile(t, dir, "scratch.txt", "x\n")
	res = r.Must(t, "verify", "--profile", "feature", "--json")
	rec = data(t, res)
	if rec["dirty"] != true || rec["evidence"] != false || rec["result"] != "pass" {
		t.Fatalf("a dirty run is not evidence: %v", rec)
	}
	if out := r.Must(t, "verify", "--profile", "feature").Stdout; !strings.Contains(out, "is information, not evidence") {
		t.Fatal(out)
	}
	if res := r.Run("verify", "--gate", "nope"); res.Code != 9 || !strings.Contains(res.Stderr, "unit, slow, env") {
		t.Fatalf("unknown gate: %d %s", res.Code, res.Stderr)
	}
	if res := r.Run("verify", "--profile", "nightly"); res.Code != 2 {
		t.Fatalf("unknown profile: %d %s", res.Code, res.Stderr)
	}
}

func errCodeOf(t *testing.T, res testkit.Result) string {
	t.Helper()
	e, _ := res.JSON(t)["error"].(map[string]any)
	c, _ := e["code"].(string)
	return c
}

func TestAR_AC_04191_PassingFullVerificationSetsLastKnownGood(t *testing.T) {
	r, dir := verifyProject(t)
	setTop(t, dir, "gates", `gates:
    - {id: unit, run: "cat reports/pass.json", parser: gotest}
    - {id: scan, run: "true"}`)
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [unit]\n    merge: [unit, scan]")
	setTop(t, dir, "tests", "tests:\n    globs: [\"**/*_test.sh\"]\n    criterion_pattern: AR[-_]AC[-_][0-9]{4,}")
	head := testkit.Git(t, dir, "rev-parse", "HEAD")
	// Not every gate ran: no last known good yet.
	r.Must(t, "verify")
	if lkg := data(t, r.Must(t, "status", "--json"))["last_known_good"]; lkg != "" {
		t.Fatalf("a partial run sets nothing: %v", lkg)
	}
	res := r.Must(t, "verify", "--profile", "merge", "--json")
	rec := data(t, res)
	if rec["last_known_good"] != true || rec["full"] != true {
		t.Fatalf("a full clean pass: %v", rec)
	}
	// The gate without a parser passed, so the fallback scan of the test files covers AR-AC-0002.
	if cov := rec["criteria"].(map[string]any)["covered"].([]any); len(cov) != 2 || cov[1] != "AR-AC-0002" {
		t.Fatalf("fallback scan: %v", rec["criteria"])
	}
	st := data(t, r.Must(t, "status", "--json"))
	if st["last_known_good"] != head[:7] {
		t.Fatalf("status shows the last known good: %v, head %s", st["last_known_good"], head)
	}
	if out := r.Must(t, "status").Stdout; !strings.Contains(out, "last known good "+head[:7]) {
		t.Fatal(out)
	}
}

func TestAR_AC_04221_RatchetComparesWithTheTargetBranch(t *testing.T) {
	r, dir := verifyProject(t)
	setTop(t, dir, "gates", `gates:
    - {id: unit, run: "cp reports/cover-50.out \"$AGENTREADY_REPORT_DIR/cover.out\"", coverage: {format: gocover, report: cover.out, min: 20, ratchet: true}}`)
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [unit]")
	rec := data(t, r.Must(t, "verify", "--json"))
	if g := rec["gates"].([]any)[0].(map[string]any); g["coverage"] != 50.0 || rec["last_known_good"] != true {
		t.Fatalf("coverage on main: %v", rec)
	}
	testkit.Git(t, dir, "switch", "-q", "-c", "feat/p01-less")
	setTop(t, dir, "gates", `gates:
    - {id: unit, run: "cp reports/cover-25.out \"$AGENTREADY_REPORT_DIR/cover.out\"", coverage: {format: gocover, report: cover.out, min: 20, ratchet: true}}`)
	res := r.Run("verify")
	if res.Code != 1 || !strings.Contains(res.Stdout, "coverage 25% is below 50% at the target branch's last known good") {
		t.Fatalf("ratchet: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
}

func TestAR_AC_04231_FlakyGateIsRecordedWithTheDifferingTests(t *testing.T) {
	r, dir := verifyProject(t)
	mark := filepath.Join(t.TempDir(), "ran-once")
	setTop(t, dir, "gates", `gates:
    - {id: unit, run: 'if [ -f "$MARK" ]; then cat reports/pass.json; else touch "$MARK"; cat reports/fail.json; exit 1; fi', parser: gotest, env: {MARK: "`+filepath.ToSlash(mark)+`"}}`)
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [unit]")
	if res := r.Run("verify"); res.Code != 1 {
		t.Fatalf("first run fails: %d %s", res.Code, res.Stdout)
	}
	res := r.Must(t, "verify", "--json")
	rec := data(t, res)
	g := rec["gates"].([]any)[0].(map[string]any)
	if rec["flaky"] != true || g["flaky"] != true || g["flaky_with"] != "AR-RUN-0001" {
		t.Fatalf("flaky: %v", rec)
	}
	if tests := g["flaky_tests"].([]any); len(tests) != 1 || tests[0] != "demo.TestOther" {
		t.Fatalf("differing tests: %v", g["flaky_tests"])
	}
	inbox, err := os.ReadFile(filepath.Join(dir, ".agentready", "state", "inbox.jsonl"))
	if err != nil || !strings.Contains(string(inbox), "known-issue") || !strings.Contains(string(inbox), "demo.TestOther") {
		t.Fatalf("known-issue candidate: %s %v", inbox, err)
	}
	found := false
	for _, ev := range readEvents(t, dir) {
		if ev["type"] == "flaky.detected" {
			found = true
		}
	}
	if !found {
		t.Fatal("flaky.detected is recorded")
	}
	if out := r.Must(t, "verify").Stdout; strings.Contains(out, "FLAKY") {
		t.Fatalf("two passes in a row are not flaky:\n%s", out)
	}
}

func TestAR_AC_04261_RunStoresToolVersionsAndEnvCheckComparesPins(t *testing.T) {
	r, dir := verifyProject(t)
	setTop(t, dir, "gates", "gates:\n    - {id: unit, run: \"true\"}")
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [unit]")
	setTop(t, dir, "env", `env:
    tools:
        - {name: fake, version_cmd: "echo fake version v1.2.3", pin: "1.3"}
        - {name: git, version_cmd: "git --version", pin: ""}`)
	rec := data(t, r.Must(t, "verify", "--json"))
	tools := rec["tools"].([]any)
	if len(tools) != 2 || tools[0].(map[string]any)["version"] != "1.2.3" || tools[0].(map[string]any)["matches"] != false {
		t.Fatalf("tool versions: %v", tools)
	}
	res := r.Run("env", "check")
	if res.Code != 1 || !strings.Contains(res.Stdout, "DIFFERS  fake") || !strings.Contains(res.Stderr, "fake 1.2.3, pinned 1.3") {
		t.Fatalf("env check: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	setTop(t, dir, "env", "env:\n    tools:\n        - {name: fake, version_cmd: \"echo fake version v1.2.3\", pin: \"1.2\"}")
	if out := r.Must(t, "env", "check").Stdout; !strings.Contains(out, "ok       fake") {
		t.Fatal(out)
	}
}

// TestAGateNamedTwiceRunsOnceAndIsNotEveryGate: --gate a --gate a with two gates configured runs a once and is not a
// run of every gate, so it records no last known good although the other gate never ran.
func TestAGateNamedTwiceRunsOnceAndIsNotEveryGate(t *testing.T) {
	r, dir := verifyProject(t)
	setTop(t, dir, "gates", "gates:\n    - {id: a, run: \"true\"}\n    - {id: b, run: \"false\"}")
	rec := data(t, r.Must(t, "verify", "--gate", "a", "--gate", "a", "--json"))
	if gates := rec["gates"].([]any); len(gates) != 1 || rec["full"] != false || rec["last_known_good"] != false {
		t.Fatalf("a gate named twice: %d gates, full %v, last known good %v", len(gates), rec["full"], rec["last_known_good"])
	}
}

// TestAFailedGateKeepsItsExitCodeInTheSummary: a gate whose command failed and whose coverage report is then missing
// still says that the command failed, not only that the report is missing.
func TestAFailedGateKeepsItsExitCodeInTheSummary(t *testing.T) {
	r, dir := verifyProject(t)
	setTop(t, dir, "gates", "gates:\n    - {id: unit, run: \"exit 3\", coverage: {format: gocover, report: none.out}}")
	res := r.Run("verify", "--gate", "unit", "--json")
	g := data(t, res)["gates"].([]any)[0].(map[string]any)
	if s := g["summary"].(string); g["result"] != "fail" || !strings.Contains(s, "exit code 3") || !strings.Contains(s, "coverage report none.out not found") {
		t.Fatalf("summary: %v %q", g["result"], s)
	}
}
