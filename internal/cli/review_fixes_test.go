package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/assets/messages"
	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

// Findings #6 and #16: every catalog entry renders product names through internal/brand (zero
// hardcoded default names remain under an alternate brand), and the stray-brace lint diagnostic
// tells the author to write {name} rather than {{name}}.
func TestCatalogUsesBrandPlaceholdersAndAccurateBraceHint(t *testing.T) {
	cat, problems := readCatalog([]byte(messages.Catalog))
	if len(problems) > 0 {
		t.Fatalf("shipped catalog has lint problems: %q", problems)
	}
	for code, entry := range cat {
		e := core.Fail(core.ExitUsage, code, "op", "msg", map[string]any{
			"binary":    "othertool",
			"vault_dir": ".othertool",
			"product":   "OtherTool",
			"command":   "othertool unlock",
			"help":      "othertool --help",
			"detected":  "new",
			"expected":  "existing",
			"path":      "/tmp/x",
			"session":   "AR-SES-0001",
			"worktree":  "main",
		})
		cat.describe(e)
		joined := e.What + "\n" + e.Why + "\n" + e.Todo
		if strings.Contains(strings.ToLower(joined), "agentready") {
			// AGENTREADY.md is a canonical filename, not the binary/vault/product brand.
			scrubbed := strings.ReplaceAll(joined, "AGENTREADY.md", "")
			if strings.Contains(strings.ToLower(scrubbed), "agentready") {
				t.Errorf("catalog entry %s hardcodes default brand:\n%s", code, joined)
			}
		}
		_ = entry
	}
	bad := "messages:\n  - code: AR-E2001\n    category: usage\n    what: \"Bad {brace\"\n    why: \"Because.\"\n    do: \"Run `{binary} --help`.\"\n"
	_, badProblems := readCatalog([]byte(bad))
	if len(badProblems) == 0 || !strings.Contains(badProblems[0], "write {name}") || strings.Contains(badProblems[0], "{{name}}") {
		t.Fatalf("stray-brace lint must suggest write {name}, got %q", badProblems)
	}
}

// Finding #4 (CLI): read-only commands (status, session list, session show) and init --dry-run
// never create or modify state/state.json when it is missing or stale.
func TestReadOnlyCommandsAndInitDryRunNeverWriteStateJSON(t *testing.T) {
	dir := t.TempDir()
	p := prepareWithSession(t, dir)
	snapPath := filepath.Join(p.vault, "state", "state.json")
	if err := os.Remove(snapPath); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, args := range [][]string{
		{"status"},
		{"session", "list"},
		{"session", "show", p.session},
		{"init", "--dry-run"},
	} {
		code, _, errText := newHarness().run(args...)
		if code != 0 || errText != "" {
			t.Fatalf("%q failed: %d %q", strings.Join(args, " "), code, errText)
		}
		if _, err := os.Stat(snapPath); !os.IsNotExist(err) {
			t.Fatalf("%q must not create missing state/state.json, stat err=%v", strings.Join(args, " "), err)
		}
	}
}

// Finding #5 (CLI): re-ending an already-ended session while a newer session is live makes zero
// vault commits and leaves the newer session live in both state and active pointer.
func TestReEndingOldSessionIsNoOpWhenNewerSessionIsLive(t *testing.T) {
	dir := t.TempDir()
	p := prepareWithSession(t, dir)
	t.Chdir(dir)
	if code, _, errText := newHarness().run("session", "end", "--note", "first done"); code != 0 {
		t.Fatalf("ending first session failed: %d %q", code, errText)
	}
	if code, _, errText := newHarness().run("session", "start", "--tool", "opencode", "--model", "m2", "--role", "reviewer"); code != 0 {
		t.Fatalf("starting second session failed: %d %q", code, errText)
	}
	beforeCommits := len(vaultCommits(t, p.vault))
	code, _, errText := newHarness().run("session", "end", "--session", p.session, "--note", "late replay")
	if code != 0 || errText != "" {
		t.Fatalf("replaying end on old session failed: %d %q", code, errText)
	}
	if afterCommits := len(vaultCommits(t, p.vault)); afterCommits != beforeCommits {
		t.Errorf("replaying end on already-ended session must make 0 commits, got %d vs %d", afterCommits, beforeCommits)
	}
	_, out, errText := newHarness().run("status", "--json")
	if errText != "" {
		t.Fatalf("status stderr: %q", errText)
	}
	sess, _ := dataOf(t, out)["session"].(map[string]any)
	if sess == nil || sess["id"] != "AR-SES-0002" {
		t.Fatalf("AR-SES-0002 must remain the live session, got %s", out)
	}
}

