// Package testkit is test support: isolated git environments, scratch projects and an in-process command runner.
// Only tests import it.
package testkit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/cli"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
)

// NoGitUpkeep is the part of a git configuration that keeps git from tidying a repository up by itself (gc, repack)
// after a commit, a merge or a fetch. On Linux and macOS git leaves that work to a background process that outlives the
// command: in a repository with many new objects it would still write there while the test's cleanup deletes the folder
// ("directory not empty"), and it would run beside the commands a performance budget measures.
const NoGitUpkeep = "[maintenance]\n\tauto = false\n[gc]\n\tauto = 0\n"

// gitConfig is the user's git configuration in a test: an identity, and nothing that differs between machines.
const gitConfig = "[user]\n\tname = Test User\n\temail = test@example.com\n[init]\n\tdefaultBranch = main\n" +
	"[commit]\n\tgpgsign = false\n" + NoGitUpkeep

// Host and User are the names of the computer and its user in every isolated test. They are as long and as random-looking
// as those of some build servers, containers and cloud desktops: what stumbles over such a name fails on every machine,
// not only on the one run in many that gets one. Only programs a test starts still see the machine's own host name.
const (
	Host = "sat12-bq145-9e2ba9f8-6c34-4d82-ac40-16c4e1bd5f81-3CE1B1C2A5C1.local"
	User = "svc-7d9f8b6c5d-0f1d2c3b-4a59-4687-9786-a5b4c3d2e1f0-x2X4z"
)

// Isolate gives the test its own HOME, user directory, computer and user name, and git configuration with an identity.
func Isolate(t *testing.T) string {
	t.Helper()
	if !InShard(t.Name()) {
		t.Skip("another part of a split test run (" + ShardEnv + ") runs this test")
	}
	// Build the engine before HOME moves: the go command keeps its module and build caches under HOME, and a
	// module cache inside the test's folder holds read-only files that the folder's cleanup cannot remove.
	binary := EngineBinary(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AGENTREADY_HOME", filepath.Join(home, ".agentready-user"))
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("AGENTREADY_ENGINE", binary)
	if dir := os.Getenv(CoverDirEnv); dir != "" {
		t.Setenv("GOCOVERDIR", dir) // the engine the hooks run writes its coverage there
	}
	for _, k := range []string{"AGENTREADY_AGENT", "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SESSION_ATTENDED", "GEMINI_CLI", "CURSOR_AGENT",
		"CODEX_SANDBOX", "CODEX_THREAD_ID", "CLINE_ACTIVE", "OPENCODE", "AGENTREADY_SESSION", "AGENTREADY_VAULT", "AGENTREADY_FAULT", "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE",
		"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "EMAIL", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT"} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
	major := engine.OpenCodeMajor
	engine.OpenCodeMajor = func(*engine.Engine) string { return "" } // whichever OpenCode this machine has
	t.Cleanup(func() { engine.OpenCodeMajor = major })
	t.Cleanup(platform.NameHost(Host))
	// 'uninstall --global' must never find the program, or on Windows the PATH, of the person who runs the tests. A test
	// of it names the folders itself.
	dirs, running, admin, can := engine.ProgramDirs, engine.RunningProgram, engine.AdminOf, engine.CanDelete
	engine.ProgramDirs = func(func(string) string, []string) []string { return nil }
	engine.RunningProgram = func() (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() {
		engine.ProgramDirs, engine.RunningProgram, engine.AdminOf, engine.CanDelete = dirs, running, admin, can
	})
	t.Cleanup(platform.NameUserPathKey(`Software\AgentReady-Test-none`))
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "ZDOTDIR", "AGENTREADY_INSTALL_DIR", "SUDO_USER", "DOAS_USER",
		// AgentReady's hooks set these for the hooks they chain, and a person's pre-push hook may run these tests.
		platform.PinnedHomeEnv, gitx.PinnedGitEnv, gitx.PinnedGit2Env} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
	for _, k := range []string{"USER", "USERNAME", "LOGNAME"} {
		t.Setenv(k, User)
	}
	WriteFile(t, home, "gitconfig", gitConfig)
	return home
}

