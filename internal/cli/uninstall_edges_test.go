package cli_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/testkit"
)

// remove runs 'uninstall --global' with the person's yes and fails the test unless it succeeds.
func (c *computer) remove(t *testing.T, args ...string) testkit.Result {
	t.Helper()
	res := c.RunHuman(append([]string{"uninstall", "--global"}, args...)...)
	if res.Code != 0 || onDisk(c.exe) {
		t.Fatalf("exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	return res
}

// husky sets a project up as husky does: git runs the hooks of an ignored folder in the working tree.
func (c *computer) husky(t *testing.T) string {
	t.Helper()
	dir := testkit.ExistingProject(t)
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	testkit.WriteFile(t, dir, ".husky/_/.gitignore", "*\n")
	testkit.Git(t, dir, "config", "core.hooksPath", ".husky/_")
	writeHook(t, filepath.Join(dir, ".husky", "_", "pre-commit"), "echo husky")
	c.in(dir).Must(t, "init", "--adapters", "claude-code")
	if !strings.Contains(readFile(t, filepath.Join(dir, ".husky", "_", "commit-msg")), "agentready") {
		t.Fatal("the hooks are not where git looks for them")
	}
	c.projects = append(c.projects, dir)
	return dir
}

// link makes a symbolic link. Windows lets only some people make them, and a simulated one hides that it is a link.
func link(t *testing.T, target, at string) bool {
	t.Helper()
	if os.Symlink(target, at) != nil {
		return false
	}
	if st, err := os.Lstat(at); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return true
	}
	if err := os.Remove(at); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return false
}

func nowhere(t *testing.T, folder string) {
	t.Helper()
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if b, err := os.ReadFile(filepath.Join(folder, e.Name())); err == nil && strings.Contains(string(b), "AgentReady") {
			t.Errorf("%s still calls AgentReady", filepath.Join(folder, e.Name()))
		}
	}
}

// TestUninstallGlobalDeletesOnlyItsOwnRecords: the user folder can be any folder, also one where the person keeps
// folders called projects and remotes.
func TestUninstallGlobalDeletesOnlyItsOwnRecords(t *testing.T) {
	c := newComputer(t, 1)
	mine := []string{"projects/webshop/thesis.txt", "projects/notes.json", "remotes/list.txt", "photos/a.jpg",
		"projects/0123456789abcdef0123456789abcdef.json/in-a-folder-of-that-name.txt"}
	for _, f := range mine {
		testkit.WriteFile(t, c.user, f, "mine")
	}
	res := runHumanAnswering(c.Runner, filepath.Join(c.user, "approval.key"), "uninstall", "--global", "--delete-key")
	if res.Code != 0 || onDisk(c.exe) {
		t.Fatalf("exit %d %s", res.Code, res.Stderr)
	}
	for _, f := range mine {
		if !onDisk(filepath.Join(c.user, filepath.FromSlash(f))) {
			t.Errorf("%s is gone", f)
		}
	}
	for _, d := range []string{"projects", "remotes"} {
		for _, name := range names(t, filepath.Join(c.user, d)) {
			if len(name) == 37 && !strings.HasPrefix(name, "0123") {
				t.Errorf("a record stays: %s/%s", d, name)
			}
		}
	}
	if onDisk(filepath.Join(c.user, "installer.txt")) || onDisk(filepath.Join(c.user, "approval.key")) {
		t.Error("AgentReady's own files stay")
	}

	// A file of that name that is not the installer's notes is somebody's own.
	c = newComputer(t, 0)
	testkit.WriteFile(t, c.user, "installer.txt", "how I installed my printer\n")
	c.remove(t)
	if !onDisk(filepath.Join(c.user, "installer.txt")) {
		t.Error("a file of the person's is gone")
	}
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// TestUninstallGlobalFindsTheHooksWhereverGitRunsThem: a hook that stays behind refuses every commit once the program is
// gone, whatever state the project is in.
func TestUninstallGlobalFindsTheHooksWhereverGitRunsThem(t *testing.T) {
	c := newComputer(t, 0)
	healthy, newer, bare := c.husky(t), c.husky(t), c.husky(t)
	testkit.WriteFile(t, newer, ".agentready/state/VERSION", "99\n")
	if err := os.RemoveAll(filepath.Join(bare, ".agentready")); err != nil {
		t.Fatal(err)
	}
	// Set up in .git/hooks, then told to use another folder and set up again there.
	twice := c.project(t)
	testkit.WriteFile(t, twice, ".gitignore", "gen/\n")
	testkit.Git(t, twice, "config", "core.hooksPath", "gen")
	c.in(twice).Must(t, "hooks", "repair")
	// A hook manager renamed the hook it found and runs it from its own.
	renamed := c.project(t)
	hooks := filepath.Join(renamed, ".git", "hooks")
	if err := os.Rename(filepath.Join(hooks, "pre-commit"), filepath.Join(hooks, "pre-commit.legacy")); err != nil {
		t.Fatal(err)
	}
	writeHook(t, filepath.Join(hooks, "pre-commit"), `if [ -e "$(dirname "$0")/pre-commit.legacy" ]; then exec "$(dirname "$0")/pre-commit.legacy" "$@"; fi`)
	c.projects = append(c.projects, twice, renamed)

	res := c.remove(t)
	wants(t, res.Stderr, healthy+"\n", newer+"  (only its git hooks", bare+"  (only its git hooks", twice+"\n", renamed+"\n")
	for _, dir := range c.projects {
		commits(t, dir)
		nowhere(t, filepath.Join(dir, ".git", "hooks"))
	}
	for _, dir := range []string{healthy, newer, bare} {
		nowhere(t, filepath.Join(dir, ".husky", "_"))
		wants(t, readFile(t, filepath.Join(dir, ".husky", "_", "pre-commit")), "echo husky")
	}
	testkit.Git(t, twice, "config", "--unset", "core.hooksPath")
	commits(t, twice)
	wants(t, readFile(t, filepath.Join(twice, ".git", "hooks", "pre-push")), "the team's own hook")
}

// TestUninstallInAProjectThatUsesAnotherHooksFolder: the same for 'uninstall' in one project, without its vault, with
// a vault that cannot be read, and with the hooks of somebody else in between.
func TestUninstallInAProjectThatUsesAnotherHooksFolder(t *testing.T) {
	c := newComputer(t, 0)
	gone, broken := c.husky(t), c.husky(t)
	if err := os.RemoveAll(filepath.Join(gone, ".agentready")); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, broken, ".agentready/config.yaml", "project: [\n")
	testkit.WriteFile(t, gone, ".husky/pre-push", "'"+filepath.ToSlash(c.exe)+"' hook pre-push \"$@\"\n")
	for _, dir := range []string{gone, broken} {
		res := c.in(dir).RunHuman("uninstall")
		if res.Code != 0 {
			t.Fatalf("exit %d %s", res.Code, res.Stderr)
		}
		wants(t, res.Stdout, "Hooks removed: ")
		if dir == gone {
			wants(t, res.Stdout, ".husky/pre-push:1")
		}
		nowhere(t, filepath.Join(dir, ".husky", "_"))
		commits(t, dir)
	}

	// A shared folder of hooks: they are another project's, and are named.
	shared, other := c.project(t), c.project(t)
	testkit.Git(t, other, "config", "core.hooksPath", filepath.ToSlash(filepath.Join(shared, ".git", "hooks")))
	res := c.in(other).RunHuman("uninstall")
	if res.Code != 0 {
		t.Fatalf("exit %d %s", res.Code, res.Stderr)
	}
	wants(t, res.Stdout, "which belong to another project")
	nowhere(t, filepath.Join(other, ".git", "hooks"))
	if hookStates(t, c.in(shared))["pre-commit"] != "ok" {
		t.Error("the other project lost its hooks")
	}
}

