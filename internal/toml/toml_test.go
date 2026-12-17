package toml

import (
	"strings"
	"testing"
)

// TestAR_AC_01347_TOMLReadsConfigurationFiles: tables, arrays of tables with sub-tables, dotted and quoted keys,
// every string form with escapes, numbers, booleans, dates, multi-line arrays with comments and inline tables read
// into plain values; a malformed document is an error that names its line.
func TestAR_AC_01347_TOMLReadsConfigurationFiles(t *testing.T) {
	doc := `#:schema ./schema.json
schema_version = 1
title = "a \"quoted\" \u00e9 line\n"
path = 'C:\tools\x'
big = 1_000
neg = -5
ratio = 0.5
on = true
when = 2026-12-16
"quoted key".inner = "x"
text = """
first \
  second"""
raw = '''
keep \n as is'''

[project]
name = "demo"   # trailing comment
stacks = [
  "go",   # a comment inside
  "node",
]

[[gates]]
id = "tests"
timeout = "10m"
[gates.with]
run = "go test ./..."
[gates.paths]
include = ["src/**"]

[[gates]]
id = "lint"
with = { run = "golangci-lint run", cwd = "." }

[workflow.commits]
types = ["feat", "fix"]
`
	m, err := Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if m["schema_version"] != int64(1) || m["title"] != "a \"quoted\" é line\n" || m["path"] != `C:\tools\x` || m["big"] != int64(1000) ||
		m["neg"] != int64(-5) || m["ratio"] != 0.5 || m["on"] != true || m["when"] != "2026-12-16" {
		t.Fatalf("scalars %v", m)
	}
	if m["text"] != "first second" || m["raw"] != `keep \n as is` {
		t.Fatalf("multi-line %q %q", m["text"], m["raw"])
	}
	if m["quoted key"].(map[string]any)["inner"] != "x" {
		t.Fatal("quoted dotted key")
	}
	if st := m["project"].(map[string]any)["stacks"].([]any); len(st) != 2 || st[1] != "node" {
		t.Fatalf("array %v", st)
	}
	gates := m["gates"].([]any)
	g0, g1 := gates[0].(map[string]any), gates[1].(map[string]any)
	if g0["with"].(map[string]any)["run"] != "go test ./..." || g0["paths"].(map[string]any)["include"].([]any)[0] != "src/**" ||
		g1["with"].(map[string]any)["run"] != "golangci-lint run" {
		t.Fatalf("gates %v", gates)
	}
	if m["workflow"].(map[string]any)["commits"].(map[string]any)["types"].([]any)[1] != "fix" {
		t.Fatal("nested table")
	}
	for _, bad := range []string{"a = \"open", "a = 1\na = 2", "[t\n", "a = [1, 2", "a = nope", "= 1", "a = 1 b = 2", "a = \"\\q\""} {
		if _, err := Parse([]byte(bad)); err == nil || !strings.HasPrefix(err.Error(), "line ") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
