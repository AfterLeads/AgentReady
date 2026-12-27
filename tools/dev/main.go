// Command dev is the development automation of this repository. It behaves the same on every platform:
//
//	go run ./tools/dev check    format, vet, lint, vulnerabilities, dependency policy, documentation links, generated
//	                            files current
//	go run ./tools/dev test     unit and integration tests with coverage thresholds and the coverage ratchet
//	                            (-record writes the new baseline)
//	go run ./tools/dev e2e      command-line scenarios against a freshly built binary (-bin PATH: an installed one)
//	go run ./tools/dev verify   check, test and e2e in order, all three also when one fails (what CI runs)
//	go run ./tools/dev gen      regenerate the reference documentation
//	go run ./tools/dev bench    performance budgets
//	go run ./tools/dev dist     release binaries, checksums and a bill of materials in dist/
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/afterleads/agentready/internal/verify"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	root, err := repoRoot()
	if err != nil {
		fail(err)
	}
	if err := os.Chdir(root); err != nil {
		fail(err)
	}
	cmds := map[string]func([]string) error{
		"check": check, "test": test, "e2e": e2e, "gen": gen, "bench": bench, "dist": dist,
		"verify": func(a []string) error {
			// Every step runs, also after one that failed: a CI run takes long, and each failure it does not get to
			// costs another one.
			return every([]named{{"check", func() error { return check(nil) }}, {"test", func() error { return test(nil) }},
				{"e2e", func() error { return e2e(nil) }}})
		},
	}
	f, ok := cmds[os.Args[1]]
	if !ok {
		usage()
		os.Exit(2)
	}
	start := time.Now()
	if err := f(os.Args[2:]); err != nil {
		fail(err)
	}
	fmt.Printf("dev %s: ok (%s)\n", os.Args[1], time.Since(start).Round(time.Millisecond))
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: go run ./tools/dev check|test|e2e|verify|gen|bench|dist")
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "dev:", err)
	os.Exit(1)
}

func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if b, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil && bytes.Contains(b, []byte("module "+module)) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("run this inside the repository")
		}
		dir = parent
	}
}

const module = "github.com/afterleads/agentready"

func step(name string) { fmt.Printf("── %s\n", name) }

type named struct {
	name string
	run  func() error
}

// every runs all steps, says at once why one failed, and returns all the failures.
func every(steps []named) error { return everyTo(os.Stdout, steps) }

