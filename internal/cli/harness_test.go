package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/session"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

// No test of this package may reach the vault of the developer's own project. The tests run with
// their working directory inside the repository, where the discovery of a vault finds it; so the
// environment names a vault that does not exist for the whole run. A prepared project clears the
// name, and a command run in any other folder is refused instead of writing there.
func init() {
	_ = os.Setenv(brand.EnvPrefix()+"VAULT", filepath.Join(os.TempDir(), "no-vault-for-the-tests", vault.VaultDirName))
	_ = os.Setenv(brand.EnvPrefix()+"SESSION", "")
}

// harness runs command lines of the engine in memory and keeps what it wrote.
type harness struct {
	stdout, stderr bytes.Buffer
	opt            Options
}

func newHarness() *harness {
	h := &harness{}
	h.opt = Options{Stdout: &h.stdout, Stderr: &h.stderr, Version: "0.0.0"}
	return h
}

// run serves one command line of the engine's own tree and returns its exit code with what it
// wrote to the standard output and to the error stream.
func (h *harness) run(args ...string) (int, string, string) {
	return h.runTree(tree, args...)
}

// runTree is run over a tree of the test's own; none given, over the tree of the engine.
func (h *harness) runTree(commands []*Command, args ...string) (int, string, string) {
	if commands == nil {
		commands = tree
	}
	code := dispatch(commands, args, h.opt)
	return code, h.stdout.String(), h.stderr.String()
}

// project is what a prepared folder offers the commands of the engine: the vault they work on and
// a session that is live in it, if one is.
type project struct {
	vault   string
	session string
}

// A layout is a project folder that every folder prepared the same way is a copy of. It is made
// once for the whole run, by the packages of the engine themselves: making a vault runs git four
// times and a session four more, and the tests of this package prepare hundreds of folders.
// TestMain removes the layouts at the end.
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

// TestMain runs the tests and removes the layouts they copied from.
func TestMain(m *testing.M) {
	code := m.Run()
	for _, l := range allLayouts {
		if l.dir != "" {
			_ = os.RemoveAll(l.dir)
		}
	}
	os.Exit(code)
}

