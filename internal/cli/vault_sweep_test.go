package cli_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/testkit"
)

// porcelain is what git reports as changed or untracked in the project, the vault excluded.
func porcelain(t *testing.T, dir string) string {
	t.Helper()
	return testkit.Git(t, dir, "status", "--porcelain", "--untracked-files=all")
}

func vaultCommits(t *testing.T, dir string) int {
	t.Helper()
	out := testkit.Git(t, filepath.Join(dir, ".agentready"), "rev-list", "--count", "HEAD")
	n := 0
	for _, c := range out {
		n = n*10 + int(c-'0')
	}
	return n
}

// vaultOf is the vault doctor reports from a folder.
func vaultOf(t *testing.T, from string) string {
	t.Helper()
	res := (&testkit.Runner{Dir: from}).Run("doctor", "--json")
	checks, _ := res.JSON(t)["data"].([]any)
	for _, c := range checks {
		m := c.(map[string]any)
		if m["name"] == "vault" {
			return m["detail"].(string)
		}
	}
	t.Fatalf("doctor from %s names no vault: %s", from, res.Stdout)
	return ""
}

func TestAR_AC_01011_TheVaultIsANestedRepositoryExcludedFromTheProject(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	testkit.WriteFile(t, dir, ".gitignore", "bin/\n")
	testkit.Git(t, dir, "add", ".gitignore")
	testkit.Git(t, dir, "commit", "-q", "-m", "chore: ignore builds")
	before, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	(&testkit.Runner{Dir: dir}).Must(t, "init")
	if got := testkit.Git(t, filepath.Join(dir, ".agentready"), "rev-parse", "--show-toplevel"); filepath.Base(got) != ".agentready" {
		t.Fatalf("the vault is not its own repository: %s", got)
	}
	ex, _ := os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if n := strings.Count(string(ex), "/.agentready/\n"); n != 1 {
		t.Fatalf("exclude must hold exactly one /.agentready/ line, has %d:\n%s", n, ex)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); string(after) != string(before) {
		t.Fatalf(".gitignore changed: %q", after)
	}
	if st := porcelain(t, dir); st != "" {
		t.Fatalf("the project shows changes: %q", st)
	}
	// A second run keeps one exclude line.
	(&testkit.Runner{Dir: dir}).Must(t, "init")
	ex, _ = os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if n := strings.Count(string(ex), "/.agentready/\n"); n != 1 {
		t.Fatalf("after a second init: %d lines", n)
	}
}

func TestAR_AC_01021_ANewVaultHoldsExactlyTheCanonicalEntries(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	(&testkit.Runner{Dir: dir}).Must(t, "init")
	entries, _ := os.ReadDir(filepath.Join(dir, ".agentready"))
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	sort.Strings(got)
	want := []string{".git", ".gitignore", "AGENTREADY.md", "config.yaml", "kit", "memory", "plans", "records", "specs", "state", "views"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("vault entries:\n got %v\nwant %v", got, want)
	}
}