func everyTo(out io.Writer, steps []named) error {
	var errs []error
	for _, st := range steps {
		if err := st.run(); err != nil {
			err = fmt.Errorf("%s: %w", st.name, err)
			_, _ = fmt.Fprintf(out, "   FAILED %v\n", err)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func output(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, stderr.String())
	}
	return string(out), nil
}

// ── check ───────────────────────────────────────────────────────────────────────────────────────────────────────

func check(_ []string) error {
	return every([]named{{"gofmt", checkFormat}, {"go vet", checkVet}, {"golangci-lint", checkLint}, {"govulncheck", checkVulnerabilities},
		{"dependency policy", func() error { step("dependency policy"); return checkDeps() }},
		{"documentation links", func() error { step("documentation links"); return checkDocLinks() }},
		{"generated reference", func() error { step("generated reference is current"); return genCheck() }}})
}

func checkFormat() error {
	step("gofmt")
	out, err := output("gofmt", "-l", "cmd", "internal", "tools", "test")
	if err != nil {
		return err
	}
	if strings.TrimSpace(out) != "" {
		return fmt.Errorf("these files need formatting:\n%s", out)
	}
	return nil
}

func checkVet() error {
	step("go vet")
	return run("go", "vet", "./...")
}

func checkLint() error {
	step("golangci-lint")
	if _, err := exec.LookPath("golangci-lint"); err != nil {
		if os.Getenv("CI") != "" {
			return errors.New("golangci-lint is required in CI")
		}
		fmt.Println("   golangci-lint is not installed: skipped (CI runs it; see VERSIONS.md for the version)")
		return nil
	}
	return run("golangci-lint", "run", "./...")
}

func checkVulnerabilities() error {
	step("govulncheck")
	if _, err := exec.LookPath("govulncheck"); err != nil {
		if os.Getenv("CI") != "" {
			return errors.New("govulncheck is required in CI")
		}
		fmt.Println("   govulncheck is not installed: skipped (CI runs it; see VERSIONS.md for the version)")
		return nil
	}
	if os.Getenv("DEV_OFFLINE") != "" && os.Getenv("CI") == "" {
		fmt.Println("   DEV_OFFLINE is set: skipped (it needs vuln.go.dev; CI always runs it)")
		return nil
	}
	return govulncheck(15 * time.Second)
}

// foundVulnerabilities is govulncheck's exit code for a finding. Any other failure is its own, most often its database
// that cannot be reached for a moment.
const foundVulnerabilities = 3

// govulncheck scans the module, up to three times while the scan itself fails, with a pause in between. A finding is
// final at once.
func govulncheck(pause time.Duration) error {
	var err error
	for try := 1; try <= 3; try++ {
		var exit *exec.ExitError
		if err = run("govulncheck", "./..."); err == nil || (errors.As(err, &exit) && exit.ExitCode() == foundVulnerabilities) {
			return err
		}
		if try < 3 {
			fmt.Printf("   the scan did not run (%v): trying again\n", err)
			time.Sleep(pause)
		}
	}
	return err
}

// checkDocLinks runs the product's own documentation gate over the tracked Markdown files: every relative link and
// anchor must resolve. The bootstrap plan under .agentready/ is left out; it is not part of the product.
func checkDocLinks() error {
	out, err := output("git", "ls-files", "-z", "--", "*.md")
	if err != nil {
		return err
	}
	docs := map[string][]byte{}
	for _, f := range strings.Split(out, "\x00") {
		if f == "" || strings.HasPrefix(f, ".agentready/") {
			continue
		}
		b, err := os.ReadFile(filepath.FromSlash(f))
		if err != nil {
			return err
		}
		docs[f] = b
	}
	broken := verify.DocLinks(docs, func(p string) bool {
		_, err := os.Stat(filepath.FromSlash(p))
		return err == nil
	})
	if len(broken) == 0 {
		fmt.Printf("   %d Markdown files, every relative link resolves\n", len(docs))
		return nil
	}
	var b strings.Builder
	for _, l := range broken {
		b.WriteString("   " + l.String() + "\n")
	}
	return fmt.Errorf("documentation links: %d broken:\n%s", len(broken), b.String())
}

// allowed lists the only modules the product may depend on, with their licences. Anything else needs a decision
// record and an update of this list (CONTRIBUTING.md).
var allowed = map[string]string{
	"go.yaml.in/yaml/v4":               "MIT,Apache-2.0",
	"golang.org/x/term":                "BSD-3-Clause",
	"golang.org/x/sys":                 "BSD-3-Clause",
	"github.com/bmatcuk/doublestar/v4": "MIT",
	"github.com/google/go-cmp":         "BSD-3-Clause",
}

var allowedLicences = map[string]bool{"MIT": true, "Apache-2.0": true, "BSD-2-Clause": true, "BSD-3-Clause": true,
	"ISC": true, "0BSD": true, "MPL-2.0": true, "Unlicense": true, "CC0-1.0": true}

func checkDeps() error {
	out, err := output("go", "list", "-deps", "-test", "-f", "{{with .Module}}{{.Path}} {{.Version}} {{.Dir}}{{end}}", "./...")
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var problems []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] == module || seen[f[0]] {
			continue
		}
		seen[f[0]] = true
		lic, ok := allowed[f[0]]
		if !ok {
			problems = append(problems, f[0]+" is not on the allowlist (tools/dev/main.go, VERSIONS.md)")
			continue
		}
		found := detectLicence(f[2])
		if found == "" {
			problems = append(problems, f[0]+": no licence file found")
			continue
		}
		if !allowedLicences[found] || !strings.Contains(lic, found) {
			problems = append(problems, fmt.Sprintf("%s: licence %s is not the recorded %s", f[0], found, lic))
		}
	}
	if len(problems) > 0 {
		return errors.New("dependency policy:\n  " + strings.Join(problems, "\n  "))
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	fmt.Printf("   %d dependencies, all allowed: %s\n", len(names), strings.Join(names, ", "))
	return nil
}

