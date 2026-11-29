package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/AfterLeads/AgentReady/internal/config"
	"github.com/AfterLeads/AgentReady/internal/platform"
)

// genTarget is the file `gen` (re)generates; check verifies it is current. It resolves against the
// repository root so a test or tool run from any directory hits the same file.
func genTarget() string {
	dir, _ := os.Getwd()
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.Join(dir, "docs", "config.schema.json")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Join("docs", "config.schema.json")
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

// runGen implements `tools/dev gen`: regenerate everything generated (the configuration JSON Schema
// today; docs/reference arrives with the reference feature).
func runGen(log io.Writer) int {
	data, err := genSchema()
	if err != nil {
		fmt.Fprintf(log, "FAIL: gen: %v\n", err)
		return 1
	}
	target := genTarget()
	if err := platform.MkdirAllUser(filepath.Dir(target)); err != nil {
		fmt.Fprintf(log, "FAIL: gen: %v\n", err)
		return 1
	}
	if existing, err := os.ReadFile(target); err == nil && bytes.Equal(existing, data) {
		fmt.Fprintf(log, "gen: %s is current\n", target)
		return 0
	}
	if err := platform.AtomicWritePoint("gen.schema", target, data, 0o644); err != nil {
		fmt.Fprintf(log, "FAIL: gen: %v\n", err)
		return 1
	}
	fmt.Fprintf(log, "gen: wrote %s\n", target)
	return 0
}

// generatedCurrent reports whether the generated files match a fresh generation.
func generatedCurrent() (bool, string) {
	data, err := genSchema()
	if err != nil {
		return false, err.Error()
	}
	existing, err := os.ReadFile(genTarget())
	if err != nil {
		return false, fmt.Sprintf("%s is missing (run go run ./tools/dev gen)", genTarget())
	}
	if !bytes.Equal(existing, data) {
		return false, fmt.Sprintf("%s is stale (run go run ./tools/dev gen)", genTarget())
	}
	return true, ""
}
