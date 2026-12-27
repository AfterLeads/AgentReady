package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/testkit"
)

// TestInitRefusesAPersonsOwnFolders: a terminal opens in the home folder. As a project it would put everything a person
// keeps there into a git repository, so init neither takes it nor tells anybody to commit it.
func TestInitRefusesAPersonsOwnFolders(t *testing.T) {
	home := platform.Canonical(testkit.Isolate(t)) // as git names it: a Mac's temporary folder is behind a link
	r := &testkit.Runner{Dir: home}
	testkit.WriteFile(t, home, "letters/private.txt", "x")
	at := func(dir string) *testkit.Runner { return &testkit.Runner{Dir: dir} }
	refused := func(t *testing.T, r *testkit.Runner, parts ...string) {
		t.Helper()
		before := picture(t, home)
		for _, args := range [][]string{{"init"}, {"init", "--dry-run"}} {
			res := r.Run(args...)
			if res.Code != 2 || strings.Contains(res.Stderr, "git add -A") {
				t.Fatalf("%v: %d %s%s", args, res.Code, res.Stdout, res.Stderr)
			}
			wants(t, res.Stderr, parts...)
		}
		if picture(t, home) != before {
			t.Error("something was written")
		}
	}
	// follow runs the commands of the refusal, as somebody does who copies them one after the other.
	follow := func(t *testing.T, dir string) (project string) {
		t.Helper()
		_, steps, _ := strings.Cut(at(dir).Run("init").Stderr, "one after the other: ")
		for _, step := range strings.Split(strings.Split(strings.Split(steps, "\n")[0], "'. ")[0], "', '") {
			switch words := strings.SplitN(strings.Trim(step, "'"), " ", 2); words[0] {
			case "mkdir":
				if err := os.Mkdir(filepath.Join(dir, words[1]), 0o755); err != nil {
					t.Fatal(err)
				}
			case "cd":
				if to := strings.Trim(words[1], `"`); filepath.IsAbs(to) {
					dir = to
				} else {
					dir = filepath.Join(dir, to)
				}
			case "git":
				testkit.Git(t, dir, words[1])
			case "agentready":
				at(dir).Must(t, words[1])
				return dir
			}
		}
		t.Fatalf("no 'agentready init' in %q", steps)
		return ""
	}
	t.Run("home", func(t *testing.T) { refused(t, r, "AR-E0310", home, "your home folder", "mkdir my-project") })
	t.Run("the folder above it", func(t *testing.T) {
		refused(t, at(filepath.Dir(home)), "AR-E0310")
		project := follow(t, filepath.Dir(home))
		if platform.Canonical(project) != filepath.Join(home, "my-project") {
			t.Errorf("the steps lead to %s", project)
		}
		if err := os.RemoveAll(project); err != nil {
			t.Fatal(err)
		}
	})
	for _, d := range []string{"Desktop", "Documents", "Downloads", "OneDrive - Company/Documents", "OneDrive - Company"} {
		t.Run(d, func(t *testing.T) {
			testkit.WriteFile(t, home, d+"/cv.txt", "x")
			refused(t, at(filepath.Join(home, filepath.FromSlash(d))), "AR-E0310", filepath.Base(d))
		})
	}
	t.Run("a desktop in the person's language", func(t *testing.T) {
		testkit.WriteFile(t, home, ".config/user-dirs.dirs", "# from the desktop\nXDG_DESKTOP_DIR=\"$HOME/سطح المكتب\"\nXDG_MUSIC_DIR=\"$HOME/\"\n")
		testkit.WriteFile(t, home, "سطح المكتب/a.txt", "x")
		refused(t, at(filepath.Join(home, "سطح المكتب")), "AR-E0310")
	})
	t.Run("a new folder in each", func(t *testing.T) {
		for _, d := range []string{"shop", "Desktop/shop", "Documents/work/shop", "OneDriveTool"} {
			dir := filepath.Join(home, filepath.FromSlash(d))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			at(dir).Must(t, "init")
		}
	})
	t.Run("documents that are a repository on purpose", func(t *testing.T) {
		dir := filepath.Join(home, "Documents")
		testkit.Git(t, dir, "init", "-q")
		refused(t, at(dir), "AR-E0310") // nothing committed yet: not the moment to suggest it
		testkit.Git(t, dir, "add", "cv.txt")
		testkit.Git(t, dir, "commit", "-qm", "mine")
		at(dir).Must(t, "init")
	})
	t.Run("a repository in the home folder", func(t *testing.T) {
		testkit.Git(t, home, "init", "-q")
		refused(t, r, "AR-E0310")
		testkit.WriteFile(t, home, ".gitconfig-mine", "x")
		testkit.Git(t, home, "add", ".gitconfig-mine")
		testkit.Git(t, home, "commit", "-qm", "settings")
		refused(t, r, "AR-E0312", "agentready init --mode existing")
		follow(t, home)
		sub := filepath.Join(home, "blog")
		testkit.WriteFile(t, sub, "post.md", "x")
		refused(t, at(sub), "AR-E0311", "git init", home)
		if _, err := os.Stat(filepath.Join(home, ".agentready")); err == nil {
			t.Fatal("the home folder is a project")
		}
		r.Must(t, "init", "--mode", "existing")
		r.Must(t, "init") // one that is set up goes on
		if err := os.RemoveAll(filepath.Join(home, ".git")); err != nil {
			t.Fatal(err)
		}
		refused(t, r, "AR-E0310") // but it is not made a repository again
	})
}

