package e2e

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/config"
	"github.com/AfterLeads/AgentReady/internal/eventlog"
	"github.com/AfterLeads/AgentReady/internal/platform"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

func init() {
	successLines["init"] = success{args: []string{"init"}, prepare: prepareNothing}
}

// prepareNothing is a folder as it comes: the folder of a new project.
func prepareNothing(*testing.T, string) {}

// gitOf is one git command in dir, with the settings of the developer hidden from it.
func gitOf(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(append([]string{}, os.Environ()...), hermetic...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %s (%v)", strings.Join(args, " "), out, err)
	}
	return strings.TrimSpace(string(out))
}

// put writes a file, making its folder.
func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// trackedProject makes dir a repository with history and a tracked file, under an identity of its
// own.
func trackedProject(t *testing.T, dir string) {
	t.Helper()
	gitOf(t, dir, "init", "-q", "-b", "main")
	gitOf(t, dir, "config", "user.name", "AgentReady Test")
	gitOf(t, dir, "config", "user.email", "test@example.invalid")
	put(t, filepath.Join(dir, "README.md"), "# A project\n")
	gitOf(t, dir, "add", "README.md")
	gitOf(t, dir, "commit", "-q", "-m", "chore(repo): initial commit")
}

// treeOf lists every file and folder under root, relative to it with slashes.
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

// AR-AC-01041: `init` in an empty folder creates a git repository on the default branch, the vault
// and a valid configuration; in a folder with files but without any commit it exits 5 and writes
// nothing; `init --dry-run` creates neither a repository nor a file and lists everything it would
// write.
func TestAR_AC_01041_InitInAnEmptyFolderMakesARepositoryAndAVault(t *testing.T) {
	empty := t.TempDir()
	code, out, errText := run(t, empty, "init")
	if code != 0 || errText != "" || !strings.Contains(out, "default branch main\n") {
		t.Fatalf("init in an empty folder does its work, got %d %q %q", code, out, errText)
	}
	if branch := gitOf(t, empty, "symbolic-ref", "--short", "HEAD"); branch != "main" {
		t.Errorf("the repository is on the default branch, got %q", branch)
	}
	v := filepath.Join(empty, vault.VaultDirName)
	cfg, err := config.Load(filepath.Join(v, "config.yaml"))
	problems := []string{}
	if err == nil {
		problems = config.Validate(cfg)
	}
	if err != nil || len(problems) != 0 {
		t.Errorf("the vault holds a valid configuration, got %v %q", err, problems)
	}
	generated, err := vault.RootFile()
	if err != nil {
		t.Fatal(err)
	}
	if rootFile, err := os.ReadFile(filepath.Join(v, "AGENTREADY.md")); err != nil || !bytes.Equal(rootFile, generated) {
		t.Errorf("the vault holds the generated root file, got %q %v", rootFile, err)
	}

	// A folder with files but without any commit: exit 5, the refusal in three parts, and
	// nothing written.
	files := t.TempDir()
	put(t, filepath.Join(files, "main.go"), "package main\n")
	before := treeOf(t, files)
	code, out, errText = run(t, files, "init")
	if code != 5 {
		t.Fatalf("a folder with files and no commit exits 5, got %d %q %q", code, out, errText)
	}
	for _, label := range []string{"What: ", "Why: ", "Do: "} {
		if !strings.Contains(errText, label) {
			t.Errorf("the refusal carries %q, got %q", label, errText)
		}
	}
	if after := treeOf(t, files); !slices.Equal(after, before) {
		t.Errorf("nothing is written, got %q against %q", after, before)
	}

	// A dry run creates neither a repository nor a file, and lists everything it would write.
	preview := t.TempDir()
	code, out, errText = run(t, preview, "init", "--dry-run", "--json")
	if code != 0 || errText != "" {
		t.Fatalf("a dry run does its work, got %d %q %q", code, out, errText)
	}
	if entries, err := os.ReadDir(preview); err != nil || len(entries) != 0 {
		t.Fatalf("a dry run creates neither a repository nor a file, got %v %v", entries, err)
	}
	data, _ := jsonLine(t, out)["data"].(map[string]any)
	writes, _ := data["writes"].([]any)
	listed := map[string]bool{}
	for _, raw := range writes {
		write, _ := raw.(map[string]any)
		path, _ := write["path"].(string)
		listed[path] = true
	}
	if len(listed) < 40 {
		t.Fatalf("the preview lists the whole layout, got %d paths %v", len(listed), listed)
	}
	// What the run left under the folder is what the preview named — apart from what git keeps
	// for itself inside a repository (the exclude entry excepted, which the engine writes) and
	// from the worklog, which every command that changes the vault writes.
	for _, path := range treeOf(t, empty) {
		inside := strings.HasPrefix(path, ".git/") || strings.HasPrefix(path, vault.VaultDirName+"/.git/")
		worklog := strings.HasPrefix(path, vault.VaultDirName+"/state/events/")
		exempt := (inside && path != ".git/info/exclude") || worklog
		if exempt == listed[path] {
			t.Errorf("%s: listed %v, git's own or the worklog %v", path, listed[path], exempt)
		}
	}
	for path := range listed {
		if _, err := os.Stat(filepath.Join(empty, filepath.FromSlash(path))); err != nil {
			t.Errorf("the preview names %s, which the run does not make: %v", path, err)
		}
	}
	if _, out, errText := run(t, t.TempDir(), "init", "--dry-run"); errText != "" || !strings.Contains(out, "dry run: nothing is written") ||
		!strings.Contains(out, vault.VaultDirName+"/AGENTREADY.md") {
		t.Errorf("for a person the preview says that nothing is written and lists the paths, got %q %q", out, errText)
	}
}