// ShardEnv splits a package's tests over several test processes run side by side: "2/4" runs the second quarter of
// the tests that call Isolate. These tests change the process environment and cannot run in parallel within one
// process, so on a machine where starting git is slow (Windows) this is how a long package finishes sooner.
const ShardEnv = "AGENTREADY_TEST_SHARD"

// InShard reports whether the test of this name belongs to the part named by ShardEnv. Subtests go with their test.
// Without ShardEnv, or with a value that is not "k/n" with 1 <= k <= n, every test belongs.
func InShard(name string) bool {
	v := os.Getenv(ShardEnv)
	if v == "" {
		return true
	}
	var k, n int
	if _, err := fmt.Sscanf(v, "%d/%d", &k, &n); err != nil || n < 1 || k < 1 || k > n {
		return true
	}
	if i := strings.IndexByte(name, '/'); i >= 0 {
		name = name[:i]
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return int(h.Sum32()%uint32(n)) == k-1
}

// CoverDirEnv names a folder for the coverage of the engine binary that git hooks run during tests. When it is set,
// EngineBinary builds a coverage-instrumented engine and Isolate points GOCOVERDIR at the folder, so that
// 'tools/dev test' can count what only the hooks exercise.
const CoverDirEnv = "AGENTREADY_COVERDIR"

var (
	binOnce sync.Once
	binPath string
	binErr  error
)

// EngineBinary builds the agentready binary once per test process. In-process tests install git hooks whose shims
// must call a real engine, not the test binary, so Isolate points AGENTREADY_ENGINE at it.
func EngineBinary(t *testing.T) string {
	t.Helper()
	binOnce.Do(func() {
		_, file, _, _ := runtime.Caller(0)
		root := filepath.Join(filepath.Dir(file), "..", "..")
		dir := filepath.Join(os.TempDir(), "agentready-testkit")
		args := []string{"go", "build", "-o", "", "./cmd/agentready"}
		if os.Getenv(CoverDirEnv) != "" {
			// A folder of its own keeps the program's name, which doctor looks at. The main package must be in the
			// list: without it the binary writes no coverage at all.
			dir = filepath.Join(dir, "cover")
			args = []string{"go", "build", "-cover", "-covermode=atomic", "-coverpkg=./internal/...,./cmd/agentready", "-o", "", "./cmd/agentready"}
		}
		if binErr = os.MkdirAll(dir, 0o755); binErr != nil {
			return
		}
		name := "agentready"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		tmp, err := os.CreateTemp(dir, "build-*-"+name)
		if err != nil {
			binErr = err
			return
		}
		_ = tmp.Close()
		args[len(args)-2] = tmp.Name()
		res, err := platform.Run(platform.Cmd{Args: args, Dir: root, Timeout: 5 * time.Minute})
		if err != nil || res.ExitCode != 0 {
			binErr = fmt.Errorf("go build: %v %s", err, res.Stderr)
			return
		}
		binPath = filepath.Join(dir, name)
		if os.Rename(tmp.Name(), binPath) != nil { // another test process replaced it: use our own copy
			binPath = tmp.Name()
		}
	})
	if binErr != nil {
		t.Fatalf("building the engine for the hooks: %v", binErr)
	}
	return binPath
}

// Git runs git in dir and fails the test on a non-zero exit.
func Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	res, err := platform.Run(platform.Cmd{Args: append([]string{"git"}, args...), Dir: dir, Extra: []string{"LC_ALL=C"}, Timeout: time.Minute})
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("git %v: exit %d: %s%s", args, res.ExitCode, res.Stdout, res.Stderr)
	}
	return strings.TrimSpace(string(res.Stdout))
}

// GitConfigFile writes one setting into a git configuration file through git itself, which quotes it: a Windows path
// written by hand has backslashes that git reads as escapes, and git then refuses the whole file.
func GitConfigFile(t *testing.T, file, key, value string) {
	t.Helper()
	Git(t, filepath.Dir(file), "config", "--file", file, key, value)
}