func detectLicence(dir string) string {
	for _, name := range []string{"LICENSE", "LICENSE.md", "LICENSE.txt", "COPYING"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		s := string(b)
		switch {
		case strings.Contains(s, "Apache License") && strings.Contains(s, "Permission is hereby granted"):
			return "MIT" // dual-licensed file (yaml): MIT text present
		case strings.Contains(s, "Permission is hereby granted, free of charge"):
			return "MIT"
		case strings.Contains(s, "Apache License") && strings.Contains(s, "Version 2.0"):
			return "Apache-2.0"
		case strings.Contains(s, "Redistribution and use in source and binary forms") &&
			strings.Contains(s, "Neither the name"):
			return "BSD-3-Clause"
		case strings.Contains(s, "Redistribution and use in source and binary forms"):
			return "BSD-2-Clause"
		case strings.Contains(s, "Permission to use, copy, modify, and/or distribute"):
			return "ISC"
		}
	}
	return ""
}

// ── test ────────────────────────────────────────────────────────────────────────────────────────────────────────

// critical are the packages whose mistakes would let an agent past a gate or lose the record; each needs 90 %.
// Session records live in internal/state, so its threshold covers them.
var critical = []string{"eventlog", "state", "approval", "review", "guard", "hooks", "plan", "trace", "vault"}

// thresholds are the minimum statement coverage overall ("") and per package; they only ever go up.
var thresholds = func() map[string]float64 {
	m := map[string]float64{"": 85}
	for _, p := range critical {
		m["internal/"+p] = 90
	}
	return m
}()

// testLimit stops a package's tests that hang. A CI job's own limit is longer than twice this, once for a package of the
// first process and once for the parts: a job that runs into its limit is stopped without a word, while go test names
// the test that hangs.
const testLimit = "90m"

// splitPackage holds most of the test time. Its tests change the process environment, so they cannot run side by side
// in one process: it runs as several processes, one part of its tests each.
const splitPackage = module + "/internal/cli"

// shardEnv and coverDirEnv are internal/testkit's ShardEnv and CoverDirEnv; a test keeps them equal, because only
// tests import that package.
const (
	shardEnv    = "AGENTREADY_TEST_SHARD"
	coverDirEnv = "AGENTREADY_COVERDIR"
)

// partsEnv sets how many parts splitPackage runs in; without it there is one per processor, at most maxParts.
const partsEnv = "AGENTREADY_TEST_PARTS"

const maxParts = 4

func testParts() (int, error) {
	v := os.Getenv(partsEnv)
	if v == "" {
		return min(runtime.NumCPU(), maxParts), nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s=%q: want a number of 1 or more", partsEnv, v)
	}
	return n, nil
}

// testRun is one go test process.
type testRun struct {
	label string
	pkgs  []string
	shard string // "k/n", or empty for a run that is not split
}

// planTests returns the processes a full run needs: every other package first, in one process that go test itself
// spreads over the processors, then the parts of splitPackage, which run side by side.
func planTests(pkgs []string, parts int) (first testRun, split []testRun) {
	first.label = "every other package"
	for _, p := range pkgs {
		if p != splitPackage {
			first.pkgs = append(first.pkgs, p)
			continue
		}
		for k := 1; k <= parts; k++ {
			split = append(split, testRun{label: fmt.Sprintf("internal/cli, part %d of %d", k, parts),
				pkgs: []string{p}, shard: fmt.Sprintf("%d/%d", k, parts)})
		}
	}
	return first, split
}

