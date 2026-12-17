package cli_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// gateResults maps each gate of a verify run to its result and summary.
func gateResults(t *testing.T, res testkit.Result) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, g := range data(t, res)["gates"].([]any) {
		m := g.(map[string]any)
		out[m["id"].(string)] = m
	}
	return out
}

// TestAR_AC_01323_RepositoryChecksRunAsGates: the four repository checks run as built-in gates, fail on what they find
// and pass once it is fixed; checks.ignore and checks.text.rules shape what they look at.
func TestAR_AC_01323_RepositoryChecksRunAsGates(t *testing.T) {
	r, dir := verifyProject(t)
	setTop(t, dir, "gates", `gates:
    - {id: files, run: "builtin:files"}
    - {id: conflicts, run: "builtin:conflicts"}
    - {id: portability, run: "builtin:portability"}
    - {id: text, run: "builtin:text"}`)
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [files, conflicts, portability, text]")
	if g := gateResults(t, r.Must(t, "verify", "--json")); g["files"]["result"] != "pass" || g["text"]["result"] != "pass" ||
		g["conflicts"]["result"] != "pass" || g["portability"]["result"] != "pass" {
		t.Fatalf("a clean project: %v", g)
	}
	testkit.WriteFile(t, dir, "config/.env", "TOKEN=x\n")
	testkit.WriteFile(t, dir, "src/merge.txt", "a\n<<<<<<< HEAD\nb\n=======\nc\n>>>>>>> topic\n")
	testkit.WriteFile(t, dir, "src/aux.txt", "device name\n")
	testkit.WriteFile(t, dir, "src/space.py", "x = 1 \n")
	testkit.WriteFile(t, dir, "vendor/lib/space.py", "x = 1 \n")
	res := r.Run("verify", "--json")
	g := gateResults(t, res)
	for id, want := range map[string]string{"files": "config/.env", "conflicts": "src/merge.txt:2", "portability": "src/aux.txt",
		"text": "src/space.py:1: trailing-space"} {
		if g[id]["result"] != "fail" || !strings.Contains(g[id]["summary"].(string), want) {
			t.Errorf("%s: %v", id, g[id])
		}
	}
	if res.Code != 1 || strings.Contains(g["text"]["summary"].(string), "vendor/") {
		t.Fatalf("exit %d, text %v", res.Code, g["text"])
	}
	setTop(t, dir, "checks", "checks:\n    files:\n        max_kb: 1024\n        forbidden: []\n    text:\n        rules: [bom]\n    ignore: [\"src/**\"]")
	if g := gateResults(t, r.Must(t, "verify", "--json")); g["files"]["result"] != "pass" || g["text"]["result"] != "pass" ||
		g["conflicts"]["result"] != "pass" || g["portability"]["result"] != "pass" {
		t.Fatalf("with the findings ignored: %v", g)
	}
	setTop(t, dir, "checks", "checks:\n    text:\n        rules: [tabs]")
	if res := r.Run("verify", "--json"); res.Code == 0 || !strings.Contains(res.Stderr+res.Stdout, "checks.text.rules") {
		t.Fatalf("an unknown rule: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
}

// TestAR_AC_01327_WorkflowGateChecksGitHubActions: builtin:workflows fails on an unpinned action and an injectable
// script and passes once they are fixed.
func TestAR_AC_01327_WorkflowGateChecksGitHubActions(t *testing.T) {
	r, dir := verifyProject(t)
	setTop(t, dir, "gates", "gates:\n    - {id: actions, run: \"builtin:workflows\"}")
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [actions]")
	testkit.WriteFile(t, dir, ".github/workflows/ci.yml", "on: issues\npermissions: {contents: read}\njobs:\n  a:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/setup-go@v5\n      - run: echo \"${{ github.event.issue.title }}\"\n")
	g := gateResults(t, r.Run("verify", "--json"))["actions"]
	if g["result"] != "fail" || !strings.Contains(g["summary"].(string), "2 new findings") {
		t.Fatalf("a risky workflow: %v", g)
	}
	testkit.WriteFile(t, dir, ".github/workflows/ci.yml", "on: issues\npermissions: {contents: read}\njobs:\n  a:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/setup-go@d35c59abb061a4a6fb18e82ac0862c26744d6ab5\n      - env: {TITLE: \"${{ github.event.issue.title }}\"}\n        run: echo \"$TITLE\"\n")
	if g := gateResults(t, r.Must(t, "verify", "--json"))["actions"]; g["result"] != "pass" {
		t.Fatalf("a safe workflow: %v", g)
	}
}

// TestAR_AC_01330_DocsGateChecksTheWorkOfTheBranch: builtin:docs fails when work on a branch changes coupled code
// without its documentation and passes once the documentation changes too.
func TestAR_AC_01330_DocsGateChecksTheWorkOfTheBranch(t *testing.T) {
	r, dir := verifyProject(t)
	setTop(t, dir, "gates", "gates:\n    - {id: docs, run: \"builtin:docs\"}")
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [docs]")
	setTop(t, dir, "docs", "docs:\n    globs: [\"docs/**\"]\n    required: [README.md]\n    coupling:\n        - {when: [\"src/api/**\"], need: [\"docs/api.md\"]}\n    not_needed_trailer: Docs-Not-Needed\n    changelog: {file: CHANGELOG.md, types: [feat]}\n    stale_days: 0\n    stale_key: last_reviewed")
	testkit.WriteFile(t, dir, "README.md", strings.Repeat("This project does useful things. ", 3)+"\n")
	if g := gateResults(t, r.Must(t, "verify", "--json"))["docs"]; g["result"] != "pass" {
		t.Fatalf("on the default branch: %v", g)
	}
	testkit.Git(t, dir, "switch", "-q", "-c", "topic")
	testkit.WriteFile(t, dir, "src/api/users.go", "package api\n")
	testkit.Git(t, dir, "add", "-A")
	testkit.Git(t, dir, "commit", "-q", "--no-verify", "-m", "feat(api): users")
	g := gateResults(t, r.Run("verify", "--json"))["docs"]
	if g["result"] != "fail" || !strings.Contains(g["summary"].(string), "2 new findings") {
		t.Fatalf("code without its documentation and changelog: %v", g)
	}
	testkit.WriteFile(t, dir, "docs/api.md", "# API\n")
	testkit.WriteFile(t, dir, "CHANGELOG.md", "# Changelog\n\n- Users\n")
	if g := gateResults(t, r.Must(t, "verify", "--json"))["docs"]; g["result"] != "pass" {
		t.Fatalf("with the documentation changed, not yet committed: %v", g)
	}
}
