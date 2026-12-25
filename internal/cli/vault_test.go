package cli_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/cli"
	"github.com/afterleads/agentready/internal/testkit"
)

func vaultGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return testkit.Git(t, filepath.Join(dir, ".agentready"), args...)
}

func vaultClean(t *testing.T, dir string) {
	t.Helper()
	if s := vaultGit(t, dir, "status", "--porcelain", "--untracked-files=all"); s != "" {
		t.Fatalf("the vault has uncommitted changes:\n%s", s)
	}
}

func TestAR_AC_01142_APlanBaselineIsAnAnnotatedVaultTag(t *testing.T) {
	p := newProject(t, true)
	tag := "plan/" + p.plan + "/r0001"
	if kind := vaultGit(t, p.dir, "cat-file", "-t", "refs/tags/"+tag); kind != "tag" {
		t.Fatalf("%s is a %s, not an annotated tag", tag, kind)
	}
	if msg := vaultGit(t, p.dir, "tag", "-l", "--format=%(contents:subject)", tag); !strings.Contains(msg, "first complete plan") {
		t.Fatalf("the tag's annotation: %q", msg)
	}
	tags := p.r.Must(t, "vault", "log", "--tags", "--json").JSON(t)["data"].([]any)
	if len(tags) != 1 || tags[0].(map[string]any)["name"] != tag {
		t.Fatalf("vault log --tags: %v", tags)
	}
	log := p.r.Must(t, "vault", "log", "--limit", "0").Stdout
	if !strings.Contains(log, "["+tag+"]") {
		t.Fatalf("vault log does not mark the tagged state:\n%s", log)
	}
	vaultClean(t, p.dir)
}

func TestAR_AC_05071_ReportProgressComparesTaggedStates(t *testing.T) {
	p := newProject(t, true)
	tag := "plan/" + p.plan + "/r0001"
	p.session(t)
	p.r.Must(t, "feature", "start", p.feat)
	p.r.Must(t, "task", "start", p.task)

	d := data(t, p.r.Must(t, "report", "progress", "--since", tag, "--json"))
	changes := map[string]string{}
	for _, c := range d["changes"].([]any) {
		m := c.(map[string]any)
		changes[m["kind"].(string)+" "+m["id"].(string)] = m["from"].(string) + " -> " + m["to"].(string)
	}
	if changes["task "+p.task] != "planned -> in_progress" || changes["feature "+p.feat] != "planned -> started" {
		t.Fatalf("changes since %s: %v", tag, changes)
	}
	if d["events"].(float64) <= 0 {
		t.Fatalf("no events counted: %v", d)
	}
	if out := p.r.Must(t, "report", "progress", "--since", tag).Stdout; !strings.Contains(out, p.task) || !strings.Contains(out, "in_progress") {
		t.Fatalf("report progress:\n%s", out)
	}
	same := data(t, p.r.Must(t, "report", "progress", "--since", tag, "--to", tag, "--json"))
	if n := len(same["changes"].([]any)); n != 0 {
		t.Fatalf("a state compared with itself shows %d changes", n)
	}
	if res := p.r.Run("report", "progress", "--since", "plan/none/r0009"); res.Code != 9 || !strings.Contains(res.Stderr, "AR-E0111") {
		t.Fatalf("an unknown state: %d %s", res.Code, res.Stderr)
	}
	if res := p.r.Run("report", "progress"); res.Code != 2 || !strings.Contains(res.Stderr, tag) {
		t.Fatalf("without --since the latest tag is suggested: %d %s", res.Code, res.Stderr)
	}
}