func test(args []string) error {
	record := false
	if len(args) > 0 && args[0] == "-record" {
		record, args = true, args[1:]
	}
	step("go test")
	_ = os.MkdirAll(".dev", 0o755)
	report := filepath.Join(".dev", "test-report.jsonl")
	// The engine binary that git hooks run during the tests is built with coverage and writes it here; it is merged
	// with the test profiles, so code that only the hooks reach counts too.
	binCover, err := filepath.Abs(filepath.Join(".dev", "cover-bin"))
	if err != nil {
		return err
	}
	if err := os.RemoveAll(binCover); err != nil {
		return err
	}
	if err := os.MkdirAll(binCover, 0o755); err != nil {
		return err
	}
	first, split := testRun{label: "a filtered run", pkgs: []string{"./..."}}, []testRun(nil)
	if len(args) == 0 {
		parts, err := testParts()
		if err != nil {
			return err
		}
		list, err := output("go", "list", "./...")
		if err != nil {
			return err
		}
		first, split = planTests(strings.Fields(list), parts)
	}
	race := raceSupported()
	runs := append([]testRun{first}, split...)
	results := make([]testResult, len(runs))
	results[0] = goTest(runs[0], 0, args, race, binCover)
	fmt.Println("   " + results[0].line(runs[0]))
	var wg sync.WaitGroup
	var out sync.Mutex
	for i := 1; i < len(runs); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = goTest(runs[i], i, args, race, binCover)
			out.Lock()
			defer out.Unlock()
			fmt.Println("   " + results[i].line(runs[i]))
		}()
	}
	wg.Wait()

	all := testSummary{}
	var events bytes.Buffer
	var profiles, broken []string
	for i, r := range results {
		all.add(r.testSummary)
		events.Write(r.events)
		profiles = append(profiles, r.profile)
		if r.err != nil && (len(r.failed) == 0 || r.err.Error() != "exit status 1") {
			broken = append(broken, runs[i].label+": "+r.err.Error()) // more than failed tests: killed, or not started
		}
	}
	if err := os.WriteFile(report, events.Bytes(), 0o644); err != nil {
		return err
	}
	fmt.Print(all.detail)
	fmt.Printf("   %d passed, %d failed, %d skipped (report %s)\n", all.count("pass"), all.count("fail"), all.count("skip"), report)
	var failures []error
	if len(all.failed) > 0 {
		failures = append(failures, fmt.Errorf("tests failed:\n  %s", strings.Join(all.failed, "\n  ")))
	}
	if len(broken) > 0 {
		failures = append(failures, errors.New("go test failed:\n  "+strings.Join(broken, "\n  ")))
	}
	if len(args) > 0 {
		return errors.Join(failures...) // a filtered run does not judge coverage
	}
	merged := filepath.Join(".dev", "cover-all.out")
	if err := mergeCoverage(profiles, binCover, merged); err != nil {
		if len(failures) == 0 {
			failures = append(failures, err)
		} // otherwise a process that was stopped wrote no coverage, and the reason is there already
		return errors.Join(failures...)
	}
	if err := checkCoverage(merged, record && len(failures) == 0); err != nil {
		if len(failures) > 0 {
			err = fmt.Errorf("%w (measured on a run that failed, so it can be too low)", err)
		}
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

type testResult struct {
	testSummary
	events  []byte // the report's lines
	profile string
	took    time.Duration
	err     error
}

func (r testResult) line(run testRun) string {
	state := "ok"
	if r.err != nil {
		state = "FAILED"
	}
	return fmt.Sprintf("%-6s %s (%s)", state, run.label, r.took.Round(time.Second))
}

// goTest runs one go test process; i keeps its files apart from those of the processes beside it.
func goTest(run testRun, i int, args []string, race bool, binCover string) (res testResult) {
	res.profile = filepath.Join(".dev", fmt.Sprintf("cover-%d.out", i))
	_ = os.Remove(res.profile)
	targs := []string{"test", "-count=1", "-timeout=" + testLimit, "-json", "-covermode=atomic",
		"-coverpkg=./internal/...", "-coverprofile=" + res.profile}
	if race {
		targs = append(targs, "-race")
	}
	targs = append(append(targs, args...), run.pkgs...)
	cmd := exec.Command("go", targs...)
	cmd.Env = append(os.Environ(), coverDirEnv+"="+binCover, shardEnv+"="+run.shard)
	cmd.Stderr = os.Stderr
	start := time.Now()
	stdout, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		res.err = err
		return res
	}
	// What go test says is also kept as it comes, for a look at a run that is still going or was cut off.
	var events io.Reader = stdout
	if raw, err := os.Create(filepath.Join(".dev", fmt.Sprintf("test-events-%d.jsonl", i))); err == nil {
		defer func() { _ = raw.Close() }()
		events = io.TeeReader(stdout, raw)
	}
	res.testSummary, res.events = summarise(events)
	res.err = cmd.Wait()
	res.took = time.Since(start)
	return res
}

