package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/config"
	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/platform"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

func init() {
	successLines["init"] = success{args: []string{"init"}, prepare: prepareNoProject}
	jsonCases["init"] = []jsonCase{
		{args: []string{"init"}, ok: true, prepare: prepareNoProject},
		{args: []string{"init", "--mode", "existing"}, ok: false, prepare: prepareNoProject},
	}
}

// gitIn is one git command in dir, with whatever configuration the test left visible.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := platform.Run(dir, nil, "git", args...)
	if err != nil {
		t.Fatalf("git %s: %s (%v)", strings.Join(args, " "), out, err)
	}
	return strings.TrimSpace(out)
}

// writeFile puts a file at path, making its folder.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// treeOf lists every file and folder under root, relative to it with slashes — the whole tree,
// what git keeps inside a repository included.
func treeOf(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." {
			return err
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// The folders init meets. Each hides the git settings of the developer.

// prepareFiles is a folder with a file that is no repository.
func prepareFiles(t *testing.T, dir string) project {
	t.Helper()
	hideGitSettings(t)
	writeFile(t, filepath.Join(dir, "main.go"), "package main\n")
	return project{}
}

// prepareRepoWithoutCommit is a repository whose branch has no commit, with a file.
func prepareRepoWithoutCommit(t *testing.T, dir string) project {
	t.Helper()
	hideGitSettings(t)
	gitIn(t, dir, "init", "-q", "-b", "develop")
	writeFile(t, filepath.Join(dir, "main.go"), "package main\n")
	return project{}
}

// prepareTracked is a repository with history and a tracked file.
func prepareTracked(t *testing.T, dir string) project {
	t.Helper()
	hideGitSettings(t)
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "config", "user.name", "AgentReady Test")
	gitIn(t, dir, "config", "user.email", "test@example.invalid")
	writeFile(t, filepath.Join(dir, "README.md"), "# A project\n")
	gitIn(t, dir, "add", "README.md")
	gitIn(t, dir, "commit", "-q", "-m", "chore(repo): initial commit")
	return project{vault: filepath.Join(dir, vault.VaultDirName)}
}

// prepareDetached is a repository with one commit on trunk and a detached head: nothing names a
// default branch.
func prepareDetached(t *testing.T, dir string) project {
	t.Helper()
	hideGitSettings(t)
	gitIn(t, dir, "init", "-q", "-b", "trunk")
	gitIn(t, dir, "config", "user.name", "AgentReady Test")
	gitIn(t, dir, "config", "user.email", "test@example.invalid")
	gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", "chore(repo): initial commit")
	gitIn(t, dir, "checkout", "-q", "--detach")
	return project{}
}

// prepareBlockedRepository is an empty folder in which git cannot make a repository: a .git that
// is a file with junk in it.
func prepareBlockedRepository(t *testing.T, dir string) project {
	t.Helper()
	hideGitSettings(t)
	writeFile(t, filepath.Join(dir, ".git"), "junk\n")
	return project{}
}

// prepareBlockedVault is an empty folder in which the vault cannot be made: a file
// where the folder of the vault must go.
func prepareBlockedVault(t *testing.T, dir string) project {
	t.Helper()
	hideGitSettings(t)
	writeFile(t, filepath.Join(dir, vault.VaultDirName), "junk\n")
	return project{}
}

// prepareOtherVault is a tracked project whose vault directory holds a configuration, memory
// files and a root file of the owner's — and no vault of the engine.
func prepareOtherVault(t *testing.T, dir string) project {
	t.Helper()
	p := prepareTracked(t, dir)
	writeFile(t, filepath.Join(p.vault, "config.yaml"), "profile: sandbox\n")
	writeFile(t, filepath.Join(p.vault, "memory", "INDEX.md"), "# My memory\n")
	writeFile(t, filepath.Join(p.vault, "memory", "LESSONS.md"), "mine\n")
	writeFile(t, filepath.Join(p.vault, "AGENTREADY.md"), "# A root file of my own\n")
	return p
}

// dataOf reads the data of an envelope of a command that did its work.
func dataOf(t *testing.T, out string) map[string]any {
	t.Helper()
	envelope := decodeJSON(t, out)
	if envelope["ok"] != true {
		t.Fatalf("the envelope is of a command that did its work, got %s", out)
	}
	data, _ := envelope["data"].(map[string]any)
	return data
}