// WriteFile writes a file below dir, creating folders.
func WriteFile(t *testing.T, dir, rel, text string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// ExistingProject creates a repository with one commit holding a Go module.
func ExistingProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	Git(t, dir, "init", "-q", "-b", "main")
	WriteFile(t, dir, "go.mod", "module example.com/demo\n\ngo 1.22\n")
	WriteFile(t, dir, "main.go", "package main\n\nfunc main() {}\n")
	Git(t, dir, "add", "-A")
	Git(t, dir, "commit", "-q", "-m", "chore: initial commit")
	return dir
}

// Result is the outcome of an in-process command.
type Result struct {
	Code   int
	Stdout string
	Stderr string
}

// JSON decodes the JSON envelope of the output.
func (r Result) JSON(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &m); err != nil {
		t.Fatalf("output is not JSON: %v\n%s\n%s", err, r.Stdout, r.Stderr)
	}
	return m
}

// Runner runs commands in-process.
type Runner struct {
	Dir   string
	Env   map[string]string
	TTY   bool
	Input string
	Clock core.Clock
	// OnCode runs when a command run by RunHuman asks for its code, before the code is typed.
	OnCode func()
}

// consoleVars describe the console the tests happen to run in (Git Bash's MinTTY window sets them). They change what
// the human channel answers, so a Runner sees them only when its Env sets them.
var consoleVars = map[string]bool{"MSYSTEM": true, "TERM_PROGRAM": true}

// Getenv is the environment a Runner gives the command: its Env, then the process's, without the console's.
func (r *Runner) Getenv(k string) string {
	if v, ok := r.Env[k]; ok {
		return v
	}
	if consoleVars[k] {
		return ""
	}
	return os.Getenv(k)
}

// Run runs agentready with args.
func (r *Runner) Run(args ...string) Result {
	var out, errb bytes.Buffer
	code := cli.Main(args, cli.IO{
		Stdin: strings.NewReader(r.Input), Stdout: &out, Stderr: &errb,
		IsTTY:  func() bool { return r.TTY },
		Getenv: r.Getenv,
		Cwd:    r.Dir, Clock: r.Clock,
	})
	return Result{Code: code, Stdout: out.String(), Stderr: errb.String()}
}

// Must runs and fails the test on a non-zero exit.
func (r *Runner) Must(t *testing.T, args ...string) Result {
	t.Helper()
	res := r.Run(args...)
	if res.Code != 0 {
		t.Fatalf("agentready %v: exit %d\nstdout:\n%s\nstderr:\n%s", args, res.Code, res.Stdout, res.Stderr)
	}
	return res
}

// RunHuman runs a human-channel command at a simulated terminal that types back the code it is shown.
func RunHuman(t *testing.T, dir string, args ...string) Result {
	t.Helper()
	return (&Runner{Dir: dir}).RunHuman(args...)
}

// RunHuman runs a human-channel command with the runner's environment and clock at a simulated terminal that types
// back the code it is shown. An agent marker in Env makes the channel refuse, as it should.
func (r *Runner) RunHuman(args ...string) Result {
	pr, pw := io.Pipe()
	var out bytes.Buffer
	errw := &codeEcho{w: pw, first: r.OnCode}
	code := cli.Main(args, cli.IO{Stdin: pr, Stdout: &out, Stderr: errw, IsTTY: func() bool { return true },
		Getenv: r.Getenv, Cwd: r.Dir, Clock: r.Clock})
	_ = pw.Close()
	return Result{Code: code, Stdout: out.String(), Stderr: errw.buf.String()}
}

// codeEcho watches standard error for "Type XXXX to confirm" and writes the code to the pipe.
type codeEcho struct {
	w     *io.PipeWriter
	buf   bytes.Buffer
	first func() // runs before the code is typed
}

func (c *codeEcho) Write(p []byte) (int, error) {
	c.buf.Write(p)
	s := c.buf.String()
	if i := strings.LastIndex(s, "Type "); i >= 0 {
		rest := s[i+5:]
		if j := strings.Index(rest, " to confirm"); j > 0 {
			code := rest[:j]
			if c.first != nil {
				first := c.first
				c.first = nil
				first()
			}
			go func() { _, _ = c.w.Write([]byte(code + "\n")) }()
		}
	}
	return len(p), nil
}