func raceSupported() bool {
	if os.Getenv("CGO_ENABLED") == "0" {
		return false
	}
	out, err := output("go", "env", "CGO_ENABLED")
	if err != nil || strings.TrimSpace(out) != "1" {
		return false
	}
	_, err = exec.LookPath(strings.TrimSpace(mustOut("go", "env", "CC")))
	return err == nil
}

func mustOut(name string, args ...string) string {
	o, _ := output(name, args...)
	return o
}

type testEvent struct {
	Action     string
	Package    string
	Test       string
	Output     string
	ImportPath string // of a build-output event, which names no package
}

// testSummary is what a run's events come to. Tests are kept by name: one that does not depend on the parts of a split
// run is run by each of them, and counts once.
type testSummary struct {
	tests  map[string]string // "package test" and how it ended: pass, skip or fail
	failed []string          // the failed tests, and "package (what went wrong)" for each package that failed
	detail string            // the output of what failed
}

func (s *testSummary) add(o testSummary) {
	if s.tests == nil {
		s.tests = map[string]string{}
	}
	for name, outcome := range o.tests {
		if s.tests[name] != "fail" {
			s.tests[name] = outcome
		}
	}
	for _, f := range o.failed {
		if !slices.Contains(s.failed, f) {
			s.failed = append(s.failed, f)
		}
	}
	s.detail += o.detail
}

func (s *testSummary) count(outcome string) int {
	n := 0
	for _, o := range s.tests {
		if o == outcome {
			n++
		}
	}
	return n
}

// maxDetail bounds the output shown for a package that failed outside a test: a run that is stopped at its limit
// prints the stack of every goroutine after the one line that matters.
const maxDetail = 60

// summarise reads the events of go test -json and returns the summary and the lines for the report. A test that only
// skipped because another part of a split run has it is in neither: the part that ran it reports it.
func summarise(r io.Reader) (s testSummary, report []byte) {
	s.tests = map[string]string{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	type running struct{ lines, outputs []string }
	tests := map[string]map[string]*running{} // what has not ended yet, by package and test ("" is the package)
	var kept bytes.Buffer
	var detail strings.Builder
	keep := func(lines ...string) {
		for _, l := range lines {
			kept.WriteString(l + "\n")
		}
	}
	// end closes a package that failed or never ended. With a time limit or a crash no test has failed, so the output
	// of the package and of the tests it was stopped in is the only place that says why.
	end := func(name, what string, lines []string) {
		s.failed = append(s.failed, name+" ("+what+")")
		pkg := tests[name]
		for _, n := range slices.Sorted(maps.Keys(pkg)) {
			lines = append(lines, pkg[n].outputs...)
			keep(pkg[n].lines...)
		}
		delete(tests, name)
		detail.WriteString(failureDetail(lines))
	}
	for sc.Scan() {
		var e testEvent
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if e.Package == "" { // the compiler's or go vet's words about a package that does not build
			keep(sc.Text())
			if e.Output != "" {
				detail.WriteString("      " + e.Output)
			}
			continue
		}
		pkg := tests[e.Package]
		if pkg == nil {
			pkg = map[string]*running{}
			tests[e.Package] = pkg
		}
		t := pkg[e.Test]
		if t == nil {
			t = &running{}
			pkg[e.Test] = t
		}
		t.lines = append(t.lines, sc.Text())
		if e.Action == "output" {
			t.outputs = append(t.outputs, e.Output)
			continue
		}
		if e.Action != "pass" && e.Action != "skip" && e.Action != "fail" {
			continue
		}
		delete(pkg, e.Test)
		if e.Action == "skip" && strings.Contains(strings.Join(t.outputs, ""), shardEnv) {
			continue
		}
		keep(t.lines...)
		if e.Test != "" {
			s.tests[e.Package+" "+e.Test] = e.Action
		}
		switch {
		case e.Test == "" && e.Action == "fail":
			end(e.Package, "package", t.outputs)
		case e.Test == "":
			delete(tests, e.Package)
		case e.Action == "fail":
			s.failed = append(s.failed, e.Package+" "+e.Test)
			for _, l := range t.outputs {
				detail.WriteString("      " + l)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(tests)) {
		end(name, "stopped before its end", nil)
	}
	if err := sc.Err(); err != nil {
		s.failed = append(s.failed, fmt.Sprintf("go test's output (%v)", err))
		_, _ = io.Copy(io.Discard, r)
	}
	s.detail = detail.String()
	return s, kept.Bytes()
}

// failureDetail returns the lines of a package's failure worth showing, at most maxDetail of them: from the panic on
// where there is one, and otherwise the last ones, where a program that gives up says why.
func failureDetail(lines []string) string {
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "panic: ") || strings.HasPrefix(l, "fatal error: ") })
	total := len(lines)
	switch {
	case i >= 0:
		lines = lines[i:min(i+maxDetail, total)]
	case total > maxDetail:
		lines = lines[total-maxDetail:]
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("      " + strings.TrimRight(l, "\n") + "\n")
	}
	if len(lines) < total {
		fmt.Fprintf(&b, "      … %d more lines in the report\n", total-len(lines))
	}
	return b.String()
}