// Finding #8: AGENTREADY_SESSION acts as the default for --session, --session overrides it, a
// malformed value exits 2, and session start ignores an ambient AGENTREADY_SESSION while still
// refusing an explicit --session flag.
func TestAgentReadySessionEnvVarFallbackAndPrecedence(t *testing.T) {
	dir := t.TempDir()
	p := prepareWithSession(t, dir)
	t.Chdir(dir)
	// Malformed AGENTREADY_SESSION exits 2.
	t.Setenv(brand.EnvPrefix()+"SESSION", "bad-id")
	if code, _, errText := newHarness().run("status"); code != core.ExitUsage || !strings.Contains(errText, "AR-SES-<number>") {
		t.Fatalf("malformed AGENTREADY_SESSION must exit 2, got %d %q", code, errText)
	}
	// --session overrides a malformed AGENTREADY_SESSION.
	if code, _, errText := newHarness().run("--session", p.session, "status"); code != 0 || errText != "" {
		t.Fatalf("--session must override AGENTREADY_SESSION, got %d %q", code, errText)
	}
	// Valid AGENTREADY_SESSION selects the session for session end.
	t.Setenv(brand.EnvPrefix()+"SESSION", p.session)
	if code, _, errText := newHarness().run("session", "end", "--note", "via env"); code != 0 || errText != "" {
		t.Fatalf("session end via AGENTREADY_SESSION failed: %d %q", code, errText)
	}
	// Ambient AGENTREADY_SESSION does not block session start (unlike explicit --session).
	if code, _, errText := newHarness().run("session", "start", "--tool", "opencode", "--model", "m2", "--role", "explorer"); code != 0 || errText != "" {
		t.Fatalf("session start must ignore ambient AGENTREADY_SESSION, got %d %q", code, errText)
	}
	if code, _, _ := newHarness().run("--session", p.session, "session", "start", "--tool", "opencode", "--model", "m2", "--role", "explorer"); code != core.ExitUsage {
		t.Fatalf("explicit --session on session start must still exit 2, got %d", code)
	}
}

// Finding #9: --vault <other-project/.agentready> from a different git repository, and running
// inside .agentready/, record the target project's git branch rather than cwd's or the vault's.
func TestVaultProjectDirRecordsTargetProjectGitPosition(t *testing.T) {
	target := t.TempDir()
	prepareTracked(t, target)
	gitIn(t, target, "checkout", "-q", "-b", "target-branch")
	t.Chdir(target)
	if code, _, errText := newHarness().run("init"); code != 0 {
		t.Fatalf("init target failed: %d %q", code, errText)
	}
	targetVault := filepath.Join(target, vault.VaultDirName)

	// Invoke from a completely separate git repo on a different branch via --vault.
	other := t.TempDir()
	prepareTracked(t, other)
	gitIn(t, other, "checkout", "-q", "-b", "other-branch")
	t.Chdir(other)
	if code, _, errText := newHarness().run("--vault", targetVault, "session", "start", "--tool", "opencode", "--model", "m1", "--role", "implementer"); code != 0 {
		t.Fatalf("session start via --vault failed: %d %q", code, errText)
	}
	events := logOf(t, targetVault)
	last := events[len(events)-1]
	if last.Git.Branch != "target-branch" {
		t.Fatalf("event recorded via --vault must carry target project branch target-branch, got %q", last.Git.Branch)
	}

	// Invoke from inside target/.agentready/ itself: must record target-branch, never vault's main.
	t.Chdir(targetVault)
	if code, _, errText := newHarness().run("session", "end", "--note", "from vault dir"); code != 0 {
		t.Fatalf("session end from inside vault dir failed: %d %q", code, errText)
	}
	events = logOf(t, targetVault)
	last = events[len(events)-1]
	if last.Git.Branch != "target-branch" {
		t.Fatalf("event recorded from inside .agentready/ must carry project branch target-branch, got %q", last.Git.Branch)
	}
}