// ApprovePlan records the approval of a plan's proposed revision directly in the worklog. Tests of the work that
// follows a plan approval use this shortcut; the human flow (`approval request --plan`, `approve`) has its own tests.
func ApprovePlan(t *testing.T, dir string, clock core.Clock, planID string) {
	t.Helper()
	if clock == nil {
		clock = core.SystemClock{}
	}
	e, err := engine.Open(engine.Env{Cwd: dir, Getenv: func(string) string { return "" }, Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Mutate("test approve", func(tx *engine.Tx) error { return e.TransitionPlan(tx, planID, "approved", nil) }); err != nil {
		t.Fatal(err)
	}
}

// ApprovePlanWithMandate is ApprovePlan under profile lazy: it also writes the sealed plan approval that a person's
// decision at the terminal would leave, with the mandate of the current config.yaml. Tests of Lazy mode merges use
// it; the human flow that grants a mandate has its own tests.
func ApprovePlanWithMandate(t *testing.T, dir string, clock core.Clock, planID string) string {
	t.Helper()
	if clock == nil {
		clock = core.SystemClock{}
	}
	e, err := engine.Open(engine.Env{Cwd: dir, Getenv: func(string) string { return "" }, Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	ps := e.State.Plans[planID]
	if ps == nil || ps.Proposed == 0 {
		t.Fatalf("%s has no proposed revision", planID)
	}
	id, err := e.V.Allocate(core.KindAPR)
	if err != nil {
		t.Fatal(err)
	}
	now := e.Stamp()
	r := &approval.Record{V: 1, ID: id, Kind: approval.KindPlanRevision, Status: approval.Consumed, CreatedAt: now, ExpiresAt: now,
		Subject:  approval.Subject{Plan: planID, PlanRevision: ps.Proposed, PlanHash: ps.ProposedHash, Tasks: []string{}, Reviews: []string{}, Runs: []string{}},
		Mandate:  &approval.Mandate{Policy: config.PolicyOf(e.Cfg).Hash(), Lazy: e.Cfg.Lazy},
		Decision: &approval.Decision{By: "human", Channel: "tty", At: now, Approved: true}, HumanTest: []approval.Step{}, ConsumedAt: &now}
	key, _, err := approval.LoadKey([]string{e.V.Root, e.Work.Dir}, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := approval.Sign(key, r); err != nil {
		t.Fatal(err)
	}
	if err := e.V.WriteJSON("records/approvals/"+id+".json", r); err != nil {
		t.Fatal(err)
	}
	data := map[string]any{"revision": ps.Proposed, "hash": ps.ProposedHash, "approval": id, "mandate": id}
	if err := e.Mutate("test approve with a mandate", func(tx *engine.Tx) error { return e.TransitionPlan(tx, planID, "approved", data) }); err != nil {
		t.Fatal(err)
	}
	return id
}

// AcceptPolicy has the human approve config.yaml as the policy after a test edited it: it files `request policy`
// without a session and approves it at a simulated terminal. A configuration that weakens nothing needs no request,
// and the next state-changing command adopts it either way.
func AcceptPolicy(t *testing.T, dir string, clock core.Clock) {
	t.Helper()
	r := &Runner{Dir: dir, Clock: clock, Env: map[string]string{"AGENTREADY_SESSION": "", "AGENTREADY_AGENT": "", "CLAUDECODE": ""}}
	res := r.Run("request", "policy", "--reason", "the test configures the project", "--json")
	if res.Code != 0 {
		// AR-E0937: nothing is weaker; AR-E0201: the test is still in the middle of its edits.
		if strings.Contains(res.Stdout, "AR-E0937") || strings.Contains(res.Stdout, "AR-E0201") {
			return
		}
		t.Fatalf("request policy: exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	m := regexp.MustCompile(`"id":\s*"(AR-RQ-\d+)"`).FindStringSubmatch(res.Stdout)
	if m == nil {
		t.Fatalf("request policy printed no id:\n%s", res.Stdout)
	}
	if res := r.RunHuman("approve", m[1]); res.Code != 0 {
		t.Fatalf("approve %s: exit %d\n%s%s", m[1], res.Code, res.Stdout, res.Stderr)
	}
}
