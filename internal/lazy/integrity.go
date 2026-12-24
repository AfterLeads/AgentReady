package lazy

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// TestFile is a test file before (Base) and after (Head) the change. An empty Base is a new file; an empty Head is a
// deleted one.
type TestFile struct {
	Path string
	Base string
	Head string
}

// Integrity is what a change did to the tests that existed before it. Any entry but Renamed sends the feature to a
// person in Lazy mode (Assure decides Human), because these are the ways an agent makes red tests green without
// fixing code; honest refactors do them too, so the rest of the run goes on.
type Integrity struct {
	DeletedFiles []string // test files removed
	RemovedTests []string // named tests that existed at the base and are gone at head
	NewSkips     []string // more skip markers than at the base
	Weakened     []string // fewer assertions than at the base
	Renamed      []string // tests whose name changed but whose body did not: listed, not a tripwire
}

// Clean reports whether nothing was weakened.
func (i Integrity) Clean() bool {
	return len(i.DeletedFiles)+len(i.RemovedTests)+len(i.NewSkips)+len(i.Weakened) == 0
}

// Findings lists every entry in plain words.
func (i Integrity) Findings() []string {
	var out []string
	for _, p := range i.DeletedFiles {
		out = append(out, "deletes the test file "+p)
	}
	for _, t := range i.RemovedTests {
		out = append(out, "removes the test "+t)
	}
	out = append(out, i.NewSkips...)
	out = append(out, i.Weakened...)
	return out
}

var (
	testNames = []*regexp.Regexp{
		regexp.MustCompile(`(?m)^func\s+((?:Test|Fuzz|Example|Benchmark)\w*)\s*\(`),                                                          // Go
		regexp.MustCompile(`(?m)^\s*(?:async\s+)?def\s+(test_\w+)\s*\(`),                                                                     // Python
		regexp.MustCompile("(?m)\\b(?:it|test)\\s*\\(\\s*['\"`]([^'\"`\\n]{1,200})['\"`]"),                                                   // JavaScript, TypeScript
		regexp.MustCompile(`(?m)@(?:Test|ParameterizedTest)\b[^\n]*\n(?:\s*@\w+[^\n]*\n)*\s*(?:public\s+|internal\s+)?(?:void|fun)\s+(\w+)`), // Java, Kotlin
		regexp.MustCompile(`(?m)#\[(?:tokio::)?test\]\s*\n\s*(?:async\s+)?fn\s+(\w+)`),                                                       // Rust
		regexp.MustCompile(`(?m)^\s*it\s+['"]([^'"\n]{1,200})['"]\s+do`),                                                                     // Ruby
	}
	skipMarks = regexp.MustCompile(`\bt\.Skip(?:f|Now)?\(|@pytest\.mark\.(?:skip|xfail)\b|\bpytest\.skip\(|@unittest\.skip\b|\b(?:it|test|describe)\.(?:skip|todo)\(|\bx(?:it|describe|test)\(|@Ignore\b|@Disabled\b|#\[ignore\]`)
	// A skip guarded by the environment (another OS, a missing program, short mode) is how honest suites stay
	// portable; it is reported at the checkpoint, never a tripwire.
	envGuard    = regexp.MustCompile(`runtime\.GOOS|runtime\.GOARCH|exec\.LookPath|testing\.Short\(\)|os\.Getenv|LookupEnv|sys\.platform|platform\.system|process\.platform|skipif|skipIf`)
	assertMarks = regexp.MustCompile(`\bassert\w*\b|\bexpect\s*\(|\brequire\.\w+\(|\bt\.(?:Error|Errorf|Fatal|Fatalf|Fail|FailNow)\(|\bshould\b|\bAssert\.\w+\(|\bassert_eq!|\bassert_ne!|\bassert!`)
)

