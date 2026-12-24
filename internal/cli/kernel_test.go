package cli_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

func TestConfigCommands(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	if res := r.Must(t, "config", "get", "git.push"); strings.TrimSpace(res.Stdout) != "auto" {
		t.Fatalf("config get: %q", res.Stdout)
	}
	if res := r.Run("config", "get", "git.nope"); res.Code != 3 {
		t.Fatalf("unknown key: %d", res.Code)
	}
	r.Must(t, "config", "validate")
	if res := r.Must(t, "config", "explain", "limits"); !strings.Contains(res.Stdout, "limits.task_attempts") {
		t.Fatal(res.Stdout)
	}
	if res := r.Run("config", "explain", "zzz"); res.Code == 0 {
		t.Fatal("explain of an unknown prefix succeeded")
	}
	if res := r.Must(t, "detect"); !strings.Contains(res.Stdout, "go") {
		t.Fatal(res.Stdout)
	}
	if res := r.Must(t, "status"); !strings.Contains(res.Stdout, "not confirmed") {
		t.Fatalf("status must mention unconfirmed gates:\n%s", res.Stdout)
	}
}

func TestSessionListShowAndLog(t *testing.T) {
	testkit.Isolate(t)
	r := &testkit.Runner{Dir: t.TempDir()}
	r.Must(t, "init")
	if res := r.Must(t, "session", "list"); !strings.Contains(res.Stdout, "No sessions") {
		t.Fatal(res.Stdout)
	}
	r.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "reviewer")
	if res := r.Run("session", "start", "--tool", "t", "--model", "m", "--role", "boss"); res.Code != 2 {
		t.Fatalf("bad role: %d", res.Code)
	}
	if res := r.Must(t, "session", "show", "AR-SES-0001"); !strings.Contains(res.Stdout, "reviewer") {
		t.Fatal(res.Stdout)
	}
	if res := r.Run("session", "show", "AR-SES-0099"); res.Code != 9 {
		t.Fatalf("missing session: %d", res.Code)
	}
	r.Must(t, "session", "end")
	if res := r.Run("session", "end"); res.Code != 2 {
		t.Fatalf("no session in use: %d %s", res.Code, res.Stderr)
	}
	if res := r.Must(t, "session", "list"); !strings.Contains(res.Stdout, "ended") {
		t.Fatal(res.Stdout)
	}
	if res := r.Must(t, "log", "show", "--limit", "2"); strings.Count(res.Stdout, "\n") != 2 {
		t.Fatalf("limit: %q", res.Stdout)
	}
	if res := r.Run("stop", "--clear"); res.Code != 2 {
		t.Fatalf("clear without a stop: %d", res.Code)
	}
	if res := r.Run("stop"); res.Code != 2 {
		t.Fatalf("stop without reason: %d", res.Code)
	}
	if res := (&testkit.Runner{Dir: t.TempDir()}).Run("status"); res.Code != 3 || !strings.Contains(res.Stderr, "AR-E0101") {
		t.Fatalf("no vault: %d %s", res.Code, res.Stderr)
	}
}

func TestHumanChannelAcceptsTheTypedCode(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	r.Must(t, "stop", "--reason", "x")
	// The code is random; a reader that echoes back whatever the prompt shows proves the round trip.
	human := &testkit.Runner{Dir: dir, TTY: true}
	human.Input = "" // empty input: cancelled
	if res := human.Run("stop", "--clear"); res.Code != 8 {
		t.Fatalf("empty code: %d", res.Code)
	}
	res := testkit.RunHuman(t, dir, "stop", "--clear")
	if res.Code != 0 {
		t.Fatalf("human clear: %d %s", res.Code, res.Stderr)
	}
	if res := r.Must(t, "status", "--json"); res.JSON(t)["data"].(map[string]any)["stop"] != nil {
		t.Fatal("stop not cleared")
	}
}

// TestConfigExplainWarnsWhenConfigYamlIsBroken: explain still lists the keys of a config.yaml that does not validate
// (the refusal of every other command points to it), but says that the values it shows are the defaults.
func TestConfigExplainWarnsWhenConfigYamlIsBroken(t *testing.T) {
	testkit.Isolate(t)
	dir := t.TempDir()
	r := &testkit.Runner{Dir: dir}
	r.Must(t, "init")
	testkit.WriteFile(t, dir, ".agentready/config.yaml", "schema_version: 1\nprofile: lazy\nbogus_key: 1\n")
	res := r.Must(t, "config", "explain", "profile")
	if !strings.Contains(res.Stdout, "profile") || !strings.Contains(res.Stderr, "AR-W0201") || !strings.Contains(res.Stderr, "bogus_key") {
		t.Fatalf("explain of a broken config.yaml:\n%s%s", res.Stdout, res.Stderr)
	}
}