func checkCoverage(profile string, record bool) error {
	step("coverage")
	b, err := os.ReadFile(profile)
	if err != nil {
		return err
	}
	got := parseCoverage(string(b))
	names := make([]string, 0, len(got))
	for n := range got {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Printf("   %-34s %5.1f%%\n", or(n, "total"), got[n])
	}
	ratchet := runtime.GOOS == baselineOS
	if record {
		if !ratchet {
			return fmt.Errorf("the baseline is recorded on %s only", baselineOS)
		}
		if err := writeBaseline(baselineFile, got); err != nil {
			return err
		}
		fmt.Println("   recorded", baselineFile)
	}
	base := map[string]float64{}
	if ratchet {
		if base, err = readBaseline(baselineFile); err != nil {
			return err
		}
	} else {
		fmt.Printf("   the thresholds hold here too; the baseline is from %s, whose files and tests differ, and is compared there\n", baselineOS)
	}
	if problems := judgeCoverage(got, thresholds, base); len(problems) > 0 {
		return errors.New("coverage below threshold: " + strings.Join(problems, "; "))
	}
	return nil
}

// mergeCoverage writes the test processes' profiles followed by the engine binary's coverage, as one profile.
func mergeCoverage(profiles []string, binDir, out string) error {
	merged := []byte("mode: atomic\n")
	add := func(path string) error {
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if _, blocks, ok := bytes.Cut(b, []byte("\n")); ok { // without its own mode line
			merged = append(merged, blocks...)
		}
		return nil
	}
	for _, p := range profiles {
		if err := add(p); err != nil {
			return err
		}
	}
	if entries, _ := os.ReadDir(binDir); len(entries) > 0 {
		text := filepath.Join(binDir, "profile.txt")
		if _, err := output("go", "tool", "covdata", "textfmt", "-i="+binDir, "-o="+text); err != nil {
			return fmt.Errorf("reading the engine binary's coverage: %w", err)
		}
		if err := add(text); err != nil {
			return err
		}
	}
	return os.WriteFile(out, merged, 0o644)
}

func or(s, alt string) string {
	if s == "" {
		return alt
	}
	return s
}

// parseCoverage reads a Go cover profile and returns statement coverage per package, with the total under "".
func parseCoverage(profile string) map[string]float64 {
	type acc struct{ stmts, covered int }
	per := map[string]*acc{"": {}}
	blocks := map[string][2]int{}
	for _, line := range strings.Split(profile, "\n")[1:] {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		n, _ := strconv.Atoi(f[1])
		c, _ := strconv.Atoi(f[2])
		prev := blocks[f[0]]
		if c > 0 {
			prev[1] = 1
		}
		prev[0] = n
		blocks[f[0]] = prev
	}
	for k, v := range blocks {
		file := k[:strings.LastIndex(k, ":")]
		pkg := strings.TrimPrefix(filepath.ToSlash(filepath.Dir(file)), module+"/")
		if pkg == "internal/testkit" || !strings.HasPrefix(pkg, "internal/") {
			continue // test support is not product code, and the thresholds are about the internal packages
		}
		for _, name := range []string{pkg, ""} {
			a := per[name]
			if a == nil {
				a = &acc{}
				per[name] = a
			}
			a.stmts += v[0]
			if v[1] > 0 {
				a.covered += v[0]
			}
		}
	}
	out := map[string]float64{}
	for n, a := range per {
		if a.stmts == 0 {
			out[n] = 100
			continue
		}
		out[n] = float64(a.covered) * 100 / float64(a.stmts)
	}
	return out
}

