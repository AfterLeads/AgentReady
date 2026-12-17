package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/testkit"
)

const userOpenCodeConfig = `{
  "$schema": "https://opencode.ai/config.json",
  "model": "anthropic/claude-sonnet-5-5",
  "instructions": ["CONTRIBUTING.md"],
  "permissions": [
    { "action": "shell", "resource": "*", "effect": "allow" }
  ]
}
`

// TestAR_AC_11091_OpenCodeAdapter: the OpenCode adapter writes skills, commands, agents and its part of opencode.json;
// the user's keys are kept, the adapter's deny rules come after the user's allow (OpenCode applies the last match),
// and removing the adapter gives the user's configuration back.
func TestAR_AC_11091_OpenCodeAdapter(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	testkit.WriteFile(t, dir, "opencode.json", userOpenCodeConfig)
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init", "--adapters", "opencode")

	var paths []string
	for _, f := range readManifest(t, dir).Tools["opencode"].Files {
		paths = append(paths, f.Path+" ("+f.Mode+")")
	}
	sort.Strings(paths)
	golden(t, "opencode-files.golden.txt", strings.Join(paths, "\n")+"\n")

	var cfg struct {
		Schema       string   `json:"$schema"`
		Model        string   `json:"model"`
		Instructions []string `json:"instructions"`
		Permissions  []struct{ Action, Resource, Effect string }
	}
	if err := json.Unmarshal([]byte(readText(t, filepath.Join(dir, "opencode.json"))), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Model != "anthropic/claude-sonnet-5-5" || cfg.Schema == "" || len(cfg.Instructions) != 2 || cfg.Instructions[1] != ".agentready/AGENTREADY.md" {
		t.Fatalf("config: %+v", cfg)
	}
	if p := cfg.Permissions; len(p) < 50 || p[0].Effect != "allow" || p[len(p)-1].Effect != "deny" {
		t.Fatalf("the user's rule stays first and the denies follow: %d rules", len(p))
	}
	cmd := readText(t, filepath.Join(dir, ".opencode", "commands", "agentready-context.md"))
	if !strings.HasPrefix(cmd, "---\ndescription: ") || !strings.Contains(cmd, "Load the skill `agentready-context`") {
		t.Fatalf("command:\n%s", cmd)
	}
	if rev := readText(t, filepath.Join(dir, ".opencode", "agents", "agentready-reviewer.md")); !strings.Contains(rev, "mode: subagent") {
		t.Fatalf("reviewer:\n%s", rev)
	}
	if res := r.Must(t, "adapter", "status", "opencode", "--json"); !strings.Contains(res.Stdout, `"drifted": 0`) ||
		!strings.Contains(res.Stdout, `"permission rules; plugin (with plugin)"`) {
		t.Fatalf("status:\n%s", res.Stdout)
	}
	if res := r.RunHuman("adapter", "remove", "opencode"); res.Code != 0 {
		t.Fatalf("remove: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	var want, got any
	_ = json.Unmarshal([]byte(userOpenCodeConfig), &want)
	_ = json.Unmarshal([]byte(readText(t, filepath.Join(dir, "opencode.json"))), &got)
	wb, _ := json.Marshal(want)
	gb, _ := json.Marshal(got)
	if string(wb) != string(gb) {
		t.Fatalf("the user's configuration was not given back:\n%s\n%s", wb, gb)
	}
	if exists(filepath.Join(dir, ".opencode", "commands")) || exists(filepath.Join(dir, ".opencode", "skills", "agentready-start")) {
		t.Fatal("adapter files left behind")
	}
}

// TestOpenCodeTrackedConfig: with opencode.json tracked by git, the adapter leaves it untouched and writes its part
// into .opencode/opencode.json instead; it keeps that place on update.
func TestOpenCodeTrackedConfig(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	testkit.WriteFile(t, dir, "opencode.json", userOpenCodeConfig)
	testkit.Git(t, dir, "add", "opencode.json")
	testkit.Git(t, dir, "commit", "-q", "-m", "chore: opencode config")
	r := &testkit.Runner{Dir: dir, Clock: &core.FixedClock{T: time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}}
	r.Must(t, "init", "--adapters", "opencode")
	if readText(t, filepath.Join(dir, "opencode.json")) != userOpenCodeConfig {
		t.Fatal("a tracked opencode.json was changed")
	}
	alt := readText(t, filepath.Join(dir, ".opencode", "opencode.json"))
	if !strings.Contains(alt, ".agentready/AGENTREADY.md") {
		t.Fatalf("alternative config:\n%s", alt)
	}
	r.Must(t, "adapter", "update")
	if readText(t, filepath.Join(dir, "opencode.json")) != userOpenCodeConfig {
		t.Fatal("an update changed the tracked opencode.json")
	}
	if out := testkit.Git(t, dir, "status", "--porcelain"); strings.TrimSpace(out) != "" {
		t.Fatalf("the project's git status changed:\n%s", out)
	}
}
