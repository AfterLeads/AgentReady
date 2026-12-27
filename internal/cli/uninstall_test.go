package cli_test

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/testkit"
)

// realProgramDirs is taken before testkit.Isolate puts one in its place that finds nothing.
var realProgramDirs = engine.ProgramDirs

// computer is a whole computer in a test's folder: a home folder, the program where the installer and 'go install' put
// it, startup files and projects. The commands see nothing outside it.
type computer struct {
	*testkit.Runner
	home, user   string // the home folder and AgentReady's folder in it
	bin, gobin   string // the installer's folder and Go's
	exe, goexe   string
	projects     []string
	profile, rc  string // the startup files the installer changed (the first did not exist before)
	line, before string // the installer's line, and what rc held
}

func newComputer(t *testing.T, projects int) *computer {
	t.Helper()
	home := testkit.Isolate(t)
	if d, err := platform.UserDir(); err != nil || !platform.Within(home, d) {
		t.Fatalf("the person's own folder is in reach: %s %v", d, err) // these tests delete what they find there
	}
	if h, err := filepath.EvalSymlinks(home); err == nil {
		home = h
	}
	c := &computer{home: home, user: os.Getenv("AGENTREADY_HOME"), bin: filepath.Join(home, ".local", "bin"), gobin: filepath.Join(home, "go", "bin"),
		profile: filepath.Join(home, ".profile"), rc: filepath.Join(home, ".bashrc"), before: "export MINE=1\n# no line end after this"}
	name := "agentready"
	if runtime.GOOS == "windows" {
		name += ".exe"
		c.bin = filepath.Join(home, "AppData", "Local", "agentready", "bin")
	}
	c.exe, c.goexe = filepath.Join(c.bin, name), filepath.Join(c.gobin, name)
	for _, p := range []string{c.exe, c.goexe} {
		copyProgram(t, p)
	}
	// Somebody else's program of the same name, in a folder that is on PATH too.
	testkit.WriteFile(t, home, "other/"+name, "#!/bin/sh\necho not AgentReady\n")
	c.Runner = &testkit.Runner{Dir: home, Env: map[string]string{
		"HOME": home, "USERPROFILE": home, "LOCALAPPDATA": filepath.Join(home, "AppData", "Local"), "GOBIN": "", "GOPATH": filepath.Join(home, "go"),
		"PATH":              strings.Join([]string{filepath.Join(home, "other"), c.gobin, c.bin}, string(os.PathListSeparator)),
		"AGENTREADY_ENGINE": c.exe,
	}}
	engine.ProgramDirs, engine.RunningProgram = realProgramDirs, func() (string, error) { return c.exe, nil } // Isolate puts them back

	if runtime.GOOS == "windows" {
		setUserPath(t, c.bin+`;%USERPROFILE%\bin;C:\tools\`)
		testkit.WriteFile(t, c.user, "installer.txt", "path-entry "+c.bin+"\n")
	} else {
		c.line = `case ":${PATH:-}:" in *":$HOME/.local/bin:"*) ;; *) export PATH="$HOME/.local/bin${PATH:+:$PATH}" ;; esac # added by the AgentReady installer`
		testkit.WriteFile(t, home, ".profile", c.line+"\n")
		testkit.WriteFile(t, home, ".bashrc", c.before+"\n"+c.line+"\nexport AFTER=1\n")
		testkit.WriteFile(t, c.user, "installer.txt", "created-file "+c.profile+"\nstartup-file "+c.rc+"\n")
	}
	for range projects {
		c.projects = append(c.projects, c.project(t))
	}
	return c
}

// project sets AgentReady up in a new project, with a hook of the project's own and an agent tool.
func (c *computer) project(t *testing.T) string {
	t.Helper()
	dir := testkit.ExistingProject(t)
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	writeHook(t, filepath.Join(dir, ".git", "hooks", "pre-push"), "echo the team's own hook")
	c.in(dir).Must(t, "init", "--adapters", "claude-code")
	return dir
}

// in is the same person in another folder.
func (c *computer) in(dir string) *testkit.Runner {
	r := *c.Runner
	r.Dir = dir
	return &r
}