// ratchetSlack absorbs the small run-to-run differences that concurrent code produces in a cover profile.
const ratchetSlack = 0.5

// judgeCoverage returns every package (and the total, named "total") that is below its threshold or has fallen
// more than ratchetSlack points below its recorded baseline.
func judgeCoverage(got, min, base map[string]float64) []string {
	var problems []string
	names := make([]string, 0, len(got))
	for n := range got {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		p := got[n]
		if m, ok := min[n]; ok && p < m {
			problems = append(problems, fmt.Sprintf("%s %.1f%% < %.0f%%", or(n, "total"), p, m))
		}
		if b, ok := base[n]; ok && p < b-ratchetSlack {
			problems = append(problems, fmt.Sprintf("%s %.1f%% fell below its baseline %.1f%%", or(n, "total"), p, b))
		}
	}
	return problems
}

// The baseline holds the figures of one system. Another one builds other files and leaves out tests that need a POSIX
// shell or a Windows call, so its figures differ by a few points from the start.
const (
	baselineFile = "tools/dev/coverage-baseline.json"
	baselineOS   = "linux"
)

func readBaseline(path string) (map[string]float64, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]float64{}, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]float64
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if t, ok := m["total"]; ok {
		m[""] = t
		delete(m, "total")
	}
	return m, nil
}