// Findings #10, #12, #14 and #15: dot-joined command names are refused, 3+ leading dashes are
// refused, global-flag-shaped values after local string flags are preserved, --vault through a
// regular file exits 9 uniformly, and custom tree group help lists its own subcommands.
func TestDispatcherFlagAndHelpEdgeCases(t *testing.T) {
	// Finding #10: dot-joined subcommand syntax is rejected.
	if code, _, _ := newHarness().run("session.start"); code != core.ExitUsage {
		t.Fatalf("dot-joined 'session.start' must exit 2, got %d", code)
	}
	// Finding #12a: 3+ leading dashes are rejected as an invalid flag.
	if code, _, _ := newHarness().run("---json", "version"); code != core.ExitUsage {
		t.Fatalf("'---json' must exit 2, got %d", code)
	}
	if code, _, _ := newHarness().run("version", "-----help"); code != core.ExitUsage {
		t.Fatalf("'-----help' must exit 2, got %d", code)
	}
	// Finding #12b: a global-flag-shaped value passed to a local string flag is not hijacked.
	dir := t.TempDir()
	p := prepareWithSession(t, dir)
	t.Chdir(dir)
	code, out, errText := newHarness().run("session", "end", "--note", "--quiet")
	if code != 0 || errText != "" || !strings.Contains(out, "note: --quiet") {
		t.Fatalf("--note --quiet must record note '--quiet' without enabling --quiet, got %d %q %q", code, out, errText)
	}
	if rec := recordOf(t, p.vault, p.session); rec.Note != "--quiet" {
		t.Fatalf("recorded note must be '--quiet', got %q", rec.Note)
	}
	// Finding #14: --vault through a regular file exits 9 (AR-E9001) on every platform.
	fileDir := t.TempDir()
	writeFile(t, filepath.Join(fileDir, "blocker"), "x\n")
	code, _, errText = newHarness().run("--vault", filepath.Join(fileDir, "blocker", vault.VaultDirName), "status")
	if code != core.ExitNotFound || !strings.Contains(errText, "There is no folder") {
		t.Fatalf("--vault through a file must exit 9 (AR-E9001), got %d %q", code, errText)
	}
	// Finding #15: custom tree group help displays subcommands from the dispatched tree.
	customTree := []*Command{
		{Path: []string{"custom"}, Purpose: "Custom group.", Help: "Group help.", Examples: []Example{{Args: "custom sub", What: "one"}, {Args: "custom sub --json", What: "two"}}},
		{Path: []string{"custom", "sub"}, Purpose: "Custom leaf.", Help: "Leaf help.", Examples: []Example{{Args: "custom sub", What: "one"}, {Args: "custom sub --json", What: "two"}}, Data: pingData{}, Run: func(ctx *Context) error { return ctx.Output(pingData{Answer: "ok"}, say("ok")) }},
	}
	h := newHarness()
	code, out, errText = h.runTree(customTree, "custom", "--help")
	if code != 0 || errText != "" || !strings.Contains(out, "custom sub") || !strings.Contains(out, "Custom leaf.") {
		t.Fatalf("custom group --help must list its own subcommands, got %d %q %q", code, out, errText)
	}
}
