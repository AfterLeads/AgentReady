package adapter_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/afterleads/agentready/assets"
	"github.com/afterleads/agentready/internal/adapter"
)

// TestAR_AC_10111_OpenCodePermissions: the OpenCode permission rules generated from the shipped policy match the
// golden file; every rule is a deny in OpenCode V2's action, resource, effect form.
func TestAR_AC_10111_OpenCodePermissions(t *testing.T) {
	rules := adapter.OpenCodePermissions(adapter.Input{Rules: defaultRules(t), VaultDir: ".agentready"})
	if len(rules) < 50 {
		t.Fatalf("only %d rules", len(rules))
	}
	var b strings.Builder
	for _, r := range rules {
		if r.Effect != "deny" || (r.Action != "shell" && r.Action != "read" && r.Action != "edit") || r.Resource == "" {
			t.Errorf("rule: %+v", r)
		}
		b.WriteString(r.Action + " " + r.Resource + " " + r.Effect + "\n")
	}
	golden(t, "opencode/permissions.txt", []byte(b.String()))
	s := b.String()
	for _, want := range []string{"shell git push * --force * deny", "read */.env deny", "edit .agentready/state/* deny", "edit */.agentready/config.yaml deny"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q", want)
		}
	}
}

// TestOpenCodeConfigShape: the config fragment holds the instruction entry and the permissions list only.
func TestOpenCodeConfigShape(t *testing.T) {
	s := string(adapter.OpenCodeConfig(adapter.Input{Rules: defaultRules(t), VaultDir: ".agentready"}))
	if !strings.HasPrefix(s, "{\n  \"instructions\": [\n    \".agentready/AGENTREADY.md\"\n  ],\n  \"permissions\": [\n") {
		t.Fatalf("fragment:\n%.300s", s)
	}
}

// TestOpenCodePluginsTakeNoDecisionFromASubagentPrompt: an agent writes the prompt of the subagent it starts, so in
// both plugins a child session's message never reaches the engine as the person's message (where "approve <ID>"
// would decide an approval through prompt-hook).
func TestOpenCodePluginsTakeNoDecisionFromASubagentPrompt(t *testing.T) {
	for _, v := range []string{"1", "2"} {
		b, err := adapter.OpenCodePluginFile(assets.Kit, v, "/bin/agentready", "/home/me/.agentready")
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		i := strings.LastIndex(s, `ask("user-prompt"`)
		if i < 0 {
			t.Fatalf("v%s: no user-prompt call", v)
		}
		before := s[max(0, i-400):i]
		if !strings.Contains(before, "const session = await rootOf(") || !strings.Contains(before, "if (session !== ") {
			t.Errorf("v%s: the prompt handler sends a subagent's prompt as the person's:\n%s", v, before)
		}
	}
}

