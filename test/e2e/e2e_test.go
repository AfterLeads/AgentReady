//go:build e2e

// Package e2e runs command-line scenarios against the binary built by 'go run ./tools/dev e2e', in temporary
// repositories with the real git.
package e2e

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// result is the outcome of one invocation.
type result struct {
	code   int
	stdout string
	stderr string
}

// env is an isolated environment: a user directory, a home and a scratch folder.
type env struct {
	t    *testing.T
	bin  string
	home string
	dir  string
	vars []string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	bin := os.Getenv("AGENTREADY_E2E_BIN")
	if bin == "" {
		t.Skip("AGENTREADY_E2E_BIN is not set; run: go run ./tools/dev e2e")
	}
	root := t.TempDir()
	e := &env{t: t, bin: bin, home: filepath.Join(root, "home"), dir: filepath.Join(root, "work")}
	_ = os.MkdirAll(e.dir, 0o755)
	_ = os.MkdirAll(e.home, 0o755)
	testkit.WriteFile(t, e.home, ".gitconfig", testkit.NoGitUpkeep) // no git process outlives the test and its folder
	e.vars = []string{
		"HOME=" + e.home, "USERPROFILE=" + e.home, "AGENTREADY_HOME=" + filepath.Join(e.home, "ar"),
		"GIT_CONFIG_GLOBAL=" + filepath.Join(e.home, ".gitconfig"), "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Test User", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test User", "GIT_COMMITTER_EMAIL=test@example.com",
		"PATH=" + os.Getenv("PATH"), "TMPDIR=" + os.TempDir(), "SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
	}
	return e
}

func (e *env) run(args ...string) result {
	e.t.Helper()
	return e.runIn(e.dir, nil, args...)
}

func (e *env) runIn(dir string, extra []string, args ...string) result {
	e.t.Helper()
	cmd := exec.Command(e.bin, args...)
	cmd.Dir = dir
	cmd.Env = append(append([]string{}, e.vars...), extra...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		e.t.Fatalf("cannot run %v: %v", args, err)
	}
	return result{code, out.String(), errb.String()}
}

func (e *env) git(args ...string) string {
	e.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = e.dir
	cmd.Env = e.vars
	out, err := cmd.CombinedOutput()
	if err != nil {
		e.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (e *env) jsonOf(r result) map[string]any {
	e.t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &m); err != nil {
		e.t.Fatalf("not JSON: %v\n%s\n%s", err, r.stdout, r.stderr)
	}
	return m
}

func TestAR_AC_12011_VersionExitsZeroAndTheBinaryIsStatic(t *testing.T) {
	e := newEnv(t)
	r := e.run("version")
	if r.code != 0 || !strings.HasPrefix(r.stdout, "agentready ") {
		t.Fatalf("version: %+v", r)
	}
	m := e.jsonOf(e.run("version", "--json"))
	if m["ok"] != true || m["api"].(float64) != 1 {
		t.Fatalf("envelope: %v", m)
	}
	if out, err := exec.Command("go", "version", "-m", e.bin).Output(); err == nil {
		if !strings.Contains(string(out), "CGO_ENABLED=0") {
			t.Fatalf("the binary must be built without cgo:\n%s", out)
		}
	}
}

func TestKernelLifecycleWithTheRealBinary(t *testing.T) {
	e := newEnv(t)
	if r := e.run("init"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	if got := e.git("log", "--format=%s"); got != "chore(repo): initial commit" {
		t.Fatalf("history: %q", got)
	}
	r := e.run("session", "start", "--tool", "cli", "--model", "none", "--role", "implementer", "--json")
	if r.code != 0 {
		t.Fatalf("session start: %+v", r)
	}
	if r := e.run("status"); r.code != 0 || !strings.Contains(r.stdout, "AR-SES-0001") {
		t.Fatalf("status: %+v", r)
	}
	// An interrupted run leaves the vault consistent: kill a command right after it appends an event.
	r = e.runIn(e.dir, []string{"AGENTREADY_FAULT=event.appended"}, "session", "end")
	if r.code != 86 {
		t.Fatalf("fault injection did not fire: %+v", r)
	}
	if r := e.run("doctor", "--fix"); r.code != 0 {
		t.Fatalf("doctor after crash: %+v", r)
	}
	if r := e.run("status", "--json"); r.code != 0 || len(e.jsonOf(r)["data"].(map[string]any)["sessions"].([]any)) != 0 {
		t.Fatalf("the appended session end must survive the crash: %+v", r)
	}
	// The emergency stop refuses changing commands; reading works; only a human clears it.
	if r := e.run("stop", "--reason", "testing"); r.code != 0 {
		t.Fatalf("stop: %+v", r)
	}
	if r := e.run("session", "start", "--tool", "cli", "--model", "none", "--role", "implementer"); r.code != 1 || !strings.Contains(r.stderr, "AR-E0107") {
		t.Fatalf("a changing command during a stop must exit 1: %+v", r)
	}
	if r := e.run("stop", "--clear"); r.code != 5 {
		t.Fatalf("stop --clear without a terminal must exit 5: %+v", r)
	}
	if r := e.run("log", "verify"); r.code != 0 {
		t.Fatalf("log verify: %+v", r)
	}
	// The audit trail lists the stop and ends with the integrity of the worklog.
	if r := e.run("report", "audit"); r.code != 0 || !strings.Contains(r.stdout, "stop.set") || !strings.Contains(r.stdout, "Worklog intact") {
		t.Fatalf("report audit: %+v", r)
	}
	if r := e.run("doctor"); r.code != 0 {
		t.Fatalf("doctor: %+v", r)
	}
	if r := e.run("status", "--json"); r.code != 0 || e.jsonOf(r)["data"].(map[string]any)["stop"] == nil {
		t.Fatalf("status shows the stop: %+v", r)
	}
}
