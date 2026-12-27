package detect

import (
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if strings.ReplaceAll(string(want), "\r\n", "\n") != string(got) {
		t.Fatalf("%s differs:\n--- want\n%s\n--- got\n%s", name, want, got)
	}
}

func TestCatalogIsValid(t *testing.T) {
	sigs, err := LoadCatalog(signatureFiles)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, sg := range sigs {
		if seen[sg.ID] {
			t.Errorf("signature %s is defined twice", sg.ID)
		}
		seen[sg.ID] = true
	}
	if len(sigs) < 30 {
		t.Fatalf("%d signatures", len(sigs))
	}
}

// The fixture repositories of the detection golden test, as files.
var fixtures = map[string]map[string]string{
	"go-cli": {
		"go.mod": "module example.com/tool\n\ngo 1.27\n", "cmd/tool/main.go": "package main\n\nfunc main() {}\n",
		".github/workflows/ci.yml": "on: push\n", "AGENTS.md": "# Agents\n",
	},
	"go-http-service": {
		"go.mod":              "module example.com/shortly\n\ngo 1.27\n",
		"cmd/shortly/main.go": "package main\n\nimport \"net/http\"\n\nfunc main() { _ = http.ListenAndServe(\":8080\", nil) }\n",
	},
	"node-web": {
		"package.json":   `{"name":"web","scripts":{"build":"next build","lint":"eslint .","test":"vitest run","test:e2e":"playwright test"},"devDependencies":{"typescript":"5.9.0"}}`,
		"pnpm-lock.yaml": "lockfileVersion: '9.0'\n", "next.config.ts": "export default {}\n", "tsconfig.json": "{}\n",
		".husky/pre-commit": "pnpm lint\n", "CLAUDE.md": "# Claude\n",
	},
	"python-lib": {
		"pyproject.toml":      "[project]\nname = \"lib\"\n\n[tool.ruff]\nline-length = 100\n\n[tool.mypy]\nstrict = true\n",
		"src/lib/__init__.py": "", ".pre-commit-config.yaml": "repos: []\n",
	},
	"monorepo": {
		"package.json": `{"name":"root","private":true,"workspaces":["packages/*"],"scripts":{"build":"turbo build","test":"turbo test"}}`,
		"turbo.json":   "{}\n", "yarn.lock": "", "packages/a/package.json": `{"name":"a"}`,
		".gitlab-ci.yml":      "test:\n  script: yarn test\n",
		"packages/b/index.js": "",
	},
	"terraform": {
		"main.tf": "terraform {}\n", "variables.tf": "", "Dockerfile": "FROM scratch\n",
	},
	"documentation": {
		"README.md": "# Handbook\n", "docs/index.md": "# Start\n", "mkdocs.yml": "site_name: Handbook\n",
	},
}

func TestAR_AC_02031_DetectFixturesMatchTheirGoldenFacts(t *testing.T) {
	for name, files := range fixtures {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, files)
			r := Detect(dir)
			b, err := json.MarshalIndent(r, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "detect-"+name+".golden.json", append(b, '\n'))
		})
	}
}

// ownGit drops the variables that a git hook sets: run from one, plain git commands would work on the repository of the
// person who runs the tests and not on the test's.
func ownGit(t *testing.T) {
	t.Helper()
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY"} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
}

// gitAt runs git in dir with the author and committer date set to at.
func gitAt(t *testing.T, dir string, at time.Time, args ...string) {
	t.Helper()
	ownGit(t)
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	d := at.Format(time.RFC3339)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+d, "GIT_COMMITTER_DATE="+d, "GIT_AUTHOR_NAME=Dev", "GIT_AUTHOR_EMAIL=dev@example.com",
		"GIT_COMMITTER_NAME=Dev", "GIT_COMMITTER_EMAIL=dev@example.com", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestAR_AC_09151_HistoryAnalysisReportsHotspotsActivityAndConventions(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return now.AddDate(0, 0, -n) }
	gitAt(t, dir, day(200), "init", "-q", "-b", "main")
	commit := func(at time.Time, msg string, files map[string]string) {
		t.Helper()
		write(t, dir, files)
		gitAt(t, dir, at, "add", "-A")
		gitAt(t, dir, at, "commit", "-q", "-m", msg)
	}
	commit(day(200), "initial import", map[string]string{"README.md": "x", "docs/guide.md": "v1"})
	commit(day(120), "docs: guide", map[string]string{"docs/guide.md": "v2"}) // outside the window
	commit(day(60), "feat(api): add the server", map[string]string{"internal/api/server.go": "v1", "go.mod": "module x"})
	gitAt(t, dir, day(50), "switch", "-q", "-c", "feat/sessions")
	commit(day(50), "feat(api): sessions", map[string]string{"internal/api/server.go": "v2", "internal/api/session.go": "v1"})
	commit(day(40), "fix(api): session expiry", map[string]string{"internal/api/session.go": "v2"})
	gitAt(t, dir, day(40), "switch", "-q", "main")
	gitAt(t, dir, day(39), "merge", "-q", "--no-ff", "-m", "Merge branch 'feat/sessions'", "feat/sessions")
	gitAt(t, dir, day(30), "switch", "-q", "-c", "fix/login")
	commit(day(30), "fix: login redirect", map[string]string{"internal/api/server.go": "v3", "web/login.html": "v1"})
	gitAt(t, dir, day(29), "switch", "-q", "main")
	gitAt(t, dir, day(29), "merge", "-q", "--no-ff", "-m", "Merge branch 'fix/login'", "fix/login")
	gitAt(t, dir, day(10), "branch", "chore-deps")
	commit(day(5), "update readme", map[string]string{"README.md": "y"})

	h, err := AnalyseHistory(dir, now, 90)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.MarshalIndent(h, "", "  ")
	golden(t, "history.golden.json", append(b, '\n'))
	golden(t, "history.golden.txt", []byte(FormatHistory(h)))
}

// TestHistoryWindowComparesTimesAndNamesFilesAsTheyAre: a commit date written with a far offset is in or out of the
// window by its instant, not by its text, and a file name outside ASCII is listed as it is, not as octal escapes.
func TestHistoryWindowComparesTimesAndNamesFilesAsTheyAre(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	since := now.AddDate(0, 0, -90)
	gitAt(t, dir, since.AddDate(0, 0, -10), "init", "-q", "-b", "main")
	commit := func(at time.Time, msg string, files map[string]string) {
		t.Helper()
		write(t, dir, files)
		gitAt(t, dir, at, "add", "-A")
		gitAt(t, dir, at, "commit", "-q", "-m", msg)
	}
	// An hour before the window, written at +14:00 (its text sorts after the window's start).
	commit(since.Add(-time.Hour).In(time.FixedZone("east", 14*3600)), "chore: before", map[string]string{"old.txt": "x"})
	// An hour into the window, written at -12:00 (its text sorts before the window's start).
	commit(since.Add(time.Hour).In(time.FixedZone("west", -12*3600)), "feat: inside", map[string]string{"données.txt": "x"})
	h, err := AnalyseHistory(dir, now, 90)
	if err != nil {
		t.Fatal(err)
	}
	if h.Commits != 1 || len(h.Hotspots) != 1 || h.Hotspots[0].Path != "données.txt" {
		t.Fatalf("commits in the window %d, hotspots %v", h.Commits, h.Hotspots)
	}
}