func TestAR_AC_01022_DoctorNamesAnUnknownEntryInTheVault(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	writeVault(t, dir, "scratch.txt", "left here by hand\n")
	res := r.Run("doctor")
	if res.Code != 0 || !strings.Contains(res.Stdout, "warn  vault layout") || !strings.Contains(res.Stdout, "scratch.txt") {
		t.Fatalf("doctor must warn about scratch.txt: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
}

func TestAR_AC_01031_TheRootFileIsShortAndNamesThePathsButNoWorkItems(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	r.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer")
	text := vaultFile(t, dir, "AGENTREADY.md")
	if n := strings.Count(text, "\n"); n > 60 {
		t.Fatalf("AGENTREADY.md has %d lines", n)
	}
	for _, p := range []string{"memory/INDEX.md", "config.yaml", "plans/", "records/", "kit/skills"} {
		if !strings.Contains(text, p) {
			t.Errorf("AGENTREADY.md does not name %s", p)
		}
	}
	for _, id := range []string{"AR-TASK-", "AR-FEAT-", "AR-SES-"} {
		if strings.Contains(text, id) {
			t.Errorf("AGENTREADY.md names a work item (%s)", id)
		}
	}
}

func TestAR_AC_01041_InitInAnEmptyFolderARefusedFolderAndADryRun(t *testing.T) {
	testkit.Isolate(t)
	empty := t.TempDir()
	r := &testkit.Runner{Dir: empty}
	res := r.Must(t, "init", "--json")
	if d := data(t, res); d["default_branch"] != "main" || d["mode"] != "new" {
		t.Fatalf("report: %v", d)
	}
	if b := testkit.Git(t, empty, "branch", "--show-current"); b != "main" {
		t.Fatalf("branch %q", b)
	}
	r.Must(t, "config", "validate")

	files := t.TempDir()
	testkit.WriteFile(t, files, "notes.txt", "hello")
	if res := (&testkit.Runner{Dir: files}).Run("init"); res.Code != 5 {
		t.Fatalf("files without a commit: exit %d", res.Code)
	}
	if entries, _ := os.ReadDir(files); len(entries) != 1 {
		t.Fatalf("a refused init wrote files: %d entries", len(entries))
	}

	dry := t.TempDir()
	res = (&testkit.Runner{Dir: dry}).Must(t, "init", "--dry-run")
	for _, w := range []string{".git/ (a new git repository on main)", "an empty root commit", ".git/info/exclude", ".agentready/config.yaml",
		".agentready/AGENTREADY.md", ".agentready/memory/INDEX.md", ".agentready/specs/requirements/", ".git/hooks/"} {
		if !strings.Contains(res.Stdout, w) {
			t.Errorf("the preview does not list %s", w)
		}
	}
	if !strings.Contains(res.Stdout, "Would write:") {
		t.Fatalf("a dry run lists what it would create:\n%s", res.Stdout)
	}
	if entries, _ := os.ReadDir(dry); len(entries) != 0 {
		t.Fatal("a dry run wrote files")
	}
}

func TestAR_AC_01044_InitMakesOneEmptyRootCommitAndNeedsAnIdentity(t *testing.T) {
	testkit.Isolate(t)
	for _, staged := range []bool{false, true} {
		dir := t.TempDir()
		testkit.Git(t, dir, "init", "-q")
		if staged {
			testkit.WriteFile(t, dir, ".agentready/config.yaml", "profile: guarded\n")
			testkit.Git(t, dir, "add", "-f", ".agentready/config.yaml")
		}
		(&testkit.Runner{Dir: dir}).Must(t, "init")
		if n := testkit.Git(t, dir, "rev-list", "--count", "HEAD"); n != "1" {
			t.Fatalf("staged=%v: %s commits", staged, n)
		}
		if tree := testkit.Git(t, dir, "rev-parse", "HEAD^{tree}"); tree != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" {
			t.Fatalf("staged=%v: the root commit is not empty", staged)
		}
	}
	testkit.Git(t, os.Getenv("HOME"), "config", "--global", "--unset", "user.email")
	t.Setenv("EMAIL", "")
	noID := t.TempDir()
	if res := (&testkit.Runner{Dir: noID}).Run("init"); res.Code != 4 || !strings.Contains(res.Stderr, "AR-E0305") {
		t.Fatalf("no identity: %d %s", res.Code, res.Stderr)
	}
	if entries, _ := os.ReadDir(noID); len(entries) != 0 {
		t.Fatal("init without an identity wrote files")
	}
}

func TestAR_AC_01051_InitInAnExistingRepositoryChangesNothingInIt(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	head := testkit.Git(t, dir, "rev-parse", "HEAD")
	tracked := testkit.Git(t, dir, "ls-files", "-s")
	(&testkit.Runner{Dir: dir}).Must(t, "init")
	if testkit.Git(t, dir, "rev-parse", "HEAD") != head {
		t.Fatal("init made a commit")
	}
	if testkit.Git(t, dir, "ls-files", "-s") != tracked {
		t.Fatal("init changed a tracked file")
	}
	if st := porcelain(t, dir); st != "" {
		t.Fatalf("status is not clean: %q", st)
	}
}

func TestAR_AC_01053_InitKeepsExistingMemoryAndConfigurationAndReplacesTheRootFile(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	vault := filepath.Join(dir, ".agentready")
	testkit.WriteFile(t, vault, "memory/decisions.md", "# Decisions\n\n- keep the API small\n")
	testkit.WriteFile(t, vault, "config.yaml", "profile: phase-gated\n")
	testkit.WriteFile(t, vault, "AGENTREADY.md", "my own notes\n")
	mem, _ := os.ReadFile(filepath.Join(vault, "memory", "decisions.md"))
	cfg, _ := os.ReadFile(filepath.Join(vault, "config.yaml"))
	(&testkit.Runner{Dir: dir}).Must(t, "init")
	if b, _ := os.ReadFile(filepath.Join(vault, "memory", "decisions.md")); string(b) != string(mem) {
		t.Fatal("init changed a memory file")
	}
	if b, _ := os.ReadFile(filepath.Join(vault, "config.yaml")); string(b) != string(cfg) {
		t.Fatal("init changed the configuration")
	}
	root := vaultFile(t, dir, "AGENTREADY.md")
	if strings.Contains(root, "my own notes") || !strings.Contains(root, "memory/INDEX.md") {
		t.Fatalf("the root file was not replaced:\n%s", root)
	}
	backups, _ := filepath.Glob(filepath.Join(vault, "state", "backups", "*", "AGENTREADY.md*"))
	all, _ := filepath.Glob(filepath.Join(vault, "state", "backups", "*AGENTREADY*"))
	if len(backups)+len(all) == 0 {
		var found []string
		_ = filepath.WalkDir(filepath.Join(vault, "state"), func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.Contains(p, "backup") {
				found = append(found, p)
			}
			return nil
		})
		ok := false
		for _, f := range found {
			if b, _ := os.ReadFile(f); string(b) == "my own notes\n" {
				ok = true
			}
		}
		if !ok {
			t.Fatalf("the replaced root file was not kept as a backup: %v", found)
		}
	}
}

