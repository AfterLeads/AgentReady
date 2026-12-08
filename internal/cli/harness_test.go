package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// harness runs command lines of the engine in memory and keeps what it wrote.
type harness struct {
	stdout, stderr bytes.Buffer
	opt            Options
}

func newHarness() *harness {
	h := &harness{}
	h.opt = Options{Stdout: &h.stdout, Stderr: &h.stderr, Version: "0.0.0"}
	return h
}

// run serves one command line of the engine's own tree and returns its exit code with what it
// wrote to the standard output and to the error stream.
func (h *harness) run(args ...string) (int, string, string) {
	return h.runTree(tree, args...)
}

// runTree is run over a tree of the test's own; none given, over the tree of the engine.
func (h *harness) runTree(commands []*Command, args ...string) (int, string, string) {
	if commands == nil {
		commands = tree
	}
	code := dispatch(commands, args, h.opt)
	return code, h.stdout.String(), h.stderr.String()
}

// project is what a prepared folder offers the success lines of the commands: the vault they work
// on and a session that is live in it.
type project struct {
	vault   string
	session string
}

// prepareProject makes the folder every success line runs in. It grows with the commands of the
// engine: the first command line that needs a vault, a session or a plan prepares it here.
var prepareProject = func(t *testing.T, dir string) project { return project{} }

// successLines is, for every command of the tree, a command line that does its work inside a
// prepared folder. The table test of the global flags (AR-AC-12012) holds every command to having
// one, so a command cannot be added to the engine without it.
var successLines = map[string][]string{}

// jsonCase is one command line of a command and whether it does its work.
type jsonCase struct {
	args []string
	ok   bool
}

// jsonCases is, for every command of the tree, a command line that does its work and one that is
// refused: the machine output of both must validate against the published schemas (AR-AC-12021).
var jsonCases = map[string][]jsonCase{}

// inProject prepares a folder, works in it, and returns what the success line of a command
// produced there.
func inProject(t *testing.T, args ...string) (int, string, string, project) {
	t.Helper()
	dir := t.TempDir()
	p := prepareProject(t, dir)
	t.Chdir(dir)
	code, out, err := newHarness().run(args...)
	return code, out, err, p
}

// decodeJSON reads what a command wrote with --json: one JSON document, its numbers as written.
func decodeJSON(t *testing.T, out string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(out))
	decoder.UseNumber()
	var value map[string]any
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("the machine output is not one JSON object: %v\n%s", err, out)
	}
	var rest any
	if err := decoder.Decode(&rest); err == nil {
		t.Fatalf("the machine output is more than one document:\n%s", out)
	}
	return value
}

// testRoot is the folder of the module, read before any test changes its directory.
var testRoot = func() string {
	root, err := repoRoot()
	if err != nil {
		panic(err)
	}
	return root
}()

// readSchema reads a published schema.
func readSchema(t *testing.T, name string) map[string]any {
	t.Helper()
	root := testRoot
	raw, err := os.ReadFile(filepath.Join(root, "docs", "reference", "schemas", name+".json"))
	if err != nil {
		t.Fatalf("the schema %s is not published (run go run ./tools/dev gen): %v", name, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value map[string]any
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("the schema %s is not one JSON object: %v", name, err)
	}
	return value
}

// schemaProblems reports how value does not satisfy schema: the part of JSON Schema the engine's
// generator writes — type, properties, required, additionalProperties, items, enum and const. A
// validator of the whole standard is not a dependency of this repository; this one reads exactly
// what the generator can produce, and a keyword it does not know makes itself heard as a problem.
func schemaProblems(schema, value any, path string) []string {
	switch s := schema.(type) {
	case bool:
		if !s {
			return []string{path + ": nothing is allowed here"}
		}
		return nil
	case map[string]any:
		return objectSchemaProblems(s, value, path)
	}
	return []string{path + ": the schema is of no form this check reads"}
}

func objectSchemaProblems(s map[string]any, value any, path string) []string {
	var problems []string
	for keyword := range s {
		switch keyword {
		case "type", "properties", "required", "additionalProperties", "items", "enum", "const", "$schema", "description":
		default:
			problems = append(problems, path+": the schema uses "+keyword+", which this check does not read")
		}
	}
	var types []string
	switch t := s["type"].(type) {
	case string:
		types = []string{t}
	case []any:
		for _, name := range t {
			types = append(types, name.(string))
		}
	}
	if len(types) > 0 && !oneOfTypes(types, value) {
		problems = append(problems, path+": is a "+kindOf(value)+", not "+strings.Join(types, " or "))
	}
	if list, ok := s["enum"].([]any); ok && !member(list, value) {
		problems = append(problems, path+": is not one of the listed values")
	}
	if want, ok := s["const"]; ok && want != value {
		problems = append(problems, path+": is not the one value it must have")
	}
	if object, ok := value.(map[string]any); ok {
		properties, _ := s["properties"].(map[string]any)
		for name, sub := range properties {
			if field, has := object[name]; has {
				problems = append(problems, schemaProblems(sub, field, path+"."+name)...)
			}
		}
		if required, ok := s["required"].([]any); ok {
			for _, name := range required {
				if _, has := object[name.(string)]; !has {
					problems = append(problems, path+": "+name.(string)+" is required")
				}
			}
		}
		switch additional := s["additionalProperties"].(type) {
		case bool:
			if !additional {
				for name := range object {
					if _, known := properties[name]; !known {
						problems = append(problems, path+": "+name+" is not a field of the schema")
					}
				}
			}
		case map[string]any:
			for name, field := range object {
				if _, known := properties[name]; !known {
					problems = append(problems, schemaProblems(additional, field, path+"."+name)...)
				}
			}
		}
	}
	if array, ok := value.([]any); ok {
		if items, has := s["items"]; has {
			for i, item := range array {
				problems = append(problems, schemaProblems(items, item, path+"["+strconv.Itoa(i)+"]")...)
			}
		}
	}
	return problems
}

func oneOfTypes(types []string, value any) bool {
	for _, t := range types {
		switch t {
		case "object":
			if _, ok := value.(map[string]any); ok {
				return true
			}
		case "array":
			if _, ok := value.([]any); ok {
				return true
			}
		case "string":
			if _, ok := value.(string); ok {
				return true
			}
		case "boolean":
			if _, ok := value.(bool); ok {
				return true
			}
		case "null":
			if value == nil {
				return true
			}
		case "integer", "number":
			if n, ok := value.(json.Number); ok {
				if t == "number" {
					return true
				}
				if _, err := n.Int64(); err == nil {
					return true
				}
			}
		}
	}
	return false
}

func kindOf(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case bool:
		return "boolean"
	case json.Number:
		return "number"
	}
	return "something else"
}

func member(list []any, value any) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// threeLines returns the What, the Why and the Do of a refusal written for a person, each with
// its text; anything else on the error stream is a problem. Colour is taken out before the lines
// are read.
func threeLines(t *testing.T, stderr string) (what, why, do string) {
	t.Helper()
	plain := strings.NewReplacer("\x1b[31m", "", "\x1b[32m", "", "\x1b[0m", "").Replace(stderr)
	lines := strings.Split(strings.TrimSuffix(plain, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("a refusal is three lines, got %d:\n%s", len(lines), stderr)
	}
	for i, label := range []string{"What: ", "Why: ", "Do: "} {
		if !strings.HasPrefix(lines[i], label) {
			t.Fatalf("line %d of a refusal starts with %q, got %q", i+1, label, lines[i])
		}
	}
	return lines[0][len("What: "):], lines[1][len("Why: "):], lines[2][len("Do: "):]
}