// TestInitWithAHomeFolderInsideTheProject, as build machines and sandboxes have it.
func TestInitWithAHomeFolderInsideTheProject(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	home := filepath.Join(dir, ".cache", "home")
	testkit.WriteFile(t, home, "x", "x")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	testkit.WriteFile(t, dir, "src/a.go", "package a\n")
	(&testkit.Runner{Dir: filepath.Join(dir, "src")}).Must(t, "init", "--dry-run")
	(&testkit.Runner{Dir: dir}).Must(t, "init")
}

// TestADamagedVaultHistoryNeverRecordsInTheProject: git looks for a repository in the folders above, and the one above
// the vault is the person's own. What they had staged would be committed there, on a protected branch.
func TestADamagedVaultHistoryNeverRecordsInTheProject(t *testing.T) {
	for name, damage := range map[string]func(git string) error{
		"gone":       os.RemoveAll,
		"no HEAD":    func(git string) error { return os.Remove(filepath.Join(git, "HEAD")) },
		"empty HEAD": func(git string) error { return os.WriteFile(filepath.Join(git, "HEAD"), nil, 0o644) },
	} {
		t.Run(name, func(t *testing.T) {
			testkit.Isolate(t)
			dir := platform.Canonical(testkit.ExistingProject(t))
			r := &testkit.Runner{Dir: dir}
			r.Must(t, "init")
			vault := filepath.Join(dir, ".agentready")
			before := testkit.Git(t, vault, "rev-list", "HEAD")
			if err := damage(filepath.Join(vault, ".git")); err != nil {
				t.Fatal(err)
			}
			head := testkit.Git(t, dir, "rev-parse", "HEAD")
			testkit.WriteFile(t, dir, "half-done.txt", "private")
			testkit.Git(t, dir, "add", "half-done.txt")
			untouched := func(after string) {
				t.Helper()
				if got := testkit.Git(t, dir, "rev-parse", "HEAD"); got != head {
					t.Fatalf("after %s the project has a new commit: %s", after, testkit.Git(t, dir, "log", "--stat", "-1"))
				}
				if got := testkit.Git(t, dir, "status", "--porcelain"); !strings.Contains(got, "A  half-done.txt") {
					t.Errorf("after %s: %s", after, got)
				}
			}
			res := r.Run("hooks", "repair")
			untouched("hooks repair")
			if res.Code != 3 {
				t.Errorf("hooks repair: %d %s", res.Code, res.Stdout)
			}
			wants(t, res.Stderr, "AR-E0102", "the history in "+filepath.Join(vault, ".git"), "agentready init")
			res = r.Run("doctor")
			untouched("doctor")
			wants(t, res.Stdout, "vault history", "missing or damaged", "agentready init")
			res = r.Must(t, "init")
			untouched("init")
			wants(t, res.Stdout, "was missing or damaged; AgentReady records its changes there again")
			if strings.Contains(res.Stdout, "No changes") {
				t.Error(res.Stdout)
			}
			if got := testkit.Git(t, vault, "rev-list", "HEAD"); name != "gone" && !strings.HasSuffix(got, before) {
				t.Errorf("the earlier history is not there any more: %q, before %q", got, before)
			}
			r.Must(t, "hooks", "repair")
			untouched("a repair that can record")
			if res := r.Must(t, "init"); !strings.Contains(res.Stdout, "No changes") {
				t.Error(res.Stdout)
			}
		})
	}
}

