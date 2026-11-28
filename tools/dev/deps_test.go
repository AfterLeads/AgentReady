package main

import (
	"os"
	"strings"
	"testing"
)

// AR-AC-00121: the development check fails when a dependency outside the pre-approved list or with a
// disallowed licence is present.
func TestAR_AC_00121_DependencyCheckFailsOnUnlistedOrDisallowedLicence(t *testing.T) {
	if err := checkDeps([]moduleDep{
		{"go.yaml.in/yaml/v4", "v4.1.0", ""},
		{"golang.org/x/term", "v0.1.0", "BSD-3-Clause"},
	}); err != nil {
		t.Fatalf("pre-approved dependencies must pass, with or without an explicit licence: %v", err)
	}
	if err := checkDeps([]moduleDep{{"example.com/not-approved", "v1.0.0", ""}}); err == nil ||
		!strings.Contains(err.Error(), "example.com/not-approved") {
		t.Fatalf("dependency outside the allowlist must fail naming it, got %v", err)
	}
	if err := checkDeps([]moduleDep{{"golang.org/x/term", "v0.1.0", "GPL-3.0"}}); err == nil ||
		!strings.Contains(err.Error(), "GPL-3.0") {
		t.Fatalf("disallowed licence must fail naming it, got %v", err)
	}
	if err := checkDeps([]moduleDep{{"golang.org/x/term", "v0.1.0", "MIT"}}); err == nil ||
		!strings.Contains(err.Error(), "does not match its recorded licence") {
		t.Fatalf("a licence that contradicts the recorded one must fail, got %v", err)
	}
}

func TestRequiredModulesParsesGoMod(t *testing.T) {
	gomod := strings.Join([]string{
		"module github.com/AfterLeads/AgentReady",
		"",
		"go 1.27",
		"",
		"require golang.org/x/term v0.30.0",
		"",
		"require (",
		"\tgithub.com/bmatcuk/doublestar/v4 v4.9.0",
		"\t// indirect comment line",
		"\tgithub.com/google/go-cmp v0.7.0",
		")",
	}, "\n")
	path := t.TempDir() + "/go.mod"
	if err := os.WriteFile(path, []byte(gomod), 0o644); err != nil {
		t.Fatal(err)
	}
	deps, err := requiredModules(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(deps) != 3 {
		t.Fatalf("expected 3 required modules, got %d: %v", len(deps), deps)
	}
	if deps[0].Path != "golang.org/x/term" || deps[1].Path != "github.com/bmatcuk/doublestar/v4" ||
		deps[2].Path != "github.com/google/go-cmp" {
		t.Fatalf("unexpected parse result: %v", deps)
	}
}
