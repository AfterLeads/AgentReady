package adapter

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

const userSettings = `{
  "model": "opus",
  "permissions": {
    "allow": ["Bash(make test)"],
    "deny": ["Read(./secrets/**)"]
  },
  "hooks": {
    "PreToolUse": [
      {"matcher": "Edit", "hooks": [{"type": "command", "command": "./lint.sh"}]}
    ]
  }
}`

const fragV1 = `{"env":{"AGENTREADY_AGENT":"claude-code"},"permissions":{"deny":["Bash(git push *)"]},` +
	`"hooks":{"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"ar hook"}]}]}}`

const fragV2 = `{"env":{"AGENTREADY_AGENT":"claude-code"},"permissions":{"deny":["Bash(git reset *)"]},` +
	`"hooks":{"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"ar hook v2"}]}]}}`

// TestMergeJSONKeepsTheUsersSettings: a merge adds the fragment, keeps every key of the user's in its order, and a
// removal gives back the same content.
func TestMergeJSONKeepsTheUsersSettings(t *testing.T) {
	out, made, err := MergeJSON([]byte(userSettings), nil, []byte(fragV1), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{`"model": "opus"`, `"Bash(make test)"`, `"Read(./secrets/**)"`, `"./lint.sh"`,
		`"Bash(git push *)"`, `"ar hook"`, `"AGENTREADY_AGENT": "claude-code"`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in\n%s", want, s)
		}
	}
	if strings.Index(s, `"model"`) > strings.Index(s, `"permissions"`) || strings.Index(s, `"permissions"`) > strings.Index(s, `"env"`) {
		t.Errorf("key order changed:\n%s", s)
	}
	if len(made) != 1 || made[0] != "/env" {
		t.Errorf("created keys: %v", made)
	}
	if !HasJSON(out, []byte(fragV1)) || HasJSON([]byte(userSettings), []byte(fragV1)) {
		t.Error("HasJSON")
	}
	// an update replaces the old fragment's entries and keeps the user's
	out2, made2, err := MergeJSON(out, []byte(fragV1), []byte(fragV2), made)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(out2); strings.Contains(s, "git push") || strings.Contains(s, `"ar hook"`) || !strings.Contains(s, "git reset") ||
		!strings.Contains(s, "./lint.sh") || !strings.Contains(s, "Read(./secrets/**)") {
		t.Errorf("update:\n%s", s)
	}
	back, empty, err := RemoveJSON(out2, []byte(fragV2), made2)
	if err != nil || empty {
		t.Fatal(err, empty)
	}
	want, _ := parseJSON([]byte(userSettings))
	got, _ := parseJSON(back)
	if !equal(want, got) {
		t.Errorf("removal did not give back the user's settings:\n%s", back)
	}
}

// TestMergeJSONIntoNothing: a file the adapter created holds only the fragment and is empty after removal.
func TestMergeJSONIntoNothing(t *testing.T) {
	out, made, err := MergeJSON(nil, nil, []byte(fragV1), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(out), "{\n  \"env\"") || !strings.HasSuffix(string(out), "}\n") {
		t.Errorf("format:\n%s", out)
	}
	if len(made) != 3 {
		t.Errorf("created: %v", made)
	}
	back, empty, err := RemoveJSON(out, []byte(fragV1), made)
	if err != nil || !empty {
		t.Fatalf("not empty: %s %v", back, err)
	}
}