// TestUninstallAfterNoHooks: what 'init --no-hooks' set up because of a shared folder of hooks can be taken out again.
func TestUninstallAfterNoHooks(t *testing.T) {
	c := newComputer(t, 0)
	dir := testkit.ExistingProject(t)
	testkit.Git(t, dir, "config", "core.hooksPath", filepath.ToSlash(filepath.Join(c.home, "gh")))
	c.in(dir).Must(t, "init", "--no-hooks", "--adapters", "claude-code")
	c.remove(t)
	if onDisk(filepath.Join(dir, ".claude")) {
		t.Error("the tool files stay")
	}
	commits(t, dir)

	// The same project when its vault cannot be opened: nothing takes the tool files out, so they are named.
	copyProgram(t, c.exe)
	c.in(dir).Must(t, "adapter", "install", "claude-code")
	testkit.WriteFile(t, dir, ".agentready/state/VERSION", "99\n")
	res := c.remove(t)
	wants(t, res.Stderr, filepath.Join(".claude", "settings.local.json")+" calls AgentReady")
}

// TestUninstallGlobalFinishesWithDamagedRecords: no single file of one project keeps AgentReady on the computer.
func TestUninstallGlobalFinishesWithDamagedRecords(t *testing.T) {
	c := newComputer(t, 2)
	testkit.WriteFile(t, c.projects[0], ".agentready/state/hooks.json", "{")
	testkit.WriteFile(t, c.projects[1], ".agentready/kit/adapters.json", "{")
	res := c.remove(t)
	wants(t, res.Stderr, filepath.Join(c.projects[1], ".claude", "settings.local.json")+" calls AgentReady")
	for _, dir := range c.projects {
		commits(t, dir)
		nowhere(t, filepath.Join(dir, ".git", "hooks"))
	}
}

// TestUninstallKeepsHooksThatAreNotAgentReadys: a person's hook in the place of one of AgentReady's stays as it is, their
// lines in one of AgentReady's are kept, and the newest hook they had replaced comes back.
func TestUninstallKeepsHooksThatAreNotAgentReadys(t *testing.T) {
	c := newComputer(t, 1)
	dir := c.projects[0]
	hooks := filepath.Join(dir, ".git", "hooks")
	own := "#!/bin/sh\necho my own check\n"
	writeHook(t, filepath.Join(hooks, "commit-msg"), "echo my own check")
	edited := readFile(t, filepath.Join(hooks, "pre-commit")) + "npm run lint || exit 1\n"
	if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte(edited), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"first", "second"} {
		writeHook(t, filepath.Join(hooks, "post-merge"), "echo "+n)
		if res := c.in(dir).RunHuman("hooks", "install", "--replace"); res.Code != 0 {
			t.Fatalf("exit %d %s", res.Code, res.Stderr)
		}
	}
	writeHook(t, filepath.Join(hooks, "commit-msg"), "echo my own check") // --replace retired it, too
	// The person deleted AgentReady's hook: what it had chained is theirs.
	if err := os.Remove(filepath.Join(hooks, "pre-push")); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, hooks, "pre-push.agentready-chained", "#!/bin/sh\necho the team's own hook\n")
	if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte(edited), 0o755); err != nil {
		t.Fatal(err)
	}
	res := c.in(dir).RunHuman("uninstall")
	if res.Code != 0 {
		t.Fatalf("exit %d %s", res.Code, res.Stderr)
	}
	if got := readFile(t, filepath.Join(hooks, "commit-msg")); got != own {
		t.Errorf("the person's hook:\n%s", got)
	}
	if got := readFile(t, filepath.Join(hooks, "pre-commit.agentready-edited")); got != edited || !strings.Contains(res.Stdout, "pre-commit.agentready-edited") {
		t.Errorf("the lines they added:\n%s\n%s", got, res.Stdout)
	}
	wants(t, readFile(t, filepath.Join(hooks, "post-merge")), "echo second")
	wants(t, readFile(t, filepath.Join(hooks, "pre-push")), "the team's own hook")
	commits(t, dir)
}

