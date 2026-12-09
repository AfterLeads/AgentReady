package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/eventlog"
	"github.com/AfterLeads/AgentReady/internal/session"
	"github.com/AfterLeads/AgentReady/internal/state"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

func init() {
	successLines["session.start"] = success{args: []string{"session", "start", "--tool", "opencode", "--model", "model-x", "--role", "implementer"}}
	successLines["session.end"] = success{args: []string{"session", "end"}, prepare: prepareWithSession}
	successLines["session.list"] = success{args: []string{"session", "list"}}
	successLines["session.show"] = success{args: []string{"session", "show", "AR-SES-0001"}, prepare: prepareWithSession}
}

// sessionOf reads the session of an envelope a session command wrote with --json.
func sessionOf(t *testing.T, out string) map[string]any {
	t.Helper()
	envelope := jsonLine(t, out)
	if envelope["ok"] != true {
		t.Fatalf("the envelope is of a command that did its work, got %s", out)
	}
	data, _ := envelope["data"].(map[string]any)
	s, _ := data["session"].(map[string]any)
	if s == nil {
		t.Fatalf("the data of the envelope carries a session, got %s", out)
	}
	return s
}

// vaultCommits returns the subjects of the commits of a vault's own repository, newest first.
func vaultCommits(t *testing.T, vaultDir string) []string {
	t.Helper()
	cmd := exec.Command("git", "log", "--format=%s")
	cmd.Dir = vaultDir
	cmd.Env = append(os.Environ(), hermetic...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the commits of the vault: %v %s", err, out)
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n")
}

// AR-AC-04061: session start and session end record tool, model, role and host; every event
// written in between references the session. Through the built binary. The engine has no command
// of its own yet that writes an event between the start and the end of a session — the first
// arrives with a later feature, built the way this test writes one: through the session package
// of the engine, in the name the engine gives the session.
func TestAR_AC_04061_SessionsRecordWhatTheyWereStartedWithAndEveryEventInBetweenNamesTheSession(t *testing.T) {
	dir := t.TempDir()
	prepareProject(t, dir)
	v := session.Vault{Dir: filepath.Join(dir, vault.VaultDirName), ProjectDir: dir}

	code, out, errText := run(t, dir, "session", "start", "--tool", "opencode", "--model", "model-x", "--role", "reviewer", "--json")
	started := sessionOf(t, out)
	if code != 0 || errText != "" {
		t.Fatalf("session start does its work, got %d %q", code, errText)
	}
	for field, want := range map[string]string{"id": "AR-SES-0001", "tool": "opencode", "model": "model-x", "role": "reviewer",
		"host": vault.Hostname(), "worktree": "main", "ended": "", "note": ""} {
		if started[field] != want {
			t.Errorf("the session is recorded with %s %q, got %v", field, want, started[field])
		}
	}
	if at, _ := started["started"].(string); at == "" {
		t.Errorf("the session is recorded with when it started, got %v", started)
	}

	// An event in between, while the session is live.
	acting, err := session.Acting(v, session.MainWorktree, "")
	if err != nil || acting.Role != "reviewer" || acting.Session != "AR-SES-0001" || acting.Tool != "opencode" || acting.Model != "model-x" {
		t.Fatalf("the live session is the one that acts, got %+v %v", acting, err)
	}
	if err := session.Change(v, func(_ state.Snapshot, store *eventlog.Store) error {
		_, err := store.Append(eventlog.Event{Type: "test.mark", Key: "test.mark", Actor: acting, Subject: map[string]any{"session": acting.Session}})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	code, out, errText = run(t, dir, "session", "end", "--note", "the work is done", "--json")
	ended := sessionOf(t, out)
	if code != 0 || errText != "" {
		t.Fatalf("session end does its work, got %d %q", code, errText)
	}
	if ended["id"] != "AR-SES-0001" || ended["tool"] != "opencode" || ended["model"] != "model-x" || ended["role"] != "reviewer" ||
		ended["host"] != vault.Hostname() || ended["started"] != started["started"] || ended["note"] != "the work is done" {
		t.Errorf("the session ends as it started, with the note, got %v", ended)
	}
	if at, _ := ended["ended"].(string); at == "" {
		t.Errorf("the session is recorded with when it ended, got %v", ended)
	}

	// The log: the start, the event in between and the end, and every one names the session.
	events, _, err := (eventlog.Store{Dir: v.Dir}).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 {
		t.Fatalf("a start, an event in between and an end: three events, got %+v", events)
	}
	for _, e := range events {
		if e.Actor.Session != "AR-SES-0001" || e.Actor.Role != "reviewer" || e.Actor.Tool != "opencode" || e.Actor.Model != "model-x" {
			t.Errorf("%s references the session and what it was started with, got %+v", e.Type, e.Actor)
		}
	}
	if events[0].Type != "session.started" || events[0].Data["host"] != vault.Hostname() || events[0].Ts != started["started"] {
		t.Errorf("the start is one event with the host and the time, got %+v %v", events[0], events[0].Data)
	}
	if events[1].Type != "test.mark" {
		t.Errorf("the event in between stands between the start and the end, got %+v", events[1])
	}
	if events[2].Type != "session.ended" || events[2].Ts != ended["ended"] || events[2].Data["note"] != "the work is done" {
		t.Errorf("the end is one event with the time and the note, got %+v %v", events[2], events[2].Data)
	}

	// What the binary answers afterwards agrees with the log, and each command that changed the
	// vault left one commit.
	if code, out, errText := run(t, dir, "session", "show", "AR-SES-0001", "--json"); code != 0 || errText != "" || sessionOf(t, out)["ended"] != ended["ended"] {
		t.Errorf("session show says when the session ended, got %d %s %q", code, out, errText)
	}
	if code, out, errText := run(t, dir, "session", "list", "--json"); code != 0 || errText != "" || !strings.Contains(out, `"ended":"`) {
		t.Errorf("session list shows the session as ended, got %d %s %q", code, out, errText)
	}
	if commits := vaultCommits(t, v.Dir); len(commits) != 3 ||
		commits[0] != "chore(vault): session.end AR-SES-0001" || commits[1] != "chore(vault): session.start AR-SES-0001" {
		t.Errorf("each command that changed the vault made one commit, got %q", commits)
	}

	// AGENTREADY_SESSION acts as the default for --session on the built binary (04 §10).
	dirEnv := projectFor(t, success{prepare: prepareWithSession})
	cmd := command(dirEnv, "session", "end", "--note", "closed via env", "--json")
	cmd.Env = append(cmd.Env, brand.EnvPrefix()+"SESSION=AR-SES-0001")
	outBytes, err := cmd.Output()
	if err != nil {
		t.Fatalf("session end via AGENTREADY_SESSION failed: %v", err)
	}
	if sessionOf(t, string(outBytes))["note"] != "closed via env" {
		t.Fatalf("expected session ended via AGENTREADY_SESSION, got %s", string(outBytes))
	}
}