// TestMergeJSONRefusesBrokenFiles: a settings file that is not JSON, or not an object, is refused and never
// overwritten.
func TestMergeJSONRefusesBrokenFiles(t *testing.T) {
	for _, bad := range []string{`{"a": `, `[1, 2]`, `{"a": 1} trailing`, `// comment`} {
		if _, _, err := MergeJSON([]byte(bad), nil, []byte(fragV1), nil); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// TestRemoveJSONKeepsTheUsersEqualScalar: a value the user already had, equal to the fragment's (Cursor's
// "version": 1), stays when the adapter is removed; one the adapter added goes.
func TestRemoveJSONKeepsTheUsersEqualScalar(t *testing.T) {
	user := `{"version": 1, "hooks": {"stop": [{"command": "./audit.sh"}]}}`
	frag := `{"version": 1, "hooks": {"stop": [{"command": "ar hook"}], "sessionStart": [{"command": "ar hook"}]}}`
	out, made, err := MergeJSON([]byte(user), nil, []byte(frag), nil)
	if err != nil {
		t.Fatal(err)
	}
	back, empty, err := RemoveJSON(out, []byte(frag), made)
	if err != nil || empty {
		t.Fatal(err, empty)
	}
	want, _ := parseJSON([]byte(user))
	got, _ := parseJSON(back)
	if !equal(want, got) {
		t.Errorf("removal changed the user's file:\n%s", back)
	}
	alone, _, _ := MergeJSON(nil, nil, []byte(frag), nil)
	if _, empty, _ := RemoveJSON(alone, []byte(frag), []string{"/version", "/hooks"}); !empty {
		t.Error("a file the adapter made should be empty after removal")
	}
}

// TestRemoveJSONGivesTheFileBack: whatever the user's file holds, taking the adapter out gives it back in its order, also
// after updates, a change of OpenCode's version and values that stood where the adapter's belong.
func TestRemoveJSONGivesTheFileBack(t *testing.T) {
	one := []byte(`{"instructions": ["a.md"], "permission": {"bash": {"rm *": "deny", "a/b *": "deny"}, "edit": {"x/*": "deny"}}}`)
	two := []byte(`{"instructions": ["a.md"], "permissions": [{"action": "shell", "resource": "rm *", "effect": "deny"}, {"action": "edit", "resource": "x/*", "effect": "deny"}]}`)
	three := []byte(`{"instructions": ["a.md", "b.md"], "permission": {"bash": {"rm *": "deny"}, "read": {".env": "deny"}}}`)
	frags := [][]byte{one, two, three}
	fixed := []string{
		`{"permission": "ask"}`, `{"permission": {"bash": "ask"}}`, `{"instructions": "A.md", "model": "x"}`, `{"instructions": {"a": 1}}`,
		`{"permissions": [{"action": "shell", "resource": "rm *", "effect": "deny"}, {"action": "shell", "resource": "*", "effect": "allow"}, {"action": "shell", "resource": "rm *", "effect": "deny"}]}`,
		`{"note": "a && b < c", "n": 12345678901234567890, "permission": {}}`,
	}
	r := rand.New(rand.NewSource(7))
	pick := func(from ...string) string { return from[r.Intn(len(from))] }
	patterns := func() string {
		var out []string
		for _, p := range r.Perm(5)[:r.Intn(6)] {
			out = append(out, fmt.Sprintf("%q: %q", []string{"*", "rm *", "a/b *", "x/*", "ls *"}[p], pick("allow", "ask", "deny")))
		}
		return "{" + strings.Join(out, ", ") + "}"
	}
	users := fixed
	for range 3000 {
		var parts []string
		for _, k := range r.Perm(4)[:r.Intn(5)] {
			switch k {
			case 0:
				parts = append(parts, `"model": "m"`)
			case 1:
				parts = append(parts, `"instructions": `+pick(`["a.md"]`, `["b.md", "a.md"]`, `[]`, `"c.md"`))
			case 2:
				var tools []string
				for _, x := range r.Perm(3)[:r.Intn(4)] {
					tools = append(tools, fmt.Sprintf("%q: %s", []string{"bash", "edit", "webfetch"}[x], pick(`"ask"`, patterns(), patterns())))
				}
				parts = append(parts, `"permission": `+pick(`"allow"`, "{"+strings.Join(tools, ", ")+"}", "{"+strings.Join(tools, ", ")+"}"))
			case 3:
				var rules []string
				for range r.Intn(5) {
					rules = append(rules, fmt.Sprintf(`{"action": "shell", "resource": %q, "effect": %q}`, pick("rm *", "*", "x/*"), pick("allow", "deny")))
				}
				parts = append(parts, `"permissions": [`+strings.Join(rules, ", ")+"]")
			}
		}
		users = append(users, "{"+strings.Join(parts, ", ")+"}")
	}
	for _, user := range users {
		cur, made := []byte(user), []string(nil)
		var old []byte
		var err error
		steps := ""
		for range 1 + r.Intn(4) {
			next := frags[r.Intn(len(frags))]
			if cur, made, err = MergeJSON(cur, old, next, made); err != nil {
				t.Fatal(err)
			}
			if !HasJSON(cur, next) {
				t.Fatalf("%s: the adapter's part is not there:\n%s", user, cur)
			}
			steps += fmt.Sprintf("%s\n", cur)
			old = next
		}
		back, _, err := RemoveJSON(cur, old, made)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := parseJSON([]byte(user))
		if string(want.bytes()) != string(back) {
			t.Fatalf("the user's file\n%s\ncame back as\n%s\nsteps:\n%s\n%q", want.bytes(), back, steps, made)
		}
	}
}

// TestRemoveJSONAfterTheUsersOwnChanges: what the user wrote since the install stays as they wrote it, and nothing is
// put back into a place that is gone.
func TestRemoveJSONAfterTheUsersOwnChanges(t *testing.T) {
	frag := []byte(`{"permission": {"bash": {"rm *": "deny", "ls": "deny"}}}`)
	_, made, err := MergeJSON([]byte(`{"permission": {"bash": {"*": "ask", "rm *": "allow"}}}`), nil, frag, nil)
	if err != nil {
		t.Fatal(err)
	}
	for since, want := range map[string]string{
		`{"permission": {"bash": "deny"}}`:                        `{"permission": {"bash": "deny"}}`,
		`{"model": "x"}`:                                          `{"model": "x"}`,
		`{"permission": {"bash": {"rm *": "ask", "ls": "deny"}}}`: `{"permission": {"bash": {"rm *": "ask"}}}`,
	} {
		back, _, err := RemoveJSON([]byte(since), frag, made)
		w, _ := parseJSON([]byte(want))
		if err != nil || string(back) != string(w.bytes()) {
			t.Errorf("%s: %v\n%s", since, err, back)
		}
	}
}