func copyProgram(t *testing.T, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(testkit.EngineBinary(t))
	if err == nil {
		err = os.WriteFile(to, b, 0o755)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// picture is every file below the folders with its content, to show that nothing changed.
func picture(t *testing.T, dirs ...string) string {
	t.Helper()
	h := sha256.New()
	for _, d := range dirs {
		err := filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			_, _ = h.Write([]byte(p + "\x00"))
			if e.Type().IsRegular() {
				b, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				s := sha256.Sum256(b)
				_, _ = h.Write(s[:])
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (c *computer) picture(t *testing.T) string {
	t.Helper()
	return picture(t, append([]string{c.home}, c.projects...)...) + userPath(t)
}

func onDisk(p string) bool { _, err := os.Lstat(p); return err == nil }

func wants(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Errorf("no %q in:\n%s", p, text)
		}
	}
}

// commits makes a commit in a project with plain git, which its hooks refuse when they cannot start AgentReady.
func commits(t *testing.T, dir string) {
	t.Helper()
	testkit.Git(t, dir, "checkout", "-q", "-B", "after")
	testkit.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "any message")
}

func TestUninstallGlobalLeavesEverythingButAgentReady(t *testing.T) {
	c := newComputer(t, 2)
	res := c.RunHuman("uninstall", "--global")
	if res.Code != 0 {
		t.Fatalf("exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	wants(t, res.Stderr, c.projects[0], c.projects[1], c.exe, c.goexe, "Taken off PATH:", "approval.key") // listed before the question
	wants(t, res.Stdout, "AgentReady is removed from this computer: 2 projects, 2 program files.", "Your approval key stays in "+c.user)
	for _, p := range []string{c.exe, c.goexe, filepath.Join(c.user, "projects"), filepath.Join(c.user, "installer.txt")} {
		if onDisk(p) {
			t.Errorf("%s is still there", p)
		}
	}
	if !onDisk(filepath.Join(c.home, "other", filepath.Base(c.exe))) {
		t.Error("another program of the same name was deleted")
	}
	if !onDisk(filepath.Join(c.user, "approval.key")) {
		t.Error("the approval key was deleted")
	}
	if runtime.GOOS == "windows" {
		if got := userPath(t); got != `[expand] %USERPROFILE%\bin;C:\tools\` {
			t.Errorf("the user's PATH: %s", got)
		}
		if onDisk(c.bin) {
			t.Error("the installer's empty folder stays")
		}
	} else {
		if got := readFile(t, c.rc); got != c.before+"\nexport AFTER=1\n" {
			t.Errorf(".bashrc:\n%s", got)
		}
		if onDisk(c.profile) {
			t.Error("the startup file that only the installer needed stays")
		}
	}
	for _, dir := range c.projects {
		commits(t, dir)
		if b := readFile(t, filepath.Join(dir, ".git", "hooks", "pre-push")); !strings.Contains(b, "the team's own hook") {
			t.Errorf("the project's own hook:\n%s", b)
		}
		if !onDisk(filepath.Join(dir, ".agentready", "state", "events")) || onDisk(filepath.Join(dir, ".claude")) {
			t.Errorf("%s: the vault stays and the tool files go", dir)
		}
	}
	res = c.RunHuman("uninstall", "--global")
	if res.Code != 0 || !strings.Contains(res.Stdout, "AgentReady is not on this computer") {
		t.Errorf("a second time: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	// Installed again, it goes on with the same vault and the same key.
	copyProgram(t, c.exe)
	again := c.in(c.projects[0])
	again.Must(t, "init")
	if hookStates(t, again)["pre-commit"] != "ok" {
		t.Error("init after the removal installs the hooks again")
	}
	again.Must(t, "log", "verify")
}

func TestUninstallGlobalChangesNothingUntilAPersonSaysSo(t *testing.T) {
	c := newComputer(t, 1)
	before := c.picture(t)
	same := func(what string) {
		t.Helper()
		if c.picture(t) != before {
			t.Fatalf("%s changed something", what)
		}
	}
	res := c.Run("uninstall", "--global", "--dry-run")
	if res.Code != 0 {
		t.Fatalf("--dry-run: %d %s", res.Code, res.Stderr)
	}
	wants(t, res.Stdout, c.projects[0], c.exe, c.goexe, "Nothing was changed.")
	same("--dry-run")
	d := data(t, c.Run("uninstall", "--global", "--dry-run", "--json"))
	if len(d["projects"].([]any)) != 1 || len(d["programs"].([]any)) != 2 || len(d["key_files"].([]any)) == 0 {
		t.Fatalf("--json: %v", d)
	}
	if res := c.Run("uninstall", "--global"); res.Code != 5 {
		t.Fatalf("without a terminal: %d %s", res.Code, res.Stderr)
	}
	for _, mark := range []string{"AGENTREADY_AGENT", "CLAUDECODE"} {
		agent := c.in(c.home)
		agent.Env = map[string]string{mark: "1"}
		for k, v := range c.Env {
			agent.Env[k] = v
		}
		if res := agent.RunHuman("uninstall", "--global"); res.Code != 5 || strings.Contains(res.Stderr, "to confirm") {
			t.Fatalf("an agent (%s): %d %s", mark, res.Code, res.Stderr)
		}
	}
	if res := runHumanAnswering(c.Runner, "no", "uninstall", "--global", "--delete-key"); res.Code != 8 || !strings.Contains(res.Stderr, "AR-E0125") {
		t.Fatalf("a wrong second answer: %d %s", res.Code, res.Stderr)
	}
	same("a refusal")
	for _, args := range [][]string{{"--dry-run"}, {"--delete-key"}, {"--search", c.home}, {"--global", "--purge"}} {
		if res := c.RunHuman(append([]string{"uninstall"}, args...)...); res.Code != 2 || !strings.Contains(res.Stderr, "AR-E0005") {
			t.Errorf("uninstall %v: %d %s", args, res.Code, res.Stderr)
		}
	}
	if res := c.RunHuman("uninstall", "--global", "--search", filepath.Join(c.home, "nowhere")); res.Code != 2 {
		t.Errorf("a folder that is not there: %d %s", res.Code, res.Stderr)
	}
	same("a wrong flag")
}

func TestUninstallGlobalStopsAtWorkUnderWay(t *testing.T) {
	c := newComputer(t, 2)
	r := c.in(c.projects[1])
	ses := data(t, r.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer", "--json"))["session"].(string)
	before := c.picture(t)
	res := c.RunHuman("uninstall", "--global")
	if res.Code != 7 || strings.Contains(res.Stderr, "to confirm") {
		t.Fatalf("a live session: %d %s", res.Code, res.Stderr)
	}
	wants(t, res.Stderr, "AR-E0123", c.projects[1], "session "+ses+" is live")
	if c.picture(t) != before {
		t.Fatal("the refusal changed something")
	}
	r.Env = map[string]string{"AGENTREADY_SESSION": ses}
	r.Must(t, "session", "end")

	// Work that starts while the person reads the list stops it, too.
	c.OnCode = func() {
		ses = data(t, c.in(c.projects[1]).Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer", "--json"))["session"].(string)
	}
	res = c.RunHuman("uninstall", "--global")
	c.OnCode = nil
	if res.Code != 7 || !onDisk(c.exe) || !onDisk(c.goexe) || hookStates(t, c.in(c.projects[0]))["pre-commit"] != "ok" {
		t.Fatalf("work that starts while the question is open: %d %s", res.Code, res.Stderr)
	}
	wants(t, res.Stderr, "AR-E0123", c.projects[1])
	r.Env = map[string]string{"AGENTREADY_SESSION": ses}
	r.Must(t, "session", "end")
	if res = c.RunHuman("uninstall", "--global"); res.Code != 0 || onDisk(c.exe) {
		t.Fatalf("the next run: %d %s", res.Code, res.Stderr)
	}
	for _, dir := range c.projects {
		commits(t, dir)
	}
}

func TestUninstallGlobalDeletesTheKeyOnlyWhenAsked(t *testing.T) {
	c := newComputer(t, 1)
	key := filepath.Join(c.user, "approval.key")
	res := runHumanAnswering(c.Runner, key, "uninstall", "--global", "--delete-key")
	if res.Code != 0 {
		t.Fatalf("exit %d %s", res.Code, res.Stderr)
	}
	wants(t, res.Stderr, "Deleted, because you asked for it:", "Type "+key+" to confirm")
	if onDisk(c.user) {
		t.Errorf("%s stays", c.user)
	}
	if !onDisk(filepath.Join(c.projects[0], ".agentready", "state", "events")) {
		t.Error("the vault was deleted")
	}
}

// TestUninstallGlobalProjectsThatCannotBeOpened: their hooks would block git for ever, so at least these go.
func TestUninstallGlobalProjectsThatCannotBeOpened(t *testing.T) {
	c := newComputer(t, 3)
	broken, gone, moved := c.projects[0], c.projects[1], c.projects[2]
	testkit.WriteFile(t, broken, ".agentready/config.yaml", "project: [\n")
	if err := os.RemoveAll(filepath.Join(gone, ".agentready")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved, moved+"-elsewhere"); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, broken, ".husky/pre-commit", "npm test\n# '/x/agentready' hook pre-commit\n'"+filepath.ToSlash(c.exe)+"' hook pre-commit \"$@\"\n")
	res := c.RunHuman("uninstall", "--global", "--search", filepath.Dir(moved))
	if res.Code != 0 {
		t.Fatalf("exit %d %s", res.Code, res.Stderr)
	}
	wants(t, res.Stderr, broken+"  (only its git hooks", gone+"  (only its git hooks", moved+"-elsewhere\n",
		filepath.Join(broken, ".claude", "settings.local.json")+" calls AgentReady", filepath.Join(broken, ".husky", "pre-commit:3")+" calls AgentReady")
	if strings.Contains(res.Stderr, "pre-commit:2") {
		t.Error("a line that is commented out calls nothing")
	}
	for _, dir := range []string{broken, gone, moved + "-elsewhere"} {
		commits(t, dir)
		if b := readFile(t, filepath.Join(dir, ".git", "hooks", "pre-push")); !strings.Contains(b, "the team's own hook") {
			t.Errorf("%s: the project's own hook:\n%s", dir, b)
		}
	}
}

// TestUninstallGlobalFindsProjectsOfOlderVersions: version 1.1.0 kept no notes of the projects but a record of the
// trusted remotes, and the ones before it nothing.
func TestUninstallGlobalFindsProjectsOfOlderVersions(t *testing.T) {
	c := newComputer(t, 1)
	list := func(args ...string) []any {
		t.Helper()
		return data(t, c.Must(t, append([]string{"uninstall", "--global", "--dry-run", "--json"}, args...)...))["projects"].([]any)
	}
	if err := os.RemoveAll(filepath.Join(c.user, "projects")); err != nil {
		t.Fatal(err)
	}
	if got := list(); len(got) != 1 {
		t.Fatalf("by the record of the remotes: %v", got)
	}
	if err := os.RemoveAll(filepath.Join(c.user, "remotes")); err != nil {
		t.Fatal(err)
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("with nothing to go by: %v", got)
	}
	if got := list("--search", filepath.Dir(c.projects[0])); len(got) != 1 {
		t.Fatalf("--search: %v", got)
	}
	// Any changing command in the project notes it again.
	c.in(c.projects[0]).Must(t, "stop", "--reason", "x")
	if got := list(); len(got) != 1 || got[0].(map[string]any)["root"] != c.projects[0] {
		t.Fatalf("after a change there: %v", got)
	}
	if res := c.in(c.projects[0]).RunHuman("uninstall"); res.Code != 0 { // also while work is stopped
		t.Fatalf("uninstall in the project: %d %s", res.Code, res.Stderr)
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("after 'uninstall' in the project: %v", got)
	}
}

// TestUninstallGlobalKeepsAFolderOthersNeedOnPath: ~/.local/bin is everybody's.
func TestUninstallGlobalKeepsAFolderOthersNeedOnPath(t *testing.T) {
	c := newComputer(t, 0)
	testkit.WriteFile(t, c.bin, "uv", "")
	path := userPath(t)
	res := c.RunHuman("uninstall", "--global")
	if res.Code != 0 || onDisk(c.exe) {
		t.Fatalf("exit %d %s", res.Code, res.Stderr)
	}
	wants(t, res.Stdout, "Stays on PATH:", c.bin+": other programs are in that folder (uv)")
	if runtime.GOOS == "windows" {
		if userPath(t) != path {
			t.Errorf("PATH: %s", userPath(t))
		}
	} else if !strings.Contains(readFile(t, c.rc), c.line) {
		t.Error("the PATH line went")
	}
}

// TestUninstallInAProjectWithoutItsVault: somebody deleted .agentready by hand, and git refuses every commit since.
func TestUninstallInAProjectWithoutItsVault(t *testing.T) {
	c := newComputer(t, 1)
	dir := c.projects[0]
	if err := os.RemoveAll(filepath.Join(dir, ".agentready")); err != nil {
		t.Fatal(err)
	}
	r := c.in(dir)
	if res := r.Run("uninstall"); res.Code != 5 {
		t.Fatalf("without a person: %d %s", res.Code, res.Stderr)
	}
	res := r.RunHuman("uninstall")
	if res.Code != 0 {
		t.Fatalf("exit %d %s", res.Code, res.Stderr)
	}
	wants(t, res.Stderr, "(its .agentready folder is gone)", "its git hooks refuse every commit there")
	wants(t, res.Stdout, "Hooks removed: ", "Hooks restored: pre-push", ".claude/settings.local.json")
	commits(t, dir)
	res = r.RunHuman("uninstall")
	if res.Code != 9 {
		t.Fatalf("nothing left to uninstall: %d %s", res.Code, res.Stderr)
	}
	wants(t, res.Stderr, "AR-E0127", "uninstall --global")
}

// TestUninstallInACopyOfAProject: a copied folder has the original's records, which name the original's hooks.
func TestUninstallInACopyOfAProject(t *testing.T) {
	c := newComputer(t, 1)
	dir := c.projects[0]
	twin := dir + "-copy"
	if err := os.CopyFS(twin, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	if res := c.in(twin).RunHuman("uninstall"); res.Code != 0 {
		t.Fatalf("exit %d %s", res.Code, res.Stderr)
	}
	commits(t, twin)
	if hookStates(t, c.in(dir))["pre-commit"] != "ok" {
		t.Error("the original lost its hooks")
	}
}