// TestInitBringsLostSettingsBack: as the defaults they would quietly drop the person's checks and their profile.
func TestInitBringsLostSettingsBack(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	file := filepath.Join(dir, ".agentready", "config.yaml")
	save := func(text string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		testkit.Git(t, filepath.Join(dir, ".agentready"), "commit", "-qam", "settings")
	}
	mine := strings.Replace(readFile(t, file), "gates:", "# my note\ngates:", 1)
	save(mine)
	save("project: [\n") // cannot be read: the one before it comes back
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if res := r.Run("status"); !strings.Contains(res.Stderr, "AR-E0102") || !strings.Contains(res.Stderr, "agentready init") {
		t.Fatalf("status: %d %s", res.Code, res.Stderr)
	}
	wants(t, r.Must(t, "init", "--dry-run").Stdout, "config.yaml (the version AgentReady saved last)")
	res := r.Must(t, "init")
	if strings.Contains(res.Stdout, "No changes") || readFile(t, file) != mine {
		t.Fatalf("%s\n%s", res.Stdout, readFile(t, file))
	}
	wants(t, res.Stdout, "config.yaml was missing. The version that AgentReady saved last is back, from 20")
	if got := data(t, r.Must(t, "init", "--json")); got["no_changes"] != true || got["settings"] != nil {
		t.Errorf("a second time: %v", got)
	}

	// Also when more is lost than the settings, and when a part of the history cannot be read.
	remove := func(parts ...string) {
		t.Helper()
		if err := os.RemoveAll(filepath.Join(append([]string{dir, ".agentready"}, parts...)...)); err != nil {
			t.Fatal(err)
		}
	}
	remove("config.yaml")
	remove("state", "VERSION")
	wants(t, r.Must(t, "init").Stdout, "AgentReady saved last is back, from 20")
	first := strings.Fields(testkit.Git(t, filepath.Join(dir, ".agentready"), "rev-list", "--max-parents=0", "HEAD"))[0]
	remove("config.yaml")
	remove(".git", "objects", first[:2], first[2:])
	wants(t, r.Must(t, "init").Stdout, "AgentReady saved last is back")
	if readFile(t, file) != mine {
		t.Fatalf("got\n%s", readFile(t, file))
	}

	// Without any history the defaults are all there is, and init says so, even when it could not finish the first time.
	remove(".git")
	remove("config.yaml")
	if res := r.Must(t, "init", "--dry-run"); strings.Contains(res.Stdout, "saved last") {
		t.Errorf("a history that is not there is promised:\n%s", res.Stdout)
	}
	testkit.Git(t, filepath.Join(dir, ".agentready"), "init", "-q", "-b", "main")
	testkit.WriteFile(t, dir, ".agentready/.git/index.lock", "")
	if res := r.Run("init"); res.Code == 0 || !strings.Contains(res.Stderr, "index.lock") {
		t.Fatalf("while git cannot record: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	remove(".git", "index.lock")
	wants(t, r.Must(t, "init").Stdout, "AgentReady's history has none", "default settings")
}

// TestInitBringsLazyModeBack: the case the beginner test met.
func TestInitBringsLazyModeBack(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	if res := r.RunHuman("lazy", "on"); res.Code != 0 {
		t.Fatalf("lazy on: %d %s", res.Code, res.Stderr)
	}
	file := filepath.Join(dir, ".agentready", "config.yaml")
	want := readFile(t, file)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	r.Must(t, "init")
	if got := readFile(t, file); got != want || !strings.Contains(got, "lazy") {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}