// AR-AC-01051: `init` in a repository with history and tracked files leaves `git status` clean,
// changes no tracked file and creates no commit in the project repository.
func TestAR_AC_01051_InitInARepositoryWithHistoryLeavesTheProjectRepositoryAlone(t *testing.T) {
	dir := t.TempDir()
	trackedProject(t, dir)
	head := gitOf(t, dir, "rev-parse", "HEAD")
	code, out, errText := run(t, dir, "init")
	if code != 0 || !strings.Contains(out, "Mode    : existing") || errText != "" {
		t.Fatalf("init in a repository with history does its work, got %d %q %q", code, out, errText)
	}
	if status := gitOf(t, dir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Errorf("git status is clean, got %q", status)
	}
	if files := gitOf(t, dir, "ls-files"); files != "README.md" {
		t.Errorf("the repository tracks what it tracked, got %q", files)
	}
	if text, err := os.ReadFile(filepath.Join(dir, "README.md")); err != nil || string(text) != "# A project\n" {
		t.Errorf("the tracked file is as it was, got %q %v", text, err)
	}
	if after := gitOf(t, dir, "rev-parse", "HEAD"); after != head {
		t.Errorf("no commit is made in the project repository, got %s for %s", after, head)
	}
}

// AR-AC-00191: after `init` in private mode — the mode of every project whose owner did not opt
// the vault into the repository — `git status --porcelain --untracked-files=all` and `git ls-files`
// of the project show no file the engine created or changed. The vault stays out of the repository
// through the local exclude file, which is never committed.
func TestAR_AC_00191_AfterInitTheProjectRepositoryShowsNothingOfTheEngine(t *testing.T) {
	dir := t.TempDir()
	trackedProject(t, dir)
	if code, _, errText := run(t, dir, "init"); code != 0 {
		t.Fatalf("init does its work, got %d %q", code, errText)
	}
	if status := gitOf(t, dir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Errorf("git status shows nothing of the engine, got %q", status)
	}
	if files := gitOf(t, dir, "ls-files"); files != "README.md" {
		t.Errorf("git ls-files shows nothing of the engine, got %q", files)
	}
	if exclude, err := os.ReadFile(filepath.Join(dir, ".git", "info", "exclude")); err != nil || strings.Count(string(exclude), "/"+vault.VaultDirName+"/") != 1 {
		t.Errorf("the local exclude file names the vault exactly once, got %q %v", exclude, err)
	}
}

