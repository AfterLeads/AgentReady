//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// minGit is the oldest git the product supports (gitx.MinVersion); CI runs the whole suite with it.
const minGit = "2.34"

func gitVersion(t *testing.T) (string, [2]int) {
	t.Helper()
	out, err := exec.Command("git", "version").Output()
	if err != nil {
		t.Fatalf("git version: %v", err)
	}
	m := regexp.MustCompile(`(\d+)\.(\d+)`).FindStringSubmatch(string(out))
	if m == nil {
		t.Fatalf("cannot read the git version from %q", out)
	}
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[2])
	return strings.TrimSpace(string(out)), [2]int{a, b}
}

// TestAR_AC_00081_TheScenariosRunWithTheMinimumSupportedGit: the end-to-end suite runs on Linux, macOS and Windows,
// and one CI job runs every test with git 2.34. When AGENTREADY_E2E_GIT names a version, the git on the path must be
// that version, so that the job cannot pass with a newer git by mistake. The engine itself accepts the version.
func TestAR_AC_00081_TheScenariosRunWithTheMinimumSupportedGit(t *testing.T) {
	e := newEnv(t)
	full, v := gitVersion(t)
	t.Logf("%s", full)
	if want := os.Getenv("AGENTREADY_E2E_GIT"); want != "" && !strings.HasPrefix(full, "git version "+want+".") {
		t.Fatalf("this run must use git %s, the path has %q", want, full)
	}
	if v[0] < 2 || (v[0] == 2 && v[1] < 34) {
		t.Fatalf("git %d.%d is older than the minimum supported %s", v[0], v[1], minGit)
	}
	if r := e.run("init"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	r := e.run("doctor", "--json")
	if r.code != 0 {
		t.Fatalf("doctor: %+v", r)
	}
	if !strings.Contains(r.stdout, `"git"`) {
		t.Fatalf("doctor must check git: %s", r.stdout)
	}
}

// TestAR_AC_00092_CRLFInputsAndLongPathsAreHandled works with paths longer than the 260 characters of the old
// Windows limit, with core.autocrlf=true as on a typical Windows set-up: the engine's files stay LF, a configuration
// file with CRLF endings is read, an item file with CRLF endings is reported with what to do, hook input and a
// commit message with CRLF endings are read, a source file whose path is longer than 300 characters is committed
// through the hooks, and the worklog stays intact.
//
// Windows starts no program in a working folder longer than about 258 characters (CreateProcess refuses it as "the
// directory name is invalid", whatever the long-path setting), so no one can run git or AgentReady from such a folder.
// The project folder is therefore long but below that, and the long paths are the files inside it: the vault's own
// files and a deeply nested source file.
func TestAR_AC_00092_CRLFInputsAndLongPathsAreHandled(t *testing.T) {
	e := newEnv(t)
	deep := e.dir
	for i := 0; len(deep) < 180; i++ {
		deep = filepath.Join(deep, "a-folder-with-a-long-name-"+strconv.Itoa(i))
	}
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatalf("cannot create the long path: %v", err)
	}
	// A source file whose full path is longer than 300 characters.
	nested := deep
	for i := 0; len(nested) < 300; i++ {
		nested = filepath.Join(nested, "nested-"+strconv.Itoa(i))
	}
	longFile := filepath.Join(nested, "long-path-file.txt")
	e.dir = deep
	e.git("config", "--global", "core.autocrlf", "true")
	e.git("config", "--global", "core.longpaths", "true")

	if r := e.run("init"); r.code != 0 {
		t.Fatalf("init in a %d-character path: %+v", len(deep), r)
	}
	vault := filepath.Join(deep, ".agentready")
	if req := filepath.Join(vault, "specs", "requirements"); len(req) < 200 {
		t.Fatalf("the vault's item folders must be long: %d characters", len(req))
	}
	for _, f := range []string{"config.yaml", "AGENTREADY.md", filepath.Join("state", "state.json")} {
		b, err := os.ReadFile(filepath.Join(vault, f))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "\r\n") {
			t.Fatalf("%s was written with CRLF endings", f)
		}
	}

	// A configuration file saved with CRLF endings by an editor is read as it is.
	cfg := filepath.Join(vault, "config.yaml")
	b, _ := os.ReadFile(cfg)
	if err := os.WriteFile(cfg, []byte(strings.ReplaceAll(string(b), "\n", "\r\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := e.run("config", "validate"); r.code != 0 {
		t.Fatalf("config validate with CRLF endings: %+v", r)
	}
	if r := e.run("status"); r.code != 0 {
		t.Fatalf("status with a CRLF configuration: %+v", r)
	}

	// An item saved with CRLF endings is a format error with its file, never a crash.
	if r := e.run("new", "req", "--title", "Export a report"); r.code != 0 {
		t.Fatalf("new req: %+v", r)
	}
	reqs, _ := filepath.Glob(filepath.Join(vault, "specs", "requirements", "AR-REQ-0001-*.md"))
	if len(reqs) != 1 {
		t.Fatalf("requirement file: %v", reqs)
	}
	b, _ = os.ReadFile(reqs[0])
	if err := os.WriteFile(reqs[0], []byte(strings.ReplaceAll(string(b), "\n", "\r\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	r := e.run("lint")
	if r.code != 3 || !strings.Contains(r.stdout+r.stderr, "FMT-01") || !strings.Contains(r.stdout+r.stderr, "AR-REQ-0001-export-a-report.md") {
		t.Fatalf("lint must name the CRLF file: %+v", r)
	}
	if err := os.WriteFile(reqs[0], b, 0o644); err != nil {
		t.Fatal(err)
	}
	if r := e.run("lint"); strings.Contains(r.stdout+r.stderr, "FMT-01") {
		t.Fatalf("after converting back the format error must go: %+v", r)
	}

	// Hook input with CRLF endings, as some Windows shells pipe it.
	in := "{\"hook_event_name\":\"PreToolUse\",\r\n\"tool_name\":\"Bash\",\r\n\"tool_input\":{\"command\":\"git push --force origin main\"}}\r\n"
	cmd := exec.Command(e.bin, "hook", "agent", "--tool", "claude-code", "--event", "pre-tool")
	cmd.Dir, cmd.Env, cmd.Stdin = deep, e.vars, strings.NewReader(in)
	out, err := cmd.Output()
	if err != nil || !strings.Contains(string(out), `"permissionDecision":"deny"`) {
		t.Fatalf("hook with CRLF input: %v %s", err, out)
	}

	// A commit message with CRLF endings passes the installed commit-msg hook.
	if err := os.WriteFile(filepath.Join(deep, "notes.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	msg := filepath.Join(e.home, "msg.txt")
	if err := os.WriteFile(msg, []byte("docs: add notes\r\n\r\nWritten on Windows.\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("cannot create the long path: %v", err)
	}
	if err := os.WriteFile(longFile, []byte("deep\n"), 0o644); err != nil {
		t.Fatalf("cannot write a %d-character path: %v", len(longFile), err)
	}
	if r := e.run("status"); r.code != 0 {
		t.Fatalf("status with a %d-character file path: %+v", len(longFile), r)
	}
	e.git("switch", "-q", "-c", "notes")
	e.git("add", "notes.txt", longFile)
	e.git("commit", "-q", "-F", msg)
	if got := e.git("log", "-1", "--format=%s"); got != "docs: add notes" {
		t.Fatalf("commit subject: %q", got)
	}
	rel, err := filepath.Rel(deep, longFile)
	if err != nil {
		t.Fatal(err)
	}
	if got := e.git("ls-files", "--", filepath.ToSlash(rel)); got != filepath.ToSlash(rel) {
		t.Fatalf("the long file was not committed: %q", got)
	}

	for _, args := range [][]string{{"log", "verify"}, {"doctor"}} {
		if r := e.run(args...); r.code != 0 {
			t.Fatalf("%v: %+v", args, r)
		}
	}
}