// TestOpenCodeConfigForVersion1: OpenCode 1.x does not start with the permission list of 2.x, so it gets the same rules
// as patterns per tool. A user's single word for a tool stays as its first rule, and taking the adapter out leaves it.
func TestOpenCodeConfigForVersion1(t *testing.T) {
	in := adapter.Input{Kit: assets.Kit, Rules: defaultRules(t), VaultDir: ".agentready", OpenCodeMajor: "1"}
	frag := adapter.OpenCodeConfig(in)
	var c struct {
		Permission  map[string]map[string]string
		Permissions any
	}
	if err := json.Unmarshal(frag, &c); err != nil || c.Permissions != nil {
		t.Fatalf("%v\n%s", err, frag)
	}
	if c.Permission["bash"]["rm *"] != "deny" || c.Permission["edit"][".agentready/config.yaml"] != "deny" && c.Permission["edit"][".agentready/*"] != "deny" {
		t.Fatalf("rules are missing:\n%s", frag)
	}
	n := 0
	for _, r := range c.Permission {
		n += len(r)
	}
	if want := len(adapter.OpenCodePermissions(in)); n != want {
		t.Fatalf("%d of %d rules", n, want)
	}
	if adapter.OpenCodeConfigMajor(frag) != "1" || adapter.OpenCodeConfigMajor(adapter.OpenCodeConfig(adapter.Input{Rules: in.Rules, VaultDir: ".agentready"})) != "2" {
		t.Fatal("the version of a fragment")
	}

	user := []byte(`{"permission": {"bash": "ask", "webfetch": "deny"}}`)
	out, made, err := adapter.MergeJSON(user, nil, frag, nil)
	if err != nil {
		t.Fatal(err)
	}
	i, j := strings.Index(string(out), `"*": "ask"`), strings.Index(string(out), `"rm *": "deny"`)
	if i < 0 || j < i || !strings.Contains(string(out), `"webfetch": "deny"`) {
		t.Fatalf("the user's rule comes first:\n%s", out)
	}
	if !adapter.HasJSON(out, frag) {
		t.Fatal("the adapter's rules are not found again")
	}
	rest, empty, err := adapter.RemoveJSON(out, frag, made)
	if err != nil || empty || !sameJSON(t, rest, user) {
		t.Fatalf("%v %v\n%s", err, empty, rest)
	}
	// Everything allowed in one word for all tools.
	if out, _, err = adapter.MergeJSON([]byte(`{"permission": "allow"}`), nil, frag, nil); err != nil || !strings.Contains(string(out), `"*": "allow"`) || !strings.Contains(string(out), `"rm *": "deny"`) {
		t.Fatalf("%v\n%s", err, out)
	}
	// The change of version replaces the old form.
	v2 := adapter.OpenCodeConfig(adapter.Input{Rules: in.Rules, VaultDir: ".agentready"})
	first, made, _ := adapter.MergeJSON(nil, nil, v2, nil)
	second, _, err := adapter.MergeJSON(first, v2, frag, made)
	if err != nil || strings.Contains(string(second), `"permissions"`) || !strings.Contains(string(second), `"permission"`) {
		t.Fatalf("%v\n%s", err, second)
	}
}

func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y bytes.Buffer // compacting keeps the order of keys, which decides here
	if err := json.Compact(&x, a); err != nil {
		t.Fatalf("%v\n%s", err, a)
	}
	if err := json.Compact(&y, b); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	return x.String() == y.String()
}

// TestOpenCodeRulesStandLastAndGiveBackTheUsers: OpenCode follows the last rule that matches, so a rule of the adapter
// that the user's file holds too, with another answer or in front of a broader one, is written last; taking the adapter
// out, after an update too, gives back the user's file in its order.
func TestOpenCodeRulesStandLastAndGiveBackTheUsers(t *testing.T) {
	rules := defaultRules(t)
	for major, user := range map[string]string{
		"1": `{"permission": {"bash": {"rm *": "allow", "git push *": "deny", "ls *": "allow", "*": "allow"}, "edit": "ask", "read": {"*/.env": "allow", "*": "allow"}}}`,
		"2": `{"permissions": [{"action": "shell", "resource": "rm *", "effect": "deny"}, {"action": "shell", "resource": "*", "effect": "allow"}]}`,
	} {
		frag := adapter.OpenCodeConfig(adapter.Input{Rules: rules, VaultDir: ".agentready", OpenCodeMajor: major})
		out, made, err := adapter.MergeJSON([]byte(user), nil, frag, nil)
		if err != nil {
			t.Fatal(err)
		}
		s := string(out)
		last, all := `"rm *": "deny"`, `"*": "allow"`
		if major == "2" {
			last, all = `"resource": "rm *"`, `"resource": "*"`
		}
		if strings.LastIndex(s, last) < strings.Index(s, all) {
			t.Errorf("%s: a rule of the user's undoes ours:\n%s", major, s)
		}
		for range 2 { // an update writes the same again
			again, keys, err := adapter.MergeJSON(out, frag, frag, made)
			if err != nil || !bytes.Equal(again, out) {
				t.Fatalf("%s: an update changed the file: %v\n%s\n%s", major, err, out, again)
			}
			made = keys
		}
		if rest, _, err := adapter.RemoveJSON(out, frag, made); err != nil || !sameJSON(t, rest, []byte(user)) {
			t.Errorf("%s: %v: the user's file came back as\n%s", major, err, rest)
		}
	}
}

