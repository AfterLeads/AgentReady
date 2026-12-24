package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

func TestInitNewProjectCreatesAnEmptyRootCommitAndAnExcludedVault(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	r := &testkit.Runner{Dir: dir}
	res := r.Must(t, "init", "--json")
	data := res.JSON(t)["data"].(map[string]any)
	if data["mode"] != "new" || data["default_branch"] != "main" || data["root_commit"] != true {
		t.Fatalf("unexpected report: %v", data)
	}
	if got := testkit.Git(t, dir, "log", "--format=%s"); got != "chore(repo): initial commit" {
		t.Fatalf("history = %q", got)
	}
	if tree := testkit.Git(t, dir, "rev-parse", "HEAD^{tree}"); tree != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" {
		t.Fatal("the root commit is not empty")
	}
	if st := testkit.Git(t, dir, "status", "--porcelain"); st != "" {
		t.Fatalf("the vault shows up in the product repository: %q", st)
	}
	if testkit.Git(t, filepath.Join(dir, ".agentready"), "log", "--oneline") == "" {
		t.Fatal("the vault repository has no commit")
	}
	for _, p := range []string{"AGENTREADY.md", "config.yaml", "memory/INDEX.md", "state/VERSION", "state/state.json"} {
		if _, err := os.Stat(filepath.Join(dir, ".agentready", filepath.FromSlash(p))); err != nil {
			t.Errorf("missing %s", p)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".agentready", "AGENTREADY.md"))
	if n := strings.Count(string(b), "\n"); n > 60 {
		t.Errorf("AGENTREADY.md has %d lines, at most 60 allowed", n)
	}
	// A second init changes nothing.
	before := testkit.Git(t, filepath.Join(dir, ".agentready"), "rev-parse", "HEAD")
	res = r.Must(t, "init", "--json")
	if res.JSON(t)["data"].(map[string]any)["resumed"] != true {
		t.Fatal("second init not reported as resumed")
	}
	if testkit.Git(t, dir, "rev-list", "--count", "HEAD") != "1" {
		t.Fatal("second init added a commit to the product")
	}
	_ = before
}

func TestInitExistingProjectKeepsHistoryAndProposesGates(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	head := testkit.Git(t, dir, "rev-parse", "HEAD")
	r := &testkit.Runner{Dir: dir}
	res := r.Must(t, "init", "--json")
	data := res.JSON(t)["data"].(map[string]any)
	if data["mode"] != "existing" || data["root_commit"] != false {
		t.Fatalf("report: %v", data)
	}
	if testkit.Git(t, dir, "rev-parse", "HEAD") != head {
		t.Fatal("init changed the product history")
	}
	cfg, _ := os.ReadFile(filepath.Join(dir, ".agentready", "config.yaml"))
	if !strings.Contains(string(cfg), "go test") || !strings.Contains(string(cfg), "confirm: true") {
		t.Fatalf("Go gates not proposed:\n%s", cfg)
	}
}