// init in an empty folder makes the repository of the project on the default branch, the vault
// with a configuration that can be read, and one commit in the vault's own repository; it writes
// the initialisation and its steps to the worklog, and the project's repository does not show the
// vault.
func TestInitInAnEmptyFolderMakesTheRepositoryAndTheVault(t *testing.T) {
	code, out, errText, _ := inPrepared(t, prepareNoProject, "init")
	root := mustCwd(t)
	v := filepath.Join(root, vault.VaultDirName)
	if code != 0 || errText != "" {
		t.Fatalf("init does its work, got %d %q %q", code, out, errText)
	}
	for _, want := range []string{"Mode    : new · default branch main\n", "Vault   : " + v + "\n", "Next    : agentready status"} {
		if !strings.Contains(out, want) {
			t.Errorf("init says %q, got %q", want, out)
		}
	}
	if repo, err := vault.Inspect(root, nil); err != nil || !repo.Exists || repo.HasCommit || repo.Branch != "main" {
		t.Errorf("a repository without a commit on the default branch, got %+v %v", repo, err)
	}
	cfg, err := config.Load(filepath.Join(v, "config.yaml"))
	problems := []string{}
	if err == nil {
		problems = config.Validate(cfg)
	}
	if err != nil || len(problems) != 0 {
		t.Errorf("the configuration of the vault reads and is valid, got %v %q", err, problems)
	}
	if text, err := os.ReadFile(filepath.Join(v, "AGENTREADY.md")); err != nil || !strings.Contains(string(text), "## Rules that are enforced") {
		t.Errorf("the root file is the generated one, got %q %v", text, err)
	}
	events := logOf(t, v)
	var types []string
	for _, e := range events {
		types = append(types, e.Type)
	}
	if !slices.Equal(types, []string{"vault.initialised", "init.step.completed", "init.step.completed", "init.step.completed"}) {
		t.Fatalf("the initialisation and its three steps are recorded, in order, got %q", types)
	}
	if events[0].Data["mode"] != "new" || events[0].Data["default_branch"] != "main" {
		t.Errorf("the initialisation records the mode and the default branch, got %v", events[0].Data)
	}
	var steps []string
	for _, e := range events[1:] {
		steps = append(steps, e.Data["step"].(string))
	}
	if !slices.Equal(steps, []string{vault.StepExclude, vault.StepRootFile, vault.StepMemory}) {
		t.Errorf("the steps after the vault exists are recorded, got %q", steps)
	}
	if commits := vaultCommits(t, v); len(commits) != 1 || !strings.HasPrefix(commits[0], "chore(vault): init ") {
		t.Errorf("init makes exactly one commit in the vault, got %q", commits)
	}
	if status := gitIn(t, root, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Errorf("the project's repository does not show the vault, got %q", status)
	}
	// The same for a script.
	_, out, errText, _ = inPrepared(t, prepareNoProject, "--json", "init")
	data := dataOf(t, out)
	if errText != "" || data["mode"] != "new" || data["branch"] != "main" || data["dry_run"] != false || data["changed"] != true {
		t.Fatalf("the envelope says what was done, got %s", out)
	}
	said := writtenPaths(t, data)
	written := mustCwd(t)
	for _, want := range []string{".git", ".agentready/.git", ".agentready/AGENTREADY.md", ".agentready/config.yaml", ".agentready/memory/INDEX.md", ".git/info/exclude"} {
		if !slices.Contains(said, want) {
			t.Errorf("the envelope lists %s among what was written, got %q", want, said)
		}
	}
	// No path is listed twice, and every path the envelope lists is there.
	seen := map[string]bool{}
	for _, path := range said {
		if seen[path] {
			t.Errorf("the envelope lists %s twice, got %q", path, said)
		}
		seen[path] = true
		if _, err := os.Stat(filepath.Join(written, filepath.FromSlash(path))); err != nil {
			t.Errorf("the envelope lists a path that is there, %s: %v", path, err)
		}
	}
	if next, _ := data["next"].([]any); len(next) == 0 {
		t.Errorf("the envelope names what to do next, got %s", out)
	}
	// A dry run lists exactly what the run writes.
	_, preview, errText, _ := inPrepared(t, prepareNoProject, "init", "--dry-run", "--json")
	previewed := writtenPaths(t, dataOf(t, preview))
	if errText != "" || !slices.Equal(previewed, said) {
		t.Errorf("a dry run lists exactly what init writes, got %q against %q %q", previewed, said, errText)
	}
}

// writtenPaths lists the paths in what the envelope of init says was written, or would be.
func writtenPaths(t *testing.T, data map[string]any) []string {
	t.Helper()
	var paths []string
	for _, raw := range data["writes"].([]any) {
		write, _ := raw.(map[string]any)
		path, _ := write["path"].(string)
		paths = append(paths, path)
	}
	return paths
}

