package verify

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Canonical writes a criterion identifier with hyphens and in upper case: AR_AC_0001 and ar-ac-0001 are AR-AC-0001.
func Canonical(id string) string {
	return strings.ToUpper(strings.ReplaceAll(id, "_", "-"))
}

// Criteria is the outcome of criterion mapping.
type Criteria struct {
	Covered []string `json:"covered"` // at least one passing test names it and none fails
	Failing []string `json:"failing"` // a test naming it failed
	// Tests names, for each covered criterion, the passing tests that name it.
	Tests map[string][]string `json:"tests,omitempty"`
}

// MapCriteria finds criterion identifiers in test names. A criterion is covered when at least one test naming
// it passed and none naming it failed; a skipped test covers nothing.
func MapCriteria(results []TestResult, pattern *regexp.Regexp) Criteria {
	passed, failed := map[string]bool{}, map[string]bool{}
	tests := map[string][]string{}
	for _, r := range results {
		for _, m := range pattern.FindAllString(r.Name, -1) {
			id := Canonical(m)
			switch r.Status {
			case Pass:
				passed[id] = true
				tests[id] = appendOnce(tests[id], r.Key())
			case Fail:
				failed[id] = true
			}
		}
	}
	return build(passed, failed, tests)
}

func build(passed, failed map[string]bool, tests map[string][]string) Criteria {
	var c Criteria
	for id := range passed {
		if !failed[id] {
			c.Covered = append(c.Covered, id)
			if len(tests[id]) > 0 {
				if c.Tests == nil {
					c.Tests = map[string][]string{}
				}
				t := append([]string(nil), tests[id]...)
				sort.Strings(t)
				c.Tests[id] = t
			}
		}
	}
	for id := range failed {
		c.Failing = append(c.Failing, id)
	}
	sort.Strings(c.Covered)
	sort.Strings(c.Failing)
	return c
}

func appendOnce(list []string, x string) []string {
	for _, y := range list {
		if y == x {
			return list
		}
	}
	return append(list, x)
}

// Merge combines the criteria of several gates: a failure anywhere wins over a pass elsewhere.
func Merge(parts ...Criteria) Criteria {
	passed, failed := map[string]bool{}, map[string]bool{}
	tests := map[string][]string{}
	for _, p := range parts {
		for _, id := range p.Covered {
			passed[id] = true
			for _, t := range p.Tests[id] {
				tests[id] = appendOnce(tests[id], t)
			}
		}
		for _, id := range p.Failing {
			failed[id] = true
		}
	}
	return build(passed, failed, tests)
}

// ScanFiles is the fallback mapping for gates without a parser: the identifiers present in test files. The caller
// counts them only when the gate passed.
func ScanFiles(files map[string][]byte, pattern *regexp.Regexp) []string {
	seen := map[string]bool{}
	for _, b := range files {
		for _, m := range pattern.FindAll(b, -1) {
			seen[Canonical(string(m))] = true
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Differing lists the tests whose status differs between two runs of the same gate, sorted. A test present in only
// one run differs.
func Differing(a, b []TestResult) []string {
	ma := map[string]string{}
	for _, r := range a {
		ma[r.Key()] = r.Status
	}
	mb := map[string]string{}
	for _, r := range b {
		mb[r.Key()] = r.Status
	}
	var out []string
	for k, s := range ma {
		if mb[k] != s {
			out = append(out, k)
		}
	}
	for k := range mb {
		if _, ok := ma[k]; !ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// Round2 rounds a percentage to two decimals, the precision coverage is compared and shown with.
func Round2(v float64) float64 { return math.Round(v*100) / 100 }

// CheckCoverage applies a gate's threshold and ratchet. baseline is the value at the target branch's last known good,
// or nil when there is none (the ratchet then passes). It returns "" when the value is acceptable, otherwise why not.
func CheckCoverage(value float64, minPct int, ratchet bool, baseline *float64) string {
	v := Round2(value)
	if math.IsNaN(v) {
		return "coverage is not a number"
	}
	if minPct > 0 && v < float64(minPct) {
		return "coverage " + Pct(v) + " is below the minimum " + strconv.Itoa(minPct) + "%"
	}
	if ratchet && baseline != nil && v < Round2(*baseline) {
		return "coverage " + Pct(v) + " is below " + Pct(*baseline) + " at the target branch's last known good"
	}
	return ""
}

// Pct formats a percentage with up to two decimals.
func Pct(v float64) string {
	return strconv.FormatFloat(Round2(v), 'f', -1, 64) + "%"
}
