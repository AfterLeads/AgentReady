// Package verify holds the pure parts of verification: test report parsers, criterion mapping, coverage readers,
// the flaky comparison and tool version checks. It reads bytes and returns values; running gates and storing
// runs is the engine's job.
package verify

import (
	"bufio"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Test statuses.
const (
	Pass = "pass"
	Fail = "fail"
	Skip = "skip"
)

// Parsers lists the report formats a gate may declare.
var Parsers = []string{"none", "junit", "gotest", "tap"}

// TestResult is one test case from a report.
type TestResult struct {
	Name   string `json:"name"`
	Class  string `json:"class,omitempty"`
	Status string `json:"status"`
}

// Key identifies a test across runs.
func (t TestResult) Key() string {
	if t.Class == "" {
		return t.Name
	}
	return t.Class + "." + t.Name
}

// Counts summarises results.
type Counts struct {
	Passed  int `json:"passed"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
}

// Count tallies results.
func Count(rs []TestResult) Counts {
	var c Counts
	for _, r := range rs {
		switch r.Status {
		case Pass:
			c.Passed++
		case Fail:
			c.Failed++
		default:
			c.Skipped++
		}
	}
	return c
}

// Failing returns the keys of failing tests, sorted.
func Failing(rs []TestResult) []string {
	var out []string
	for _, r := range rs {
		if r.Status == Fail {
			out = append(out, r.Key())
		}
	}
	sort.Strings(out)
	return out
}

// Parse reads a report in the named format. "none" and "" return no results.
func Parse(parser string, data []byte) ([]TestResult, error) {
	switch parser {
	case "", "none":
		return nil, nil
	case "junit":
		return ParseJUnit(data)
	case "gotest":
		return ParseGoTest(data)
	case "tap":
		return ParseTAP(data)
	}
	return nil, fmt.Errorf("unknown parser %q", parser)
}

// ParseJUnit reads JUnit XML: every testcase element, failed when it holds a failure or error element, skipped when
// it holds a skipped element. Suites may nest.
func ParseJUnit(data []byte) ([]TestResult, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	var out []TestResult
	var cur *TestResult
	seen := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, fmt.Errorf("junit: %w", err)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "testsuites", "testsuite":
				seen = true
			case "testcase":
				seen = true
				cur = &TestResult{Status: Pass}
				for _, a := range el.Attr {
					switch a.Name.Local {
					case "name":
						cur.Name = a.Value
					case "classname":
						cur.Class = a.Value
					}
				}
			case "failure", "error":
				if cur != nil {
					cur.Status = Fail
				}
			case "skipped":
				if cur != nil && cur.Status != Fail {
					cur.Status = Skip
				}
			}
		case xml.EndElement:
			if el.Name.Local == "testcase" && cur != nil {
				out = append(out, *cur)
				cur = nil
			}
		}
	}
	if !seen {
		return nil, errors.New("junit: no testsuite or testcase element")
	}
	return out, nil
}

type goEvent struct {
	Action  string
	Package string
	Test    string
}

// ParseGoTest reads `go test -json` output. Lines that are not JSON (a build error) are ignored; the last action of
// each test counts. A package that failed without a failing test (it did not build, a test panicked or timed out,
// TestMain exited non-zero) counts as one failing result named "(package)", so a gate whose exit code is lost, as
// in a pipe, still fails.
func ParseGoTest(data []byte) ([]TestResult, error) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	index := map[string]int{}
	var out []TestResult
	pkgFailed := map[string]bool{}
	var pkgOrder []string
	events := false
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var ev goEvent
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		events = true
		if ev.Test == "" {
			if ev.Package != "" && (ev.Action == "pass" || ev.Action == "fail" || ev.Action == "skip") {
				if _, seen := pkgFailed[ev.Package]; !seen {
					pkgOrder = append(pkgOrder, ev.Package)
				}
				pkgFailed[ev.Package] = ev.Action == "fail"
			}
			continue
		}
		var st string
		switch ev.Action {
		case "pass":
			st = Pass
		case "fail":
			st = Fail
		case "skip":
			st = Skip
		default:
			continue
		}
		r := TestResult{Name: ev.Test, Class: ev.Package, Status: st}
		if i, ok := index[r.Key()]; ok {
			out[i] = r
			continue
		}
		index[r.Key()] = len(out)
		out = append(out, r)
	}
	if err := sc.Err(); err != nil {
		return out, fmt.Errorf("gotest: %w", err)
	}
	if !events {
		return nil, errors.New("gotest: no go test -json events")
	}
	for _, pkg := range pkgOrder {
		if !pkgFailed[pkg] {
			continue
		}
		testFailed := false
		for _, r := range out {
			testFailed = testFailed || (r.Class == pkg && r.Status == Fail)
		}
		if !testFailed {
			out = append(out, TestResult{Name: "(package)", Class: pkg, Status: Fail})
		}
	}
	return out, nil
}

var tapLine = regexp.MustCompile(`^(not ok|ok)\b\s*(\d+)?\s*(?:-\s*)?([^#]*?)\s*(?:#\s*(.*))?$`)

var tapPlan = regexp.MustCompile(`^1\.\.(\d+)\b`)

// ParseTAP reads TAP 13 and 14, subtests included: "ok" passes, "not ok" fails, a SKIP directive skips and a TODO
// directive on a failing test does not count as a failure. "Bail out!" is a failure, and so is a run whose top-level
// plan (1..N) names more or fewer tests than the top-level test lines, as when the test process died part way.
func ParseTAP(data []byte) ([]TestResult, error) {
	var out []TestResult
	plan := false
	planned, top := -1, 0
	for _, raw := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		indented := strings.HasPrefix(raw, " ") || strings.HasPrefix(raw, "\t")
		if strings.HasPrefix(line, "TAP version") {
			plan = true
			continue
		}
		if strings.HasPrefix(line, "1..") {
			plan = true
			if m := tapPlan.FindStringSubmatch(line); m != nil && !indented && planned < 0 {
				if n, err := strconv.Atoi(m[1]); err == nil {
					planned = n
				}
			}
			continue
		}
		if strings.HasPrefix(line, "Bail out!") {
			name := strings.TrimSpace(line)
			out = append(out, TestResult{Name: name, Status: Fail})
			continue
		}
		m := tapLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if !indented {
			top++
		}
		r := TestResult{Name: strings.TrimSpace(m[3]), Status: Pass}
		if r.Name == "" {
			r.Name = "test " + m[2]
		}
		if m[1] == "not ok" {
			r.Status = Fail
		}
		dir := strings.ToUpper(strings.TrimSpace(m[4]))
		switch {
		case strings.HasPrefix(dir, "SKIP"):
			r.Status = Skip
		case strings.HasPrefix(dir, "TODO") && r.Status == Fail:
			r.Status = Skip
		}
		out = append(out, r)
	}
	if planned >= 0 && top != planned {
		out = append(out, TestResult{Name: "plan 1.." + strconv.Itoa(planned) + " but " + strconv.Itoa(top) + " tests reported", Status: Fail})
	}
	if len(out) == 0 && !plan {
		return nil, errors.New("tap: no test lines")
	}
	return out, nil
}
