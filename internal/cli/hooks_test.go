package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/testkit"
)

// gitTry runs git in dir without failing the test and returns the exit code and both streams.
func gitTry(t *testing.T, dir string, args ...string) (int, string) {
	t.Helper()
	res, err := platform.Run(platform.Cmd{Args: append([]string{"git"}, args...), Dir: dir, Extra: []string{"LC_ALL=C"}, Timeout: time.Minute})
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return res.ExitCode, string(res.Stdout) + string(res.Stderr)
}

// hooksProject is an initialised repository with the hooks installed and no plan.
func hooksProject(t *testing.T, before func(dir string)) (*testkit.Runner, string) {
	t.Helper()
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	if before != nil {
		before(dir)
	}
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init")
	return r, dir
}

func hooksStatus(t *testing.T, r *testkit.Runner) map[string]any {
	t.Helper()
	return data(t, r.Must(t, "hooks", "status", "--json"))
}

func hookStates(t *testing.T, r *testkit.Runner) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, h := range hooksStatus(t, r)["hooks"].([]any) {
		m := h.(map[string]any)
		out[m["name"].(string)] = m["state"].(string)
	}
	return out
}

func gitHooksDir(t *testing.T, dir string) string {
	t.Helper()
	return testkit.Git(t, dir, "rev-parse", "--path-format=absolute", "--git-path", "hooks")
}

func writeHook(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// script writes a shell script that git runs through its own sh, also on Windows, and returns its path as sh reads it.
func script(t *testing.T, path, body string) string {
	t.Helper()
	writeHook(t, path, body)
	return "'" + filepath.ToSlash(path) + "'"
}

func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the shell scripts used as foreign hooks here are POSIX")
	}
}

func TestAR_AC_01042_InitInstallsTheHooksAndDoctorWarnsWithout(t *testing.T) {
	r, _ := hooksProject(t, nil)
	st := hooksStatus(t, r)
	if st["installed"] != true || st["healthy"] != true {
		t.Fatalf("installed by init: %v", st)
	}
	states := hookStates(t, r)
	for _, n := range []string{"pre-commit", "commit-msg", "pre-merge-commit", "reference-transaction", "post-commit", "pre-push"} {
		if states[n] != "ok" {
			t.Fatalf("%s: %v", n, states)
		}
	}
	if b := st["protection_bases"].(map[string]any); b["main"] == nil {
		t.Fatalf("the first installation records the base of main: %v", st)
	}

	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r2 := &testkit.Runner{Dir: dir}
	r2.Must(t, "init", "--no-hooks")
	if hooksStatus(t, r2)["installed"] != false {
		t.Fatal("--no-hooks installs nothing")
	}
	if doc := r2.Run("doctor").Stdout; !strings.Contains(doc, "agentready hooks install") {
		t.Fatalf("doctor names the command:\n%s", doc)
	}
}

func TestAR_AC_01052_AnExistingHookIsBackedUpAndChained(t *testing.T) {
	skipOnWindows(t)
	r, dir := hooksProject(t, func(dir string) {
		writeHook(t, filepath.Join(dir, ".git", "hooks", "pre-commit"), `echo ran >> "$(git rev-parse --show-toplevel)/.git/chained.log"`)
	})
	hd := gitHooksDir(t, dir)
	if b, _ := os.ReadFile(filepath.Join(hd, "pre-commit.agentready-chained")); !strings.Contains(string(b), "chained.log") {
		t.Fatalf("the foreign hook is kept as the chained hook: %q", b)
	}
	backups, _ := filepath.Glob(filepath.Join(dir, ".agentready", "state", "backups", "hooks", "pre-commit.*"))
	if len(backups) != 1 {
		t.Fatalf("one backup in the vault: %v", backups)
	}
	if st := hooksStatus(t, r); !strings.Contains(strings.Join(strs(st["chained"]), ","), "pre-commit") {
		t.Fatalf("status shows the chain: %v", st["chained"])
	}
	testkit.Git(t, dir, "checkout", "-q", "-b", "scratch")
	testkit.WriteFile(t, dir, "a.txt", "a\n")
	testkit.Git(t, dir, "add", "a.txt")
	testkit.Git(t, dir, "commit", "-q", "-m", "chore: a")
	if b, _ := os.ReadFile(filepath.Join(dir, ".git", "chained.log")); string(b) != "ran\n" {
		t.Fatalf("the chained hook ran once before the checks: %q", b)
	}
	// A refusing chained hook refuses the commit.
	writeHook(t, filepath.Join(hd, "pre-commit.agentready-chained"), "exit 3")
	testkit.WriteFile(t, dir, "b.txt", "b\n")
	testkit.Git(t, dir, "add", "b.txt")
	if code, out := gitTry(t, dir, "commit", "-q", "-m", "chore: b"); code == 0 || !strings.Contains(out, "AR-E0960") {
		t.Fatalf("a refusing chained hook: %d %s", code, out)
	}
}

