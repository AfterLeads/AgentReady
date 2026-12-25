package core

import (
	"math/rand"
	"path"
	"strings"
	"testing"
	"time"
)

// backtrackingMatch is the matcher GlobMatch had before: right, but exponential in the number of "**" segments. It is
// the reference the randomised test compares with, on inputs short enough for it.
func backtrackingMatch(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			rest := pat[1:]
			if len(rest) == 0 {
				return true
			}
			for i := 0; i <= len(name); i++ {
				if backtrackingMatch(rest, name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, err := path.Match(pat[0], name[0]); err != nil || !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}

// TestGlobMatchStaysFast: a pattern with many "**" segments is matched against a long path in well under a second,
// whether it matches or not (a scope pattern an agent writes cannot hang a command).
func TestGlobMatchStaysFast(t *testing.T) {
	pattern := strings.Repeat("**/a/", 30) + "b"
	name := strings.TrimSuffix(strings.Repeat("a/", 400), "/")
	start := time.Now()
	if GlobMatch(pattern, name) {
		t.Error("the path does not end in b")
	}
	if !GlobMatch(pattern, name+"/b") {
		t.Error("the path ends in b")
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("two matches took %s", d)
	}
}

// TestGlobMatchAgreesWithBacktracking compares the matcher with the old one on random short patterns and paths.
func TestGlobMatchAgreesWithBacktracking(t *testing.T) {
	rnd := rand.New(rand.NewSource(1)) //nolint:gosec // a fixed seed: the same cases on every run
	pats := []string{"**", "**", "*", "a", "b", "a*", "?", "[ab]", "[", "ab"}
	names := []string{"a", "b", "ab", "c", "", "**"}
	pick := func(from []string, n int) []string {
		out := make([]string, rnd.Intn(n+1))
		for i := range out {
			out[i] = from[rnd.Intn(len(from))]
		}
		return out
	}
	matched := 0
	for range 200000 {
		p, n := pick(pats, 6), pick(names, 6)
		want := backtrackingMatch(p, n)
		if got := matchSegs(p, n); got != want {
			t.Fatalf("pattern %q, path %q: got %v, want %v", strings.Join(p, "/"), strings.Join(n, "/"), got, want)
		}
		if want {
			matched++
		}
	}
	if matched < 1000 {
		t.Errorf("only %d random cases match; the comparison shows little", matched)
	}
}