func TestAR_AC_01061_InitTwiceChangesNothingAndAnInterruptedInitCompletes(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	commits := vaultCommits(t, dir)
	res := r.Must(t, "init")
	if !strings.Contains(strings.ToLower(res.Stdout), "no changes") {
		t.Fatalf("a second init must report no changes:\n%s", res.Stdout)
	}
	if vaultCommits(t, dir) != commits {
		t.Fatal("a second init committed the vault")
	}
	// A kill after each step: the repeated command completes the initialisation.
	bin := testkit.EngineBinary(t)
	for _, point := range []string{"file.written", "event.appended", "snapshot.written", "vault.committed"} {
		for n := 1; n <= 3; n++ {
			d := t.TempDir()
			cmd := exec.Command(bin, "init")
			cmd.Dir = d
			cmd.Env = append(os.Environ(), "AGENTREADY_FAULT="+point+"#"+itoa(n))
			out, _ := cmd.CombinedOutput()
			if cmd.ProcessState.ExitCode() != 86 {
				continue // the point is not reached that often
			}
			again := exec.Command(bin, "init")
			again.Dir = d
			if out2, err := again.CombinedOutput(); err != nil {
				t.Fatalf("init after a kill at %s#%d: %v\n%s\n%s", point, n, err, out, out2)
			}
			check := exec.Command(bin, "doctor")
			check.Dir = d
			if out2, err := check.CombinedOutput(); err != nil {
				t.Fatalf("doctor after a kill at %s#%d and a repeat: %v\n%s", point, n, err, out2)
			}
		}
	}
}

func TestAR_AC_00191_InitInPrivateModeLeavesNoTraceInTheProject(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	files := testkit.Git(t, dir, "ls-files")
	(&testkit.Runner{Dir: dir}).Must(t, "init")
	if st := porcelain(t, dir); st != "" {
		t.Fatalf("git status shows: %q", st)
	}
	if got := testkit.Git(t, dir, "ls-files"); got != files {
		t.Fatalf("tracked files changed:\n%s", got)
	}
}

func TestAR_AC_01081_AWorktreeAndASubdirectoryResolveTheMainVault(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	(&testkit.Runner{Dir: dir}).Must(t, "init")
	sub := filepath.Join(dir, "deep", "inside")
	_ = os.MkdirAll(sub, 0o755)
	wt := filepath.Join(t.TempDir(), "linked")
	testkit.Git(t, dir, "worktree", "add", "-q", "-b", "side", wt)
	want, _ := filepath.EvalSymlinks(filepath.Join(dir, ".agentready"))
	for _, from := range []string{sub, wt} {
		got := vaultOf(t, from)
		if g, _ := filepath.EvalSymlinks(got); g != want {
			t.Fatalf("from %s the vault is %s, want %s", from, got, want)
		}
	}
}

func TestAR_AC_00091_PathsWithSpacesUnicodeAndAnyCaseWork(t *testing.T) {
	testkit.Isolate(t)
	dir := filepath.Join(t.TempDir(), "My Project ünïcødé 项目")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	r.Must(t, "new", "plan", "--mode", "new", "--title", "Première version", "--goal", "Ein erstes Release")
	r.Must(t, "new", "req", "--title", "Exporter un rapport", "--statement", "Le système doit exporter un rapport.",
		"--ac", "Étant donné un rapport, quand on l'exporte, alors un fichier apparaît.")
	r.Must(t, "lint")
	r.Must(t, "status")
	r.Must(t, "log", "verify")
	r.Must(t, "doctor")
	// On a case-insensitive file system the same folder typed in another case finds the same vault.
	upper := strings.ToUpper(dir)
	if fi, err := os.Stat(upper); err == nil && fi.IsDir() && upper != dir {
		// Compared as folders, not as text: git gives the path with links resolved, and macOS's temporary folder is
		// under /var, a link to /private/var.
		if v := vaultOf(t, upper); !platform.SameFile(v, filepath.Join(dir, ".agentready")) {
			t.Fatalf("from %s the vault is %s", upper, v)
		}
	} else {
		t.Logf("the file system is case-sensitive (%s); the case check runs on macOS and Windows", runtime.GOOS)
	}
}

