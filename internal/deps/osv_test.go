package deps

import (
	"testing"
)

// TestAR_AC_01341_OSVRecordsMatchLockedVersions: an OSV record affects a locked version through its list of versions,
// a semantic-version range (introduced, fixed, last_affected, Go and Composer versions without their v), or a range
// that covers every version; a withdrawn record, another ecosystem, a fixed version and a range type it cannot
// compare affect nothing; PyPI names compare as PEP 503 says; a record without an id is an error.
func TestAR_AC_01341_OSVRecordsMatchLockedVersions(t *testing.T) {
	rec := func(s string) Record {
		t.Helper()
		r, err := ParseRecord([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	golang := rec(`{"id":"GO-2026-1","details":"first line\nsecond","affected":[{"package":{"ecosystem":"Go","name":"golang.org/x/net"},
		"ranges":[{"type":"SEMVER","events":[{"introduced":"0"},{"fixed":"0.23.0"},{"introduced":"0.30.0"},{"last_affected":"0.31.2"}]}]}]}`)
	for v, want := range map[string]bool{"v0.1.0": true, "v0.23.0": false, "v0.29.9": false, "v0.30.0": true, "v0.31.2": true, "v0.31.3": false,
		"v0.23.0-rc.1": true} {
		if got := golang.Affects(Package{Ecosystem: EcoGo, Name: "golang.org/x/net", Version: v}); got != want {
			t.Errorf("Go %s: %v, want %v", v, got, want)
		}
	}
	if golang.Advisory().Summary != "first line" || golang.Affects(Package{Ecosystem: EcoNpm, Name: "golang.org/x/net", Version: "0.1.0"}) {
		t.Fatal("summary from details, or another ecosystem matched")
	}
	py := rec(`{"id":"PYSEC-1","affected":[{"package":{"ecosystem":"PyPI","name":"Some_Pkg"},"versions":["1.0","1.1"],
		"ranges":[{"type":"ECOSYSTEM","events":[{"introduced":"1.0"},{"fixed":"1.2"}]}]}]}`)
	if !py.Affects(Package{Ecosystem: EcoPyPI, Name: "some-pkg", Version: "1.1"}) || py.Affects(Package{Ecosystem: EcoPyPI, Name: "some.pkg", Version: "1.1.5"}) {
		t.Fatal("PyPI: listed versions decide; an unlisted one is not guessed")
	}
	mal := rec(`{"id":"MAL-2026-7","affected":[{"package":{"ecosystem":"RubyGems","name":"rest-clint"},"ranges":[{"type":"ECOSYSTEM","events":[{"introduced":"0"}]}]}]}`)
	if !mal.Affects(Package{Ecosystem: EcoRubyGems, Name: "rest-clint", Version: "9.9.9.beta"}) || !mal.Advisory().Malicious {
		t.Fatal("a malicious record covers every version")
	}
	gone := rec(`{"id":"GHSA-x","withdrawn":"2026-01-01T00:00:00Z","affected":[{"package":{"ecosystem":"npm","name":"a"},"versions":["1.0.0"]}]}`)
	if gone.Affects(Package{Ecosystem: EcoNpm, Name: "a", Version: "1.0.0"}) {
		t.Fatal("a withdrawn record matched")
	}
	php := rec(`{"id":"GHSA-p","affected":[{"package":{"ecosystem":"Packagist","name":"Vendor/Pkg"},"versions":["2.0.0"]},
		{"package":{"ecosystem":"npm","name":"g"},"ranges":[{"type":"GIT","events":[{"introduced":"0"},{"fixed":"abc123"}]}]}]}`)
	if !php.Affects(Package{Ecosystem: EcoPackagist, Name: "vendor/pkg", Version: "v2.0.0"}) || php.Affects(Package{Ecosystem: EcoNpm, Name: "g", Version: "1.0.0"}) {
		t.Fatal("Composer versions without v, and git ranges decide nothing")
	}
	if _, err := ParseRecord([]byte(`{"summary":"x"}`)); err == nil {
		t.Fatal("a record without an id was accepted")
	}
	for _, c := range []struct {
		a, b string
		want int
	}{{"1.0.0", "1.0.0-rc.1", 1}, {"1.0.0-alpha", "1.0.0-alpha.1", -1}, {"1.0.0-alpha.beta", "1.0.0-beta", -1}, {"1.0.0-2", "1.0.0-11", -1},
		{"1.0.0-rc.1", "1.0.0-alpha", 1}, {"0", "0.0.1", -1}, {"1.2", "1.2.0", 0}, {"1.0.0+build", "1.0.0", 0}} {
		if got := CompareSemver(c.a, c.b); got != c.want {
			t.Errorf("CompareSemver(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
