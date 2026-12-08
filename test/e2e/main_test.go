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
	"testing"

	"github.com/AfterLeads/AgentReady/internal/brand"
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
	os.Exit(code)
}

// binary is the built engine.
var binary string

// hermetic hides the git settings of the developer from the engine: a scenario needs none.
var hermetic = []string{"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1"}

// prepareProject makes the folder the success lines run in. It grows with the commands of the
// engine: the first command line that needs a vault or a session prepares it here.
var prepareProject = func(t *testing.T, dir string) {}

// successLines is, for every command of the engine, a command line that does its work in a
// prepared folder. The table tests hold every command to having one: a command cannot be added to
// the engine without it.
var successLines = map[string][]string{"version": {"version"}}

// line is a command line as one reads it.
func line(args []string) string { return "agentready " + strings.Join(args, " ") }

// command is the built engine ready to run in dir with args.
func command(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), hermetic...)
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
