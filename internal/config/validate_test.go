package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestValidateAcceptsTheDefaults(t *testing.T) {
	if problems := Validate(Defaults()); len(problems) != 0 {
		t.Fatalf("the defaults must validate, got %v", problems)
	}
}

func TestValidateNamesTheKeyOfEveryViolation(t *testing.T) {
	c := Defaults()
	c.Profile = "bogus"
	c.Git.BranchPattern = "["
	c.Git.Merge.Mode = "rebase"
	c.Limits.LockWaitSeconds = -1
	c.Approval.Channels = []string{"tty", "carrier-pigeon"}
	c.Gates = []GateConfig{{ID: "a", Parser: "none", TimeoutSeconds: 1}, {ID: "a", Parser: "x", TimeoutSeconds: 0}}
	problems := Validate(c)
	joined := strings.Join(problems, "\n")
	for _, want := range []string{"profile:", "git.branch_pattern", "git.merge.mode:", "limits.lock_wait_seconds:",
		"approval.channels:", `gates: the id "a"`, "gates[a].parser:", "gates[a].timeout_seconds:"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("violations lack %q:\n%s", want, joined)
		}
	}
}

// The golden text of `config explain` for the default configuration. A wording change is a
// deliberate, reviewed change: update this constant together with the explanation.
const goldenExplain = `AgentReady configuration — profile "guarded".
Protected branches: auto ("auto" means the default branch, resolved at init).
Branches must match "^(feat|fix|chore|refactor|docs|test|perf|build|ci|release)/[a-z0-9][a-z0-9._-]*$". Commits are conventional with a header of at most 72 characters and the trailer "Refs".
Commits carry no sign-off requirement.
Push mode "auto" to remote "origin". Merges: mode "local", keep after the merge; phases are tagged "phase-{nn}-done".
Approval is requested per feature through tty, expires after 72 hours, and requires the human test.
Reviews use the lenses spec, tests, quality, regression, git, docs; model diversity is "warn".
Limits: 3 task attempts, 3 review rounds, a lock wait of 30 seconds, leases 30 minutes.
Budgets: mode "warn" at 120 minutes, 200 commands, 40 changed files, 1500 changed lines.
Scope enforcement "warn"; the guard answers unknown commands with "allow" and the network with "ask".
Memory budgets: 150 lines per file, 600 characters per entry, 80 index lines, 400 context lines.
Dependencies outside the pre-approved list need an approved request; allowed licences: MIT, Apache-2.0, BSD-2-Clause, BSD-3-Clause, ISC, 0BSD, MPL-2.0.
`

func TestExplainMatchesTheGoldenText(t *testing.T) {
	if got := Explain(Defaults()); got != goldenExplain {
		t.Fatalf("explain drifted from the golden text:\n--- got ---\n%s--- want ---\n%s", got, goldenExplain)
	}
}

func TestGetRoundTripsThroughYAML(t *testing.T) {
	text, err := Get(Defaults())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, "# The effective configuration") {
		t.Fatalf("the header comment is missing:\n%s", text)
	}
	// The rendered configuration must pass the strict decoder and be semantically equal to the
	// defaults. Nil versus empty collections are normalised: the YAML form renders empty collections
	// as empty and the decoder preserves the defaults for omitted keys.
	cfg, err := Decode([]byte(text))
	if err != nil {
		t.Fatalf("the rendered configuration must pass the strict decoder: %v", err)
	}
	if path := firstDiff(reflect.ValueOf(cfg), reflect.ValueOf(Defaults()), ""); path != "" {
		t.Fatalf("the round trip must be faithful to the defaults; first difference at %s", path)
	}
}

// firstDiff returns the field path of the first semantic difference (nil versus empty collections
// are equal), or "" when the values are equal.
func firstDiff(a, b reflect.Value, path string) string {
	if !a.IsValid() || !b.IsValid() {
		if a.IsValid() != b.IsValid() {
			return path + " (validity)"
		}
		return ""
	}
	switch a.Kind() {
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			f := a.Type().Field(i)
			if p := firstDiff(a.Field(i), b.Field(i), path+"."+f.Name); p != "" {
				return p
			}
		}
		return ""
	case reflect.Slice:
		if a.Len() != b.Len() {
			return path + fmt.Sprintf(" (len %d vs %d)", a.Len(), b.Len())
		}
		for i := 0; i < a.Len(); i++ {
			if p := firstDiff(a.Index(i), b.Index(i), fmt.Sprintf("%s[%d]", path, i)); p != "" {
				return p
			}
		}
		return ""
	case reflect.Map:
		if a.Len() != b.Len() {
			return path + fmt.Sprintf(" (len %d vs %d)", a.Len(), b.Len())
		}
		for _, key := range a.MapKeys() {
			if p := firstDiff(a.MapIndex(key), b.MapIndex(key), path+"."+fmt.Sprint(key.Interface())); p != "" {
				return p
			}
		}
		return ""
	}
	if reflect.DeepEqual(a.Interface(), b.Interface()) {
		return ""
	}
	return path + fmt.Sprintf(" (%v vs %v)", a.Interface(), b.Interface())
}

func TestJSONSchemaIsWellFormedAndComplete(t *testing.T) {
	schema := JSONSchema()
	if schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Fatalf("the root must be a closed object: %v", schema["type"])
	}
	props := schema["properties"].(map[string]any)
	for _, want := range []string{"schema_version", "project", "profile", "git", "worktrees", "gates",
		"gate_profiles", "tests", "docs", "dod", "env", "limits", "budgets", "approval", "review",
		"planning", "scope", "deps", "guard", "memory", "privacy", "adapters", "triggers"} {
		if _, ok := props[want]; !ok {
			t.Fatalf("the schema lacks %q", want)
		}
	}
	gates := props["gates"].(map[string]any)
	if gates["type"] != "array" {
		t.Fatalf("gates must be an array: %v", gates)
	}
	items := gates["items"].(map[string]any)
	gprops := items["properties"].(map[string]any)
	if gprops["env"].(map[string]any)["type"] != "object" {
		t.Fatal("a gate's env must be a mapping")
	}
	if _, err := json.Marshal(schema); err != nil {
		t.Fatalf("the schema must be JSON-marshalable: %v", err)
	}
}