func TestInitRefusals(t *testing.T) {
	testkit.Isolate(t)
	// Files without a commit: exit 5, nothing written.
	dir := t.TempDir()
	testkit.WriteFile(t, dir, "notes.txt", "hello")
	r := &testkit.Runner{Dir: dir}
	if res := r.Run("init"); res.Code != 5 || !strings.Contains(res.Stderr, "AR-E0306") || !strings.Contains(res.Stderr, "git init") {
		t.Fatalf("files without commit, in a folder that is no repository yet (the Do starts with git init): %d %s", res.Code, res.Stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		t.Fatal("a repository was created although init refused")
	}
	// --mode disagreeing with detection: exit 2.
	if res := (&testkit.Runner{Dir: t.TempDir()}).Run("init", "--mode", "existing"); res.Code != 2 || !strings.Contains(res.Stderr, "AR-E0307") {
		t.Fatalf("mode mismatch: %d %s", res.Code, res.Stderr)
	}
	// Dry run writes nothing.
	empty := t.TempDir()
	if res := (&testkit.Runner{Dir: empty}).Run("init", "--dry-run"); res.Code != 0 {
		t.Fatalf("dry run: %s", res.Stderr)
	}
	if entries, _ := os.ReadDir(empty); len(entries) != 0 {
		t.Fatal("dry run wrote files")
	}
	// No identity for the root commit: exit 4 before anything is written.
	testkit.Git(t, os.Getenv("HOME"), "config", "--global", "--unset", "user.email")
	t.Setenv("EMAIL", "")
	noID := t.TempDir()
	testkit.Git(t, noID, "init", "-q")
	if res := (&testkit.Runner{Dir: noID}).Run("init"); res.Code != 4 || !strings.Contains(res.Stderr, "AR-E0305") {
		t.Fatalf("no identity: %d %s", res.Code, res.Stderr)
	}
	if _, err := os.Stat(filepath.Join(noID, ".agentready")); err == nil {
		t.Fatal("vault created without identity")
	}
}

func TestSessionsStopAndDoctor(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	if res := r.Run("session", "start", "--tool", "t"); res.Code != 2 {
		t.Fatalf("missing flags: %d", res.Code)
	}
	res := r.Must(t, "session", "start", "--tool", "claude-code", "--model", "m", "--role", "implementer", "--json")
	if id := res.JSON(t)["data"].(map[string]any)["session"]; id != "AR-SES-0001" {
		t.Fatalf("session id %v", id)
	}
	if res := r.Run("session", "start", "--tool", "x", "--model", "m", "--role", "implementer"); res.Code != 7 || !strings.Contains(res.Stderr, "AR-SES-0001") {
		t.Fatalf("second writing session in the same worktree: %d %s", res.Code, res.Stderr)
	}
	r.Must(t, "stop", "--reason", "tests delete data")
	if res := r.Run("session", "start", "--tool", "x", "--model", "m", "--role", "reviewer"); res.Code != 1 || !strings.Contains(res.Stderr, "AR-E0107") {
		t.Fatalf("mutation during stop: %d %s", res.Code, res.Stderr)
	}
	r.Must(t, "status") // reading works while stopped
	// Clearing needs the human channel: no terminal, or an agent marker, refuses with exit 5.
	if res := r.Run("stop", "--clear"); res.Code != 5 {
		t.Fatalf("clear without terminal: %d", res.Code)
	}
	agent := &testkit.Runner{Dir: dir, TTY: true, Input: "XXXX\n", Env: map[string]string{"CLAUDECODE": "1"}}
	if res := agent.Run("stop", "--clear"); res.Code != 5 {
		t.Fatalf("clear with agent marker: %d", res.Code)
	}
	wrong := &testkit.Runner{Dir: dir, TTY: true, Input: "nope\n"}
	if res := wrong.Run("stop", "--clear"); res.Code != 5 { // a wrong code exits 5
		t.Fatalf("clear with wrong code: %d %s", res.Code, res.Stderr)
	}
	// Only the reading commands, doctor without --fix and stop --clear run while stopped.
	for _, args := range [][]string{{"session", "end", "--note", "bye"}, {"state", "rebuild"}, {"doctor", "--fix"}} {
		if res := r.Run(args...); res.Code != 1 || !strings.Contains(res.Stderr, "AR-E0107") {
			t.Fatalf("%v during stop: %d %s", args, res.Code, res.Stderr)
		}
	}
	r.Must(t, "log", "verify")
	r.Must(t, "doctor")
	if res := r.Must(t, "log", "show", "--type", "stop", "--json"); len(res.JSON(t)["data"].([]any)) != 1 {
		t.Fatal("stop event not listed")
	}
}

func TestDoctorRepairsATornWorklogLine(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	var last string
	_ = filepath.WalkDir(filepath.Join(dir, ".agentready", "state", "events"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			last = p
		}
		return nil
	})
	f, _ := os.OpenFile(last, os.O_APPEND|os.O_WRONLY, 0o644)
	_, _ = f.WriteString(`{"v":1,"seq":`)
	_ = f.Close()
	if res := r.Run("doctor"); res.Code == 0 {
		t.Fatal("doctor did not fail on a torn line")
	}
	r.Must(t, "doctor", "--fix")
	r.Must(t, "log", "verify")
	r.Must(t, "doctor")
}