// mustCwd is the working directory of the test.
func mustCwd(t *testing.T) string {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// Files that no commit holds stop init before anything is written (04 §3.1): the engine never
// commits the files of the owner. The owner commits first; a dry run stops the same way.
func TestInitStopsWithExit5OnFilesNoCommitHoldsAndWritesNothing(t *testing.T) {
	for name, prepare := range map[string]func(*testing.T, string) project{"no repository": prepareFiles, "no commit": prepareRepoWithoutCommit} {
		dir := t.TempDir()
		prepare(t, dir)
		before := treeOf(t, dir)
		t.Chdir(dir)
		for _, args := range [][]string{{"init"}, {"init", "--dry-run"}} {
			code, _, errText := newHarness().run(args...)
			what, _, _ := threeLines(t, errText)
			if code != core.ExitHuman || !strings.Contains(what, "files that no commit holds") {
				t.Errorf("%s: %q stops with exit 5 and says why, got %d %q", name, strings.Join(args, " "), code, what)
			}
		}
		if after := treeOf(t, dir); !slices.Equal(after, before) {
			t.Errorf("%s: nothing is written, got %q against %q", name, after, before)
		}
	}
}

// A dry run stops after the preview (04 §3.1): it creates neither a repository nor a file and
// lists everything it would write.
func TestInitDryRunListsEverythingAndWritesNothing(t *testing.T) {
	code, out, errText, _ := inPrepared(t, prepareNoProject, "init", "--dry-run")
	root := mustCwd(t)
	if code != 0 || errText != "" {
		t.Fatalf("a dry run does its work, got %d %q %q", code, out, errText)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("a dry run creates neither a repository nor a file, got %v %v", entries, err)
	}
	for _, want := range []string{"dry run: nothing is written", "default branch main", "create  .git — the repository, on main\n", ".agentready/AGENTREADY.md", ".agentready/config.yaml",
		".agentready/memory/INDEX.md", ".agentready/state/VERSION", ".git/info/exclude", "Next    : agentready init"} {
		if !strings.Contains(out, want) {
			t.Errorf("the preview lists %q, got %q", want, out)
		}
	}
	_, out, errText, _ = inPrepared(t, prepareNoProject, "init", "--dry-run", "--json")
	data := dataOf(t, out)
	if errText != "" || data["dry_run"] != true || data["changed"] != false {
		t.Fatalf("the envelope of a dry run, got %s", out)
	}
	// No path is listed twice: each step says of a path only what it would do, and a path an
	// earlier step makes is in place for a later one.
	seen := map[string]bool{}
	for _, path := range writtenPaths(t, data) {
		if seen[path] {
			t.Errorf("the preview lists %s twice, got %q", path, writtenPaths(t, data))
		}
		seen[path] = true
	}
	for _, want := range []string{".git", ".agentready/AGENTREADY.md", ".agentready/config.yaml", ".git/info/exclude"} {
		if !slices.Contains(writtenPaths(t, data), want) {
			t.Errorf("the envelope lists %s among what it would write", want)
		}
	}
	if next, _ := data["next"].([]any); len(next) != 1 || next[0] != "agentready init" {
		t.Errorf("what to do next is init itself, got %v", next)
	}
}

// A second init reports no changes (AR-REQ-0106): it writes nothing, records nothing and commits
// nothing, and it keeps the mode and the default branch that were recorded — a --mode that names
// another mode is refused.
func TestInitTwiceReportsNoChangesAndKeepsWhatWasRecorded(t *testing.T) {
	if code, _, errText, _ := inPrepared(t, prepareNoProject, "init"); code != 0 {
		t.Fatalf("the first init does its work, got %d %q", code, errText)
	} else if code, out, errText := newHarness().run("init"); code != 0 || !strings.Contains(out, "No changes") || errText != "" {
		t.Fatalf("the second init reports no changes, got %d %q %q", code, out, errText)
	}
	v := filepath.Join(mustCwd(t), vault.VaultDirName)
	if events := logOf(t, v); len(events) != 4 {
		t.Errorf("the second init records nothing, got %d events", len(events))
	}
	if commits := vaultCommits(t, v); len(commits) != 1 {
		t.Errorf("the second init commits nothing, got %q", commits)
	}
	_, out, errText := newHarness().run("--json", "init")
	data := dataOf(t, out)
	writes, _ := data["writes"].([]any)
	if errText != "" || data["changed"] != false || len(writes) != 0 || data["mode"] != "new" || data["branch"] != "main" {
		t.Errorf("the envelope of the third init says no changes and what was recorded, got %s %q", out, errText)
	}
	if code, _, errText := newHarness().run("init", "--mode", "existing"); code != core.ExitUsage || !strings.Contains(errText, "it is new, not existing") {
		t.Errorf("a mode that is not the recorded one is refused, got %d %q", code, errText)
	}
	// Even after the project gains a commit, a repeated init still reports the mode it recorded the
	// first time and refuses --mode existing.
	root := mustCwd(t)
	gitIn(t, root, "config", "user.name", "AgentReady Test")
	gitIn(t, root, "config", "user.email", "test@example.invalid")
	writeFile(t, filepath.Join(root, "README.md"), "# Now tracked\n")
	gitIn(t, root, "add", "README.md")
	gitIn(t, root, "commit", "-q", "-m", "chore(repo): first commit")
	_, out, errText = newHarness().run("--json", "init")
	data = dataOf(t, out)
	if errText != "" || data["changed"] != false || data["mode"] != "new" || data["branch"] != "main" {
		t.Errorf("after the project gains a commit, init still keeps the recorded mode, got %s %q", out, errText)
	}
	if code, _, errText := newHarness().run("init", "--mode", "existing"); code != core.ExitUsage || !strings.Contains(errText, "it is new, not existing") {
		t.Errorf("a mode that is not the recorded one is refused, got %d %q", code, errText)
	}
}

// Init in a repository with history and tracked files changes no tracked file, makes no commit in
// the project's repository and leaves its status clean.
func TestInitInATrackedProjectTouchesNothingOfTheProject(t *testing.T) {
	code, out, errText, _ := inPrepared(t, prepareTracked, "init")
	root := mustCwd(t)
	if code != 0 || !strings.Contains(out, "Mode    : existing") || errText != "" {
		t.Fatalf("init in an existing project does its work, got %d %q %q", code, out, errText)
	}
	if status := gitIn(t, root, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Errorf("the status of the project is clean, got %q", status)
	}
	if files := gitIn(t, root, "ls-files"); files != "README.md" {
		t.Errorf("the project tracks what it tracked, got %q", files)
	}
	if count := gitIn(t, root, "rev-list", "--count", "HEAD"); count != "1" {
		t.Errorf("no commit is made in the project's repository, got %s commits", count)
	}
	if text, err := os.ReadFile(filepath.Join(root, "README.md")); err != nil || string(text) != "# A project\n" {
		t.Errorf("the tracked file is as it was, got %q %v", text, err)
	}
}

// AR-AC-01053: init in a folder whose vault directory already holds memory files, a configuration
// and a root file with other content leaves the memory files and the configuration
// byte-identical and replaces the root file after copying it to state/backups/.
func TestAR_AC_01053_InitKeepsWhatIsThereAndBacksUpARootFileItReplaces(t *testing.T) {
	dir := t.TempDir()
	p := prepareOtherVault(t, dir)
	kept := map[string]string{"config.yaml": "", "memory/INDEX.md": "", "memory/LESSONS.md": ""}
	for rel := range kept {
		content, err := os.ReadFile(filepath.Join(p.vault, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		kept[rel] = string(content)
	}
	t.Chdir(dir)
	code, out, errText := newHarness().run("--json", "init")
	if code != 0 || errText != "" {
		t.Fatalf("init does its work, got %d %q", code, errText)
	}
	for rel, content := range kept {
		if got, err := os.ReadFile(filepath.Join(p.vault, filepath.FromSlash(rel))); err != nil || string(got) != content {
			t.Errorf("%s stays byte-identical, got %q %v", rel, got, err)
		}
	}
	// The envelope says the same: the root file is replaced after a copy, and nothing of what
	// was kept is written.
	var replaced map[string]any
	for _, raw := range dataOf(t, out)["writes"].([]any) {
		write, _ := raw.(map[string]any)
		path, _ := write["path"].(string)
		if path == vault.VaultDirName+"/AGENTREADY.md" {
			replaced = write
		}
		if slices.Contains([]string{vault.VaultDirName + "/config.yaml", vault.VaultDirName + "/memory/INDEX.md", vault.VaultDirName + "/memory/LESSONS.md"}, path) {
			t.Errorf("what is there is not written, and the envelope says it was: %v", write)
		}
	}
	if replaced == nil || replaced["action"] != vault.ActionReplace || replaced["backup"] == "" {
		t.Errorf("the envelope says the root file was replaced after a copy to a backup, got %v in %s", replaced, out)
	}
	generated, err := vault.RootFile()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(p.vault, "AGENTREADY.md")); err != nil || !bytes.Equal(got, generated) {
		t.Errorf("the root file with other content is replaced by the generated one, got %q %v", got, err)
	}
	backups, err := os.ReadDir(filepath.Join(p.vault, "state", "backups"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("the other root file is copied to state/backups before, got %v %v", backups, err)
	}
	if got, err := os.ReadFile(filepath.Join(p.vault, "state", "backups", backups[0].Name())); err != nil || string(got) != "# A root file of my own\n" {
		t.Errorf("the copy is the other root file, got %q %v", got, err)
	}
}

// Init refuses what it must, each with its exit code and its code of the catalog: a mode that is
// no mode, a mode that is not the one found, a repository whose default branch cannot be named, a
// folder in which no repository can be made, a folder in which the vault cannot be made — in a dry
// run too —, a --vault that names another folder, and an argument it does not take. Each refusal
// writes nothing.
func TestInitRefusesWhatIsNotItsToTake(t *testing.T) {
	refusals := []struct {
		exit    int
		code    string
		because string // in the What of the refusal
		prepare func(t *testing.T, dir string) project
		args    []string
	}{
		{core.ExitUsage, codeInvalidArgument, `the mode must be new or existing, not "old"`, prepareNoProject, []string{"init", "--mode", "old"}},
		{core.ExitUsage, codeOtherMode, "it is new, not existing", prepareNoProject, []string{"init", "--mode", "existing"}},
		{core.ExitUsage, "AR-E2006", "The default branch of this repository cannot be named", prepareDetached, []string{"init"}},
		{core.ExitEnvironment, "AR-E4002", "The git repository could not be made", prepareBlockedRepository, []string{"init"}},
		{core.ExitEnvironment, "AR-E4003", "The vault could not be made", prepareBlockedVault, []string{"init"}},
		{core.ExitEnvironment, "AR-E4003", "The vault could not be made", prepareBlockedVault, []string{"init", "--dry-run"}},
		{core.ExitUsage, codeInvalidArgument, "init makes the vault in", prepareTracked, []string{"init", "--vault", "elsewhere"}},
		{core.ExitUsage, codeInvalidArgument, "agentready init takes no argument", prepareNoProject, []string{"init", "extra"}},
	}
	for _, r := range refusals {
		line := strings.Join(r.args, " ")
		dir := t.TempDir()
		r.prepare(t, dir)
		before := treeOf(t, dir)
		t.Chdir(dir)
		code, _, errText := newHarness().run(r.args...)
		what, _, _ := threeLines(t, errText)
		if code != r.exit || !strings.Contains(what, r.because) {
			t.Errorf("%q must exit %d and say %q, got %d %q", line, r.exit, r.because, code, what)
		}
		if after := treeOf(t, dir); !slices.Equal(after, before) {
			t.Errorf("%q writes nothing, got %q against %q", line, after, before)
		}
		_, out, _, _ := inPrepared(t, r.prepare, append([]string{"--json"}, r.args...)...)
		envelope := decodeJSON(t, out)
		failure, _ := envelope["error"].(map[string]any)
		if envelope["ok"] != false || failure == nil || failure["code"] != r.code {
			t.Errorf("%q refuses with %s in the envelope, got %s", line, r.code, out)
		}
	}
}

// The default branch of a repository init makes is what git names for new repositories (04 §3.1)
// — init.defaultBranch, else main —; the repository is made on it and the log records it.
func TestInitMakesTheRepositoryOnTheBranchGitNamesForNewOnes(t *testing.T) {
	setting := filepath.Join(t.TempDir(), "gitconfig")
	writeFile(t, setting, "[init]\n\tdefaultBranch = trunk\n")
	namesTrunk := func(t *testing.T, dir string) project {
		p := prepareNoProject(t, dir)
		t.Setenv("GIT_CONFIG_GLOBAL", filepath.ToSlash(setting))
		return p
	}
	code, out, errText, _ := inPrepared(t, namesTrunk, "init")
	if code != 0 || !strings.Contains(out, "default branch trunk\n") || errText != "" {
		t.Fatalf("init names the branch git names for new repositories, got %d %q %q", code, out, errText)
	}
	root := mustCwd(t)
	if repo, err := vault.Inspect(root, nil); err != nil || repo.Branch != "trunk" {
		t.Errorf("the repository is made on that branch, got %+v %v", repo, err)
	}
	if events := logOf(t, filepath.Join(root, vault.VaultDirName)); len(events) == 0 || events[0].Data["default_branch"] != "trunk" {
		t.Errorf("the initialisation records that branch, got %+v", events)
	}
}
