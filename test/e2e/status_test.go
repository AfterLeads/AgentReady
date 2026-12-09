package e2e

import (
	"strings"
	"testing"
)

func init() {
	successLines["status"] = success{args: []string{"status"}, prepare: prepareProject}
}

// End-to-end walkthrough of init --dry-run, init and status in an empty folder: status prints the
// effective profile, mode, default branch and session state, and git status stays completely clean.
func TestInitThenStatusInAnEmptyFolderShowsStateAndLeavesGitClean(t *testing.T) {
	dir := t.TempDir()
	code, preview, errText := run(t, dir, "init", "--dry-run")
	if code != 0 || errText != "" || !strings.Contains(preview, "dry run: nothing is written") {
		t.Fatalf("init --dry-run failed: %d %q %q", code, preview, errText)
	}
	code, _, errText = run(t, dir, "init")
	if code != 0 || errText != "" {
		t.Fatalf("init failed: %d %q", code, errText)
	}
	code, out, errText := run(t, dir, "status")
	if code != 0 || errText != "" {
		t.Fatalf("status failed: %d %q %q", code, out, errText)
	}
	for _, want := range []string{
		"Profile : guarded\n",
		"Project : new · default branch main\n",
		"Session : none\n",
		"Pending : none",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status output must contain %q, got:\n%s", want, out)
		}
	}
	if status := gitOf(t, dir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Errorf("git status must stay clean after init and status, got %q", status)
	}
	// JSON output validates cleanly and carries the same facts.
	code, jOut, errText := run(t, dir, "status", "--json")
	if code != 0 || errText != "" {
		t.Fatalf("status --json failed: %d %q %q", code, jOut, errText)
	}
	env := jsonLine(t, jOut)
	data, _ := env["data"].(map[string]any)
	if env["ok"] != true || env["command"] != "status" || data["profile"] != "guarded" || data["initialised"] != true {
		t.Fatalf("unexpected status JSON envelope: %s", jOut)
	}
}