// TestOpenCodeWordsAreCarriedToTheSecondFile: when opencode.json is tracked by git, the rules go to a second file that
// OpenCode 1 reads over it. A single word there covers every pattern, and a list in the second file would replace it.
func TestOpenCodeWordsAreCarriedToTheSecondFile(t *testing.T) {
	frag := adapter.OpenCodeConfig(adapter.Input{Rules: defaultRules(t), VaultDir: ".agentready", OpenCodeMajor: "1"})
	for user, want := range map[string]string{
		`{"permission": {"bash": "ask", "webfetch": "deny"}}`: `"bash": {` + "\n" + `      "*": "ask"`,
		`{"permission": "ask"}`:                               `"permission": {` + "\n" + `    "*": "ask"`,
		`{"model": "x"}`:                                      `"bash": {` + "\n" + `      "`,
	} {
		if got := string(adapter.CarryOpenCodeWords([]byte(user), nil, frag)); !strings.Contains(got, want) || strings.Contains(got, "webfetch") {
			t.Errorf("%s:\n%s", user, got)
		}
	}
}

// TestOpenCodeAgentsForVersion1: a read-only agent file for OpenCode 1.x carries the same rules in that version's form,
// the broad denial first.
func TestOpenCodeAgentsForVersion1(t *testing.T) {
	k, err := adapter.Load(assets.Kit)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range k.Roles {
		one, _ := adapter.RenderRole(r, adapter.ToolOpenCode, adapter.RoleOptions{OpenCodeMajor: "1"})
		two, _ := adapter.RenderRole(r, adapter.ToolOpenCode, adapter.RoleOptions{})
		if !r.Limited() {
			if !bytes.Equal(one, two) {
				t.Errorf("%s differs", r.Name)
			}
			continue
		}
		s := string(one)
		if strings.Contains(s, "permissions:") || !strings.Contains(s, "permission:\n  edit:\n    \"*\": deny\n") || !strings.Contains(s, "\n  bash:\n    \"*\": deny\n    \"agentready context*\": allow\n") {
			t.Errorf("%s:\n%s", r.Name, s)
		}
		if n, m := strings.Count(s, ": allow\n"), strings.Count(string(two), "effect: allow\n"); n != m || n == 0 {
			t.Errorf("%s: %d of %d allowed", r.Name, n, m)
		}
	}
}

// TestOpenCodeWordsLeaveTheSecondFileAlone: what the user's own second file says for a tool is OpenCode's answer
// already, so no word is carried over it; and when a word in the tracked file changes, the adapter's file is no longer
// in order.
func TestOpenCodeWordsLeaveTheSecondFileAlone(t *testing.T) {
	frag := adapter.OpenCodeConfig(adapter.Input{Rules: defaultRules(t), VaultDir: ".agentready", OpenCodeMajor: "1"})
	tracked := []byte(`{"permission": {"bash": "allow", "edit": "ask"}}`)
	for _, second := range []string{`{"permission": {"bash": "ask"}}`, `{"permission": {"bash": {"*": "ask", "npm test *": "allow"}}}`, `{"permission": "deny"}`} {
		with := adapter.CarryOpenCodeWords(tracked, []byte(second), frag)
		out, made, err := adapter.MergeJSON([]byte(second), nil, with, nil)
		if err != nil || strings.Contains(string(out), `"*": "allow"`) {
			t.Errorf("%v: a word of the tracked file replaced one of the second file %s:\n%s", err, second, out)
		}
		if strings.Contains(second, "npm") && strings.Index(string(out), `"npm test *"`) < strings.Index(string(out), `"*"`) {
			t.Errorf("the user's rules changed their order:\n%s", out)
		}
		if adapter.OpenCodeWordsMoved(tracked, out, with, made) {
			t.Errorf("%s: nothing moved", second)
		}
		if rest, _, err := adapter.RemoveJSON(out, with, made); err != nil || !sameJSON(t, rest, []byte(second)) {
			t.Errorf("%v: the second file came back as\n%s", err, rest)
		}
	}
	with := adapter.CarryOpenCodeWords(tracked, nil, frag)
	out, made, _ := adapter.MergeJSON(nil, nil, with, nil)
	if adapter.OpenCodeWordsMoved(tracked, out, with, made) || !adapter.OpenCodeWordsMoved([]byte(`{"permission": {"bash": "deny", "edit": "ask"}}`), out, with, made) ||
		!adapter.OpenCodeWordsMoved([]byte(`{}`), out, with, made) {
		t.Error("a change of the tracked words is not seen, or one is that did not happen")
	}
	if again := adapter.CarryOpenCodeWords(tracked, nil, with); !sameJSON(t, again, with) {
		t.Errorf("carried twice:\n%s", again)
	}
}