// copy puts the layout into dir: built by build the first time it is asked for, and copied from
// then on.
func (l *layout) copy(t *testing.T, dir string, build func(root string) error) {
	t.Helper()
	l.once.Do(func() {
		if l.dir, l.err = os.MkdirTemp("", "agentready-layout-"); l.err != nil {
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

// hideGitSettings keeps the git configuration of the developer away from a test: its hooks and
// its identity must not reach a vault the test makes. It also turns off the automatic maintenance
// of git (maintenance.auto, git-config(1)): a command that writes into a repository starts
// `git maintenance run --auto` in the background, and that process makes and removes
// .git/objects/maintenance.lock after the command returned. A test that lists the whole tree
// right after a fixture's commit saw that lock in its listing on a CI runner. The setting goes
// through the environment (GIT_CONFIG_COUNT), so every git the engine starts in a test reads it.
func hideGitSettings(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "maintenance.auto")
	t.Setenv("GIT_CONFIG_VALUE_0", "false")
	t.Setenv(brand.EnvPrefix()+"VAULT", "")
	t.Setenv(brand.EnvPrefix()+"SESSION", "")
}

// A fixture that commits must leave no background work of git behind: the git of a prepared
// folder has the automatic maintenance off, so nothing of git touches the folder after the
// fixture returned and a listing taken then is a stable one.
func TestTheFixturesTurnOffTheAutomaticMaintenanceOfGit(t *testing.T) {
	for name, prepare := range map[string]func(*testing.T, string) project{
		"tracked":   prepareTracked,
		"detached":  prepareDetached,
		"withVault": prepareProject,
	} {
		dir := t.TempDir()
		prepare(t, dir)
		if got := gitIn(t, dir, "config", "--get", "maintenance.auto"); got != "false" {
			t.Errorf("%s: the fixture turns off the automatic maintenance of git, got %q", name, got)
		}
	}
	// The setting is read where the commits are made: in a repository the test made itself, and
	// in the repository of a vault the engine committed in.
	dir := t.TempDir()
	prepareFiles(t, dir)
	gitIn(t, dir, "init", "-q", "-b", "main")
	if got := gitIn(t, dir, "config", "--get", "maintenance.auto"); got != "false" {
		t.Errorf("a repository the test made reads the setting too, got %q", got)
	}
	if code, _, errText, _ := inPrepared(t, prepareProject, "init"); code != 0 {
		t.Fatalf("init in a project does its work, got %d %q", code, errText)
	} else if got := gitIn(t, mustCwd(t), "config", "--get", "maintenance.auto"); got != "false" {
		t.Errorf("the git the engine started read the setting, got %q", got)
	}
}

// prepareProject makes a folder a project with its vault: a copy of the plain layout.
func prepareProject(t *testing.T, dir string) project {
	t.Helper()
	hideGitSettings(t)
	plainLayout.copy(t, dir, buildVault)
	return project{vault: filepath.Join(dir, vault.VaultDirName)}
}

// prepareNoProject is a folder that belongs to no project: nothing in it, and no vault named.
func prepareNoProject(t *testing.T, dir string) project {
	t.Helper()
	hideGitSettings(t)
	return project{}
}

// prepareWithSession is prepareProject and a live session in the main worktree: a copy of the
// live layout.
func prepareWithSession(t *testing.T, dir string) project {
	t.Helper()
	hideGitSettings(t)
	liveLayout.copy(t, dir, startLive)
	return project{vault: filepath.Join(dir, vault.VaultDirName), session: "AR-SES-0001"}
}

// buildVault is the plain layout: the vault package makes a vault in the folder.
func buildVault(root string) error { return vault.Create(root, nil) }

// startLive is the live layout: a project with a vault and a session started and committed in it
// the way session start does it.
func startLive(root string) error {
	if err := vault.Create(root, nil); err != nil {
		return err
	}
	v := filepath.Join(root, vault.VaultDirName)
	s, err := session.Start(session.Vault{Dir: v, ProjectDir: root}, session.MainWorktree, "opencode", "model-x", "implementer")
	if err != nil {
		return err
	}
	return vault.CommitAll(v, "chore(vault): session.start "+s.ID, nil)
}

// prepareBrokenVault is prepareWithSession whose repository cannot be committed: a commit of the
// vault fails from here on.
func prepareBrokenVault(t *testing.T, dir string) project {
	t.Helper()
	p := prepareWithSession(t, dir)
	if err := os.Remove(filepath.Join(p.vault, ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
	return p
}

// cutLockWait sets the lock wait of a vault to one second, the shortest the configuration takes:
// a command that meets a held lock waits that long and is refused with exit 7.
func cutLockWait(t *testing.T, vaultDir string) {
	t.Helper()
	path := filepath.Join(vaultDir, "config.yaml")
	cfg, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	short := strings.Replace(string(cfg), "lock_wait_seconds: 30", "lock_wait_seconds: 1", 1)
	if short == string(cfg) {
		t.Fatal("the configuration template names the lock wait: adjust this test to its line")
	}
	if err := os.WriteFile(path, []byte(short), 0o600); err != nil {
		t.Fatal(err)
	}
}

// prepareHeldLock is prepareWithSession whose vault lock another process holds — this one, until
// the test ends.
func prepareHeldLock(t *testing.T, dir string) project {
	t.Helper()
	p := prepareWithSession(t, dir)
	cutLockWait(t, p.vault)
	lock, err := vault.Acquire(p.vault, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lock.Release)
	return p
}

// success is a command line of a command that does its work, and what the folder it runs in
// needs first: none named, a project with its vault.
type success struct {
	args    []string
	prepare func(t *testing.T, dir string) project
}

// prepared is what the line needs before it runs; none named, a project with its vault.
func (s success) prepared(t *testing.T, dir string) project {
	t.Helper()
	if s.prepare == nil {
		return prepareProject(t, dir)
	}
	return s.prepare(t, dir)
}

// successLines is, for every command of the tree, a command line that does its work. The table
// test of the global flags (AR-AC-12012) holds every command to having one, so a command cannot
// be added to the engine without it.
var successLines = map[string]success{}

// jsonCase is one command line of a command and whether it does its work.
type jsonCase struct {
	args    []string
	ok      bool
	prepare func(t *testing.T, dir string) project
}

// jsonCases is, for every command of the tree, a command line that does its work and one that is
// refused: the machine output of both must validate against the published schemas (AR-AC-12021).
var jsonCases = map[string][]jsonCase{}

// inProject prepares a folder, works in it, and returns what a command produced there.
func inProject(t *testing.T, args ...string) (int, string, string, project) {
	t.Helper()
	return inPrepared(t, prepareProject, args...)
}

// inPrepared is inProject over a folder a command's own preparation made; none given, a
// project with its vault.
func inPrepared(t *testing.T, prepare func(t *testing.T, dir string) project, args ...string) (int, string, string, project) {
	t.Helper()
	if prepare == nil {
		prepare = prepareProject
	}
	return inTree(t, prepare, tree, args...)
}

// inTree is inPrepared over a tree of the test's own; none prepared, the folder belongs to no
// project.
func inTree(t *testing.T, prepare func(t *testing.T, dir string) project, commands []*Command, args ...string) (int, string, string, project) {
	t.Helper()
	if prepare == nil {
		prepare = prepareNoProject
	}
	dir := t.TempDir()
	p := prepare(t, dir)
	t.Chdir(dir)
	code, out, err := newHarness().runTree(commands, args...)
	return code, out, err, p
}

// decodeJSON reads what a command wrote with --json: one JSON document, its numbers as written.
func decodeJSON(t *testing.T, out string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(out))
	decoder.UseNumber()
	var value map[string]any
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("the machine output is not one JSON object: %v\n%s", err, out)
	}
	var rest any
	if err := decoder.Decode(&rest); err == nil {
		t.Fatalf("the machine output is more than one document:\n%s", out)
	}
	return value
}

// testRoot is the folder of the module, read before any test changes its directory.
var testRoot = func() string {
	root, err := repoRoot()
	if err != nil {
		panic(err)
	}
	return root
}()

// readSchema reads a published schema.
func readSchema(t *testing.T, name string) map[string]any {
	t.Helper()
	root := testRoot
	raw, err := os.ReadFile(filepath.Join(root, "docs", "reference", "schemas", name+".json"))
	if err != nil {
		t.Fatalf("the schema %s is not published (run go run ./tools/dev gen): %v", name, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value map[string]any
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("the schema %s is not one JSON object: %v", name, err)
	}
	return value
}

// schemaProblems reports how value does not satisfy schema: the part of JSON Schema the engine's
// generator writes — type, properties, required, additionalProperties, items, enum and const. A
// validator of the whole standard is not a dependency of this repository; this one reads exactly
// what the generator can produce, and a keyword it does not know makes itself heard as a problem.
func schemaProblems(schema, value any, path string) []string {
	switch s := schema.(type) {
	case bool:
		if !s {
			return []string{path + ": nothing is allowed here"}
		}
		return nil
	case map[string]any:
		return objectSchemaProblems(s, value, path)
	}
	return []string{path + ": the schema is of no form this check reads"}
}

func objectSchemaProblems(s map[string]any, value any, path string) []string {
	var problems []string
	for keyword := range s {
		switch keyword {
		case "type", "properties", "required", "additionalProperties", "items", "enum", "const", "$schema", "description":
		default:
			problems = append(problems, path+": the schema uses "+keyword+", which this check does not read")
		}
	}
	var types []string
	switch t := s["type"].(type) {
	case string:
		types = []string{t}
	case []any:
		for _, name := range t {
			types = append(types, name.(string))
		}
	}
	if len(types) > 0 && !oneOfTypes(types, value) {
		problems = append(problems, path+": is a "+kindOf(value)+", not "+strings.Join(types, " or "))
	}
	if list, ok := s["enum"].([]any); ok && !member(list, value) {
		problems = append(problems, path+": is not one of the listed values")
	}
	if want, ok := s["const"]; ok && want != value {
		problems = append(problems, path+": is not the one value it must have")
	}
	if object, ok := value.(map[string]any); ok {
		properties, _ := s["properties"].(map[string]any)
		for name, sub := range properties {
			if field, has := object[name]; has {
				problems = append(problems, schemaProblems(sub, field, path+"."+name)...)
			}
		}
		if required, ok := s["required"].([]any); ok {
			for _, name := range required {
				if _, has := object[name.(string)]; !has {
					problems = append(problems, path+": "+name.(string)+" is required")
				}
			}
		}
		switch additional := s["additionalProperties"].(type) {
		case bool:
			if !additional {
				for name := range object {
					if _, known := properties[name]; !known {
						problems = append(problems, path+": "+name+" is not a field of the schema")
					}
				}
			}
		case map[string]any:
			for name, field := range object {
				if _, known := properties[name]; !known {
					problems = append(problems, schemaProblems(additional, field, path+"."+name)...)
				}
			}
		}
	}
	if array, ok := value.([]any); ok {
		if items, has := s["items"]; has {
			for i, item := range array {
				problems = append(problems, schemaProblems(items, item, path+"["+strconv.Itoa(i)+"]")...)
			}
		}
	}
	return problems
}

func oneOfTypes(types []string, value any) bool {
	for _, t := range types {
		switch t {
		case "object":
			if _, ok := value.(map[string]any); ok {
				return true
			}
		case "array":
			if _, ok := value.([]any); ok {
				return true
			}
		case "string":
			if _, ok := value.(string); ok {
				return true
			}
		case "boolean":
			if _, ok := value.(bool); ok {
				return true
			}
		case "null":
			if value == nil {
				return true
			}
		case "integer", "number":
			if n, ok := value.(json.Number); ok {
				if t == "number" {
					return true
				}
				if _, err := n.Int64(); err == nil {
					return true
				}
			}
		}
	}
	return false
}

func kindOf(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case bool:
		return "boolean"
	case json.Number:
		return "number"
	}
	return "something else"
}

func member(list []any, value any) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// threeLines returns the What, the Why and the Do of a refusal written for a person, each with
// its text; anything else on the error stream is a problem. Colour is taken out before the lines
// are read.
func threeLines(t *testing.T, stderr string) (what, why, do string) {
	t.Helper()
	plain := strings.NewReplacer("\x1b[31m", "", "\x1b[32m", "", "\x1b[0m", "").Replace(stderr)
	lines := strings.Split(strings.TrimSuffix(plain, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("a refusal is three lines, got %d:\n%s", len(lines), stderr)
	}
	for i, label := range []string{"What: ", "Why: ", "Do: "} {
		if !strings.HasPrefix(lines[i], label) {
			t.Fatalf("line %d of a refusal starts with %q, got %q", i+1, label, lines[i])
		}
	}
	return lines[0][len("What: "):], lines[1][len("Why: "):], lines[2][len("Do: "):]
}
