package adapter

import (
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