func writeBaseline(path string, got map[string]float64) error {
	m := map[string]float64{}
	for n, p := range got {
		m[or(n, "total")] = math.Floor(p*10) / 10
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// ── e2e ─────────────────────────────────────────────────────────────────────────────────────────────────────────

// e2e runs the end-to-end scenarios against a binary built from this tree, or, with -bin PATH first, against an
// installed binary such as a release candidate.
func e2e(args []string) error {
	var bin string
	if len(args) >= 2 && args[0] == "-bin" {
		abs, err := filepath.Abs(args[1])
		if err != nil {
			return err
		}
		if st, err := os.Stat(abs); err != nil || st.IsDir() {
			return fmt.Errorf("-bin %s: not a binary", args[1])
		}
		bin, args = abs, args[2:]
		step("end-to-end scenarios against " + bin)
	} else {
		step("build the binary")
		abs, err := filepath.Abs(filepath.Join(".dev", "bin", "agentready"+exe()))
		if err != nil {
			return err
		}
		if err := build(abs, runtime.GOOS, runtime.GOARCH, "e2e"); err != nil {
			return fmt.Errorf("building the binary: %w", err)
		}
		bin = abs
	}
	step("end-to-end scenarios")
	targs := append([]string{"test", "-count=1", "-tags", "e2e"}, args...)
	targs = append(targs, "./test/e2e/...")
	cmd := exec.Command("go", targs...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "AGENTREADY_E2E_BIN="+bin)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the scenarios: %w", err)
	}
	return nil
}

func exe() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

func build(out, goos, goarch, version string) error {
	commit := strings.TrimSpace(mustOut("git", "rev-parse", "HEAD"))
	date := strings.TrimSpace(mustOut("git", "log", "-1", "--format=%cI"))
	ld := fmt.Sprintf("-s -w -X %[1]s/internal/brand.Version=%[2]s -X %[1]s/internal/brand.Commit=%[3]s -X %[1]s/internal/brand.Date=%[4]s",
		module, version, commit, date)
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", ld, "-o", out, "./cmd/agentready")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// ── dist ────────────────────────────────────────────────────────────────────────────────────────────────────────

var platforms = [][2]string{{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "amd64"}, {"darwin", "arm64"},
	{"windows", "amd64"}, {"windows", "arm64"}}

// maxBinary is the size budget of one release binary.
const maxBinary = 20 << 20

func dist(args []string) error {
	version := "0.0.0-dev"
	if len(args) > 0 {
		version = strings.TrimPrefix(args[0], "v")
	}
	step("release scan: licences and known vulnerabilities")
	if err := releaseScan(); err != nil {
		return err
	}
	return distTo("dist", version)
}

// releaseScan is the scan a release build must pass: every dependency's licence is on the allowlist,
// and govulncheck finds no known vulnerability that the code reaches. Outside CI, DEV_OFFLINE skips the
// vulnerability database, which needs the network; CI always runs it.
func releaseScan() error {
	if err := checkDeps(); err != nil {
		return err
	}
	if _, err := exec.LookPath("govulncheck"); err != nil {
		if os.Getenv("CI") != "" {
			return errors.New("govulncheck is required in CI")
		}
		fmt.Println("   govulncheck is not installed: the vulnerability scan was skipped")
		return nil
	}
	if os.Getenv("DEV_OFFLINE") != "" && os.Getenv("CI") == "" {
		fmt.Println("   DEV_OFFLINE is set: the vulnerability scan was skipped (it needs vuln.go.dev)")
		return nil
	}
	return govulncheck(15 * time.Second)
}

// distTo builds every platform's archive into out, with SHA256SUMS and a CycloneDX bill of materials. Each archive
// holds one folder, agentready_<version>_<os>_<arch>, with the binary, the two licence files and README.md, which is the layout
// the install scripts expect.
func distTo(out, version string) error {
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	var sums []string
	for _, p := range platforms {
		step("build " + p[0] + "/" + p[1])
		name := fmt.Sprintf("agentready_%s_%s_%s", version, p[0], p[1])
		dir := filepath.Join(out, name)
		binName := "agentready"
		if p[0] == "windows" {
			binName += ".exe"
		}
		if err := build(filepath.Join(dir, binName), p[0], p[1], version); err != nil {
			return err
		}
		st, err := os.Stat(filepath.Join(dir, binName))
		if err != nil {
			return err
		}
		if st.Size() > maxBinary {
			return fmt.Errorf("%s is %d bytes, over the budget of %d", name, st.Size(), maxBinary)
		}
		for _, f := range []string{"LICENSE", "LICENSE-0BSD", "README.md"} {
			if err := copyFile(f, filepath.Join(dir, f)); err != nil {
				return err
			}
		}
		archive := name + ".tar.gz"
		if p[0] == "windows" {
			archive = name + ".zip"
			if err := zipDir(dir, filepath.Join(out, archive)); err != nil {
				return err
			}
		} else if err := tarDir(dir, filepath.Join(out, archive)); err != nil {
			return err
		}
		sum, err := fileSHA(filepath.Join(out, archive))
		if err != nil {
			return err
		}
		sums = append(sums, sum+"  "+archive)
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	sort.Strings(sums)
	if err := os.WriteFile(filepath.Join(out, "SHA256SUMS"), []byte(strings.Join(sums, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	step("bill of materials")
	return writeSBOM(out, version)
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o644)
}

func fileSHA(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func writeSBOM(dir, version string) error {
	out, err := output("go", "list", "-deps", "-f", "{{with .Module}}{{.Path}} {{.Version}}{{end}}", "./cmd/agentready")
	if err != nil {
		return err
	}
	seen := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(l)
		if len(f) == 2 && f[0] != module {
			seen[f[0]] = f[1]
		}
	}
	type comp struct {
		Type     string `json:"type"`
		Name     string `json:"name"`
		Version  string `json:"version"`
		Purl     string `json:"purl"`
		Licenses []any  `json:"licenses,omitempty"`
	}
	var comps []comp
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		c := comp{Type: "library", Name: n, Version: seen[n], Purl: "pkg:golang/" + n + "@" + seen[n]}
		if lic := allowed[n]; lic != "" {
			c.Licenses = []any{map[string]any{"expression": strings.ReplaceAll(lic, ",", " OR ")}}
		}
		comps = append(comps, c)
	}
	doc := map[string]any{
		"bomFormat": "CycloneDX", "specVersion": "1.6", "version": 1,
		"metadata": map[string]any{
			"component": map[string]any{"type": "application", "name": "agentready", "version": version,
				"purl": "pkg:golang/" + module + "@v" + version},
		},
		"components": comps,
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "sbom.cdx.json"), append(b, '\n'), 0o644)
}

// ── bench ───────────────────────────────────────────────────────────────────────────────────────────────────────

func bench(_ []string) error {
	step("performance budgets (test/perf, on a release build)")
	if err := os.Setenv("AGENTREADY_PERF", "1"); err != nil {
		return err
	}
	return run("go", "test", "-count=1", "-v", "-timeout", "20m", "./test/perf/...")
}
