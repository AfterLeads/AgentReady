package main

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

// preApproved is the pre-approved dependency list (blueprint/12-AGENT-WORKFLOW.md §8, AR-NFR-0012).
// Each entry records the licences that module ships, restricted to the allowed licence set below.
// Anything outside this list needs an ADR and the owner's approval (GR-05).
var preApproved = map[string][]string{
	"go.yaml.in/yaml/v4":               {"MIT", "Apache-2.0"},
	"go.yaml.in/yaml/v3":               {"MIT"},
	"golang.org/x/term":                {"BSD-3-Clause"},
	"golang.org/x/sys":                 {"BSD-3-Clause"},
	"github.com/bmatcuk/doublestar/v4": {"MIT"},
	"github.com/google/go-cmp":         {"Apache-2.0"},
}

// allowedLicences is the licence allowlist of 12 §8. Anything else stops the build.
var allowedLicences = map[string]bool{
	"MIT": true, "Apache-2.0": true, "BSD-2-Clause": true, "BSD-3-Clause": true,
	"ISC": true, "0BSD": true, "MPL-2.0": true, "Unlicense": true, "CC0-1.0": true,
}

// moduleDep is one required module with the licence it ships.
type moduleDep struct {
	Path    string
	Version string
	Licence string
}

// checkDeps fails when a dependency is outside the pre-approved list or carries a disallowed licence
// (AR-NFR-0012). A Licence of "" means "not determined here": for a pre-approved module that is fine —
// the table above records the licence that was verified when the module was approved (12 §7.3) —
// while an unknown module always fails. An explicit licence must be allowed and match the table.
func checkDeps(deps []moduleDep) error {
	var problems []string
	for _, d := range deps {
		licences, approved := preApproved[d.Path]
		switch {
		case !approved:
			problems = append(problems, fmt.Sprintf("module %s %s is outside the pre-approved list (12 §8): needs an ADR and the owner's approval", d.Path, d.Version))
		case d.Licence != "" && !allowedLicences[d.Licence]:
			problems = append(problems, fmt.Sprintf("module %s has licence %s, which is not on the licence allowlist", d.Path, d.Licence))
		case d.Licence != "" && !contains(licences, d.Licence):
			problems = append(problems, fmt.Sprintf("module %s has licence %s, which does not match its recorded licence (%s)", d.Path, d.Licence, strings.Join(licences, ", ")))
		}
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("dependency check failed:\n  - %s", strings.Join(problems, "\n  - "))
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// requiredModules reads go.mod and returns every required module (main module excluded). It parses
// the file directly so the checker itself needs no dependency.
func requiredModules(goMod string) ([]moduleDep, error) {
	data, err := os.ReadFile(goMod)
	if err != nil {
		return nil, err
	}
	var deps []moduleDep
	inBlock := false
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 0 || strings.HasPrefix(fields[0], "//") {
			continue
		}
		switch {
		case fields[0] == "require" && len(fields) >= 3:
			deps = append(deps, moduleDep{Path: fields[1], Version: fields[2]})
		case fields[0] == "require" && strings.HasSuffix(line, "("):
			inBlock = true
		case inBlock && fields[0] == ")":
			inBlock = false
		case inBlock && len(fields) >= 2 && fields[0] != ")" && !strings.HasPrefix(fields[0], "//"):
			deps = append(deps, moduleDep{Path: fields[0], Version: fields[1]})
		}
	}
	return deps, nil
}
