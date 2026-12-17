package cli_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// TestAR_AC_01329_HistoryScanFindsRemovedSecretsAndTheGateScansTheTree: secrets scan --history reports a secret a
// commit added and a later commit removed, once, at the commit that added it; builtin:secrets fails on a secret in
// the working tree.
func TestAR_AC_01329_HistoryScanFindsRemovedSecretsAndTheGateScansTheTree(t *testing.T) {
	r, dir := verifyProject(t)
	testkit.Git(t, dir, "switch", "-q", "-c", "topic")
	token := "npm" + "_" + strings.Repeat("Ab3dEf7hIj", 4)[:36]
	testkit.WriteFile(t, dir, ".npmrc", "//registry.npmjs.org/:_authToken="+token+"\n")
	testkit.Git(t, dir, "add", ".npmrc")
	testkit.Git(t, dir, "commit", "-q", "--no-verify", "-m", "chore: registry")
	added := strings.TrimSpace(testkit.Git(t, dir, "rev-parse", "HEAD"))
	testkit.WriteFile(t, dir, ".npmrc", "//registry.npmjs.org/:_authToken=${NPM_TOKEN}\n")
	testkit.Git(t, dir, "commit", "-q", "--no-verify", "-am", "chore: read the token from the environment")
	testkit.WriteFile(t, dir, "copy.txt", "again "+token+"\n")
	testkit.Git(t, dir, "add", "copy.txt")
	testkit.Git(t, dir, "commit", "-q", "--no-verify", "-m", "chore: copy")
	testkit.Git(t, dir, "rm", "-q", "copy.txt")
	testkit.Git(t, dir, "commit", "-q", "--no-verify", "-m", "chore: drop the copy")

	if res := r.Run("secrets", "scan", "--project"); res.Code != 0 {
		t.Fatalf("the tree is clean now: %d %s", res.Code, res.Stdout)
	}
	res := r.Run("secrets", "scan", "--history", "--json")
	if res.Code == 0 {
		t.Fatalf("the history holds the token: %s", res.Stdout)
	}
	found := data(t, res)["findings"].([]any)
	if len(found) != 2 {
		t.Fatalf("one finding per file, got %v", found)
	}
	first := found[0].(map[string]any)
	if first["rule"] != "SEC-NPM-TOKEN" || first["path"] != ".npmrc" || first["commit"] != added {
		t.Fatalf("the finding names the commit that added it: %v", first)
	}
	if strings.Contains(res.Stdout+res.Stderr, token) {
		t.Fatal("the value itself is printed")
	}
	if res := r.Run("secrets", "scan", "--history", "--project"); res.Code == 0 {
		t.Fatal("--history with --project is refused")
	}

	setTop(t, dir, "gates", "gates:\n    - {id: secrets, run: \"builtin:secrets\"}")
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [secrets]")
	if g := gateResults(t, r.Must(t, "verify", "--json"))["secrets"]; g["result"] != "pass" {
		t.Fatalf("a clean tree: %v", g)
	}
	testkit.WriteFile(t, dir, "deploy/env.txt", "TOKEN="+token+"\n")
	g := gateResults(t, r.Run("verify", "--json"))["secrets"]
	if g["result"] != "fail" || !strings.Contains(g["summary"].(string), "deploy/env.txt:1: SEC-NPM-TOKEN") {
		t.Fatalf("a secret in the tree: %v", g)
	}
}
