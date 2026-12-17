package deps

import "testing"

// TestAR_AC_01309_LookalikePackageNamesAreFound: a name one small step from a popular package is found, with how it
// resembles it; popular, protected and ignored names are not.
func TestAR_AC_01309_LookalikePackageNamesAreFound(t *testing.T) {
	for _, c := range []struct{ eco, name, target, how string }{
		{PyPI, "reqeusts", "requests", "typo"},
		{PyPI, "requestss", "requests", "typo"},
		{Npm, "lodahs", "lodash", "typo"},
		{Npm, "l0dash", "lodash", "letters"},
		{Npm, "lodash-js", "lodash", "affix"},
		{Npm, "types-node", "@types/node", "separators"},
		{Cargo, "serde_jsom", "serde_json", "typo"},
		{Npm, "my-cornpany-ui", "my-company-ui", "letters"},
	} {
		got, ok := FindLookalike(c.eco, c.name, []string{"my-company-ui"}, nil)
		if !ok || got.Target != c.target || got.How != c.how {
			t.Errorf("%s %s: %+v %v, want %s by %s", c.eco, c.name, got, ok, c.target, c.how)
		}
	}
	for _, c := range []struct{ eco, name string }{
		{PyPI, "requests"}, {PyPI, "Requests"}, {PyPI, "python_dateutil"}, {Npm, "lodash"}, {Npm, "my-company-ui"},
		{Npm, "zod"}, {Npm, "left-pad-x"}, {"", "requests"}, {PyPI, "reqeusts-ignored"},
	} {
		if got, ok := FindLookalike(c.eco, c.name, []string{"my-company-ui"}, []string{"reqeusts-ignored"}); ok {
			t.Errorf("%s %s is no look-alike: %+v", c.eco, c.name, got)
		}
	}
	if _, ok := FindLookalike(PyPI, "reqeusts", nil, []string{"REQEUSTS"}); ok {
		t.Error("an ignored name is left alone")
	}
	if got, _ := FindLookalike(PyPI, "reqeusts", nil, nil); got.Text() != "reqeusts looks like the popular package requests (one letter added, removed, changed or swapped)" {
		t.Errorf("text: %s", got.Text())
	}
}

func TestWithin1(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"abcde", "abcde", false}, {"abcde", "abdce", true}, {"abcde", "abcdef", true}, {"abcde", "bcde", true},
		{"abcde", "abxde", true}, {"abcde", "axcxe", false}, {"abcde", "abc", false}} {
		if got := within1([]rune(c.a), []rune(c.b)); got != c.want {
			t.Errorf("%s %s: %v", c.a, c.b, got)
		}
	}
}
