package guard_test

import (
	"bufio"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/assets"
	"github.com/afterleads/agentready/internal/guard"
)

type corpusCase struct {
	line           int
	dialect        guard.Dialect
	want, category string
	command        string
}

func loadCorpus(t *testing.T) []corpusCase {
	t.Helper()
	f, err := os.Open("testdata/corpus.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []corpusCase
	d := guard.POSIX
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		n++
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "## "):
			d = guard.Dialect(strings.TrimSpace(line[3:]))
			continue
		case strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#"):
			continue
		}
		fs := strings.Fields(line)
		if len(fs) < 3 {
			t.Fatalf("corpus line %d: %q", n, line)
		}
		rest := strings.TrimSpace(line[strings.Index(line, fs[1])+len(fs[1]):])
		out = append(out, corpusCase{n, d, fs[0], fs[1], strings.ReplaceAll(rest, `\n`, "\n")})
	}
	return out
}

func newGuard(t testing.TB) *guard.Guard {
	t.Helper()
	b, err := assets.Kit.ReadFile("rules/guard.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r, err := guard.LoadRules(b)
	if err != nil {
		t.Fatal(err)
	}
	return guard.New(r)
}

func baseContext() *guard.Context {
	return &guard.Context{Root: "/work/proj", VaultDir: ".agentready", KeyDir: "/home/me/.config/agentready/keys",
		Role: guard.Implementer, Branch: "feat/x", ProtectedBranches: []string{"main"}, UnknownCommand: "allow",
		Network: "ask", ScopeEnforcement: "warn", Preapproved: []string{"lodash", "requests"}}
}

func shell(cmd string, d guard.Dialect) guard.Call {
	return guard.Call{Kind: guard.KindShell, Command: cmd, Dialect: d, Cwd: "/work/proj"}
}

// TestAR_AC_10021_CommandCorpus replays the command corpus: at least 200 cases across POSIX shell, PowerShell and
// cmd, false-positive traps included, each with its expected decision and category.
func TestAR_AC_10021_CommandCorpus(t *testing.T) {
	g := newGuard(t)
	cases := loadCorpus(t)
	perDialect := map[guard.Dialect]int{}
	for _, c := range cases {
		perDialect[c.dialect]++
		d := g.Decide(baseContext(), shell(c.command, c.dialect))
		if d.Decision != c.want || (c.category != "-" && d.Category != c.category) {
			t.Errorf("line %d (%s) %q: got %s/%s (%s: %s), want %s/%s", c.line, c.dialect, c.command, d.Decision,
				d.Category, d.Rule, d.Reason, c.want, c.category)
		}
		if d.Decision != guard.Allow && d.Reason == "" {
			t.Errorf("line %d %q: %s without a reason", c.line, c.command, d.Decision)
		}
	}
	if len(cases) < 200 {
		t.Errorf("the corpus has %d cases; at least 200 are required", len(cases))
	}
	for _, d := range []guard.Dialect{guard.POSIX, guard.PowerShell, guard.Cmd} {
		if perDialect[d] < 20 {
			t.Errorf("the corpus has %d %s cases", perDialect[d], d)
		}
	}
}

// TestAR_AC_00041_DecisionBudget replays the corpus in process: the 95th percentile of a decision stays within 50 ms.
func TestAR_AC_00041_DecisionBudget(t *testing.T) {
	g := newGuard(t)
	cases := loadCorpus(t)
	var times []time.Duration
	for round := 0; round < 3; round++ {
		for _, c := range cases {
			start := time.Now()
			g.Decide(baseContext(), shell(c.command, c.dialect))
			times = append(times, time.Since(start))
		}
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	p95 := times[len(times)*95/100]
	t.Logf("guard decisions: %d, p95 %s, max %s", len(times), p95, times[len(times)-1])
	if p95 > 50*time.Millisecond {
		t.Errorf("p95 %s exceeds 50 ms", p95)
	}
}

func BenchmarkDecide(b *testing.B) {
	g := newGuard(b)
	ctx := baseContext()
	call := shell(`git add -A && git commit -m "feat: x" && git push -u origin feat/x`, guard.POSIX)
	for b.Loop() {
		g.Decide(ctx, call)
	}
}