// TestRepairNeverRebuildsTheSnapshotFromATamperedWorklog: an event edited by hand breaks the chain; doctor --fix and
// resume keep the snapshot instead of rebuilding it from the edited worklog, and say why.
func TestRepairNeverRebuildsTheSnapshotFromATamperedWorklog(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	var first string
	_ = filepath.WalkDir(filepath.Join(dir, ".agentready", "state", "events"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && first == "" {
			first = p
		}
		return nil
	})
	b, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"mode":"new"`) {
		t.Fatalf("the first event records the mode:\n%s", b)
	}
	if err := os.WriteFile(first, []byte(strings.Replace(string(b), `"mode":"new"`, `"mode":"existing"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	mode := func() any { return r.Must(t, "status", "--json").JSON(t)["data"].(map[string]any)["mode"] }
	doc := r.Run("doctor", "--fix")
	if doc.Code == 0 || !strings.Contains(doc.Stdout, "FAIL  worklog") || !strings.Contains(doc.Stdout, "not compared with a rebuild") || strings.Contains(doc.Stdout, "rebuilt from the worklog") {
		t.Fatalf("doctor --fix: %d\n%s", doc.Code, doc.Stdout)
	}
	if m := mode(); m != "new" {
		t.Fatalf("doctor --fix took the edited event into the state: mode %v", m)
	}
	if res := r.Run("resume", "--check", "--json"); res.Code == 0 || !strings.Contains(res.Stdout, "not compared with a rebuild") {
		t.Fatalf("resume --check: %d\n%s", res.Code, res.Stdout)
	}
	r.Run("resume")
	if m := mode(); m != "new" {
		t.Fatalf("resume took the edited event into the state: mode %v", m)
	}
	if res := r.Run("state", "rebuild"); res.Code != 3 || !strings.Contains(res.Stderr, "AR-E1001") {
		t.Fatalf("state rebuild of a broken worklog: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	if m := mode(); m != "new" {
		t.Fatalf("state rebuild took the edited event into the state: mode %v", m)
	}
}

// TestContextNeverReadsOutsideMemory: memory/INDEX.md is a file an agent may edit, so a loading map that names a place
// outside memory/ (with .. or an absolute path) must not print that file: it could be one the guard keeps from agents.
func TestContextNeverReadsOutsideMemory(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	secret := filepath.Join(t.TempDir(), "outside.key")
	if err := os.WriteFile(secret, []byte("SECRET-VALUE-0042\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(filepath.Join(dir, ".agentready", "memory"), secret)
	if err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(dir, ".agentready", "memory", "INDEX.md")
	b, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	evil := `read: ["` + filepath.ToSlash(rel) + `", "` + filepath.ToSlash(secret) + `", "CONVENTIONS.md"]`
	text := strings.Replace(string(b), `read: ["PROJECT.md#essentials", "CONVENTIONS.md", "ACTIVE.md"]`, evil, 1)
	if text == string(b) {
		t.Fatalf("the index has no always rule to change:\n%s", b)
	}
	if err := os.WriteFile(index, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	res := r.Must(t, "context", "--print")
	if strings.Contains(res.Stdout, "SECRET-VALUE-0042") {
		t.Fatalf("context printed a file outside memory/:\n%s", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "# Conventions") {
		t.Fatalf("context still prints the places inside memory/:\n%s", res.Stdout)
	}
}

// TestInitNextStepFitsTheProposedGates: init's next step asks to confirm proposed gates only when detection proposed
// some, and asks to add the checks when it found none.
func TestInitNextStepFitsTheProposedGates(t *testing.T) {
	testkit.Isolate(t)
	next := func(dir string) string {
		r := &testkit.Runner{Dir: dir}
		var out []string
		for _, n := range r.Must(t, "init", "--json").JSON(t)["data"].(map[string]any)["next"].([]any) {
			out = append(out, n.(string))
		}
		return strings.Join(out, "\n")
	}
	if n := next(t.TempDir()); strings.Contains(n, "confirm the proposed gates") || !strings.Contains(n, "add your project's checks") {
		t.Fatalf("an empty project has no proposed gates to confirm:\n%s", n)
	}
	if n := next(testkit.ExistingProject(t)); !strings.Contains(n, "confirm the proposed gates") {
		t.Fatalf("a Go project's proposed gates wait for confirmation:\n%s", n)
	}
}
