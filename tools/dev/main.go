// Command dev is the development automation of this repository. It behaves the same on every platform:
//
//	go run ./tools/dev check    format, vet, lint, vulnerabilities, dependency policy, documentation links, generated
//	                            files current
//	go run ./tools/dev test     unit and integration tests with coverage thresholds and the coverage ratchet
//	                            (-record writes the new baseline)
//	go run ./tools/dev e2e      command-line scenarios against a freshly built binary (-bin PATH: an installed one)
//	go run ./tools/dev verify   check, test and e2e in order (what CI runs)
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
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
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
			for _, f := range []func([]string) error{check, test, e2e} {
				if err := f(nil); err != nil {
					return err
				}
			}
			return nil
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
	step("gofmt")
	out, err := output("gofmt", "-l", "cmd", "internal", "tools", "test")
	if err != nil {
		return err
	}
	if strings.TrimSpace(out) != "" {
		return fmt.Errorf("gofmt: these files need formatting:\n%s", out)
	}
	step("go vet")
	if err := run("go", "vet", "./..."); err != nil {
		return err
	}
	step("golangci-lint")
	if _, err := exec.LookPath("golangci-lint"); err != nil {
		if os.Getenv("CI") != "" {
			return errors.New("golangci-lint is required in CI")
		}
		fmt.Println("   golangci-lint is not installed: skipped (CI runs it; see VERSIONS.md for the version)")
	} else if err := run("golangci-lint", "run", "./..."); err != nil {
		return err
	}
	step("govulncheck")
	if _, err := exec.LookPath("govulncheck"); err != nil {
		if os.Getenv("CI") != "" {
			return errors.New("govulncheck is required in CI")
		}
		fmt.Println("   govulncheck is not installed: skipped (CI runs it; see VERSIONS.md for the version)")
	} else if os.Getenv("DEV_OFFLINE") != "" && os.Getenv("CI") == "" {
		fmt.Println("   DEV_OFFLINE is set: skipped (it needs vuln.go.dev; CI always runs it)")
	} else if err := run("govulncheck", "./..."); err != nil {
		return err
	}
	step("dependency policy")
	if err := checkDeps(); err != nil {
		return err
	}
	step("documentation links")
	if err := checkDocLinks(); err != nil {
		return err
	}
	step("generated reference is current")
	return genCheck()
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

func test(args []string) error {
	record := false
	if len(args) > 0 && args[0] == "-record" {
		record, args = true, args[1:]
	}
	step("go test")
	_ = os.MkdirAll(".dev", 0o755)
	profile := filepath.Join(".dev", "cover.out")
	report := filepath.Join(".dev", "test-report.jsonl")
	// The engine binary that git hooks run during the tests is built with coverage and writes it here; it is merged
	// with the test profile, so code that only the hooks reach counts too.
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
	// With the race detector and atomic coverage the command-line package runs for longer than go test's default
	// limit on a hosted runner, so the limit is raised.
	targs := []string{"test", "-count=1", "-timeout=40m", "-json", "-covermode=atomic", "-coverpkg=./internal/...", "-coverprofile=" + profile}
	if raceSupported() {
		targs = append(targs, "-race")
	}
	targs = append(targs, args...)
	targs = append(targs, "./...")
	cmd := exec.Command("go", targs...)
	cmd.Env = append(os.Environ(), "AGENTREADY_COVERDIR="+binCover)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	f, err := os.Create(report)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := cmd.Start(); err != nil {
		return err
	}
	pass, failN, skip, failed := summarise(io.TeeReader(stdout, f))
	werr := cmd.Wait()
	merged := filepath.Join(".dev", "cover-all.out")
	if err := mergeBinaryCoverage(profile, binCover, merged); err != nil && werr == nil {
		return err
	}
	fmt.Printf("   %d passed, %d failed, %d skipped (report %s)\n", pass, failN, skip, report)
	if werr != nil {
		if len(failed) > 0 {
			return fmt.Errorf("tests failed:\n  %s", strings.Join(failed, "\n  "))
		}
		return werr
	}
	if len(args) > 0 {
		return nil // a filtered run does not judge coverage
	}
	return checkCoverage(merged, record)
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
	Action  string
	Package string
	Test    string
	Output  string
}

func summarise(r io.Reader) (pass, fail, skip int, failed []string) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	outputs := map[string][]string{}
	for sc.Scan() {
		var e testEvent
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		key := e.Package + " " + e.Test
		switch e.Action {
		case "output":
			if e.Test != "" {
				outputs[key] = append(outputs[key], e.Output)
			}
		case "pass":
			if e.Test != "" {
				pass++
			}
		case "skip":
			if e.Test != "" {
				skip++
			}
		case "fail":
			if e.Test != "" {
				fail++
				failed = append(failed, key)
				for _, l := range outputs[key] {
					fmt.Print("      ", l)
				}
			} else if e.Package != "" {
				failed = append(failed, e.Package+" (package)")
			}
		}
	}
	return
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
	if record {
		if err := writeBaseline(baselineFile, got); err != nil {
			return err
		}
		fmt.Println("   recorded", baselineFile)
	}
	base, err := readBaseline(baselineFile)
	if err != nil {
		return err
	}
	if problems := judgeCoverage(got, thresholds, base); len(problems) > 0 {
		return errors.New("coverage below threshold: " + strings.Join(problems, "; "))
	}
	return nil
}

// mergeBinaryCoverage writes the test profile followed by the engine binary's coverage, as one profile.
func mergeBinaryCoverage(profile, binDir, out string) error {
	b, err := os.ReadFile(profile)
	if err != nil {
		return err
	}
	if entries, _ := os.ReadDir(binDir); len(entries) > 0 {
		text := filepath.Join(binDir, "profile.txt")
		if _, err := output("go", "tool", "covdata", "textfmt", "-i="+binDir, "-o="+text); err != nil {
			return fmt.Errorf("reading the engine binary's coverage: %w", err)
		}
		extra, err := os.ReadFile(text)
		if err != nil {
			return err
		}
		b = append(b, extra...)
	}
	return os.WriteFile(out, b, 0o644)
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

const baselineFile = "tools/dev/coverage-baseline.json"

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
			return err
		}
		bin = abs
	}
	step("end-to-end scenarios")
	targs := append([]string{"test", "-count=1", "-tags", "e2e"}, args...)
	targs = append(targs, "./test/e2e/...")
	cmd := exec.Command("go", targs...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "AGENTREADY_E2E_BIN="+bin)
	return cmd.Run()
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
	return run("govulncheck", "./...")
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