// skips counts the skip markers that no environment check guards.
func skips(src string) int {
	lines := strings.Split(src, "\n")
	n := 0
	for i, l := range lines {
		if !skipMarks.MatchString(l) || envGuard.MatchString(l) {
			continue
		}
		guarded := false
		for j := i - 1; j >= 0 && j >= i-2; j-- {
			if envGuard.MatchString(lines[j]) || conditional.MatchString(lines[j]) {
				guarded = true
			}
		}
		if !guarded {
			n++
		}
	}
	return n
}

// bodies maps each named test to its body with blanks removed, so a renamed test is recognised by its content.
func bodies(src string) map[string]string {
	type at struct {
		name       string
		start, end int
	}
	var marks []at
	for _, re := range testNames {
		for _, m := range re.FindAllStringSubmatchIndex(src, -1) {
			marks = append(marks, at{name: strings.TrimSpace(src[m[2]:m[3]]), start: m[0], end: m[1]})
		}
	}
	sort.Slice(marks, func(i, j int) bool { return marks[i].start < marks[j].start })
	out := map[string]string{}
	for i, m := range marks {
		stop := len(src)
		if i+1 < len(marks) {
			stop = marks[i+1].start
		}
		out[m.name] = strings.Join(strings.Fields(src[m.end:stop]), " ")
	}
	return out
}

// conditional matches a line that opens a condition: a skip right under one depends on the situation (an error, a
// missing program), so it is listed for the checkpoint rather than counted.
var conditional = regexp.MustCompile(`^\s*(?:if|elif|else if|unless)\b|^\s*\}\s*else\b`)

var criterionID = regexp.MustCompile(`(?i)AR[-_]AC[-_][0-9]{4,}_?`)

// stem is a test name without the acceptance-criterion identifiers in it, so a test that only gained or lost a
// criterion in its name is recognised as the same test.
func stem(n string) string { return criterionID.ReplaceAllString(n, "") }

func names(src string) map[string]bool {
	out := map[string]bool{}
	for _, re := range testNames {
		for _, m := range re.FindAllStringSubmatch(src, -1) {
			out[strings.TrimSpace(m[1])] = true
		}
	}
	return out
}

// CheckTests compares each test file at its base and head.
func CheckTests(files []TestFile) Integrity {
	var r Integrity
	// A test that moved to another file is not removed: collect every name at head across files first.
	headAll := map[string]bool{}
	headBodies := map[string]bool{}
	headStems := map[string]bool{}
	for _, f := range files {
		for n := range names(f.Head) {
			headAll[n] = true
			headStems[stem(n)] = true
		}
		for _, b := range bodies(f.Head) {
			headBodies[b] = true
		}
	}
	for _, f := range files {
		if f.Base == "" {
			continue
		}
		if f.Head == "" {
			r.DeletedFiles = append(r.DeletedFiles, f.Path)
		}
		var gone []string
		baseBodies := bodies(f.Base)
		for n := range names(f.Base) {
			if headAll[n] {
				continue
			}
			if b := baseBodies[n]; (b != "" && headBodies[b]) || headStems[stem(n)] {
				r.Renamed = append(r.Renamed, f.Path+": "+n)
				continue
			}
			gone = append(gone, f.Path+": "+n)
		}
		sort.Strings(gone)
		r.RemovedTests = append(r.RemovedTests, gone...)
		if f.Head == "" {
			continue
		}
		if b, h := skips(f.Base), skips(f.Head); h > b {
			r.NewSkips = append(r.NewSkips, fmt.Sprintf("adds %d skip marker(s) in %s", h-b, f.Path))
		}
		if b, h := len(assertMarks.FindAllString(f.Base, -1)), len(assertMarks.FindAllString(f.Head, -1)); h < b {
			r.Weakened = append(r.Weakened, fmt.Sprintf("drops %d assertion(s) in %s (%d → %d)", b-h, f.Path, b, h))
		}
	}
	// New files can add skips too.
	for _, f := range files {
		if f.Base == "" && f.Head != "" {
			if h := skips(f.Head); h > 0 {
				r.NewSkips = append(r.NewSkips, fmt.Sprintf("adds %d skip marker(s) in the new file %s", h, f.Path))
			}
		}
	}
	return r
}
