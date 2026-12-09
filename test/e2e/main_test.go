package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/session"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

// TestMain builds the engine once for every scenario of the package and removes it afterwards.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "agentready-e2e-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot make a folder for the build: %v\n", err)
		os.Exit(1)
	}
	exe := filepath.Join(dir, "agentready")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	build := exec.Command("go", "build", "-o", exe, "github.com/AfterLeads/AgentReady/cmd/agentready")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOTOOLCHAIN=local")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build failed: %v\n%s", err, out)
		os.Exit(1)
	}
	binary = exe
	code := m.Run()
	_ = os.RemoveAll(dir)
	for _, l := range allLayouts {
		if l.dir != "" {
			_ = os.RemoveAll(l.dir)
		}
	}
	os.Exit(code)
}

// binary is the built engine.
var binary string

// hermetic hides what the environment of the developer says to git, and turns off its automatic
// maintenance (maintenance.auto, git-config(1)): a command that writes into a repository starts
// `git maintenance run --auto` in the background, and that process makes and removes
// .git/objects/maintenance.lock after the command returned. The binary in a scenario needs none
// of the developer's settings, and neither does a layout the scenarios copy from.
var hermetic = []string{
	"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
	"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=maintenance.auto", "GIT_CONFIG_VALUE_0=false",
}

// The environment the scenarios give the engine turns off the automatic maintenance of git, so
// no command of the engine leaves a background process behind in a repository of a scenario.
func TestTheScenarioEnvironmentTurnsOffTheAutomaticMaintenanceOfGit(t *testing.T) {
	probe := exec.Command("git", "config", "--get", "maintenance.auto")
	probe.Env = command(t.TempDir(), "version").Env
	out, err := probe.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "false" {
		t.Fatalf("the environment of a scenario turns off the automatic maintenance of git, got %q %v", out, err)
	}
}

// A layout is a project folder that every folder a scenario runs in is a copy of: made once for
// the whole run, by the vault package of the engine in this process — until `init` arrives, the
// binary cannot make one. TestMain removes the layouts at the end.
type layout struct {
	once sync.Once
	dir  string
	err  error
}

var (
	plainLayout layout // a project with its vault
	liveLayout  layout // a project with a live session, recorded and committed as session start does
	allLayouts  = []*layout{&plainLayout, &liveLayout}
)

// copy puts the layout into dir: built by build the first time it is asked for, and copied from
// then on.
func (l *layout) copy(t *testing.T, dir string, build func(root string) error) {
	t.Helper()
	l.once.Do(func() {
		if l.dir, l.err = os.MkdirTemp("", "agentready-e2e-layout-"); l.err != nil {
			return
		}
		l.err = build(l.dir)
	})
	if l.err != nil {
		t.Fatal(l.err)
	}
	if err := os.CopyFS(dir, os.DirFS(l.dir)); err != nil {
		t.Fatal(err)
	}
}

// prepareProject makes dir a project with its vault: a copy of the plain layout.
func prepareProject(t *testing.T, dir string) {
	t.Helper()
	plainLayout.copy(t, dir, func(root string) error { return vault.Create(root, hermetic) })
}

// prepareWithSession is prepareProject and a live session in the main worktree: a copy of the
// live layout.
func prepareWithSession(t *testing.T, dir string) {
	t.Helper()
	liveLayout.copy(t, dir, func(root string) error {
		if err := vault.Create(root, hermetic); err != nil {
			return err
		}
		v := filepath.Join(root, vault.VaultDirName)
		s, err := session.Start(session.Vault{Dir: v, ProjectDir: root}, session.MainWorktree, "opencode", "model-x", "implementer")
		if err != nil {
			return err
		}
		return vault.CommitAll(v, "chore(vault): session.start "+s.ID, hermetic)
	})
}

// success is a command line that does the work of a command, and what the folder it runs in
// needs first: none named, a project with its vault.
type success struct {
	args    []string
	prepare func(t *testing.T, dir string)
}

// projectFor makes a folder a line works in, the way its success says.
func projectFor(t *testing.T, s success) string {
	t.Helper()
	dir := t.TempDir()
	if s.prepare == nil {
		prepareProject(t, dir)
	} else {
		s.prepare(t, dir)
	}
	return dir
}

// successLines is, for every command of the engine, a command line that does its work in a
// folder prepared for it. The table tests hold every command to having one: a command cannot be
// added to the engine without it.
var successLines = map[string]success{"version": {args: []string{"version"}}}

// line is a command line as one reads it.
func line(args []string) string { return "agentready " + strings.Join(args, " ") }

// command is the built engine ready to run in dir with args: the environment of this process
// without what it says to git, and without the vault it may name — a scenario works on the vault
// of its folder.
func command(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	env := []string{}
	vaultKey := brand.EnvPrefix() + "VAULT="
	sessionKey := brand.EnvPrefix() + "SESSION="
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, vaultKey) && !strings.HasPrefix(entry, sessionKey) {
			env = append(env, entry)
		}
	}
	cmd.Env = append(append(env, hermetic...), vaultKey, sessionKey)
	return cmd
}

// run runs the built binary in dir, with nothing on its standard input, and returns its exit code
// with what it wrote to the output and to the error stream.
func run(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	cmd := command(dir, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	return exitOf(t, cmd.Run()), stdout.String(), stderr.String()
}

// exitOf turns what Run returned into the exit code of the engine.
func exitOf(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	exit, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("cannot run the engine: %v", err)
	}
	return exit.ExitCode()
}

// jsonLine reads what the engine wrote with --json: one JSON object, its numbers as written.
func jsonLine(t *testing.T, out string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(out))
	decoder.UseNumber()
	var value map[string]any
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("the machine output is not one JSON object: %v\n%s", err, out)
	}
	return value
}

// examples counts the examples of a help text: the lines of its examples section that name the
// program. It is -1 when the text has no such section.
func examples(out string) int {
	lines := strings.Split(out, "\n")
	start := -1
	for i, l := range lines {
		if l == "Examples:" {
			start = i
		}
	}
	if start < 0 {
		return -1
	}
	n := 0
	for _, l := range lines[start+1:] {
		if strings.HasPrefix(l, "  "+brand.Binary()+" ") {
			n++
		}
	}
	return n
}
