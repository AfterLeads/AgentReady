package main

import (
	"fmt"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
)

// packageCoverage is the statement coverage of one package.
type packageCoverage struct {
	pkg        string
	statements int
	covered    int
}

// parseCoverage reads a `go test -coverprofile` body and returns the per-package statement coverage
// plus the total. With -coverpkg=./… the merged profile contains the same block once per test
// binary; identical blocks are merged with an OR of their counts, exactly like `go tool cover`
// does. Entries with zero statements contribute nothing.
func parseCoverage(profile string) ([]packageCoverage, int, int, error) {
	type block struct {
		pkg   string
		stmts int
		count int
	}
	blocks := map[string]block{}
	for i, line := range strings.Split(profile, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}
		// <file>:<startLine>.<col>,<endLine>.<col> <numStmts> <count>
		parts := strings.Fields(line)
		if len(parts) != 3 {
			return nil, 0, 0, fmt.Errorf("profile line %d is malformed: %q", i+1, line)
		}
		stmts, err := strconv.Atoi(parts[1])
		if err != nil {
			return nil, 0, 0, fmt.Errorf("profile line %d has a bad statement count: %q", i+1, line)
		}
		count, err := strconv.Atoi(parts[2])
		if err != nil {
			return nil, 0, 0, fmt.Errorf("profile line %d has a bad hit count: %q", i+1, line)
		}
		key := parts[0] // file and block boundaries identify a block
		if prev, ok := blocks[key]; ok {
			if prev.stmts != stmts {
				return nil, 0, 0, fmt.Errorf("profile line %d contradicts an earlier entry for %s", i+1, key)
			}
			if count > prev.count {
				prev.count = count
				blocks[key] = prev
			}
			continue
		}
		blocks[key] = block{pkg: path.Dir(strings.SplitN(parts[0], ":", 2)[0]), stmts: stmts, count: count}
	}
	pkgs := map[string]*packageCoverage{}
	total, covered := 0, 0
	for _, b := range blocks {
		p := pkgs[b.pkg]
		if p == nil {
			p = &packageCoverage{pkg: b.pkg}
			pkgs[b.pkg] = p
		}
		p.statements += b.stmts
		total += b.stmts
		if b.count > 0 {
			p.covered += b.stmts
			covered += b.stmts
		}
	}
	list := make([]packageCoverage, 0, len(pkgs))
	for _, p := range pkgs {
		list = append(list, *p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].pkg < list[j].pkg })
	return list, total, covered, nil
}

// coverageCheck compares a profile with the configured thresholds ("total" plus package paths) and
// returns one failure line per unmet threshold. A package without statements always passes
// (10-QUALITY §6). Malformed profiles are an error, never a silent pass.
func coverageCheck(profile string, thresholds map[string]int) ([]string, error) {
	pkgs, total, covered, err := parseCoverage(profile)
	if err != nil {
		return nil, err
	}
	var failures []string
	// The total threshold applies when there is at least one statement; an empty module passes.
	if want, ok := thresholds["total"]; ok && total > 0 && percent(covered, total) < want {
		failures = append(failures, fmt.Sprintf("total coverage %s is below the threshold of %d %%", pct(covered, total), want))
	}
	for _, p := range pkgs {
		want, ok := thresholds[p.pkg]
		if !ok || p.statements == 0 {
			continue
		}
		if percent(p.covered, p.statements) < want {
			failures = append(failures, fmt.Sprintf("package %s coverage %s is below the threshold of %d %%", p.pkg, pct(p.covered, p.statements), want))
		}
	}
	// Deterministic order: the total line first, then the per-package lines in package order.
	return failures, nil
}

func percent(covered, total int) int { return covered * 100 / total }

func pct(covered, total int) string {
	if total == 0 {
		return "100.0 %"
	}
	return fmt.Sprintf("%.1f %%", float64(covered)*100/float64(total))
}

// loadThresholds reads and validates the configured coverage thresholds (AR-NFR-0013): `total` plus
// full import paths, exactly as the coverage profile names them. A missing `total`, an out-of-range
// value or a malformed line is an error — a misconfigured file must fail loudly, never silently
// weaken the gate.
func loadThresholds(path string) (map[string]int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	t, err := parseThresholds(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	if _, ok := t["total"]; !ok {
		return nil, fmt.Errorf("%s: no total threshold configured", path)
	}
	for k, v := range t {
		if v < 0 || v > 100 {
			return nil, fmt.Errorf("%s: threshold %s=%d is outside 0..100", path, k, v)
		}
	}
	return t, nil
}

// parseThresholds reads `key=value` lines, where key is `total` or an import path. Blank lines and
// `#` comments are ignored; anything else is an error.
func parseThresholds(data string) (map[string]int, error) {
	t := map[string]int{}
	for i, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("line %d is not key=value: %q", i+1, line)
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return nil, fmt.Errorf("line %d has a non-numeric value: %q", i+1, line)
		}
		t[strings.TrimSpace(k)] = n
	}
	return t, nil
}