func TestAR_AC_01112_DoctorReportsAndRepairsBrokenHooks(t *testing.T) {
	r, dir := hooksProject(t, nil)
	hd := gitHooksDir(t, dir)
	if err := os.Remove(filepath.Join(hd, "pre-push")); err != nil {
		t.Fatal(err)
	}
	writeHook(t, filepath.Join(hd, "commit-msg"), "exit 0")
	states := hookStates(t, r)
	if states["pre-push"] != "missing" || states["commit-msg"] != "modified" {
		t.Fatalf("states: %v", states)
	}
	res := r.Run("doctor")
	if res.Code == 0 || !strings.Contains(res.Stdout, "pre-push missing") || !strings.Contains(res.Stdout, "agentready hooks repair") {
		t.Fatalf("doctor: %d\n%s", res.Code, res.Stdout)
	}
	r.Must(t, "hooks", "repair")
	for n, s := range hookStates(t, r) {
		if s != "ok" {
			t.Fatalf("after repair %s is %s", n, s)
		}
	}
}

func TestAR_AC_09161_AMovedEngineFailsClosed(t *testing.T) {
	skipOnWindows(t)
	r, dir := hooksProject(t, nil)
	// Install with an engine that is then removed.
	moved := filepath.Join(t.TempDir(), "agentready")
	b, err := os.ReadFile(testkit.EngineBinary(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(moved, b, 0o755); err != nil {
		t.Fatal(err)
	}
	r.Env = map[string]string{"AGENTREADY_ENGINE": moved}
	r.Must(t, "hooks", "repair")
	if st := hooksStatus(t, r); st["engine"] != moved {
		t.Fatalf("the shims name the engine: %v", st["engine"])
	}
	testkit.Git(t, dir, "checkout", "-q", "-b", "scratch")
	_ = os.Remove(moved)
	// Another agentready on the PATH that would accept everything is never used.
	fake := t.TempDir()
	writeHook(t, filepath.Join(fake, "agentready"), "exit 0")
	t.Setenv("PATH", fake+string(os.PathListSeparator)+os.Getenv("PATH"))
	testkit.WriteFile(t, dir, "a.txt", "a\n")
	testkit.Git(t, dir, "add", "a.txt")
	code, out := gitTry(t, dir, "commit", "-q", "-m", "chore: a")
	if code == 0 || !strings.Contains(out, moved) {
		t.Fatalf("a commit with the engine gone: %d %s", code, out)
	}
	if states := hookStates(t, r); states["pre-commit"] != "engine-missing" {
		t.Fatalf("status names the cause: %v", states)
	}
}

func TestAR_AC_09162_ReplaceIsHumanAndBacksUpTheForeignHook(t *testing.T) {
	skipOnWindows(t)
	r, dir := hooksProject(t, func(dir string) {
		writeHook(t, filepath.Join(dir, ".git", "hooks", "pre-push"), "exit 0")
	})
	agent := &testkit.Runner{Dir: dir, Env: map[string]string{"AGENTREADY_AGENT": "1"}}
	if res := agent.Run("hooks", "install", "--replace"); res.Code != 5 || !strings.Contains(res.Stderr, "run in their own terminal: agentready hooks install --replace\n") {
		t.Fatalf("--replace outside the human channel, naming the command with its flag: %d %s", res.Code, res.Stderr)
	}
	if res := r.RunHuman("hooks", "install", "--replace"); res.Code != 0 {
		t.Fatalf("human --replace: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	hd := gitHooksDir(t, dir)
	if _, err := os.Stat(filepath.Join(hd, "pre-push.agentready-chained")); err == nil {
		t.Fatal("a replaced hook no longer runs")
	}
	backups, _ := filepath.Glob(filepath.Join(dir, ".agentready", "state", "backups", "hooks", "pre-push.*"))
	if len(backups) == 0 {
		t.Fatal("the replaced hook is in the backups")
	}
	if !strings.Contains(r.Must(t, "log", "show", "--type", "protection.started").Stdout, "main") {
		t.Fatal("the bases are recorded")
	}
}

func TestAR_AC_01012_VaultFilesCannotBeCommitted(t *testing.T) {
	_, dir := hooksProject(t, nil)
	testkit.Git(t, dir, "checkout", "-q", "-b", "scratch")
	// The vault is ignored and is a repository of its own, so the file is put in the index directly.
	blob := testkit.Git(t, dir, "hash-object", "-w", filepath.Join(dir, ".agentready", "config.yaml"))
	testkit.Git(t, dir, "update-index", "--add", "--cacheinfo", "100644,"+blob+",.agentready/config.yaml")
	code, out := gitTry(t, dir, "commit", "-q", "-m", "chore: vault")
	if code == 0 || !strings.Contains(out, "AR-E0951") || !strings.Contains(out, ".agentready/config.yaml") {
		t.Fatalf("staged vault file: %d %s", code, out)
	}
}

func TestAR_AC_09042_NoVerifyDoesNotMoveAProtectedBranch(t *testing.T) {
	_, dir := hooksProject(t, nil)
	before := testkit.Git(t, dir, "rev-parse", "main")
	code, out := gitTry(t, dir, "commit", "-q", "--no-verify", "--allow-empty", "-m", "feat: straight to main")
	if code == 0 || !strings.Contains(out, "AR-E0956") {
		t.Fatalf("--no-verify on main: %d %s", code, out)
	}
	if after := testkit.Git(t, dir, "rev-parse", "main"); after != before {
		t.Fatalf("main moved: %s -> %s", before, after)
	}
}

func TestAR_AC_09041_ACommitOnAProtectedBranchIsRefused(t *testing.T) {
	_, dir := hooksProject(t, nil)
	testkit.WriteFile(t, dir, "a.txt", "a\n")
	testkit.Git(t, dir, "add", "a.txt")
	code, out := gitTry(t, dir, "commit", "-q", "-m", "feat: a")
	if code == 0 || !strings.Contains(out, "AR-E0950") {
		t.Fatalf("commit on main: %d %s", code, out)
	}
}

func TestAR_AC_09043_ResetsForceMovesAndDeletionsAreRefused(t *testing.T) {
	_, dir := hooksProject(t, nil)
	main := testkit.Git(t, dir, "rev-parse", "main")
	testkit.Git(t, dir, "checkout", "-q", "-b", "feat/x")
	testkit.Git(t, dir, "-c", "core.hooksPath="+os.DevNull, "commit", "-q", "--allow-empty", "-m", "feat: x")
	for _, args := range [][]string{
		{"branch", "-f", "main", "feat/x"},
		{"update-ref", "-d", "refs/heads/main"},
		{"branch", "-D", "main"},
		{"push", ".", "HEAD:main"}, // a fast-forward that no remote vouches for
	} {
		if code, out := gitTry(t, dir, args...); code == 0 || (!strings.Contains(out, "AR-E0956") && !strings.Contains(out, "AR-E0957")) {
			t.Fatalf("git %v: %d %s", args, code, out)
		}
	}
	if got := testkit.Git(t, dir, "rev-parse", "main"); got != main {
		t.Fatalf("main moved to %s", got)
	}
	testkit.Git(t, dir, "tag", "v1")
	if code, out := gitTry(t, dir, "tag", "-d", "v1"); code == 0 || !strings.Contains(out, "AR-E0956") {
		t.Fatalf("tag deletion: %d %s", code, out)
	}
}

func TestAR_AC_00021_TheReferenceTransactionFastPathIsQuick(t *testing.T) {
	_, dir := hooksProject(t, nil)
	bin := testkit.EngineBinary(t)
	in := strings.Repeat("0", 40) + " " + strings.Repeat("a", 40) + " ORIG_HEAD\n"
	run := func() time.Duration {
		start := time.Now()
		res, err := platform.Run(platform.Cmd{Args: []string{bin, "hook", "reference-transaction", "prepared"}, Dir: dir, Stdin: strings.NewReader(in), Timeout: time.Minute})
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("hook: %v %d %s", err, res.ExitCode, res.Stderr)
		}
		return time.Since(start)
	}
	// AR-NFR-0002: at most 100 ms on Linux and macOS and 200 ms on Windows, where starting a process and git costs
	// more, process start included; measured as the median of 50 runs, as the quality plan says. The median is what
	// the code costs: a real slowdown moves every run, and so the median, while a few runs that wait for a busy
	// machine (the export runs the command-line tests in four parts side by side) do not decide.
	limit := 100 * time.Millisecond
	if runtime.GOOS == "windows" {
		limit = 200 * time.Millisecond
	}
	if os.Getenv(testkit.CoverDirEnv) != "" {
		limit *= 2 // this engine counts coverage and writes it to a file as it ends; the product does neither
	}
	run() // warm the file cache
	runs := make([]time.Duration, 50)
	for i := range runs {
		runs[i] = run()
	}
	slices.Sort(runs)
	if med := (runs[24] + runs[25]) / 2; med > limit {
		t.Fatalf("the fast path takes %v (median of %d runs; fastest %v, slowest %v), more than %v", med, len(runs), runs[0], runs[len(runs)-1], limit)
	}
}

// workProject is a started task on its feature branch, with the hooks installed by init.
func workProject(t *testing.T) *project {
	t.Helper()
	p := newProject(t, true)
	p.session(t)
	p.r.Must(t, "feature", "start", p.feat)
	p.r.Must(t, "task", "start", p.task)
	return p
}

func TestAR_AC_09051_ATaskCommitNeedsItsTrailerAndMergesAreExempt(t *testing.T) {
	p := workProject(t)
	testkit.WriteFile(t, p.dir, "internal/auth/a.go", "package auth\n")
	testkit.Git(t, p.dir, "add", "-A")
	code, out := gitTry(t, p.dir, "commit", "-q", "-m", "feat(auth): a")
	if code == 0 || !strings.Contains(out, "AR-E0955") || !strings.Contains(out, "Refs") {
		t.Fatalf("no trailer: %d %s", code, out)
	}
	// Lines that look like comments stay in a message given with -m, so a trailer in front of them is not the last block.
	if code, out := gitTry(t, p.dir, "commit", "-q", "-m", "feat(auth): a\n\nRefs: "+p.task+"\n# ------------------------ >8 ------------------------\n\nmore"); code == 0 || !strings.Contains(out, "AR-E0955") {
		t.Fatalf("a trailer hidden from git: %d %s", code, out)
	}
	if code, out := gitTry(t, p.dir, "commit", "-q", "-m", "feat(auth): a\n\nRefs: AR-TASK-0999"); code == 0 || !strings.Contains(out, "AR-E0955") {
		t.Fatalf("a task of no feature: %d %s", code, out)
	}
	if code, out := gitTry(t, p.dir, "commit", "-q", "-m", "Added a"); code == 0 || !strings.Contains(out, "AR-E0954") {
		t.Fatalf("message policy: %d %s", code, out)
	}
	commit(t, p.dir, "feat(auth): a", p.task)
	// A merge commit git writes is exempt.
	testkit.Git(t, p.dir, "checkout", "-q", "-b", "side")
	testkit.WriteFile(t, p.dir, "internal/auth/b.go", "package auth\n")
	commit(t, p.dir, "feat(auth): b", "")
	testkit.Git(t, p.dir, "checkout", "-q", p.branch)
	testkit.WriteFile(t, p.dir, "internal/auth/c.go", "package auth\n")
	commit(t, p.dir, "feat(auth): c", p.task)
	if code, out := gitTry(t, p.dir, "merge", "-q", "--no-ff", "--no-edit", "side"); code != 0 {
		t.Fatalf("merge commit: %d %s", code, out)
	}
}

func TestAR_AC_04082_PostCommitLinksTheCommitAndRenewsTheLease(t *testing.T) {
	p := workProject(t)
	testkit.WriteFile(t, p.dir, "internal/auth/a.go", "package auth\n")
	commit(t, p.dir, "feat(auth): a", p.task)
	head := testkit.Git(t, p.dir, "rev-parse", "HEAD")
	linked := p.r.Must(t, "log", "show", "--type", "commit.linked", "--json").Stdout
	if !strings.Contains(linked, head) || !strings.Contains(linked, p.task) {
		t.Fatalf("commit.linked: %s", linked)
	}
	if !strings.Contains(p.r.Must(t, "log", "show", "--type", "lease.renewed").Stdout, p.task) {
		t.Fatal("the lease is renewed")
	}
}

func TestAR_AC_09183_ADeletionNeedsAnApprovedRequest(t *testing.T) {
	p := newRequestProject(t)
	testkit.WriteFile(t, p.dir, "docs/old.md", "# Old\n")
	commit(t, p.dir, "docs: old page", p.task)
	testkit.Git(t, p.dir, "rm", "-q", "docs/old.md")
	code, out := gitTry(t, p.dir, "commit", "-q", "-m", "docs: remove\n\nRefs: "+p.task)
	if code == 0 || !strings.Contains(out, "AR-E0953") || !strings.Contains(out, "docs/old.md") {
		t.Fatalf("an unrequested deletion: %d %s", code, out)
	}
	testkit.Git(t, p.dir, "reset", "-q", "HEAD", "--", "docs/old.md")
	testkit.Git(t, p.dir, "checkout", "-q", "--", "docs/old.md")
	id, _ := p.file(t, "delete-file", "docs/old.md", "--reason", "superseded")
	p.approve(t, id)
	p.r.Must(t, "request", "run", id)
	commit(t, p.dir, "docs: remove the old page", p.task)
	p.r.Must(t, "run", "--", "true")
	if s := p.status(t, id); s != "consumed" {
		t.Fatalf("the commit consumes the request: %s", s)
	}
}

func TestAR_AC_10041_AStagedSecretIsRefused(t *testing.T) {
	p := workProject(t)
	secret := "gh" + "p_" + strings.Repeat("Ab3", 12) // built at run time; never committed as a literal
	testkit.WriteFile(t, p.dir, "internal/auth/key.go", "package auth\n\nconst k = \""+secret+"\"\n")
	testkit.Git(t, p.dir, "add", "-A")
	code, out := gitTry(t, p.dir, "commit", "-q", "-m", "feat(auth): key\n\nRefs: "+p.task)
	if code == 0 || !strings.Contains(out, "AR-E0952") || !strings.Contains(out, "internal/auth/key.go:3") || strings.Contains(out, secret) {
		t.Fatalf("a staged secret: %d %s", code, out)
	}
	// The allowlist names the path, rule and hash; the value itself never appears.
	sum := regexp.MustCompile(`sha256:([0-9a-f]{64})`).FindStringSubmatch(out)[1]
	writeVault(t, p.dir, "kit/overrides/secrets-allow.yaml", "allow:\n- path: internal/auth/key.go\n  rule: SEC-GITHUB-TOKEN\n  hash: sha256:"+sum+"\n")
	if code, out2 := gitTry(t, p.dir, "commit", "-q", "-m", "feat(auth): key\n\nRefs: "+p.task); code != 0 {
		t.Fatalf("an allowed value: %d %s\nfirst: %s\nallow: %s", code, out2, out, vaultFile(t, p.dir, "kit/overrides/secrets-allow.yaml"))
	}
	// The inline marker exempts a line.
	testkit.WriteFile(t, p.dir, "internal/auth/fixture.go", "package auth\n\nconst f = \""+secret+"x\" // agentready:allow-secret SEC-GITHUB-TOKEN\n")
	commit(t, p.dir, "test(auth): fixture", p.task)
}

func TestAR_AC_09171_PushRefusesForceDeletionAndUnaccountedCommits(t *testing.T) {
	r, dir := hooksProject(t, nil)
	remote := t.TempDir()
	testkit.Git(t, remote, "init", "-q", "--bare")
	testkit.Git(t, dir, "remote", "add", "origin", remote)
	base := hooksStatus(t, r)["protection_bases"].(map[string]any)["main"].(string)
	testkit.Git(t, dir, "push", "-q", "origin", "main") // history up to the base
	r.Must(t, "hooks", "install")
	if got := hooksStatus(t, r)["protection_bases"].(map[string]any)["main"]; got != base {
		t.Fatalf("a later install moved the base: %v", got)
	}
	testkit.Git(t, dir, "checkout", "-q", "-b", "feat/x")
	testkit.Git(t, dir, "-c", "core.hooksPath="+os.DevNull, "commit", "-q", "--allow-empty", "-m", "feat: x")
	if code, out := gitTry(t, dir, "push", "-q", "origin", "feat/x:main"); code == 0 || !strings.Contains(out, "AR-E0957") {
		t.Fatalf("an unaccounted commit on main: %d %s", code, out)
	}
	testkit.Git(t, dir, "checkout", "-q", "--orphan", "other")
	testkit.Git(t, dir, "-c", "core.hooksPath="+os.DevNull, "commit", "-q", "--allow-empty", "-m", "chore: other")
	if code, out := gitTry(t, dir, "push", "-q", "--force", "origin", "other:main"); code == 0 || !strings.Contains(out, "AR-E0957") {
		t.Fatalf("a force push: %d %s", code, out)
	}
	if code, out := gitTry(t, dir, "push", "-q", "origin", ":main"); code == 0 || !strings.Contains(out, "AR-E0957") {
		t.Fatalf("a deletion: %d %s", code, out)
	}
	if code, out := gitTry(t, dir, "push", "-q", "origin", "feat/x"); code != 0 {
		t.Fatalf("a feature branch pushes: %d %s", code, out)
	}
}

func TestAR_AC_09173_ANewlyProtectedBranchGetsItsBaseAtPolicyAcceptance(t *testing.T) {
	r, dir := hooksProject(t, nil)
	testkit.Git(t, dir, "branch", "release")
	cfg := vaultFile(t, dir, "config.yaml")
	writeVault(t, dir, "config.yaml", strings.Replace(cfg, "protected_branches:\n        - auto", "protected_branches:\n        - auto\n        - release", 1))
	testkit.AcceptPolicy(t, dir, r.Clock)
	r.Must(t, "new", "plan", "--mode", "new", "--title", "Next", "--goal", "Any changing command adopts the policy")
	bases := hooksStatus(t, r)["protection_bases"].(map[string]any)
	if bases["release"] != testkit.Git(t, dir, "rev-parse", "release") {
		t.Fatalf("release base: %v", bases)
	}
	remote := t.TempDir()
	testkit.Git(t, remote, "init", "-q", "--bare")
	testkit.Git(t, dir, "remote", "add", "origin", remote)
	if code, out := gitTry(t, dir, "push", "-q", "origin", "release"); code != 0 {
		t.Fatalf("the history up to the base is pushed: %d %s", code, out)
	}
	testkit.Git(t, dir, "checkout", "-q", "release")
	testkit.Git(t, dir, "-c", "core.hooksPath="+os.DevNull, "commit", "-q", "--allow-empty", "-m", "chore: without a token")
	if code, out := gitTry(t, dir, "push", "-q", "origin", "release"); code == 0 || !strings.Contains(out, "AR-E0957") {
		t.Fatalf("a later commit without a merge token: %d %s", code, out)
	}
}

func TestAR_AC_00171_HookManagersCoexist(t *testing.T) {
	for _, m := range []struct{ name, file string }{{"husky", ".husky/pre-commit"}, {"lefthook", "lefthook.yml"}, {"pre-commit", ".pre-commit-config.yaml"}} {
		t.Run(m.name, func(t *testing.T) {
			r, _ := hooksProject(t, func(dir string) {
				testkit.WriteFile(t, dir, m.file, "# "+m.name+"\n")
				testkit.Git(t, dir, "add", "-A")
				testkit.Git(t, dir, "commit", "-q", "-m", "chore: "+m.name)
			})
			st := hooksStatus(t, r)
			b, _ := json.Marshal(st["managers"])
			if !strings.Contains(string(b), `"`+m.name+`"`) || len(strs(st["snippets"])) == 0 || st["installed"] != true {
				t.Fatalf("%s: %v", m.name, st)
			}
		})
	}
}

func TestAR_AC_04052_RefsAgentReadyAreNeverPushed(t *testing.T) {
	_, dir := hooksProject(t, nil)
	remote := t.TempDir()
	testkit.Git(t, remote, "init", "-q", "--bare")
	testkit.Git(t, dir, "remote", "add", "origin", remote)
	for _, ref := range []string{"refs/agentready/x", "refs/agentready/wip/AR-TASK-0001"} {
		if code, out := gitTry(t, dir, "push", "-q", "origin", "HEAD:"+ref); code == 0 || !strings.Contains(out, "AR-E0957") {
			t.Fatalf("%s: %d %s", ref, code, out)
		}
	}
	if out := testkit.Git(t, remote, "for-each-ref", "refs/agentready/"); out != "" {
		t.Fatalf("the remote got %s", out)
	}
}
