package vault

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/platform"
)

// gitOf is one git command in dir, with the developer's settings hidden.
func gitOf(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := platform.Run(dir, hermeticGit, "git", args...)
	if err != nil {
		t.Fatalf("git %s: %s (%v)", strings.Join(args, " "), out, err)
	}
	return strings.TrimSpace(out)
}

// commitTree commits what lies in dir — nothing, too — under the fixture's own identity.
func commitTree(t *testing.T, dir, message string) {
	t.Helper()
	ownIdentity(t, dir)
	gitOf(t, dir, "add", "-A")
	gitOf(t, dir, "commit", "-q", "--allow-empty", "-m", message)
}

// settingsFile is a global git configuration with the given content: a test's git calls read it
// and nothing else of the developer's.
func settingsFile(t *testing.T, content string) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return []string{"GIT_CONFIG_GLOBAL=" + filepath.ToSlash(path), "GIT_CONFIG_NOSYSTEM=1"}
}

// pathsOf lists every file and folder under root, relative to it with slashes; of a repository it
// names the .git entry and nothing inside it.
func pathsOf(t *testing.T, root string) []string {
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
		if d.Name() == ".git" && d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// Inspect says what a folder is (04 §3.1): a work tree or not, whether its branch has a commit,
// whether that commit is empty, and whether the working tree holds anything outside .git and the
// vault directory. The mode follows: new for an empty project, existing for any other.
func TestInspectSaysWhatAFolderIsAndNamesItsMode(t *testing.T) {
	empty := t.TempDir()
	if r, err := Inspect(empty, hermeticGit); err != nil || r.Exists || !r.Empty || r.HasCommit || !r.EmptyTree || r.Root != empty || r.Branch != "" {
		t.Fatalf("an empty folder is no repository and an empty project, got %+v %v", r, err)
	} else if r.Mode() != ModeNew {
		t.Fatalf("an empty project is new, got %q", r.Mode())
	}
	files := t.TempDir()
	if err := os.WriteFile(filepath.Join(files, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, err := Inspect(files, hermeticGit); err != nil || r.Exists || r.Empty || r.Mode() != ModeExisting {
		t.Fatalf("a folder with a file is no repository and no empty project, got %+v %v", r, err)
	}
	// The vault directory is not content: a folder that holds nothing else is empty.
	withVault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(withVault, VaultDirName, "memory"), 0o700); err != nil {
		t.Fatal(err)
	}
	if r, err := Inspect(withVault, hermeticGit); err != nil || !r.Empty || r.Mode() != ModeNew {
		t.Fatalf("the vault directory does not count as content, got %+v %v", r, err)
	}
	headless := t.TempDir()
	gitOf(t, headless, "init", "-q", "-b", "develop")
	if r, err := Inspect(headless, hermeticGit); err != nil || !r.Exists || r.HasCommit || !r.Empty || r.Branch != "develop" || r.Root != headless {
		t.Fatalf("a repository without a commit, got %+v %v", r, err)
	}
	if err := os.WriteFile(filepath.Join(headless, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, err := Inspect(headless, hermeticGit); err != nil || r.Empty || r.Mode() != ModeExisting {
		t.Fatalf("files without a commit are no empty project, got %+v %v", r, err)
	}
	// A repository whose only commit has an empty tree is an empty project; one that tracks a
	// file is not.
	rooted := t.TempDir()
	gitOf(t, rooted, "init", "-q", "-b", "main")
	ownIdentity(t, rooted)
	gitOf(t, rooted, "commit", "-q", "--allow-empty", "-m", "chore(repo): initial commit")
	if r, err := Inspect(rooted, hermeticGit); err != nil || !r.HasCommit || !r.EmptyTree || !r.Empty || r.Branch != "main" || r.Mode() != ModeNew {
		t.Fatalf("a repository with an empty root commit is an empty project, got %+v %v", r, err)
	}
	if err := os.WriteFile(filepath.Join(rooted, ".gitignore"), []byte("/bin/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitOf(t, rooted, "add", ".gitignore")
	gitOf(t, rooted, "commit", "-q", "-m", "chore(repo): gitignore")
	if r, err := Inspect(rooted, hermeticGit); err != nil || r.EmptyTree || r.Empty || r.Mode() != ModeExisting {
		t.Fatalf("a repository that tracks a file is an existing project, got %+v %v", r, err)
	}
}

// defaultBranchOf names the default branch of the repository in dir, or the failure.
func defaultBranchOf(dir string, env []string) (string, error) {
	r, err := Inspect(dir, env)
	if err != nil {
		return "", err
	}
	return r.DefaultBranch("origin", env)
}

// The default branch is the one `auto` protects (04 §3.1): without a repository the one git names
// for new repositories, else main; in a repository without commits the branch checked out; with
// commits, the first that exists of the branch the remote's HEAD points at, the one git names for
// new repositories, main, master and the branch checked out — and with a detached head and none
// of them, a usage error that asks to check out the branch to protect.
func TestTheDefaultBranchFollowsTheDocumentedOrder(t *testing.T) {
	noRepository := t.TempDir()
	if b, err := defaultBranchOf(noRepository, hermeticGit); err != nil || b != "main" {
		t.Fatalf("without a repository and without a setting: main, got %q %v", b, err)
	}
	if b, err := defaultBranchOf(noRepository, settingsFile(t, "[init]\n\tdefaultBranch = trunk\n")); err != nil || b != "trunk" {
		t.Fatalf("without a repository: the setting of git, got %q %v", b, err)
	}
	headless := t.TempDir()
	gitOf(t, headless, "init", "-q", "-b", "develop")
	if b, err := defaultBranchOf(headless, settingsFile(t, "[init]\n\tdefaultBranch = trunk\n")); err != nil || b != "develop" {
		t.Fatalf("without a commit: the branch checked out, whatever git names for new repositories, got %q %v", b, err)
	}

	// A repository with commits, main, master, develop and release, and nothing said: main comes
	// before master.
	repo := t.TempDir()
	gitOf(t, repo, "init", "-q", "-b", "main")
	commitTree(t, repo, "first")
	gitOf(t, repo, "branch", "master")
	gitOf(t, repo, "branch", "develop")
	gitOf(t, repo, "branch", "release")
	if b, err := defaultBranchOf(repo, hermeticGit); err != nil || b != "main" {
		t.Fatalf("no remote and no setting: main, got %q %v", b, err)
	}
	if b, err := defaultBranchOf(repo, settingsFile(t, "[init]\n\tdefaultBranch = develop\n")); err != nil || b != "develop" {
		t.Fatalf("the setting of git names a branch that exists, got %q %v", b, err)
	}
	if b, err := defaultBranchOf(repo, settingsFile(t, "[init]\n\tdefaultBranch = nothing\n")); err != nil || b != "main" {
		t.Fatalf("the setting names a branch that is not there: main, got %q %v", b, err)
	}
	// The branch the remote's HEAD points at comes before all of that. Real git symbolic refs for a
	// remote HEAD always point to refs/remotes/<remote>/<branch>; a non-remote ref is ignored.
	gitOf(t, repo, "update-ref", "refs/remotes/origin/release", "refs/heads/release")
	gitOf(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/heads/release")
	if b, err := defaultBranchOf(repo, hermeticGit); err != nil || b != "main" {
		t.Fatalf("a non-remote HEAD target is ignored and falls back to main, got %q %v", b, err)
	}
	gitOf(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/release")
	if b, err := defaultBranchOf(repo, settingsFile(t, "[init]\n\tdefaultBranch = develop\n")); err != nil || b != "release" {
		t.Fatalf("the branch the remote points at, got %q %v", b, err)
	}

	// Without main: master, and after it the branch checked out.
	old := t.TempDir()
	gitOf(t, old, "init", "-q", "-b", "master")
	commitTree(t, old, "first")
	if b, err := defaultBranchOf(old, hermeticGit); err != nil || b != "master" {
		t.Fatalf("no main and no setting: master, got %q %v", b, err)
	}
	trunk := t.TempDir()
	gitOf(t, trunk, "init", "-q", "-b", "trunk")
	commitTree(t, trunk, "first")
	if b, err := defaultBranchOf(trunk, hermeticGit); err != nil || b != "trunk" {
		t.Fatalf("none of the candidates: the branch checked out, got %q %v", b, err)
	}
	gitOf(t, trunk, "checkout", "-q", "--detach")
	_, err := defaultBranchOf(trunk, hermeticGit)
	var e *Error
	if !errors.As(err, &e) || e.Code != core.ExitUsage || e.ID != "AR-E2006" {
		t.Fatalf("a detached head with no candidate is a usage error, got %v", err)
	}
}

// InitRepository makes the folder a repository whose checked-out branch is the one named, and
// nothing else: no commit, no file.
func TestInitRepositoryMakesARepositoryOnTheBranchAndNothingElse(t *testing.T) {
	root := t.TempDir()
	if err := InitRepository(root, "trunk", hermeticGit); err != nil {
		t.Fatal(err)
	}
	r, err := Inspect(root, hermeticGit)
	if err != nil || !r.Exists || r.HasCommit || !r.Empty || r.Branch != "trunk" {
		t.Fatalf("a repository without a commit on the branch named, got %+v %v", r, err)
	}
	if paths := pathsOf(t, root); !slices.Equal(paths, []string{".git"}) {
		t.Fatalf("the repository and nothing else, got %q", paths)
	}
	// When git cannot be launched (missing working directory -> empty output), AR-E4002 still
	// carries a non-empty message from err.Error() rather than an empty string.
	err = InitRepository(filepath.Join(t.TempDir(), "does-not-exist"), "main", hermeticGit)
	var ve *Error
	if !errors.As(err, &ve) || ve.Code != core.ExitEnvironment || ve.ID != "AR-E4002" || strings.TrimSpace(ve.Msg) == "" {
		t.Fatalf("launch failure must populate AR-E4002 Msg, got %+v", err)
	}
}

// applySteps runs every step of the maker and returns what they wrote.
func applySteps(m Maker) ([]Change, error) {
	var all []Change
	for _, step := range m.Steps() {
		changes, err := step.Apply()
		if err != nil {
			return all, err
		}
		all = append(all, changes...)
	}
	return all, nil
}

// previewSteps says what every step of the maker would write.
func previewSteps(m Maker) ([]Change, error) {
	var all []Change
	for _, step := range m.Steps() {
		changes, err := step.Preview()
		if err != nil {
			return all, err
		}
		all = append(all, changes...)
	}
	return all, nil
}

// inside is whether a path lies in a repository, where git keeps its own files.
func inside(path string) bool {
	return strings.HasPrefix(path, ".git/") || strings.HasPrefix(path, VaultDirName+"/.git/")
}

// The maker says what it would write — the whole layout, the vault's repository and the exclude
// entry — and the preview writes nothing; what it writes is exactly what it said.
func TestTheMakerPreviewsTheWholeLayoutAndWritesWhatItSaid(t *testing.T) {
	root := t.TempDir()
	m := Maker{Root: root, Env: hermeticGit}
	preview, err := previewSteps(m)
	if err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("the preview writes nothing, got %v %v", entries, err)
	}
	var said []string
	for _, c := range preview {
		// In an empty folder everything is created — except the entry of the exclude file, which
		// is a line added to the file git makes with the repository.
		action := ActionCreate
		if c.Path == ".git/info/exclude" {
			action = ActionAppend
		}
		if c.Action != action || c.Backup != "" {
			t.Errorf("in an empty folder %s is %s, got %+v", c.Path, action, c)
		}
		if !inside(c.Path) && c.Path != ".git/info/exclude" {
			said = append(said, c.Path)
		}
	}
	slices.Sort(said)
	for _, want := range []string{VaultDirName, VaultDirName + "/.git", VaultDirName + "/AGENTREADY.md", VaultDirName + "/config.yaml",
		VaultDirName + "/memory/INDEX.md", VaultDirName + "/state/VERSION"} {
		if !slices.Contains(said, want) {
			t.Errorf("the preview names %s, got %q", want, said)
		}
	}
	if written, err := applySteps(m); err != nil {
		t.Fatal(err)
	} else if len(written) != len(preview) {
		t.Fatalf("the maker writes what it said, %d against %d", len(written), len(preview))
	}
	// Every path under the folder that is not git's own is one the preview named, and every one
	// named is there.
	var made []string
	for _, p := range pathsOf(t, root) {
		if !inside(p) && p != ".git" {
			made = append(made, p)
		}
	}
	if !slices.Equal(said, made) {
		t.Errorf("the preview is what lies there afterwards.\nsaid: %q\nmade: %q", said, made)
	}
	if exclude, err := os.ReadFile(filepath.Join(root, ".git", "info", "exclude")); err != nil || strings.Count(string(exclude), excludeEntry) != 1 {
		t.Errorf("the exclude file carries the entry of the vault exactly once, got %q %v", exclude, err)
	}
	// With everything in place there is nothing left to write.
	if again, err := previewSteps(m); err != nil || len(again) != 0 {
		t.Fatalf("nothing left to write, got %+v %v", again, err)
	}
	if again, err := applySteps(m); err != nil || len(again) != 0 {
		t.Fatalf("nothing left to make, got %+v %v", again, err)
	}
}

// Content that is in the vault directory is kept (AR-REQ-0105): a configuration and memory files
// that exist stay byte-identical, a root file with other content is copied to state/backups and
// replaced, and what is missing is made. A second root file with other content gets a backup of
// its own; the first stays.
func TestTheMakerKeepsWhatIsThereAndBacksUpARootFileItReplaces(t *testing.T) {
	root := t.TempDir()
	v := filepath.Join(root, VaultDirName)
	for _, folder := range []string{"memory", "state/backups"} {
		if err := os.MkdirAll(filepath.Join(v, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	kept := map[string]string{
		"config.yaml":       "profile: sandbox\n",
		"memory/INDEX.md":   "# My memory\n",
		"memory/LESSONS.md": "mine\n",
	}
	for rel, content := range kept {
		if err := os.WriteFile(filepath.Join(v, filepath.FromSlash(rel)), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(v, "AGENTREADY.md"), []byte("# A root file of my own\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := Maker{Root: root, Env: hermeticGit}
	written, err := applySteps(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range written {
		if strings.HasPrefix(c.Path, VaultDirName+"/") && slices.Contains([]string{"config.yaml", "memory/INDEX.md", "memory/LESSONS.md"}, strings.TrimPrefix(c.Path, VaultDirName+"/")) {
			t.Errorf("what is there is not written, got %+v", c)
		}
	}
	for rel, content := range kept {
		if got, err := os.ReadFile(filepath.Join(v, filepath.FromSlash(rel))); err != nil || string(got) != content {
			t.Errorf("%s stays byte-identical, got %q %v", rel, got, err)
		}
	}
	generated, err := RootFile()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(v, "AGENTREADY.md")); err != nil || !bytes.Equal(got, generated) {
		t.Fatalf("the root file with other content is replaced by the generated one, got %q %v", got, err)
	}
	backups, err := os.ReadDir(filepath.Join(v, "state", "backups"))
	if err != nil || len(backups) != 1 || !strings.HasPrefix(backups[0].Name(), "AGENTREADY.") {
		t.Fatalf("the other root file is copied to state/backups before, got %v %v", backups, err)
	}
	if got, err := os.ReadFile(filepath.Join(v, "state", "backups", backups[0].Name())); err != nil || string(got) != "# A root file of my own\n" {
		t.Fatalf("the copy is the other root file, got %q %v", got, err)
	}
	var said []Change
	for _, step := range m.Steps() {
		if step.Name != StepRootFile {
			continue
		}
		said, err = step.Preview()
	}
	if err != nil || len(said) != 0 {
		t.Fatalf("the preview says the replaced root file needs no backup again, got %+v %v", said, err)
	}
	// Another root file of the owner's: replaced too, with a backup of its own.
	if err := os.WriteFile(filepath.Join(v, "AGENTREADY.md"), []byte("# Changed by hand\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rootFile := m.Steps()[slices.IndexFunc(m.Steps(), func(s Step) bool { return s.Name == StepRootFile })]
	if changes, err := rootFile.Preview(); err != nil || len(changes) != 1 || changes[0].Action != ActionReplace || changes[0].Backup == "" {
		t.Fatalf("the preview says the root file is replaced after a copy to %s, got %+v %v", changes[0].Backup, changes, err)
	} else if changes, err := rootFile.Apply(); err != nil || len(changes) != 1 || changes[0].Action != ActionReplace {
		t.Fatalf("the root file is replaced, got %+v %v", changes, err)
	}
	if backups, err := os.ReadDir(filepath.Join(v, "state", "backups")); err != nil || len(backups) != 2 {
		t.Fatalf("two root files replaced, two copies, got %d %v", len(backups), err)
	}
}

// AR-AC-01031: the generated AGENTREADY.md is the golden one — at most 60 lines, naming the memory
// index, the configuration, the plans, the records and the skills, and holding no identifier of a
// task, a feature or a session. The golden file is what `go run ./tools/dev gen --golden` writes.
func TestAR_AC_01031_TheGeneratedRootFileIsTheGoldenOne(t *testing.T) {
	generated, err := RootFile()
	if err != nil {
		t.Fatal(err)
	}
	golden, err := os.ReadFile(filepath.Join("testdata", "AGENTREADY.md"))
	if err != nil || !bytes.Equal(generated, golden) {
		t.Fatalf("the generated root file differs from testdata/AGENTREADY.md (regenerate with go run ./tools/dev gen --golden): %v\n%s", err, generated)
	}
	text := strings.TrimSuffix(string(generated), "\n")
	if lines := strings.Count(text, "\n") + 1; lines > 60 {
		t.Errorf("at most 60 lines, got %d", lines)
	}
	for _, want := range []string{"memory/INDEX.md", "config.yaml", "plans/", "records/", "kit/skills/INDEX.md"} {
		if !strings.Contains(text, want) {
			t.Errorf("the root file names %s", want)
		}
	}
	if id := regexp.MustCompile(`AR-[A-Z]+-[0-9]+`).FindString(text); id != "" {
		t.Errorf("the root file holds no identifier, found %s", id)
	}
	// Rendered under an alternate brand, no hardcoded default product name remains (AR-REQ-0117).
	alt, err := renderRootFile("OtherTool", "othertool", ".othertool", "othertool-")
	if err != nil {
		t.Fatal(err)
	}
	altText := string(alt)
	for _, want := range []string{"# OtherTool", "(`othertool`)", "`.othertool/`", "`othertool-review`", "`othertool status`"} {
		if !strings.Contains(altText, want) {
			t.Errorf("alternate brand root file must contain %q", want)
		}
	}
	if strings.Contains(strings.ToLower(altText), "agentready") {
		t.Errorf("alternate brand root file must not hardcode agentready:\n%s", altText)
	}
}

// A run killed while git made the repository of the vault leaves it half made — a .git folder
// that is no repository for git. The next run completes it: it asks git, not the folder, and
// makes the repository again; the preview claims nothing to write, for the path is there.
func TestTheMakerCompletesARepositoryOfTheVaultThatWasLeftHalfMade(t *testing.T) {
	root := t.TempDir()
	m := Maker{Root: root, Env: hermeticGit}
	half := filepath.Join(root, VaultDirName, ".git")
	if err := os.MkdirAll(half, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(half, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := platform.Run(half, hermeticGit, "git", "rev-parse", "--git-dir"); err == nil {
		t.Fatalf("the condition is made real: a .git folder with only HEAD is no repository, git said %q", out)
	}
	if changes, err := applySteps(m); err != nil {
		t.Fatal(err)
	} else {
		for _, c := range changes {
			if c.Path == VaultDirName+"/.git" {
				t.Errorf("the path is there, so nothing is claimed to be created, got %+v", c)
			}
		}
	}
	v := filepath.Join(root, VaultDirName)
	if out, err := platform.Run(v, hermeticGit, "git", "rev-parse", "--git-dir"); err != nil || strings.TrimSpace(out) != ".git" {
		t.Fatalf("the repository is completed, got %q %v", out, err)
	}
	if branch := gitOf(t, v, "symbolic-ref", "--short", "HEAD"); branch != "main" {
		t.Errorf("on the branch the half-made repository named, got %q", branch)
	}
	if err := CommitAll(v, "chore(vault): create the vault", hermeticGit); err != nil {
		t.Errorf("the completed repository takes the commit of the vault, got %v", err)
	}
	// The same when the project root already holds a real parent .git repository: hasRepository
	// must NOT walk up to the parent .git, Maker must complete .agentready/.git, and CommitAll must
	// commit into the vault repository while leaving the parent project repository untouched.
	parent := t.TempDir()
	gitOf(t, parent, "init", "-q", "-b", "main")
	commitTree(t, parent, "chore(repo): project commit")
	parentHead := gitOf(t, parent, "rev-parse", "HEAD")
	parentHalf := filepath.Join(parent, VaultDirName, ".git")
	if err := os.MkdirAll(parentHalf, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parentHalf, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pm := Maker{Root: parent, Env: hermeticGit}
	if pm.hasRepository() {
		t.Fatal("hasRepository must be false for a half-made vault .git even inside a parent git repo")
	}
	if _, err := applySteps(pm); err != nil {
		t.Fatal(err)
	}
	if !pm.hasRepository() {
		t.Fatal("after applySteps, the vault owns its own repository")
	}
	pv := filepath.Join(parent, VaultDirName)
	if err := CommitAll(pv, "chore(vault): create the vault", hermeticGit); err != nil {
		t.Fatalf("vault commit after completing half-made repo: %v", err)
	}
	if got := gitOf(t, parent, "rev-parse", "HEAD"); got != parentHead {
		t.Errorf("parent project HEAD must not move when committing vault, got %s vs %s", got, parentHead)
	}
	if status := gitOf(t, parent, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Errorf("parent project status must stay clean, got %q", status)
	}
}

// Uncommitted says whether a folder holds files that no commit holds (04 §3.1): a folder with
// files that is no repository, and a repository whose branch has no commit. An empty folder does
// not, nor one with a commit — whatever its working tree holds: a project is empty only when the
// working tree holds nothing and the commit has an empty tree.
func TestUncommittedSaysWhetherFilesHaveNoCommit(t *testing.T) {
	empty := t.TempDir()
	if r, err := Inspect(empty, hermeticGit); err != nil || r.Uncommitted() || r.Mode() != ModeNew {
		t.Fatalf("an empty folder holds no files that need a commit, got %+v %v", r, err)
	}
	files := t.TempDir()
	if err := os.WriteFile(filepath.Join(files, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, err := Inspect(files, hermeticGit); err != nil || !r.Uncommitted() || r.Mode() != ModeExisting {
		t.Fatalf("a folder with files and no repository, got %+v %v", r, err)
	}
	headless := t.TempDir()
	gitOf(t, headless, "init", "-q", "-b", "develop")
	if err := os.WriteFile(filepath.Join(headless, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, err := Inspect(headless, hermeticGit); err != nil || !r.Uncommitted() {
		t.Fatalf("a repository whose branch has no commit, got %+v %v", r, err)
	}
	// A repository whose commit holds a file, with the file gone from the working tree: the
	// project is not empty, and nothing needs a commit.
	tracked := t.TempDir()
	gitOf(t, tracked, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(tracked, "first.txt"), []byte("first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	commitTree(t, tracked, "first")
	if err := os.Remove(filepath.Join(tracked, "first.txt")); err != nil {
		t.Fatal(err)
	}
	if r, err := Inspect(tracked, hermeticGit); err != nil || r.Uncommitted() || r.Empty || r.EmptyTree || r.Mode() != ModeExisting {
		t.Fatalf("a commit with a tree makes a project existing, got %+v %v", r, err)
	}
}

// The exclude step asks whether its file is there the same way on every platform: where .git is a
// file, the exclude file cannot exist — Windows says the path is missing, the others that a folder
// on the way is no folder — and the preview says the entry would be appended, whatever the system.
func TestTheExcludeStepReadsAMissingFileAlikeOnEveryPlatform(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".git"), []byte("junk\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := Maker{Root: root, Env: hermeticGit}
	for _, step := range m.Steps() {
		if step.Name != StepExclude {
			continue
		}
		if changes, err := step.Preview(); err != nil || len(changes) != 1 || changes[0].Action != ActionAppend {
			t.Fatalf("the entry would be appended, got %+v %v", changes, err)
		}
	}
	// A vault folder that is a file: the folders cannot be made, and the preview says so too.
	if err := os.WriteFile(filepath.Join(root, VaultDirName), []byte("junk\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, step := range m.Steps() {
		if step.Name != StepDirectory {
			continue
		}
		if changes, err := step.Preview(); err == nil {
			t.Fatalf("a file where the vault's folder must be blocks the making, got %+v", changes)
		}
	}
}
