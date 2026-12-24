package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

const repoWillRules = `#:schema ../schemas/policy.schema.json
schema_version = 1
extends = []

[project]
name = "shop"

[identity]
name = "Ann Lee"
email = "ann@example.com"
check_committer = true
signing = "ssh"

[workflow]
main_branch = "main"
protected_branches = ["main", "release"]

[workflow.branch_naming]
mode = "block"
types = ["feat", "fix"]

[workflow.commits]
convention = "conventional"
types = ["feat", "fix", "docs"]
subject_max = 60
required_trailers = ["Signed-off-by", "Reviewed-by"]
atomic = "standard"
atomic_max_files = 12
atomic_max_lines = 400

[workflow.merge]
strategy = "squash"

[guards]
main_protection = "block"

[[protection.protected_paths]]
id = "license"
pattern = "LICENSE"
mode = "immutable"

[[protection.protected_paths]]
id = "ci"
pattern = ".github/workflows/**"
mode = "warn"

[[gates]]
id = "unit"
uses = "builtin:tests"
stages = ["pre-push", "pre-merge"]
timeout = "5m"
[gates.with]
run = "go test ./..."
[gates.paths]
include = ["**/*.go"]

[[gates]]
id = "leaks"
uses = "builtin:secrets"
stages = ["pre-commit"]

[[gates]]
id = "fmt"
uses = "builtin:format"
mode = "off"

[[waivers]]
id = "W-1"
target = "gates.leaks"
reason = "test fixtures hold fake keys"
paths = ["testdata/**"]
expires = "2027-06-30"

[[waivers]]
id = "W-2"
target = "guards.delete_guard"
reason = "cleanup"
expires = "2027-01-01"

[dependencies.licenses]
allowed = ["MIT", "Zlib"]

[dependencies.lookalike]
protect = ["shop-core"]

[dependencies.versions]
min_release_age_days = 10

[dependencies.network]
mode = "online"

[docs]
staleness_days = 90

[[docs.coupling]]
when_changed = ["api/**"]
require_changed = ["docs/api.md"]

[agents]
enabled = ["claude-code", "generic", "windsurf", "aider"]

[agents.mcp]
require_pinned = true

[engine]
parallelism = 4
`

