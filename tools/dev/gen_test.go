package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `gen` publishes the JSON Schemas of the machine output (04 §5): the envelope, the help and the
// data of every command, beside the schema of the configuration; and the check names a file that
// is missing and one that is stale.
func TestGenPublishesTheSchemasOfTheMachineOutput(t *testing.T) {
	root := moduleRoot()
	files, err := genFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, file := range files {
		names[filepath.ToSlash(file.path)] = true
	}
	for _, name := range []string{"docs/config.schema.json", "docs/reference/schemas/envelope.json", "docs/reference/schemas/help.json", "docs/reference/schemas/version.json"} {
		if !names[name] {
			t.Errorf("gen writes %s, got %v", name, names)
		}
	}
	var envelope map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(files[1].data)))
	if err := decoder.Decode(&envelope); err != nil || envelope["type"] != "object" {
		t.Fatalf("the schema of the envelope is an object schema, got %v", err)
	}
	// In a root that holds what gen writes every file is current; one byte elsewhere, or a file
	// taken away, and the check names the file.
	temp := t.TempDir()
	for _, file := range files {
		path := filepath.Join(temp, file.path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, file.data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if ok, detail := filesCurrent(temp, files); !ok {
		t.Fatalf("a root with what gen writes is current, got %q", detail)
	}
	stale := filepath.Join(temp, files[1].path)
	if err := os.WriteFile(stale, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, detail := filesCurrent(temp, files); ok || !strings.Contains(detail, "stale") || !strings.Contains(detail, filepath.ToSlash(files[1].path)) {
		t.Fatalf("a changed file is stale and named, got %v %q", ok, detail)
	}
	if err := os.Remove(stale); err != nil {
		t.Fatal(err)
	}
	if ok, detail := filesCurrent(temp, files); ok || !strings.Contains(detail, "missing") || !strings.Contains(detail, filepath.ToSlash(files[1].path)) {
		t.Fatalf("a missing file is named, got %v %q", ok, detail)
	}
	if ok, detail := generatedCurrent(); !ok {
		t.Fatalf("the generated files of this repository are current (run go run ./tools/dev gen), got %q", detail)
	}
}

// The golden files hold what the engine generates (10 §2): only `gen --golden` writes them —
// `gen` alone leaves them alone, and the check never looks at them, because a stale golden file
// fails the test that compares against it. The first is the root file of a vault.
func TestGenGoldenWritesTheGoldenFilesAndGenAloneLeavesThem(t *testing.T) {
	golden, err := goldenFiles()
	if err != nil || len(golden) != 1 || filepath.ToSlash(golden[0].path) != "internal/vault/testdata/AGENTREADY.md" {
		t.Fatalf("the root file of a vault is the first golden file, got %v %v", golden, err)
	}
	generated, err := genFiles(moduleRoot())
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range generated {
		if file.path == golden[0].path {
			t.Fatalf("the check never looks at a golden file, and %s is among the generated ones", filepath.ToSlash(file.path))
		}
	}
	// In a folder of the test's own — no module there, so it is the root the tool works on.
	t.Chdir(t.TempDir())
	target := filepath.Join(".", golden[0].path)
	var log bytes.Buffer
	if code := dispatch([]string{"gen"}, &log); code != 0 {
		t.Fatalf("gen: %d\n%s", code, log.String())
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("gen alone writes no golden file, got %v", err)
	}
	if code := dispatch([]string{"gen", "--golden"}, &log); code != 0 {
		t.Fatalf("gen --golden: %d\n%s", code, log.String())
	}
	if written, err := os.ReadFile(target); err != nil || !bytes.Equal(written, golden[0].data) {
		t.Fatalf("gen --golden writes the generated root file, got %q %v", written, err)
	}
	if code := dispatch([]string{"gen", "--otherwise"}, &log); code != 2 {
		t.Fatalf("gen reads no flag but --golden, got %d", code)
	}
}
