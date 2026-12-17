package toml

import (
	"strings"
	"testing"
)

// TestAR_AC_01347_TOMLReadsEscapesAndRefusesBrokenFiles: every escape TOML defines, line-ending backslashes in
// multi-line strings, raw multi-line strings, inline tables, quoted header keys and repeated arrays of tables read as
// TOML says; each kind of broken file is refused with its line number.
func TestAR_AC_01347_TOMLReadsEscapesAndRefusesBrokenFiles(t *testing.T) {
	src := `a = "\n\t\r\b\f\e\"\\é\U0001F600"
b = """\
   joined \"x\" """""
c = '''` + "\r\n" + `raw \n'''
d = { x = 1, y = 'z' }  # inline
[t."q".'r']
k = true
[[arr]]
[[arr]]
n = -2_000
`
	m, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if m["a"] != "\n\t\r\b\f\x1b\"\\é\U0001F600" || m["b"] != `joined "x" ""` || m["c"] != `raw \n` {
		t.Fatalf("strings %q %q %q", m["a"], m["b"], m["c"])
	}
	if m["d"].(map[string]any)["y"] != "z" || len(m["arr"].([]any)) != 2 ||
		m["t"].(map[string]any)["q"].(map[string]any)["r"].(map[string]any)["k"] != true {
		t.Fatalf("tables %v", m)
	}
	for _, bad := range []string{
		`a = "\`, `a = "\u12"`, `a = "\uZZZZ"`, `a = 'open`, "a = 'open\n'", `a = """open`, `a = """\q"""`,
		"a = 1\n[[a]]", "a = 1\n[a]", "[[t]\n", "[t] x", `["k]`, `a.'b = 1`, "a = { x = 1", "a = { x = 1 y = 2 }",
		"a = [1 2]", "a = 1\n[a.b]",
	} {
		if _, err := Parse([]byte(bad)); err == nil || !strings.HasPrefix(err.Error(), "line ") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