// TestAR_AC_01347_ImportRepoWillRules: the import shows the AgentReady settings a RepoWill rules file maps to and
// lists what it does not carry over, with reasons; it writes nothing without --write, which a human confirms and an
// agent cannot; after writing, config.yaml holds the settings, the RepoWill files are untouched, and importing again
// changes nothing. A missing or broken rules file is refused.
func TestAR_AC_01347_ImportRepoWillRules(t *testing.T) {
	r, dir := verifyProject(t)
	if res := r.Run("import", "repowill"); res.Code != 3 || !strings.Contains(res.Stderr, "AR-E0987") {
		t.Fatalf("no rules: %d %s", res.Code, res.Stderr)
	}
	testkit.WriteFile(t, dir, ".repowill/policy.toml", repoWillRules)
	testkit.WriteFile(t, dir, ".repowill/baseline.json", "{}")
	before, _ := os.ReadFile(filepath.Join(dir, ".agentready", "config.yaml"))
	res := r.Run("import", "repowill")
	for _, want := range []string{
		"set   project.name = shop (from project.name)",
		"git.commit.identity.allowed = Ann Lee <ann@example.com>",
		"set   git.commit.signing = ssh",
		"git.protected_branches = auto, main, release",
		"set   git.branch_pattern = ^(feat|fix)/",
		"set   git.commit.header_max = 60",
		"set   git.commit.signoff = true",
		"set   git.commit.atomic.max_files = 12",
		"guard.protected_paths = ",
		"set   gates.unit = go test ./... (from gates.unit)",
		"set   gates.leaks = builtin:secrets",
		"set   gate_profiles.task = ",
		"set   checks.exceptions = builtin:secrets until 2027-06-30 (from waivers.W-1)",
		"set   deps.licences = ",
		"set   deps.lookalike_protect = shop-core",
		"set   deps.min_release_days = 10",
		"set   docs.stale_days = 90",
		"set   docs.coupling = api/** needs docs/api.md",
		"set   guard.require_mcp_pins = true",
		"skip  workflow.commits.required_trailers: only Signed-off-by",
		"skip  workflow.merge.strategy: AgentReady always merges with a merge commit",
		"skip  protection.protected_paths.ci: AgentReady protects .github/workflows/** fully",
		"skip  gates.fmt: it is off or manual",
		"skip  waivers.W-2: only exceptions to checks",
		"skip  dependencies.network: AgentReady makes no network calls",
		"skip  agents.enabled: aider has no AgentReady adapter",
		"skip  guards: AgentReady's guard has a fixed table",
		"skip  engine: ",
		"skip  extends: ",
		"next  agentready adapter install claude-code",
		"next  agentready adapter install windsurf",
		"next  the RepoWill baseline is not carried over",
		"settings to apply; run again with --write",
	} {
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("the plan has no %q", want)
		}
	}
	if res.Code != 0 || t.Failed() {
		t.Fatalf("plan: %d\n%s\n%s", res.Code, res.Stdout, res.Stderr)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, ".agentready", "config.yaml")); string(after) != string(before) {
		t.Fatal("the plan wrote config.yaml")
	}

	agent := &testkit.Runner{Dir: dir, Env: map[string]string{"CLAUDECODE": "1"}}
	if res := agent.RunHuman("import", "repowill", "--write"); res.Code == 0 || !strings.Contains(res.Stderr, "AR-E0401") {
		t.Fatalf("an agent wrote: %d %s", res.Code, res.Stderr)
	}
	res = r.RunHuman("import", "repowill", "--write")
	if res.Code != 0 || !strings.Contains(res.Stdout, "settings to config.yaml") {
		t.Fatalf("write: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	cfg, _ := os.ReadFile(filepath.Join(dir, ".agentready", "config.yaml"))
	for _, want := range []string{"Ann Lee <ann@example.com>", "go test ./...", "min_release_days: 10", "shop-core", "testdata/**", "require_mcp_pins: true"} {
		if !strings.Contains(string(cfg), want) {
			t.Errorf("config.yaml has no %q", want)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".repowill", "policy.toml")); string(b) != repoWillRules {
		t.Fatal("the RepoWill rules were changed")
	}
	if res := r.Run("config", "validate"); res.Code != 0 {
		t.Fatalf("the written config is not valid: %s %s", res.Stdout, res.Stderr)
	}
	if res := r.Run("import", "repowill"); res.Code != 0 || !strings.Contains(res.Stdout, "nothing to change") {
		t.Fatalf("again: %d %s", res.Code, res.Stdout)
	}
	testkit.WriteFile(t, dir, "old/.repowill/policy.toml", "[project\nname = 1\n")
	if res := r.Run("import", "repowill", "old"); res.Code != 3 || !strings.Contains(res.Stderr, "line 1") {
		t.Fatalf("a broken file: %d %s", res.Code, res.Stderr)
	}
}

// TestImportRightAfterInitAdoptsTheImportedRules: init adopts no policy, so the import a person confirms right after
// it is the first change and adopts the rules it writes; work then goes on instead of stopping at a policy that the
// import itself adopted from the file it replaced.
func TestImportRightAfterInitAdoptsTheImportedRules(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	testkit.WriteFile(t, dir, ".repowill/policy.toml", "schema_version = 1\n[dependencies.licenses]\nallowed = [\"GPL-3.0\"]\n")
	if res := r.RunHuman("import", "repowill", "--write"); res.Code != 0 {
		t.Fatalf("write: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if res := r.Run("session", "start", "--tool", "t", "--model", "m", "--role", "implementer"); res.Code != 0 {
		t.Fatalf("the next changing command after the import: %d %s", res.Code, res.Stderr)
	}
	if res := r.Run("doctor"); !strings.Contains(res.Stdout, "policy") || strings.Contains(res.Stdout, "weakens") {
		t.Fatalf("doctor: %s", res.Stdout)
	}
}