func TestAR_AC_01151_ExportAndImportRestoreAnIdenticalVaultAndRefuseDivergence(t *testing.T) {
	skipOnWindows(t)
	p := newProject(t, true)
	p.session(t)
	p.r.Must(t, "question", "add", "--question", "Which mail provider?")
	out := t.TempDir()
	b1 := filepath.Join(out, "v1.bundle")
	p.r.Must(t, "vault", "export", b1)
	if res := p.r.Run("vault", "export", b1); res.Code != 7 || !strings.Contains(res.Stderr, "AR-E0118") {
		t.Fatalf("an export never overwrites: %d %s", res.Code, res.Stderr)
	}

	// A fresh clone of the product has no vault; the import restores it exactly.
	clone := filepath.Join(t.TempDir(), "clone")
	testkit.Git(t, filepath.Dir(clone), "clone", "-q", p.dir, clone)
	cr := &testkit.Runner{Dir: clone, Clock: p.clock}
	agent := &testkit.Runner{Dir: clone, Env: map[string]string{"AGENTREADY_AGENT": "1"}}
	if res := agent.Run("vault", "import", b1); res.Code != 5 {
		t.Fatalf("import outside the human channel: %d %s", res.Code, res.Stderr)
	}
	if res := cr.RunHuman("vault", "import", b1); res.Code != 0 || !strings.Contains(res.Stdout, "Restored the vault") {
		t.Fatalf("restore: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	same := func() {
		t.Helper()
		for _, rev := range []string{"HEAD", "HEAD^{tree}"} {
			if a, b := vaultGit(t, p.dir, "rev-parse", rev), vaultGit(t, clone, "rev-parse", rev); a != b {
				t.Fatalf("%s differs: %s and %s", rev, a, b)
			}
		}
		if a, b := vaultGit(t, p.dir, "tag", "-l"), vaultGit(t, clone, "tag", "-l"); a != b {
			t.Fatalf("tags differ: %q and %q", a, b)
		}
	}
	same()
	cr.Must(t, "log", "verify")
	if !strings.Contains(readFile(t, filepath.Join(clone, ".git", "info", "exclude")), "/.agentready/") {
		t.Fatal("the restored vault is excluded from the product")
	}
	if strings.TrimSpace(vaultGit(t, clone, "remote")) != "" {
		t.Fatal("the restored vault keeps no remote")
	}

	// Importing what is already there changes nothing; a newer bundle fast-forwards.
	if res := p.r.RunHuman("vault", "import", b1); res.Code != 0 || !strings.Contains(res.Stdout, "already equals") {
		t.Fatalf("import of the same state: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	p.r.Must(t, "question", "add", "--question", "Which token lifetime?")
	b2 := filepath.Join(out, "v2.bundle")
	p.r.Must(t, "vault", "export", b2)
	if res := cr.RunHuman("vault", "import", b2); res.Code != 0 || !strings.Contains(res.Stdout, "up to date") {
		t.Fatalf("fast-forward: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	same()
	cr.Must(t, "log", "verify")
	if res := cr.RunHuman("vault", "import", b1); res.Code != 0 || !strings.Contains(res.Stdout, "already contains") {
		t.Fatalf("an older bundle: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}

	// Both sides move on without allocating identifiers: diverged, refused, nothing changed.
	refused := func(bundle, code string) {
		t.Helper()
		head := vaultGit(t, clone, "rev-parse", "HEAD")
		res := cr.RunHuman("vault", "import", bundle)
		if res.Code != 7 || !strings.Contains(res.Stderr, code) {
			t.Fatalf("a diverged import: %d %s%s, want %s", res.Code, res.Stdout, res.Stderr, code)
		}
		if vaultGit(t, clone, "rev-parse", "HEAD") != head || vaultGit(t, clone, "for-each-ref", "refs/agentready-import") != "" {
			t.Fatal("a refused import changed the vault")
		}
		vaultClean(t, clone)
	}
	p.r.Must(t, "hooks", "repair")
	cr.Must(t, "hooks", "install")
	b3 := filepath.Join(out, "v3.bundle")
	p.r.Must(t, "vault", "export", b3)
	refused(b3, "AR-E0112")

	// Both sides allocate the next requirement: duplicate identifiers.
	p.r.Must(t, "new", "req", "--title", "Sign out", "--priority", "should", "--statement", "The system shall let a user sign out.")
	cr.Must(t, "new", "req", "--title", "Reset password", "--priority", "should", "--statement", "The system shall reset a password.")
	b4 := filepath.Join(out, "v4.bundle")
	p.r.Must(t, "vault", "export", b4)
	refused(b4, "AR-E0113")

	bad := filepath.Join(out, "junk.bundle")
	if err := os.WriteFile(bad, []byte("not a bundle"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := cr.RunHuman("vault", "import", bad); res.Code != 3 || !strings.Contains(res.Stderr, "AR-E0114") {
		t.Fatalf("a file that is no bundle: %d %s", res.Code, res.Stderr)
	}
}

func TestAR_AC_01114_DoctorFixRepairsAndDeletesNothing(t *testing.T) {
	skipOnWindows(t)
	r, dir := hooksProject(t, nil)
	testkit.WriteFile(t, dir, ".agentready/records/requests/keep.md", "a note of the human\n")
	testkit.WriteFile(t, dir, "scratch.txt", "untracked product file\n")
	for _, p := range []string{".agentready/memory/components", ".agentready/state/checkpoints", ".agentready/state/state.json",
		filepath.Join(gitHooksDir(t, dir), "pre-commit")} {
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
	}
	if res := r.Run("doctor"); res.Code != 1 || !strings.Contains(res.Stdout, "memory/components") || !strings.Contains(res.Stdout, "pre-commit missing") {
		t.Fatalf("doctor reports: %d\n%s", res.Code, res.Stdout)
	}
	res := r.Run("doctor", "--fix", "--json")
	if res.Code != 0 {
		t.Fatalf("doctor --fix: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	fixed := map[string]bool{}
	for _, c := range res.JSON(t)["data"].([]any) {
		if m := c.(map[string]any); m["fixed"] == true {
			fixed[m["name"].(string)] = true
		}
	}
	for _, name := range []string{"directories", "snapshot", "hooks"} {
		if !fixed[name] {
			t.Fatalf("doctor --fix did not report %s as fixed: %v", name, fixed)
		}
	}
	for _, p := range []string{".agentready/memory/components", ".agentready/state/checkpoints", ".agentready/state/state.json"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Fatalf("%s was not recreated", p)
		}
	}
	if hookStates(t, r)["pre-commit"] != "ok" {
		t.Fatal("the pre-commit shim was not reinstalled")
	}
	for _, p := range []string{".agentready/records/requests/keep.md", "scratch.txt"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Fatalf("doctor --fix deleted %s", p)
		}
	}
	r.Must(t, "doctor")
	vaultClean(t, dir)
}

func TestAR_AC_01161_UninstallIsHumanRemovesHooksAndAdaptersAndRestoresBackups(t *testing.T) {
	skipOnWindows(t)
	r, dir := hooksProject(t, func(dir string) {
		writeHook(t, filepath.Join(dir, ".git", "hooks", "pre-push"), "echo the team's own hook")
	})
	// An adapter that replaced the user's CLAUDE.md (as phase 08 records it in kit/adapters.json).
	written := "<!-- agentready:begin v1 -->\nadapter text\n<!-- agentready:end -->\n"
	testkit.WriteFile(t, dir, "CLAUDE.md", written)
	testkit.WriteFile(t, dir, ".agentready/state/backups/adapters/CLAUDE.md.orig", "the user's own notes\n")
	sum := sha256.Sum256([]byte(written))
	testkit.WriteFile(t, dir, ".agentready/kit/adapters.json", `{"tools": {"claude-code": {"version": "1", "files": [`+
		`{"path": "CLAUDE.md", "hash": "sha256:`+hex.EncodeToString(sum[:])+`", "backup": "state/backups/adapters/CLAUDE.md.orig"}]}}}`)

	agent := &testkit.Runner{Dir: dir, Env: map[string]string{"AGENTREADY_AGENT": "1"}}
	if res := agent.Run("uninstall"); res.Code != 5 {
		t.Fatalf("uninstall outside the human channel: %d %s", res.Code, res.Stderr)
	}
	ses := data(t, r.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer", "--json"))["session"].(string)
	if res := r.RunHuman("uninstall"); res.Code != 7 || !strings.Contains(res.Stderr, "session "+ses+" is live") {
		t.Fatalf("uninstall with a live session: %d %s", res.Code, res.Stderr)
	}
	(&testkit.Runner{Dir: dir, Clock: r.Clock, Env: map[string]string{"AGENTREADY_SESSION": ses}}).Must(t, "session", "end")

	res := r.RunHuman("uninstall", "--json")
	if res.Code != 5 {
		t.Fatalf("--json cannot reach the human channel: %d", res.Code)
	}
	res = r.RunHuman("uninstall")
	if res.Code != 0 {
		t.Fatalf("uninstall: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	hd := gitHooksDir(t, dir)
	if b := readFile(t, filepath.Join(hd, "pre-push")); !strings.Contains(b, "the team's own hook") {
		t.Fatalf("the chained hook got its name back:\n%s", b)
	}
	for _, name := range []string{"pre-commit", "commit-msg", "reference-transaction", "pre-push.agentready-chained"} {
		if _, err := os.Stat(filepath.Join(hd, name)); err == nil {
			t.Fatalf("%s is still installed", name)
		}
	}
	if b := readFile(t, filepath.Join(dir, "CLAUDE.md")); b != "the user's own notes\n" {
		t.Fatalf("the adapter's file was not replaced by the backup:\n%s", b)
	}
	if !strings.Contains(readFile(t, filepath.Join(dir, ".git", "info", "exclude")), "/.agentready/") {
		t.Fatal("the vault's exclude entry stays")
	}
	r.Must(t, "log", "verify")
	vaultClean(t, dir)
	if lastEvent(t, r, "engine.uninstalled") == nil || lastEvent(t, r, "adapter.removed") == nil {
		t.Fatal("the uninstall is in the worklog")
	}
	// The vault stays, so init installs AgentReady again with it.
	r.Must(t, "init")
	if hookStates(t, r)["pre-commit"] != "ok" {
		t.Fatal("init after uninstall installs the hooks again")
	}
}

// runHumanAnswering runs a human-channel command at a simulated terminal that types the code back and answers the
// second confirmation with answer.
func runHumanAnswering(r *testkit.Runner, answer string, args ...string) testkit.Result {
	pr, pw := io.Pipe()
	var out bytes.Buffer
	w := &answering{w: pw, answer: answer}
	code := cli.Main(args, cli.IO{Stdin: pr, Stdout: &out, Stderr: w, IsTTY: func() bool { return true },
		Getenv: r.Getenv, Cwd: r.Dir, Clock: r.Clock})
	_ = pw.Close()
	return testkit.Result{Code: code, Stdout: out.String(), Stderr: w.buf.String()}
}

type answering struct {
	w      *io.PipeWriter
	buf    bytes.Buffer
	answer string
	asked  int
}

func (a *answering) Write(p []byte) (int, error) {
	a.buf.Write(p)
	n := strings.Count(a.buf.String(), " to confirm: ")
	for ; a.asked < n; a.asked++ {
		s := a.buf.String()
		reply := a.answer
		if a.asked == 0 { // the code of the human channel
			i := strings.LastIndex(s[:strings.Index(s, " to confirm: ")], "Type ")
			reply = s[i+5 : strings.Index(s, " to confirm: ")]
		}
		go func(x string) { _, _ = a.w.Write([]byte(x + "\n")) }(reply)
	}
	return len(p), nil
}

func TestAR_AC_01162_PurgeNeedsTheTypedPathAndMovesTheVault(t *testing.T) {
	skipOnWindows(t)
	r, dir := hooksProject(t, nil)
	// The confirmation is the vault path as AgentReady shows it, which git gives with links resolved (macOS's
	// /var is /private/var); the test types back what it is shown, as the human does.
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	vdir := filepath.Join(dir, ".agentready")

	if err := os.MkdirAll(filepath.Join(vdir, "worktrees", "feat-x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if res := r.RunHuman("uninstall", "--purge"); res.Code != 7 || !strings.Contains(res.Stderr, "worktree") {
		t.Fatalf("uninstall with a linked worktree: %d %s", res.Code, res.Stderr)
	}
	if err := os.RemoveAll(filepath.Join(vdir, "worktrees", "feat-x")); err != nil {
		t.Fatal(err)
	}

	head := vaultGit(t, dir, "rev-parse", "HEAD")
	if res := runHumanAnswering(r, "yes", "uninstall", "--purge"); res.Code != 8 || !strings.Contains(res.Stderr, "AR-E0116") {
		t.Fatalf("a wrong second confirmation: %d %s", res.Code, res.Stderr)
	}
	if vaultGit(t, dir, "rev-parse", "HEAD") != head || hookStates(t, r)["pre-commit"] != "ok" {
		t.Fatal("without the second confirmation nothing changes")
	}

	res := runHumanAnswering(r, vdir, "uninstall", "--purge")
	if res.Code != 0 {
		t.Fatalf("purge: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	moved := dir + ".agentready-20261211T090000Z"
	if _, err := os.Stat(vdir); !os.IsNotExist(err) {
		t.Fatal("the vault left the project")
	}
	if _, err := os.Stat(filepath.Join(moved, "state", "events")); err != nil {
		t.Fatalf("the vault was moved beside the project, not deleted: %v\n%s", err, res.Stdout)
	}
	if strings.Contains(readFile(t, filepath.Join(dir, ".git", "info", "exclude")), "/.agentready/") {
		t.Fatal("--purge removes the vault's exclude entry")
	}
	if !strings.Contains(res.Stdout, moved) {
		t.Fatalf("the output names where the vault went:\n%s", res.Stdout)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestRestoreKeepsTheVaultsLineEndingsWithAutocrlf: on a machine whose git converts line endings (core.autocrlf, Git
// for Windows' default), a restored vault still has the files exactly as they were exported.
func TestRestoreKeepsTheVaultsLineEndingsWithAutocrlf(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	bundle := filepath.Join(t.TempDir(), "vault.bundle")
	r.Must(t, "vault", "export", bundle)
	clone := filepath.Join(t.TempDir(), "clone")
	testkit.Git(t, dir, "clone", "-q", dir, clone)
	global := filepath.Join(t.TempDir(), "gitconfig")
	testkit.WriteFile(t, filepath.Dir(global), "gitconfig", "[core]\n\tautocrlf = true\n[user]\n\tname = t\n\temail = t@example.com\n"+testkit.NoGitUpkeep)
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	c := &testkit.Runner{Dir: clone}
	if res := c.RunHuman("vault", "import", bundle); res.Code != 0 {
		t.Fatalf("restore: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	for _, rel := range []string{"config.yaml", "AGENTREADY.md", "kit/skills/INDEX.md"} {
		b, err := os.ReadFile(filepath.Join(clone, ".agentready", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte("\r\n")) {
			t.Errorf("%s came back with CRLF line endings", rel)
		}
	}
	if st := testkit.Git(t, filepath.Join(clone, ".agentready"), "-c", "core.autocrlf=false", "status", "--porcelain"); st != "" {
		t.Fatalf("the restored vault differs from its history:\n%s", st)
	}
}
