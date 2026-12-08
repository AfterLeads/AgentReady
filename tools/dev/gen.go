package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/AfterLeads/AgentReady/internal/cli"
	"github.com/AfterLeads/AgentReady/internal/config"
	"github.com/AfterLeads/AgentReady/internal/platform"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

// genFile is one generated file: where it lies under the repository root and what it must hold.
type genFile struct {
	path string
	data []byte
}

// genFiles renders every file `gen` writes: the JSON Schema of the configuration and the JSON
// Schemas of the machine output — the envelope, the help and the data of every command (04 §5),
// each under the name the envelope gives it.
func genFiles(root string) ([]genFile, error) {
	configData, err := genSchema()
	if err != nil {
		return nil, err
	}
	files := []genFile{{filepath.Join("docs", "config.schema.json"), configData}}
	schemas := cli.JSONSchemas()
	names := make([]string, 0, len(schemas))
	for name := range schemas {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		data, err := json.MarshalIndent(schemas[name], "", "  ")
		if err != nil {
			return nil, err
		}
		files = append(files, genFile{filepath.Join("docs", "reference", "schemas", name+".json"), append(data, '\n')})
	}
	return files, nil
}

// moduleRoot is the folder of the module: the nearest upward from the working directory that
// holds go.mod. A test or a tool run from any directory resolves the same files.
func moduleRoot() string {
	dir, _ := os.Getwd()
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "."
		}
		dir = parent
	}
}

// genSchema renders the published JSON Schema of the configuration.
func genSchema() ([]byte, error) {
	data, err := json.MarshalIndent(config.JSONSchema(), "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// goldenFiles are the golden files of the generated output (10 §2), by their path under the
// repository root: what the engine writes when it generates a file, kept under testdata for its
// tests to compare against. Only `gen --golden` writes them, and the check never looks at them: a
// golden file that is stale fails its test.
func goldenFiles() ([]genFile, error) {
	rootFile, err := vault.RootFile()
	if err != nil {
		return nil, err
	}
	return []genFile{{filepath.Join("internal", "vault", "testdata", "AGENTREADY.md"), rootFile}}, nil
}

// runGen implements `tools/dev gen`: regenerate every generated file, and with golden the golden
// files too. A file that already holds what it must is left as it is.
func runGen(log io.Writer, golden bool) int {
	root := moduleRoot()
	files, err := genFiles(root)
	if err != nil {
		fmt.Fprintf(log, "FAIL: gen: %v\n", err)
		return 1
	}
	if golden {
		more, err := goldenFiles()
		if err != nil {
			fmt.Fprintf(log, "FAIL: gen --golden: %v\n", err)
			return 1
		}
		files = append(files, more...)
	}
	for _, file := range files {
		target := filepath.Join(root, file.path)
		if existing, err := os.ReadFile(target); err == nil && bytes.Equal(existing, file.data) {
			fmt.Fprintf(log, "gen: %s is current\n", filepath.ToSlash(file.path))
			continue
		}
		if err := platform.MkdirAllUser(filepath.Dir(target)); err != nil {
			fmt.Fprintf(log, "FAIL: gen: %v\n", err)
			return 1
		}
		if err := platform.AtomicWritePoint("gen.file", target, file.data, 0o644); err != nil {
			fmt.Fprintf(log, "FAIL: gen: %v\n", err)
			return 1
		}
		fmt.Fprintf(log, "gen: wrote %s\n", filepath.ToSlash(file.path))
	}
	return 0
}

// generatedCurrent reports whether every generated file holds what it must.
func generatedCurrent() (bool, string) {
	root := moduleRoot()
	files, err := genFiles(root)
	if err != nil {
		return false, err.Error()
	}
	return filesCurrent(root, files)
}

// filesCurrent reports the first generated file that is missing or stale.
func filesCurrent(root string, files []genFile) (bool, string) {
	for _, file := range files {
		name := filepath.ToSlash(file.path)
		existing, err := os.ReadFile(filepath.Join(root, file.path))
		if os.IsNotExist(err) {
			return false, fmt.Sprintf("%s is missing (run go run ./tools/dev gen)", name)
		}
		if err != nil {
			return false, err.Error()
		}
		if !bytes.Equal(existing, file.data) {
			return false, fmt.Sprintf("%s is stale (run go run ./tools/dev gen)", name)
		}
	}
	return true, ""
}
