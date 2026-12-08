package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

func init() {
	successLines["status"] = success{args: []string{"status"}, prepare: prepareProject}
	jsonCases["status"] = []jsonCase{
		{args: []string{"status"}, ok: true, prepare: prepareProject},
		{args: []string{"status"}, ok: true, prepare: prepareWithSession},
		{args: []string{"status"}, ok: false, prepare: prepareNoProject},
	}
}

// status after init shows the effective profile, the vault, the recorded mode and default branch,
// no live session, the event count and zero pending human items, and changes nothing in either
// repository.
func TestStatusAfterInitReportsStateAndTouchesNothing(t *testing.T) {
	code, _, errText, _ := inPrepared(t, prepareNoProject, "init")
	if code != 0 {
		t.Fatalf("init must succeed, got %d %q", code, errText)
	}
	root := mustCwd(t)
	v := filepath.Join(root, vault.VaultDirName)
	beforeCommits := len(vaultCommits(t, v))

	code, out, errText := newHarness().run("status")
	if code != 0 || errText != "" {
		t.Fatalf("status must exit 0 silently, got %d %q %q", code, out, errText)
	}
	for _, want := range []string{
		"Profile : guarded\n",
		"Vault   : " + v + "\n",
		"Project : new · default branch main\n",
		"Session : none\n",
		"Worklog : 4 events\n",
		"Pending : none (0 approvals, 0 questions, 0 escalations, 0 requests)\n",
		"Next    : agentready session start",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status output must contain %q, got:\n%s", want, out)
		}
	}
	if commits := len(vaultCommits(t, v)); commits != beforeCommits {
		t.Errorf("status is read-only and makes no vault commit, got %d against %d", commits, beforeCommits)
	}
	if status := gitIn(t, root, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Errorf("project git status stays clean after status, got %q", status)
	}

	// Quiet prints one short line, strictly shorter than the full output.
	code, qOut, errText := newHarness().run("status", "--quiet")
	if code != 0 || errText != "" || len(qOut) >= len(out) || strings.Count(qOut, "\n") != 1 || !strings.Contains(qOut, "guarded") {
		t.Errorf("quiet status prints one concise line with the profile, got %d %q %q", code, qOut, errText)
	}

	// Machine output carries the same facts in the envelope.
	code, jOut, errText := newHarness().run("status", "--json")
	if code != 0 || errText != "" {
		t.Fatalf("status --json must exit 0 silently, got %d %q %q", code, jOut, errText)
	}
	data := dataOf(t, jOut)
	if data["profile"] != "guarded" || data["vault"] != v || data["initialised"] != true ||
		data["mode"] != "new" || data["branch"] != "main" || data["session"] != nil || data["events"] != json.Number("4") {
		t.Errorf("unexpected status JSON data: %s", jOut)
	}
	pending, _ := data["pending_human"].(map[string]any)
	for _, key := range []string{"approvals", "questions", "escalations", "requests"} {
		if pending[key] != json.Number("0") {
			t.Errorf("pending_human.%s must be 0, got %v", key, pending[key])
		}
	}
}

// status with a live session names the session in both text and JSON, and suggests ending it as the
// next step; without initialisation recorded it says not initialised and points to init.
func TestStatusReportsLiveSessionAndUninitialisedVault(t *testing.T) {
	code, out, errText, p := inPrepared(t, prepareWithSession, "status")
	if code != 0 || errText != "" {
		t.Fatalf("status with a live session exits 0, got %d %q %q", code, out, errText)
	}
	for _, want := range []string{
		"Profile : guarded\n",
		"Project : not initialised\n",
		"Session : " + p.session + " · implementer · ",
		"Next    : agentready init",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status output must contain %q, got:\n%s", want, out)
		}
	}
	_, jOut, errText := newHarness().run("status", "--json")
	if errText != "" {
		t.Fatalf("status --json stderr: %q", errText)
	}
	data := dataOf(t, jOut)
	sess, _ := data["session"].(map[string]any)
	if data["initialised"] != false || sess == nil || sess["id"] != p.session || sess["role"] != "implementer" {
		t.Fatalf("JSON status must include the live session, got %s", jOut)
	}

	// After init and session start, Next suggests ending the session.
	code, _, errText, _ = inPrepared(t, prepareNoProject, "init")
	if code != 0 {
		t.Fatalf("init failed: %d %q", code, errText)
	}
	code, _, errText = newHarness().run("session", "start", "--tool", "opencode", "--model", "deepseek", "--role", "implementer")
	if code != 0 {
		t.Fatalf("session start failed: %d %q", code, errText)
	}
	code, out, errText = newHarness().run("status")
	if code != 0 || errText != "" || !strings.Contains(out, "Next    : agentready session end") {
		t.Fatalf("after init + session start, status shows the session and suggests session end, got %d %q %q", code, out, errText)
	}
}

// status refuses extra arguments (exit 2) and a folder with no vault (exit 3).
func TestStatusRefusesArgumentsAndMissingVault(t *testing.T) {
	code, _, errText, _ := inPrepared(t, prepareProject, "status", "extra")
	if code != core.ExitUsage || !strings.Contains(errText, "agentready status takes no argument") {
		t.Errorf("status with an argument exits 2, got %d %q", code, errText)
	}
	code, _, errText, _ = inPrepared(t, prepareNoProject, "status")
	if code != core.ExitConfigInvalid || !strings.Contains(errText, "belongs to no project") {
		t.Errorf("status outside a project exits 3, got %d %q", code, errText)
	}
}