// faultNames reads the sources of the command line and of the vault for the points where a run can
// be killed: a call of platform.Fault or platform.AtomicWritePoint with a literal names a point,
// and one with a concatenation names a prefix. Reading them from the source keeps this suite
// deciding every point: one added without this test is not in the lists below and fails it.
func faultNames(t *testing.T) (points, prefixes []string) {
	t.Helper()
	fset := token.NewFileSet()
	for _, folder := range []string{"cli", "vault"} {
		sources, err := filepath.Glob(filepath.Join("..", "..", "internal", folder, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		scanned := 0
		for _, source := range sources {
			if strings.HasSuffix(source, "_test.go") {
				continue
			}
			scanned++
			file, err := parser.ParseFile(fset, source, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(file, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 {
					return true
				}
				name := ""
				switch function := call.Fun.(type) {
				case *ast.SelectorExpr:
					name = function.Sel.Name
				}
				if name != "Fault" && name != "AtomicWritePoint" {
					return true
				}
				literal := func(expr ast.Expr) (*ast.BasicLit, bool) {
					lit, ok := expr.(*ast.BasicLit)
					return lit, ok && lit.Kind == token.STRING
				}
				if lit, ok := literal(call.Args[0]); ok {
					points = append(points, strings.Trim(lit.Value, `"`))
					return true
				}
				if sum, ok := call.Args[0].(*ast.BinaryExpr); ok && sum.Op == token.ADD {
					if lit, ok := literal(sum.X); ok {
						prefixes = append(prefixes, strings.Trim(lit.Value, `"`))
					}
				}
				return true
			})
		}
		if scanned == 0 {
			t.Fatalf("expected non-test Go files under internal/%s, found none", folder)
		}
	}
	slices.Sort(points)
	points = slices.Compact(points)
	slices.Sort(prefixes)
	prefixes = slices.Compact(prefixes)
	return points, prefixes
}

// initSteps are the names of the steps of making a vault, as the engine lists them.
func initSteps() []string {
	var names []string
	for _, step := range (vault.Maker{}).Steps() {
		names = append(names, step.Name)
	}
	return names
}

// templateFiles lists the files a new vault starts with, relative to the vault with slashes, read
// from a vault the built engine just made: every file in it but what git keeps in its repository
// and the worklog.
func templateFiles(t *testing.T, v string) []string {
	t.Helper()
	var files []string
	for _, path := range treeOf(t, v) {
		if strings.HasPrefix(path, ".git/") || strings.HasPrefix(path, "state/events/") {
			continue
		}
		if info, err := os.Stat(filepath.Join(v, filepath.FromSlash(path))); err == nil && !info.IsDir() {
			files = append(files, path)
		}
	}
	return files
}

// notReached are the points a first run of init in an empty folder does not reach, each with the
// reason. Every other point the sources name must be reached, or this suite has not decided it.
var notReached = map[string]string{
	"init.root-file.backup":     "no root file with other content is there to be copied",
	"vault.lock.claim":          "only the takeover of a lock whose holder died reaches it",
	"vault.lock.takeover.event": "only the takeover of a lock whose holder died reaches it",
}

// AR-AC-01061: running `init` twice reports `no changes`; killing the first run after each step
// and repeating it completes the initialisation — at every point where a run can die.
func TestAR_AC_01061_InitTwiceReportsNoChangesAndCompletesAfterAKill(t *testing.T) {
	dir := t.TempDir()
	if code, _, errText := run(t, dir, "init"); code != 0 {
		t.Fatalf("the first init does its work, got %d %q", code, errText)
	}
	if code, out, errText := run(t, dir, "init"); code != 0 || !strings.Contains(out, "No changes") || errText != "" {
		t.Fatalf("the second init reports no changes, got %d %q %q", code, out, errText)
	}
	if code, out, errText := run(t, dir, "init", "--json"); code != 0 || errText != "" {
		t.Fatalf("the third init does its work, got %d %q %q", code, out, errText)
	} else if data, _ := jsonLine(t, out)["data"].(map[string]any); data["changed"] != false {
		t.Fatalf("the third init changed nothing, got %s", out)
	}

	points, prefixes := faultNames(t)
	for _, prefix := range prefixes {
		switch prefix {
		case "init.step.":
			for _, step := range initSteps() {
				points = append(points, prefix+step)
			}
		case "vault.create.":
			for _, file := range templateFiles(t, filepath.Join(dir, vault.VaultDirName)) {
				points = append(points, prefix+file)
			}
		default:
			t.Errorf("this suite spells out the points under %q: the sources name a prefix it does not know", prefix)
		}
	}
	slices.Sort(points)
	points = slices.Compact(points)
	for _, want := range []string{"init.repository", "init.step.directory", "init.step.repository", "init.step.exclude", "init.step.root-file", "init.step.memory"} {
		if !slices.Contains(points, want) {
			t.Fatalf("expected init fault point %s in discovered points %q", want, points)
		}
	}
	for _, point := range points {
		if _, decided := notReached[point]; decided {
			continue
		}
		for _, stage := range []string{"before", "after"} {
			killed := t.TempDir()
			cmd := command(killed, "init")
			cmd.Env = append(cmd.Env, platform.FaultEnv+"="+point+"."+stage)
			if out, err := cmd.CombinedOutput(); exitOf(t, err) != 9 {
				t.Errorf("%s.%s: the first run dies here, got %v %s", point, stage, err, out)
				continue
			}
			// Repeated, it completes.
			if code, out, errText := run(t, killed, "init"); code != 0 {
				t.Errorf("%s.%s: the repeated init does its work, got %d %q %q", point, stage, code, out, errText)
				continue
			}
			assertInitialised(t, killed, point+"."+stage)
		}
	}
	for point := range notReached {
		if !slices.Contains(points, point) {
			t.Errorf("%s is decided as not reached, and the sources no longer name it: drop it", point)
		}
	}
}

// assertInitialised holds a project to being completely initialised after a killed first run:
// nothing left to write, the exclude entry in place, the worklog whole and holding the
// initialisation and each step once, and one commit in the repository of the vault.
func assertInitialised(t *testing.T, root, where string) {
	t.Helper()
	v := filepath.Join(root, vault.VaultDirName)
	for _, step := range (vault.Maker{Root: root, Env: hermetic}).Steps() {
		if changes, err := step.Preview(); err != nil || len(changes) != 0 {
			t.Errorf("%s: nothing is left to write, step %s wants %+v (%v)", where, step.Name, changes, err)
		}
	}
	if exclude, err := os.ReadFile(filepath.Join(root, ".git", "info", "exclude")); err != nil || strings.Count(string(exclude), "/"+vault.VaultDirName+"/") != 1 {
		t.Errorf("%s: the exclude entry is in place, got %q %v", where, exclude, err)
	}
	store := eventlog.Store{Dir: v}
	events, _, err := store.ReadAll()
	if err != nil {
		t.Errorf("%s: the worklog reads, got %v", where, err)
		return
	}
	if err := store.Verify(); err != nil {
		t.Errorf("%s: the worklog is whole, got %v", where, err)
	}
	seen := map[string]int{}
	for _, e := range events {
		seen[e.Type+":"+e.Key]++
	}
	if seen["vault.initialised:vault.initialised"] != 1 {
		t.Errorf("%s: the initialisation is recorded once, got %d", where, seen["vault.initialised:vault.initialised"])
	}
	for _, step := range initSteps() {
		if step == vault.StepDirectory || step == vault.StepRepository {
			continue
		}
		if seen["init.step.completed:init.step.completed:"+step] != 1 {
			t.Errorf("%s: the step %s is recorded once, got %d", where, step, seen["init.step.completed:init.step.completed:"+step])
		}
	}
	if log, err := os.ReadFile(filepath.Join(v, ".git", "logs", "HEAD")); err != nil || len(strings.Split(strings.TrimSpace(string(log)), "\n")) != 1 {
		t.Errorf("%s: one commit in the repository of the vault, got %q %v", where, log, err)
	}
}