func TestAR_AC_01141_EveryChangingCommandCommitsTheVaultOnceAndReadingCommitsNothing(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	for _, args := range [][]string{
		{"session", "start", "--tool", "t", "--model", "m", "--role", "implementer"},
		{"new", "plan", "--mode", "new", "--title", "Version 1", "--goal", "A first release"},
		{"question", "add", "--question", "Which database?"},
		{"checkpoint"},
		{"session", "end"},
	} {
		before := vaultCommits(t, dir)
		r.Must(t, args...)
		if got := vaultCommits(t, dir); got != before+1 {
			t.Fatalf("%v made %d vault commits, want 1", args, got-before)
		}
		msg := testkit.Git(t, filepath.Join(dir, ".agentready"), "log", "-1", "--format=%s")
		if msg == "" {
			t.Fatalf("%v: empty commit message", args)
		}
	}
	for _, args := range [][]string{{"status"}, {"next"}, {"log", "show"}, {"log", "verify"}, {"lint"}, {"doctor"}, {"question", "list"}} {
		before := vaultCommits(t, dir)
		r.Must(t, args...)
		if vaultCommits(t, dir) != before {
			t.Fatalf("the reading command %v committed the vault", args)
		}
	}
}

func TestAR_AC_01143_VaultCommitsUseTheEngineIdentityWhateverTheUserConfigured(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	(&testkit.Runner{Dir: dir}).Must(t, "init")
	home := os.Getenv("HOME")
	hooks := filepath.Join(home, "failing-hooks")
	for _, h := range []string{"pre-commit", "commit-msg"} {
		testkit.WriteFile(t, hooks, h, "#!/bin/sh\nexit 1\n")
		_ = os.Chmod(filepath.Join(hooks, h), 0o755)
	}
	testkit.Git(t, home, "config", "--global", "--unset", "user.name")
	testkit.Git(t, home, "config", "--global", "--unset", "user.email")
	testkit.Git(t, home, "config", "--global", "commit.gpgsign", "true")
	testkit.Git(t, home, "config", "--global", "gpg.program", "false")
	testkit.Git(t, home, "config", "--global", "core.hooksPath", hooks)
	t.Setenv("EMAIL", "")
	(&testkit.Runner{Dir: dir}).Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer")
	vault := filepath.Join(dir, ".agentready")
	if who := testkit.Git(t, vault, "log", "-1", "--format=%an <%ae>"); who != "AgentReady <agentready@localhost>" {
		t.Fatalf("author %q", who)
	}
	if sig := testkit.Git(t, vault, "log", "-1", "--format=%G?"); sig != "N" {
		t.Fatalf("the vault commit is signed: %q", sig)
	}
}

// A folder with no code gives detection nothing to run, and only a human may add gates. Init writes the built-in
// repository checks and the secrets scan instead of no gate, so a new task names gates that exist and the agent can
// write and propose the first plan before the project has a build.
func TestInitWithNothingDetectedWritesTheBuiltInChecks(t *testing.T) {
	testkit.Isolate(t)
	empty := t.TempDir()
	r := &testkit.Runner{Dir: empty}
	r.Must(t, "init")
	cfg := data(t, r.Must(t, "config", "get", "gate_profiles", "--json"))
	b, _ := json.Marshal(cfg)
	for _, w := range []string{`"task":["files","conflicts","secrets"]`, `"merge":["files","conflicts","portability","text","secrets"]`} {
		if !strings.Contains(string(b), w) {
			t.Fatalf("gate_profiles has no %s: %s", w, b)
		}
	}
	text, err := os.ReadFile(filepath.Join(empty, ".agentready", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`(?m)^\s+confirm: true`).Match(text) || !strings.Contains(string(text), "run: builtin:secrets") {
		t.Fatalf("built-in checks need no confirmation:\n%s", text)
	}
	if res := r.Must(t, "config", "validate"); !strings.Contains(res.Stdout, "5 gates") {
		t.Fatalf("validate: %s", res.Stdout)
	}
	if res := r.Must(t, "status"); strings.Contains(res.Stdout, "not confirmed") {
		t.Fatalf("status asks to confirm a built-in check:\n%s", res.Stdout)
	}

	// A project whose detection proposes commands keeps exactly those.
	existing := testkit.ExistingProject(t)
	(&testkit.Runner{Dir: existing}).Must(t, "init")
	text, _ = os.ReadFile(filepath.Join(existing, ".agentready", "config.yaml"))
	if strings.Contains(string(text), "builtin:") {
		t.Fatalf("detected gates are not replaced:\n%s", text)
	}
}
