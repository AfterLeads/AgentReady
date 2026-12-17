package deps

import (
	"strings"
	"testing"
)

// TestAR_AC_01341_OSVHelpersCoverEveryBranch: the smaller pieces behind the OSV check and the package guard read
// every case: the ecosystem of each package manager program, the names a record lists, a summary taken from the
// details and cut at 200 characters, a record that is not JSON, pre-release ordering, uv's inline sources and a
// manifest AgentReady does not read.
func TestAR_AC_01341_OSVHelpersCoverEveryBranch(t *testing.T) {
	for program, want := range map[string]string{"npm": Npm, "bunx": Npm, "uv": PyPI, "pipx": PyPI, "cargo": Cargo, "go": ""} {
		if got := EcosystemOf(program); got != want {
			t.Errorf("EcosystemOf(%q) = %q, want %q", program, got, want)
		}
	}

	r, err := ParseRecord([]byte(`{"id":"MAL-1","details":"` + strings.Repeat("x", 250) + `\nmore","affected":[` +
		`{"package":{"ecosystem":"PyPI","name":"Foo_Bar"}},{"package":{"ecosystem":"npm","name":"left"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.Names(), " "); got != "PyPI/foo-bar npm/left" {
		t.Errorf("Names() = %q", got)
	}
	a := r.Advisory()
	if !a.Malicious || !strings.HasSuffix(a.Summary, "…") || len(a.Summary) != 200+len("…") {
		t.Errorf("Advisory() = %+v", a)
	}
	if _, err := ParseRecord([]byte("not json")); err == nil {
		t.Error("a record that is not JSON was read")
	}

	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"1.0.0-alpha.1", "1.0.0-alpha", 1},
		{"1.0.0-alpha.1", "1.0.0-alpha.beta", -1},
		{"1.0.0-beta", "1.0.0-alpha.1", 1},
		{"1.0.0-beta.2", "1.0.0-beta.11", -1},
		{"1.0.0-beta.11", "1.0.0-beta.2", 1},
		{"1.0.0-rc.1", "1.0.0-rc.1", 0},
		{"1.0.0+build", "1.0.0", 0},
		{"2.0.0", "1.9.9", 1},
		{"1.0.0", "1.0.0-rc.1", 1},
		{"1.0.0-rc.1", "1.0.0", -1},
		{"junk", "1.0.0", 0},
	} {
		if got := CompareSemver(c.a, c.b); got != c.want {
			t.Errorf("CompareSemver(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}

	for src, want := range map[string]string{
		`{ registry = "https://pypi.org/simple" }`: "https://pypi.org/simple",
		`{ git = "https://example.com/r.git" }`:    "git+https://example.com/r.git",
		`{ editable = "." }`:                       "file:.",
		`{ workspace = true }`:                     `{ workspace = true }`,
		"https://files.example/x.tar.gz":           "https://files.example/x.tar.gz",
	} {
		if got := inlineSource(src); got != want {
			t.Errorf("inlineSource(%q) = %q, want %q", src, got, want)
		}
	}

	if _, err := Parse("Makefile", []byte("all:")); err == nil || !strings.Contains(err.Error(), "is not a manifest AgentReady reads") {
		t.Errorf("an unknown manifest gave %v", err)
	}
	if got := nonNil[int](nil); got == nil || len(got) != 0 {
		t.Errorf("nonNil(nil) = %#v", got)
	}
}