// TestUninstallWithTheVaultInASubfolder: the vault is not gone, only not named.
func TestUninstallWithTheVaultInASubfolder(t *testing.T) {
	c := newComputer(t, 0)
	dir := testkit.ExistingProject(t)
	vault := filepath.Join(dir, "svc", ".agentready")
	r := c.in(dir)
	r.Must(t, "init", "--vault", vault)
	before := picture(t, dir)
	res := r.RunHuman("uninstall")
	if res.Code == 0 || picture(t, dir) != before {
		t.Fatalf("exit %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	wants(t, res.Stderr, "--vault")
	if res = r.RunHuman("uninstall", "--vault", filepath.Join(dir, "typo")); res.Code != 3 || !strings.Contains(res.Stderr, "AR-E0101") {
		t.Errorf("a wrong --vault: %d %s", res.Code, res.Stderr)
	}
	c.remove(t) // the note names the vault
	commits(t, dir)
}

// TestUninstallGlobalAsAnAdministrator: with sudo it would look in the wrong account, or leave root's files in the
// person's.
func TestUninstallGlobalAsAnAdministrator(t *testing.T) {
	c := newComputer(t, 1)
	before := c.picture(t)
	theirs := filepath.Join(t.TempDir(), "sam")
	admin := func(name, home string) {
		engine.AdminOf = func(string, func(string) string) (string, string) { return name, home }
	}
	admin("sam", c.home)
	for _, args := range [][]string{nil, {"--dry-run"}} {
		res := c.RunHuman(append([]string{"uninstall", "--global"}, args...)...)
		if res.Code == 0 || !strings.Contains(res.Stderr, "AR-E0128") || !strings.Contains(res.Stderr, "sam") || c.picture(t) != before {
			t.Fatalf("in the person's home folder: %d %s", res.Code, res.Stderr)
		}
	}
	admin("sam", theirs)
	for _, d := range []string{".local/share/agentready", "Library/Application Support/agentready"} {
		testkit.WriteFile(t, theirs, d+"/approval.key", "x")
	}
	if res := c.RunHuman("uninstall", "--global"); !strings.Contains(res.Stderr, "AR-E0128") && runtime.GOOS != "windows" {
		t.Fatalf("sam set AgentReady up: %d %s", res.Code, res.Stderr)
	}
	admin("sam", filepath.Join(theirs, "nothing-here")) // a computer where only root uses it
	c.remove(t)
}

// TestUninstallGlobalWorksThroughWhatThePersonRead: the question can wait for hours.
func TestUninstallGlobalWorksThroughWhatThePersonRead(t *testing.T) {
	c := newComputer(t, 1)
	var late string
	c.OnCode = func() { late = c.project(t) }
	res := c.RunHuman("uninstall", "--global")
	c.OnCode = nil
	if res.Code == 0 || !strings.Contains(res.Stderr, "AR-E0129") || !onDisk(c.exe) {
		t.Fatalf("a project set up in the meantime: %d %s", res.Code, res.Stderr)
	}
	if hookStates(t, c.in(c.projects[0]))["pre-commit"] != "ok" || hookStates(t, c.in(late))["pre-commit"] != "ok" {
		t.Error("something was taken out")
	}
	c.OnCode = func() { testkit.WriteFile(t, c.bin, filepath.Base(c.exe), "another program now") }
	if res = c.RunHuman("uninstall", "--global"); res.Code == 0 || readFile(t, c.exe) != "another program now" {
		t.Fatalf("a program replaced in the meantime: %d %s", res.Code, res.Stderr)
	}
}

// TestUninstallGlobalStopsBeforeTheProgram: a project whose removal fails still needs the program.
func TestUninstallGlobalStopsBeforeTheProgram(t *testing.T) {
	c := newComputer(t, 1)
	exclude := filepath.Join(c.projects[0], ".git", "info", "exclude")
	if err := os.Rename(exclude, exclude+"-kept"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(exclude, 0o755); err != nil { // cannot be read as a file, by root neither
		t.Fatal(err)
	}
	res := c.RunHuman("uninstall", "--global")
	if res.Code != 4 || !onDisk(c.exe) || !onDisk(c.goexe) || !onDisk(filepath.Join(c.user, "installer.txt")) {
		t.Fatalf("exit %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	wants(t, res.Stderr, "AR-E0124", c.projects[0])
	wants(t, res.Stdout, "the program is still here")
	if err := os.Remove(exclude); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(exclude+"-kept", exclude); err != nil {
		t.Fatal(err)
	}
	c.remove(t)
	commits(t, c.projects[0])
}

// stops runs 'uninstall --global', which has to refuse before its question and to change nothing, each time.
func (c *computer) stops(t *testing.T, parts ...string) {
	t.Helper()
	before := c.picture(t)
	for range 2 {
		res := c.RunHuman("uninstall", "--global")
		if res.Code == 0 || strings.Contains(res.Stderr, "to confirm") || c.picture(t) != before {
			t.Fatalf("exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
		}
		wants(t, res.Stderr, parts...)
	}
}

// TestUninstallGlobalStopsWhereHooksWouldStay: the hooks of a shared folder that no removal takes out would refuse every
// commit once the program is gone. That is said before the question, and again the next time.
func TestUninstallGlobalStopsWhereHooksWouldStay(t *testing.T) {
	c := newComputer(t, 1)
	dir := c.projects[0]
	shared := filepath.Join(c.home, "shared-hooks")
	testkit.WriteFile(t, shared, "pre-commit", readFile(t, filepath.Join(dir, ".git", "hooks", "pre-commit")))
	testkit.Git(t, dir, "config", "core.hooksPath", filepath.ToSlash(shared))
	c.stops(t, "AR-E0130", dir, shared, "git config --unset core.hooksPath")
	// Taking AgentReady out of the project alone changes nothing about that.
	if res := c.in(dir).RunHuman("uninstall"); res.Code != 0 || !strings.Contains(res.Stdout, "which belong to another project") {
		t.Fatalf("exit %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	if err := os.RemoveAll(shared); err != nil {
		t.Fatal(err)
	}
	c.remove(t)
	commits(t, dir)

	// The folder belongs to a copy of a project, which nobody knows.
	c = newComputer(t, 1)
	twin := c.projects[0] + "-copy"
	if err := os.CopyFS(twin, os.DirFS(c.projects[0])); err != nil {
		t.Fatal(err)
	}
	other := testkit.ExistingProject(t)
	testkit.Git(t, other, "config", "core.hooksPath", filepath.ToSlash(filepath.Join(twin, ".git", "hooks")))
	c.in(other).Must(t, "init", "--no-hooks")
	c.stops(t, "AR-E0130", "--search")
	c.remove(t, "--search", filepath.Dir(twin))
	commits(t, other)
	commits(t, twin)
}

// TestUninstallGlobalStopsWhenGitCannotSay which hooks a project runs: they would be missed.
func TestUninstallGlobalStopsWhenGitCannotSay(t *testing.T) {
	c := newComputer(t, 0)
	dir := c.husky(t)
	config := filepath.Join(dir, ".git", "config")
	good := readFile(t, config)
	testkit.WriteFile(t, dir, ".git/config", good+"[broken\n")
	c.stops(t, "AR-E0130", dir)
	res := c.Must(t, "uninstall", "--global", "--dry-run")
	wants(t, res.Stdout, dir+"  (stops the removal: ")
	testkit.WriteFile(t, dir, ".git/config", good)

	path := os.Getenv("PATH")
	t.Setenv("PATH", c.home)
	t.Setenv("AGENTREADY_PIN_GIT", "")
	before := c.picture(t)
	if res := c.RunHuman("uninstall", "--global"); res.Code != 4 || !strings.Contains(res.Stderr, "AR-E0301") || c.picture(t) != before {
		t.Fatalf("without git: %d %s", res.Code, res.Stderr)
	}
	t.Setenv("PATH", path)
	c.remove(t)
	commits(t, dir)
}

// TestUninstallGlobalKeepsWhatAPersonAdded and says so for each project, as 'uninstall' does.
func TestUninstallGlobalKeepsWhatAPersonAdded(t *testing.T) {
	c := newComputer(t, 3)
	edited, overwritten, plain := c.projects[0], c.projects[1], c.projects[2]
	add := func(file, text string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(readFile(t, file)+text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	add(filepath.Join(edited, ".git", "hooks", "pre-commit"), "npm run lint\n")
	add(filepath.Join(plain, ".git", "hooks", "pre-commit"), "npm run lint\n")
	writeHook(t, filepath.Join(overwritten, ".git", "hooks", "pre-push"), "echo another manager")
	add(filepath.Join(overwritten, ".claude", "rules", "agentready.md"), "my own rule\n")
	if res := c.in(plain).RunHuman("uninstall"); res.Code != 0 { // an earlier removal of one project leaves such a copy, too
		t.Fatalf("exit %d %s", res.Code, res.Stderr)
	}
	res := c.remove(t)
	kept := filepath.Join(edited, ".git", "hooks", "pre-commit.agentready-edited")
	wants(t, res.Stdout, "In "+edited+":", kept, "In "+overwritten+":", filepath.Join(overwritten, ".git", "hooks", "pre-push.agentready-chained"), ".claude/rules/agentready.md")
	wants(t, readFile(t, kept), "npm run lint")
	for _, dir := range c.projects {
		commits(t, dir)
	}
}

// TestUninstallGlobalNamesHooksThatCallAgentReady: a line that a person wrote into their own hook, as 'hooks status'
// says, stops git there once the program is gone.
func TestUninstallGlobalNamesHooksThatCallAgentReady(t *testing.T) {
	c := newComputer(t, 0)
	call := "'" + filepath.ToSlash(c.exe) + "' hook pre-commit \"$@\""
	inside, outside := testkit.ExistingProject(t), testkit.ExistingProject(t)
	c.in(inside).Must(t, "init", "--no-hooks")
	writeHook(t, filepath.Join(inside, ".git", "hooks", "pre-commit"), call)
	shared := filepath.Join(c.home, "my-hooks")
	writeHook(t, filepath.Join(shared, "pre-commit"), "echo mine\n"+call)
	testkit.Git(t, outside, "config", "core.hooksPath", filepath.ToSlash(shared))
	c.in(outside).Must(t, "init", "--no-hooks")
	for _, dir := range []string{inside, outside} {
		c.in(dir).Must(t, "adapter", "install", "claude-code")
	}
	res := c.Must(t, "uninstall", "--global", "--dry-run")
	wants(t, res.Stdout, filepath.Join(".git", "hooks", "pre-commit:2")+" calls AgentReady", filepath.Join(shared, "pre-commit:3")+" calls AgentReady")
	res = c.in(outside).RunHuman("uninstall")
	wants(t, res.Stdout, filepath.ToSlash(filepath.Join(shared, "pre-commit"))+":3")
	_, last, _ := strings.Cut(c.remove(t).Stdout, "AgentReady is removed from this computer")
	if n := strings.Count(last, "pre-commit:2"); n != 1 {
		t.Errorf("a line to take out is named %d times at the end:\n%s", n, last)
	}
}

// TestUninstallGlobalNamesHooksThatCameBack: a hook of the person's own can call AgentReady itself. Once it is back in
// its place, it stops git there, and the last list names it by the name that it has then.
func TestUninstallGlobalNamesHooksThatCameBack(t *testing.T) {
	c := newComputer(t, 0)
	for _, how := range [][]string{{"init"}, {"hooks", "install", "--replace"}} {
		dir := c.project(t)
		if res := c.in(dir).RunHuman("uninstall"); res.Code != 0 {
			t.Fatal(res.Stderr)
		}
		hook := filepath.Join(dir, ".git", "hooks", "pre-commit")
		writeHook(t, hook, "echo mine\n'"+filepath.ToSlash(c.exe)+"' hook pre-commit \"$@\"")
		if how[0] == "hooks" {
			c.in(dir).Must(t, "init", "--no-hooks")
		}
		if res := c.in(dir).RunHuman(how...); res.Code != 0 {
			t.Fatalf("%v: %s", how, res.Stderr)
		}
		_, last, _ := strings.Cut(c.remove(t).Stdout, "AgentReady is removed from this computer")
		wants(t, last, "Left to you:", hook+":3 calls AgentReady")
		if strings.Contains(last, "agentready-chained:") || strings.Count(last, "calls AgentReady") != 1 {
			t.Errorf("%v:\n%s", how, last)
		}
		c = newComputer(t, 0)
	}
}

// bare makes a bare repository with working trees beside it, as people do who keep one folder for each branch.
func bare(t *testing.T, trees ...string) (common string, dirs []string) {
	t.Helper()
	top := t.TempDir()
	if d, err := filepath.EvalSymlinks(top); err == nil {
		top = d
	}
	common = filepath.Join(top, "repo.git")
	testkit.Git(t, top, "clone", "-q", "--bare", testkit.ExistingProject(t), "repo.git")
	for _, name := range trees {
		testkit.Git(t, common, "worktree", "add", "-q", "-b", name, "../"+name)
		dirs = append(dirs, filepath.Join(top, name))
	}
	return common, dirs
}

// TestUninstallGlobalWorkingTreesOfABareRepository have a vault each, and a relative core.hooksPath is another folder in
// each of them.
func TestUninstallGlobalWorkingTreesOfABareRepository(t *testing.T) {
	c := newComputer(t, 0)
	common, dirs := bare(t, "one", "two")
	testkit.Git(t, common, "config", "core.hooksPath", ".husky/_")
	for _, dir := range dirs {
		testkit.WriteFile(t, dir, ".husky/_/.gitignore", "*\n")
		c.in(dir).Must(t, "init", "--adapters", "claude-code")
	}
	list := func(args ...string) string {
		t.Helper()
		var roots []string
		for _, p := range data(t, c.Must(t, append([]string{"uninstall", "--global", "--dry-run", "--json"}, args...)...))["projects"].([]any) {
			m := p.(map[string]any)
			if m["hooks_only"] != nil {
				t.Errorf("%v can be opened", m)
			}
			roots = append(roots, m["root"].(string))
		}
		return strings.Join(roots, "\n")
	}
	want := strings.Join(dirs, "\n")
	if got := list(); got != want {
		t.Fatalf("by the notes: %s", got)
	}
	if err := os.RemoveAll(filepath.Join(c.user, "projects")); err != nil {
		t.Fatal(err)
	}
	if got := list(); got != want { // as version 1.1.0 leaves it
		t.Fatalf("by the record of the remotes: %s", got)
	}
	if err := os.RemoveAll(filepath.Join(c.user, "remotes")); err != nil {
		t.Fatal(err)
	}
	if got := list("--search", dirs[1]); got != want {
		t.Fatalf("--search in one of them: %s", got)
	}
	// 'uninstall' in one leaves the other alone.
	if res := c.in(dirs[0]).RunHuman("uninstall"); res.Code != 0 {
		t.Fatalf("exit %d %s", res.Code, res.Stderr)
	}
	if hookStates(t, c.in(dirs[1]))["pre-commit"] != "ok" {
		t.Error("the other working tree lost its hooks")
	}
	c.in(dirs[0]).Must(t, "init")
	c.remove(t)
	for _, dir := range dirs {
		nowhere(t, filepath.Join(dir, ".husky", "_"))
		testkit.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "any message")
	}
}

// TestUninstallGlobalToolFilesWithoutTheirRecord: a record that is gone is no proof that there are none.
func TestUninstallGlobalToolFilesWithoutTheirRecord(t *testing.T) {
	c := newComputer(t, 1)
	if err := os.Remove(filepath.Join(c.projects[0], ".agentready", "kit", "adapters.json")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(c.projects[0], ".claude", "settings.local.json")
	res := c.remove(t)
	wants(t, res.Stderr, file+" calls AgentReady")
	wants(t, res.Stdout, "Left to you:", file+" calls AgentReady: take its hooks out")
	if n := strings.Count(res.Stdout, "settings.local.json"); n != 1 {
		t.Errorf("named %d times at the end:\n%s", n, res.Stdout)
	}
}

// TestUninstallGlobalFindsACopyByThePathLine: a copy in another folder of the installer's, which this terminal does not
// have on its PATH.
func TestUninstallGlobalFindsACopyByThePathLine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps PATH in the registry, and the installer notes the folder")
	}
	c := newComputer(t, 0)
	second := filepath.Join(c.home, "tools", "agentready")
	copyProgram(t, second)
	testkit.WriteFile(t, c.home, ".kshrc", strings.ReplaceAll(c.line, "/.local/bin", "/tools")+"\n")
	mine := []string{"agentready.new.notes", "agentready.old-config", "agentready.new.v2"}
	for _, f := range mine {
		testkit.WriteFile(t, c.bin, f, "mine")
	}
	testkit.WriteFile(t, c.gobin, "agentready.new.aB3xY9", "half a download")
	res := c.remove(t)
	if onDisk(second) || onDisk(filepath.Join(c.gobin, "agentready.new.aB3xY9")) {
		t.Errorf("something of AgentReady's stays:\n%s", res.Stdout)
	}
	if got := readFile(t, filepath.Join(c.home, ".kshrc")); got != "" {
		t.Errorf(".kshrc: %s", got)
	}
	for _, f := range mine {
		if !onDisk(filepath.Join(c.bin, f)) {
			t.Errorf("%s is gone", f)
		}
	}
}

// TestUninstallBringsNoDeletedHookBack: neither one that an earlier removal gave back and the person then deleted, nor
// one that was chained and that they deleted.
func TestUninstallBringsNoDeletedHookBack(t *testing.T) {
	c := newComputer(t, 1) // its own pre-push is chained
	dir := c.projects[0]
	hook := filepath.Join(dir, ".git", "hooks", "pre-push")
	out := func() {
		t.Helper()
		if res := c.in(dir).RunHuman("uninstall"); res.Code != 0 {
			t.Fatalf("exit %d %s", res.Code, res.Stderr)
		}
	}
	out()
	wants(t, readFile(t, hook), "the team's own hook")
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	c.in(dir).Must(t, "init")
	out()
	if onDisk(hook) {
		t.Fatalf("a deleted hook is back:\n%s", readFile(t, hook))
	}
	writeHook(t, hook, "echo new")
	c.in(dir).Must(t, "init")
	if err := os.Remove(hook + ".agentready-chained"); err != nil {
		t.Fatal(err)
	}
	out()
	if onDisk(hook) {
		t.Fatalf("a deleted chained hook is back:\n%s", readFile(t, hook))
	}
}

// TestUninstallAfterCoreHooksPathChanged: git runs the hooks of the earlier folder again when it changes back.
func TestUninstallAfterCoreHooksPathChanged(t *testing.T) {
	c := newComputer(t, 0)
	dir := testkit.ExistingProject(t)
	testkit.WriteFile(t, dir, ".gitignore", "gen1/\ngen2/\n")
	testkit.Git(t, dir, "config", "core.hooksPath", "gen1")
	c.in(dir).Must(t, "init")
	testkit.Git(t, dir, "config", "core.hooksPath", "gen2")
	c.in(dir).Must(t, "hooks", "repair")
	if len(names(t, filepath.Join(dir, "gen1"))) == 0 || len(names(t, filepath.Join(dir, "gen2"))) == 0 {
		t.Fatal("both folders have hooks")
	}
	c.remove(t)
	nowhere(t, filepath.Join(dir, "gen1"))
	nowhere(t, filepath.Join(dir, "gen2"))
}

// TestUninstallInsideTheGitFolder: there is no working tree there, and the hooks are.
func TestUninstallInsideTheGitFolder(t *testing.T) {
	c := newComputer(t, 1)
	res := c.in(filepath.Join(c.projects[0], ".git")).RunHuman("uninstall")
	if res.Code == 0 || strings.Contains(res.Stderr, "AR-E0127") {
		t.Fatalf("AgentReady is set up here: %d %s", res.Code, res.Stderr)
	}
}

// TestRemovalNamesWhatItCouldNotDelete and still ends with the program that runs, so that it can be repeated.
func TestRemovalNamesWhatItCouldNotDelete(t *testing.T) {
	c := newComputer(t, 1)
	r, err := engine.PlanRemoval(engine.Env{Cwd: c.home, Getenv: c.Getenv}, engine.RemovalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, c.gobin, filepath.Base(c.goexe), "another program now")
	if err = r.Run(); err == nil || !strings.Contains(err.Error(), "AR-E0126") && !strings.Contains(err.Error(), c.goexe) {
		t.Fatalf("err = %v", err)
	}
	if len(r.Failed) != 1 || !onDisk(c.goexe) || onDisk(c.exe) {
		t.Fatalf("failed = %q", r.Failed)
	}
}

// TestUninstallGlobalLocked: a program in a folder of the administrator's is still there afterwards, and it says so.
func TestUninstallGlobalLocked(t *testing.T) {
	c := newComputer(t, 1)
	engine.CanDelete = func(p string) bool { return filepath.Dir(p) != c.gobin }
	res := c.RunHuman("uninstall", "--global")
	if res.Code != 0 || !onDisk(c.goexe) || onDisk(c.exe) {
		t.Fatalf("exit %d %s", res.Code, res.Stderr)
	}
	wants(t, res.Stdout, "One step is left for you", "sudo rm ")
	if strings.Contains(res.Stdout, "is removed from this computer") {
		t.Errorf("it is not:\n%s", res.Stdout)
	}
	res = c.RunHuman("uninstall", "--global") // nothing but that program is left
	if res.Code != 0 || strings.Contains(res.Stdout, "is not on this computer") {
		t.Errorf("%d %s%s", res.Code, res.Stdout, res.Stderr)
	}
}

// TestUninstallTakesNoArguments: somebody who names one project beside --global means only that one.
func TestUninstallTakesNoArguments(t *testing.T) {
	c := newComputer(t, 1)
	before := c.picture(t)
	for _, args := range [][]string{{"--global", c.projects[0]}, {c.projects[0]}, {"--global", "dry-run"}} {
		if res := c.in(c.projects[0]).RunHuman(append([]string{"uninstall"}, args...)...); res.Code != 2 || !strings.Contains(res.Stderr, "AR-E0004") {
			t.Errorf("uninstall %v: %d %s", args, res.Code, res.Stderr)
		}
	}
	if c.picture(t) != before {
		t.Error("something changed")
	}
}

// TestUninstallGlobalSearch: through a link, in worktrees, submodules and folders that cannot be read.
func TestUninstallGlobalSearch(t *testing.T) {
	c := newComputer(t, 0)
	code := filepath.Join(c.home, "code")
	if err := os.MkdirAll(code, 0o755); err != nil {
		t.Fatal(err)
	}
	place := func(name string) string {
		from, to := c.project(t), filepath.Join(code, name)
		if err := os.Rename(from, to); err != nil {
			t.Skip("the test folders are on two drives")
		}
		return to
	}
	plain, inner := place("plain"), place("inner")
	testkit.Git(t, plain, "worktree", "add", "-q", "../tree") // a linked worktree is no project of its own
	sub := filepath.Join(code, "outer", "lib")
	testkit.Git(t, code, "init", "-q", "outer")
	testkit.Git(t, filepath.Join(code, "outer"), "-c", "protocol.file.allow=always", "submodule", "add", "-q", filepath.ToSlash(inner), "lib")
	c.in(sub).Must(t, "init")
	if err := os.RemoveAll(filepath.Join(c.user, "projects")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(c.user, "remotes")); err != nil {
		t.Fatal(err)
	}
	through := filepath.Join(c.home, "link")
	if !link(t, code, through) {
		through = code
	}
	for _, s := range []string{through, code, "code", "~/code"} {
		d := data(t, c.Must(t, "uninstall", "--global", "--dry-run", "--json", "--search", s))
		var roots []string
		for _, p := range d["projects"].([]any) {
			roots = append(roots, p.(map[string]any)["root"].(string))
		}
		if strings.Join(roots, "\n") != strings.Join([]string{inner, sub, plain}, "\n") {
			t.Fatalf("--search %s: %q", s, roots)
		}
	}
	found, linked := []string{plain, inner, sub}, c.project(t) // a project behind a link in the folder is one of them
	if link(t, linked, filepath.Join(code, "linked")) {
		found = append(found, linked)
	}
	if err := os.RemoveAll(filepath.Join(c.user, "projects")); err != nil {
		t.Fatal(err)
	}
	res := c.remove(t, "--search", through)
	wants(t, res.Stderr, fmt.Sprintf("Looked in %s: %d projects found.", through, len(found)))
	for _, dir := range found {
		commits(t, dir)
	}
	if res := newComputer(t, 0).Must(t, "uninstall", "--global", "--dry-run", "--search", c.bin+"/.."); !strings.Contains(res.Stdout, ": 0 projects found.") {
		t.Errorf("a folder without projects:\n%s", res.Stdout)
	}
}

// TestUninstallGlobalSaysWhichProjectsItCannotKnow, always, above the question.
func TestUninstallGlobalSaysWhichProjectsItCannotKnow(t *testing.T) {
	c := newComputer(t, 1)
	away := c.projects[0]
	if err := os.Rename(away, away+"-moved"); err != nil {
		t.Fatal(err)
	}
	res := c.Must(t, "uninstall", "--global", "--dry-run")
	wants(t, res.Stdout, "Is one of your projects missing here?", "agentready uninstall --global --search <", "cannot be read", away+"\n")
}

// TestUninstallGlobalNamesAreShownAsTheyAre: a folder's name cannot pass for a line of the list.
func TestUninstallGlobalNamesAreShownAsTheyAre(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such names")
	}
	c := newComputer(t, 0)
	dir := filepath.Join(t.TempDir(), "a\nDeleted:\n  \x1b[2Jnothing")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	testkit.Git(t, dir, "init", "-q")
	testkit.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "first")
	c.in(dir).Must(t, "init")
	res := c.Must(t, "uninstall", "--global", "--dry-run")
	wants(t, res.Stdout, `a\nDeleted:\n  \x1b[2Jnothing"`)
	if strings.Contains(res.Stdout, "\x1b") {
		t.Error("an escape sequence reaches the terminal")
	}
	c.remove(t)
	commits(t, dir)
}

// TestUninstallGlobalTellsProgramsApart: by what is in the file, never by its name.
func TestUninstallGlobalTellsProgramsApart(t *testing.T) {
	src := t.TempDir() // built before the test has a home folder of its own, where Go would start with an empty cache
	testkit.WriteFile(t, src, "go.mod", "module example.com/other\n\ngo 1.24\n")
	testkit.WriteFile(t, src, "cmd/agentready/main.go", "package main\n\nfunc main() {}\n")
	build := exec.Command("go", "build", "-o", "built", "./cmd/agentready")
	build.Dir = src
	build.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off", "GOPROXY=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	c := newComputer(t, 0)
	name := filepath.Base(c.exe)
	other := filepath.Join(c.home, "other", name)
	testkit.WriteFile(t, c.home, "other/"+name, readFile(t, filepath.Join(src, "built")))
	// A build in somebody's source folder, linked into a folder on PATH: the link is AgentReady on this computer.
	built := filepath.Join(c.home, "src", "AgentReady", "dist", name)
	copyProgram(t, built)
	testkit.Git(t, c.home, "init", "-q", filepath.Join("src", "AgentReady"))
	links := filepath.Join(c.home, "links")
	if err := os.MkdirAll(links, 0o755); err != nil {
		t.Fatal(err)
	}
	c.Env["PATH"] += string(os.PathListSeparator) + links
	linked := link(t, built, filepath.Join(links, name))
	res := c.remove(t)
	for _, p := range []string{other, built} {
		if !onDisk(p) {
			t.Errorf("a program that is not the installer's is gone: %s\n%s%s", p, res.Stderr, res.Stdout)
		}
	}
	if linked {
		if onDisk(filepath.Join(links, name)) {
			t.Error("the link stays")
		}
		wants(t, res.Stdout, "Another copy, which this does not delete:", built)
	}
}

// TestUninstallGlobalProgramBehindALink: package managers keep the program elsewhere and link to it.
func TestUninstallGlobalProgramBehindALink(t *testing.T) {
	c := newComputer(t, 0)
	real := filepath.Join(c.home, "opt", "agentready-1.2.0", filepath.Base(c.exe))
	copyProgram(t, real)
	if err := os.Remove(c.exe); err != nil {
		t.Fatal(err)
	}
	if !link(t, real, c.exe) {
		t.Skip("no links here")
	}
	c.remove(t)
	if onDisk(real) {
		t.Error("the program stays")
	}
}

// TestUninstallGlobalIgnoresWhatNamesOneProject: a vault in the environment is about one project.
func TestUninstallGlobalIgnoresWhatNamesOneProject(t *testing.T) {
	c := newComputer(t, 2)
	c.Env["AGENTREADY_VAULT"] = filepath.Join(c.projects[0], ".agentready")
	c.remove(t)
	for _, dir := range c.projects {
		commits(t, dir)
	}
}

// TestUninstallGlobalStartupFiles: only the installer's own line goes, and the file stays as the person has it.
func TestUninstallGlobalStartupFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps PATH in the registry")
	}
	c := newComputer(t, 0)
	mark := " # added by the AgentReady installer"
	testkit.WriteFile(t, c.home, ".profile", c.line+"\nexport ADDED_SINCE=1\n") // the installer made this one
	testkit.WriteFile(t, c.home, "dots/bashrc", c.before+"\n"+c.line+"\n")
	if err := os.Chmod(filepath.Join(c.home, "dots", "bashrc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(c.rc); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("dots/bashrc", c.rc); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, c.home, ".zshrc", c.line+"\n") // the person made it, and it was empty
	changed := `export PATH="$HOME/.local/bin:$HOME/more:$PATH"` + mark + "\n"
	testkit.WriteFile(t, c.home, ".bash_profile", changed)
	fish := filepath.Join(c.home, "xdg", "fish", "conf.d", "agentready.fish")
	testkit.WriteFile(t, filepath.Dir(fish), filepath.Base(fish), `contains -- "$HOME"'/.local/bin' $PATH; or set -gx PATH "$HOME"'/.local/bin' $PATH`+mark+"\n")
	testkit.WriteFile(t, c.home, "z/.zshrc", "x=1\n"+c.line+"\n")
	c.Env["XDG_CONFIG_HOME"], c.Env["ZDOTDIR"] = filepath.Join(c.home, "xdg"), filepath.Join(c.home, "z")
	res := c.remove(t)
	for f, want := range map[string]string{".profile": "export ADDED_SINCE=1\n", "dots/bashrc": c.before + "\n", ".zshrc": "", ".bash_profile": changed, "z/.zshrc": "x=1\n"} {
		if got := readFile(t, filepath.Join(c.home, filepath.FromSlash(f))); got != want {
			t.Errorf("%s:\n%s\nwant\n%s", f, got, want)
		}
	}
	if st, err := os.Stat(c.rc); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", st, err)
	}
	if st, err := os.Lstat(c.rc); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Error("the link became a file")
	}
	if onDisk(fish) {
		t.Error("fish still has the line")
	}
	wants(t, res.Stdout, "Left to you:", ".bash_profile has a line of the AgentReady installer that was changed since")
}

// TestProjectNotes: one private note for each project, written by commands that change it and gone after 'uninstall'.
func TestProjectNotes(t *testing.T) {
	c := newComputer(t, 1)
	dir := filepath.Join(c.user, "projects")
	list := names(t, dir)
	if len(list) != 1 {
		t.Fatalf("notes: %q", list)
	}
	note := filepath.Join(dir, list[0])
	wants(t, filepath.FromSlash(strings.ReplaceAll(readFile(t, note), `\\`, `\`)), c.projects[0], filepath.Join(c.projects[0], ".git"))
	if st, err := os.Stat(note); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", st, err)
	}
	if res := c.in(c.projects[0]).RunHuman("uninstall"); res.Code != 0 || onDisk(note) {
		t.Errorf("after 'uninstall': %d %s", res.Code, res.Stderr)
	}
}

// TestAdapterKeepsAPrivateFilePrivate: an agent tool's settings can hold a secret.
func TestAdapterKeepsAPrivateFilePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no file modes")
	}
	c := newComputer(t, 0)
	dir := testkit.ExistingProject(t)
	settings := filepath.Join(dir, ".claude", "settings.local.json")
	testkit.WriteFile(t, dir, ".claude/settings.local.json", `{"env":{"TOKEN":"x"}}`)
	if err := os.Chmod(settings, 0o600); err != nil {
		t.Fatal(err)
	}
	private := func(when string) {
		t.Helper()
		if st, err := os.Stat(settings); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", when, st, err)
		}
	}
	c.in(dir).Must(t, "init", "--adapters", "claude-code")
	private("after the adapter")
	c.remove(t)
	private("after the removal")
	wants(t, readFile(t, settings), "TOKEN")
}
