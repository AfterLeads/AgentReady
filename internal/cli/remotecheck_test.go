package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// fakeGHRules is a gh that answers the rules API from files: rules.json for the branch's rules, rulesets.json for the
// repository's rulesets, protection.json for classic protection (absent: HTTP 404), and records each call and payload.
func fakeGHRules(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
d="$(dirname "$0")"
printf '%s\n' "$*" >> "$d/calls"
case "$*" in
*"--method"*) cat > "$d/payload"; echo '{}' ;;
*"/rules/branches/"*) if [ -f "$d/rules.json" ]; then cat "$d/rules.json"; else echo '[]'; fi ;;
*"/rulesets"*) if [ -f "$d/rulesets.json" ]; then cat "$d/rulesets.json"; else echo '[]'; fi ;;
*"/protection"*) if [ -f "$d/protection.json" ]; then cat "$d/protection.json"; else echo 'gh: Branch not protected (HTTP 404)' >&2; exit 1; fi ;;
*) echo "unexpected gh $*" >&2; exit 2 ;;
esac
`
	path := filepath.Join(dir, "gh")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, dir
}

// TestAR_AC_01372_RemoteCheckReportsDriftAndARulesetRepairsIt: remote check reads every rule GitHub applies to the
// branch and reports where it differs from the merge mode; remote protect --rulesets files a ruleset that, once
// approved, is created, and applying again updates the same ruleset instead of adding one.
func TestAR_AC_01372_RemoteCheckReportsDriftAndARulesetRepairsIt(t *testing.T) {
	p := newProject(t, true)
	p.session(t)
	gh, ghDir := fakeGHRules(t)
	p.r.Env = map[string]string{"AGENTREADY_GH": gh}
	human := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_GH": gh}}
	testkit.Git(t, p.dir, "remote", "add", "origin", "https://github.com/acme/app.git")
	// Nothing on GitHub: force pushes and deletions are allowed there.
	res := p.r.Run("remote", "check", "--json")
	if c := errCode(t, res); c != "AR-E0995" || res.Code != 1 || !strings.Contains(res.Stdout, `"setting": "no force push"`) {
		t.Fatalf("an unprotected branch drifts: %d %s\n%s", res.Code, c, res.Stdout)
	}
	// A linear-history rule refuses the --no-ff merges.
	testkit.WriteFile(t, ghDir, "rules.json", `[{"type":"deletion","ruleset_id":4},{"type":"non_fast_forward","ruleset_id":4},{"type":"required_linear_history","ruleset_id":4}]`)
	testkit.WriteFile(t, ghDir, "rulesets.json", `[{"id":4,"name":"house rules"}]`)
	res = p.r.Run("remote", "check")
	if res.Code != 1 || !strings.Contains(res.Stdout, "DRIFT  merge commits") || strings.Contains(res.Stdout, "DRIFT  no force push") {
		t.Fatalf("linear history is drift, the rest holds: %d\n%s", res.Code, res.Stdout)
	}
	// The ruleset helper shows the ruleset; --apply files a request that creates it after approval.
	show := p.r.Must(t, "remote", "protect", "--rulesets")
	for _, want := range []string{`"name": "agentready main"`, `"non_fast_forward"`, `"deletion"`, `"bypass_actors": []`, "Nothing changed"} {
		if !strings.Contains(show.Stdout, want) {
			t.Fatalf("remote protect --rulesets lacks %q:\n%s", want, show.Stdout)
		}
	}
	d := data(t, p.r.Must(t, "remote", "protect", "--rulesets", "--apply", "--json"))
	id := d["request"].(map[string]any)["id"].(string)
	if card := d["request"].(map[string]any)["card"].(string); !strings.Contains(card, "--method POST repos/acme/app/rulesets") {
		t.Fatalf("the card shows the create call:\n%s", card)
	}
	if res := human.RunHuman("approve", id); res.Code != 0 {
		t.Fatalf("approve: %d %s", res.Code, res.Stderr)
	}
	run := data(t, p.r.Must(t, "request", "run", id, "--json"))
	if !strings.Contains(run["outcome"].(string), "applied the ruleset") {
		t.Fatalf("request run: %v", run)
	}
	if payload := readOr(t, filepath.Join(ghDir, "payload")); !strings.Contains(payload, `"include":["refs/heads/main"]`) || strings.Contains(payload, "pull_request") {
		t.Fatalf("the ruleset sent: %s", payload)
	}
	// GitHub now applies it: no drift.
	testkit.WriteFile(t, ghDir, "rules.json", `[{"type":"deletion","ruleset_id":9},{"type":"non_fast_forward","ruleset_id":9}]`)
	testkit.WriteFile(t, ghDir, "rulesets.json", `[{"id":9,"name":"agentready main"}]`)
	ok := data(t, p.r.Must(t, "remote", "check", "--json"))
	if ok["drift"] != float64(0) || !strings.Contains(strings.Join(toStrings(ok["rulesets"]), ","), "agentready main") {
		t.Fatalf("no drift once applied: %v", ok)
	}
	// Applying again updates ruleset 9 in place.
	d = data(t, p.r.Must(t, "remote", "protect", "--rulesets", "--apply", "--json"))
	if card := d["request"].(map[string]any)["card"].(string); !strings.Contains(card, "--method PUT repos/acme/app/rulesets/9") {
		t.Fatalf("a second apply updates the ruleset:\n%s", card)
	}
	// Classic protection that allows force pushes is drift too.
	testkit.WriteFile(t, ghDir, "rules.json", `[]`)
	testkit.WriteFile(t, ghDir, "protection.json", `{"allow_force_pushes":{"enabled":true},"allow_deletions":{"enabled":false},"required_linear_history":{"enabled":false}}`)
	res = p.r.Run("remote", "check")
	if res.Code != 1 || !strings.Contains(res.Stdout, "DRIFT  no force push") || strings.Contains(res.Stdout, "DRIFT  no deletion") {
		t.Fatalf("classic protection is read: %d\n%s", res.Code, res.Stdout)
	}
}

// TestAR_AC_01373_CIInitWritesAPinnedReadOnlyWorkflowThatPassesTheWorkflowCheck: ci init writes a workflow with a
// read-only token and pinned actions that runs evidence verify (with --key once the public key is committed); the
// project's own workflow check finds nothing in it, and an existing file is kept unless --force is given.
func TestAR_AC_01373_CIInitWritesAPinnedReadOnlyWorkflowThatPassesTheWorkflowCheck(t *testing.T) {
	p := newProject(t, true)
	p.session(t)
	dry := p.r.Must(t, "ci", "init", "--dry-run").Stdout
	if !strings.Contains(dry, "agentready evidence verify HEAD\n") || strings.Contains(dry, "--key") {
		t.Fatalf("dry run:\n%s", dry)
	}
	if _, err := os.Stat(filepath.Join(p.dir, ".github", "workflows", "agentready.yml")); err == nil {
		t.Fatal("--dry-run wrote the file")
	}
	testkit.WriteFile(t, p.dir, ".agentready-evidence.pub", "-----BEGIN AGENTREADY ED25519 PUBLIC KEY-----\n-----END AGENTREADY ED25519 PUBLIC KEY-----\n")
	d := data(t, p.r.Must(t, "ci", "init", "--json"))
	if d["written"] != true || d["key"] != true {
		t.Fatalf("ci init: %v", d)
	}
	b, err := os.ReadFile(filepath.Join(p.dir, ".github", "workflows", "agentready.yml"))
	if err != nil {
		t.Fatal(err)
	}
	wf := string(b)
	for _, want := range []string{"permissions:\n  contents: read", "persist-credentials: false", "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1",
		"refs/notes/agentready-evidence", "--key .agentready-evidence.pub", "branches: [main]"} {
		if !strings.Contains(wf, want) {
			t.Fatalf("the workflow lacks %q:\n%s", want, wf)
		}
	}
	chk := data(t, p.r.Must(t, "check", "workflows", "--json"))
	if f, _ := chk["new"].([]any); len(f) != 0 || chk["files"] == float64(0) {
		t.Fatalf("the workflow check finds something in the generated workflow: %v", chk)
	}
	if res := p.r.Run("ci", "init", "--json"); errCode(t, res) != "AR-E0996" || res.Code != 7 {
		t.Fatalf("an existing file is kept: %d %s", res.Code, errCode(t, res))
	}
	p.r.Must(t, "ci", "init", "--force")
}
