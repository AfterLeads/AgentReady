package cli_test

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// pageData reads the data block of the progress page.
func pageData(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)<script type="application/json" id="data">(.*?)</script>`).FindSubmatch(b)
	if m == nil {
		t.Fatal("no data block")
	}
	var d map[string]any
	if err := json.Unmarshal(m[1], &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// TestAR_AC_01361_TheLocalPageShowsGatesBranchesAndRules: the progress page, written to a file and opened without a
// server, lists every configured gate with its latest result, the branches in flight with the files another branch
// also changes, and the rules in effect.
func TestAR_AC_01361_TheLocalPageShowsGatesBranchesAndRules(t *testing.T) {
	p := newParallelProject(t)
	wt1, wt2 := p.worktreeOf(t, p.feat), p.worktreeOf(t, p.feat2)
	testkit.WriteFile(t, wt1, "notes.md", "# Notes\n\none\n")
	commit(t, wt1, "one", "")
	testkit.WriteFile(t, wt2, "notes.md", "# Notes\n\none\n")
	commit(t, wt2, "two", "")
	p.r.Run("verify", "--gate", "unit")
	path, _ := data(t, p.r.Must(t, "report", "view", "--json"))["path"].(string)
	d := pageData(t, path)

	gates, _ := d["gates"].([]any)
	if len(gates) != 1 || gates[0].(map[string]any)["id"] != "unit" || gates[0].(map[string]any)["result"] == "" {
		t.Fatalf("gates: %v", d["gates"])
	}
	branches, _ := d["branches"].([]any)
	if len(branches) != 2 {
		t.Fatalf("branches: %v", d["branches"])
	}
	for _, b := range branches {
		o, _ := b.(map[string]any)["overlaps"].([]any)
		if len(o) != 1 || !strings.Contains(strings.Join(toStrings(o[0].(map[string]any)["files"]), ","), "notes.md") {
			t.Fatalf("overlaps of %v", b)
		}
	}
	rules := map[string]string{}
	for _, r := range d["rules"].([]any) {
		m := r.(map[string]any)
		rules[m["key"].(string)] = m["value"].(string)
	}
	if rules["git.merge.mode"] != "local" || rules["evidence.trace_notes"] != "on" || rules["git.protected_branches"] == "" {
		t.Fatalf("rules: %v", rules)
	}
	page, _ := os.ReadFile(path)
	for _, want := range []string{`id="gates"`, `id="branches"`, `id="rules"`, "القواعد السارية", "Rules in effect"} {
		if !strings.Contains(string(page), want) {
			t.Fatalf("the page lacks %s", want)
		}
	}
}
