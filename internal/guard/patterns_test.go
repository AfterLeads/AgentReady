package guard

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestPatternsCompile: every pattern that is compiled on first use compiles.
func TestPatternsCompile(t *testing.T) {
	if len(patterns) < 20 {
		t.Fatalf("only %d patterns are listed", len(patterns))
	}
	for _, p := range patterns {
		if _, err := regexp.Compile(p.text); err != nil {
			t.Error(err)
		}
	}
}

func TestBraceExpansion(t *testing.T) {
	for in, want := range map[string]string{
		"a{b,c}d":    "abd acd",
		"{rm,-rf,x}": "rm -rf x",
		"{a,b{c,d}}": "a bc bd",
		"{x}":        "{x}",
		"{,.bak}":    " .bak",
		"{a,b":       "{a,b",
		"plain":      "plain",
		"{x}{a,b}":   "{x}a {x}b",
	} {
		if got := strings.Join(expandBraces(in), " "); got != want {
			t.Errorf("%s: got %q, want %q", in, got, want)
		}
	}
	if n := len(expandBraces(strings.Repeat("{a,b}", 50))); n > 5000 {
		t.Errorf("a long expansion has %d words", n)
	}
}

func TestGlobsMeet(t *testing.T) {
	for _, c := range []struct {
		shell, pattern string
		want           bool
	}{
		{".agentready/con*.yaml", ".agentready/config.yaml", true},
		{".agentready/*.yaml", ".agentready/config.yaml", true},
		{".agentread?/config.yaml", ".agentready/config.yaml", true},
		{".agentready/[bc]onfig.yaml", ".agentready/config.yaml", true},
		{".git/h*/*", ".git/hooks/**", true},
		{"src/*.go", ".git/**", false},
		{".agentready/plans/*/plan.md", ".agentready/plans/*/revisions/**", false},
		{".agentready/plans/*/r*/x", ".agentready/plans/*/revisions/**", true},
	} {
		if got := globsMeet(c.shell, c.pattern); got != c.want {
			t.Errorf("%s and %s: got %v, want %v", c.shell, c.pattern, got, c.want)
		}
	}
}

// TestVariablesAndSubstitutionsOnTheLine: what the lexer records and the analysis fills in.
func TestVariablesAndSubstitutionsOnTheLine(t *testing.T) {
	programs := func(cmd string, d Dialect) []string {
		segs, err := Analyze(cmd, d)
		if err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
		var out []string
		for _, s := range segs {
			out = append(out, strings.TrimSpace(s.Program+" "+strings.Join(s.Args, " ")))
		}
		return out
	}
	for _, c := range []struct {
		d         Dialect
		cmd, want string
	}{
		{POSIX, `a=x; echo '$a' "$a"`, "echo $a x"},
		{POSIX, `prog ${a:-dflt}`, "prog dflt"},
		{POSIX, `prog $(printf '%s-%s' a b)`, "prog a-b"},
		{POSIX, `f=a; f=b; prog $f`, "prog b"},
		{PowerShell, `$a = 'x'; prog $a`, "prog x"},
		{PowerShell, `Set-Variable a z; prog $a`, "prog z"},
		{Cmd, `set A=z& call prog %A%`, "prog z"},
	} {
		if got := programs(c.cmd, c.d); !slices.Contains(got, c.want) {
			t.Errorf("%s: %q lacks %q", c.cmd, got, c.want)
		}
	}
	if got := programs(`x=1; echo '$x'`, POSIX); slices.Contains(got, "echo 1") {
		t.Errorf("a quoted variable was filled in: %q", got)
	}
}
