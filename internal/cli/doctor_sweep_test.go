package cli_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// doctorChecks runs the real binary's doctor with extra environment and returns its exit code and checks by name.
func doctorChecks(t *testing.T, dir string, env ...string) (int, map[string]map[string]any) {
	t.Helper()
	cmd := exec.Command(testkit.EngineBinary(t), "doctor", "--json")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, _ := cmd.Output()
	var envl struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(out, &envl); err != nil {
		t.Fatalf("doctor output: %v\n%s", err, out)
	}
	checks := map[string]map[string]any{}
	for _, c := range envl.Data {
		checks[c["name"].(string)] = c
	}
	return cmd.ProcessState.ExitCode(), checks
}

func wantProblem(t *testing.T, checks map[string]map[string]any, name, result, detail string) {
	t.Helper()
	c := checks[name]
	if c == nil {
		t.Fatalf("doctor has no %q check: %v", name, checks)
	}
	if c["result"] != result || !strings.Contains(c["detail"].(string), detail) {
		t.Fatalf("%s: %v, want %s with %q", name, c, result, detail)
	}
	if d, _ := c["do"].(string); d == "" {
		t.Fatalf("%s has no repair hint: %v", name, c)
	}
}

// TestAR_AC_01111_DoctorReportsEachProblemWithARepairHint breaks one thing at a time: an unsupported git, a missing
// vault folder, a broken worklog chain, a snapshot that disagrees with the worklog and another agentready first on
// the search path. Each is reported with what to do, and a failing check makes doctor exit 1.
func TestAR_AC_01111_DoctorReportsEachProblemWithARepairHint(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in programs are shell scripts")
	}
	testkit.Isolate(t)
	newDir := func() string {
		dir := t.TempDir()
		r := &testkit.Runner{Dir: dir}
		r.Must(t, "init")
		r.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer")
		r.Must(t, "session", "end")
		return dir
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	stub := func(name, body string) string {
		d := t.TempDir()
		p := filepath.Join(d, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return d
	}

	dir := newDir()
	if code, checks := doctorChecks(t, dir); code != 0 {
		t.Fatalf("a healthy vault: exit %d %v", code, checks)
	}

	oldGit := stub("git", `if [ "$1" = version ] || [ "$1" = --version ]; then echo "git version 2.20.1"; exit 0; fi; exec "`+realGit+`" "$@"`)
	code, checks := doctorChecks(t, dir, "PATH="+oldGit+string(os.PathListSeparator)+os.Getenv("PATH"))
	wantProblem(t, checks, "git", "fail", "2.20")
	if code != 1 {
		t.Fatalf("an unsupported git: exit %d", code)
	}

	other := stub("agentready", "echo another agentready")
	_, checks = doctorChecks(t, dir, "PATH="+other+string(os.PathListSeparator)+os.Getenv("PATH"))
	wantProblem(t, checks, "search path", "warn", filepath.Join(other, "agentready"))

	dir = newDir()
	if err := os.RemoveAll(filepath.Join(dir, ".agentready", "records", "reviews")); err != nil {
		t.Fatal(err)
	}
	_, checks = doctorChecks(t, dir)
	wantProblem(t, checks, "directories", "warn", "records/reviews")

	dir = newDir()
	rewriteLines(t, lastEventFile(t, dir), func(l []string) []string {
		l[1] = strings.Replace(l[1], `"ts":"`, `"ts":"1`, 1)
		return l
	})
	code, checks = doctorChecks(t, dir)
	wantProblem(t, checks, "worklog", "fail", "integrity problems")
	if code != 1 {
		t.Fatalf("a broken chain: exit %d", code)
	}

	dir = newDir()
	snap := filepath.Join(dir, ".agentready", "state", "state.json")
	b, _ := os.ReadFile(snap)
	edited := strings.Replace(string(b), `"mode": "new"`, `"mode": "existing"`, 1)
	if edited == string(b) {
		t.Fatalf("the snapshot has no mode to edit:\n%s", b)
	}
	if err := os.WriteFile(snap, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	_, checks = doctorChecks(t, dir)
	wantProblem(t, checks, "snapshot", "warn", "differs from a rebuild")
}
