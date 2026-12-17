package checks

import (
	"strings"
	"testing"
)

// mem is a Source held in memory.
type mem map[string]string

func (m mem) Paths() []string {
	var out []string
	for p := range m {
		out = append(out, p)
	}
	return out
}

func (m mem) Size(p string) int64 { return int64(len(m[p])) }

func (m mem) Read(p string) ([]byte, bool) {
	s, ok := m[p]
	return []byte(s), ok
}

func defaults() Options {
	return Options{MaxKB: 1, Forbidden: []string{".env", "*.pem", "id_rsa"}, TextRules: TextRules,
		Ignore: []string{"vendor/**", "**/testdata/**"}}
}

func rules(fs []Finding) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.File+"="+f.Rule)
	}
	return strings.Join(out, " ")
}

func TestAR_AC_01320_FilesFindsForbiddenAndLargeFiles(t *testing.T) {
	src := mem{".env": "A=1\n", "certs/server.pem": "x\n", "deploy/id_rsa": "k\n", "big.bin": strings.Repeat("x", 2048),
		"vendor/huge.js": strings.Repeat("x", 4096), "ok.txt": "fine\n"}
	got := rules(Run(Files, src, defaults()))
	want := ".env=forbidden big.bin=large certs/server.pem=forbidden deploy/id_rsa=forbidden"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	o := defaults()
	o.MaxKB = 0
	if got := rules(Run(Files, mem{"big.bin": strings.Repeat("x", 4096)}, o)); got != "" {
		t.Fatalf("max_kb 0 should turn the size check off, got %q", got)
	}
}

func TestAR_AC_01321_ConflictsFindsMarkers(t *testing.T) {
	src := mem{
		"a.go":            "package a\n<<<<<<< HEAD\nx\n=======\ny\n>>>>>>> topic\n",
		"b.txt":           "start\n<<<<<<< ours\nleft open\n",
		"c.md":            "a quote: <<<<<<< inside a line is fine\n",
		"x/testdata/d.go": "<<<<<<< HEAD\n>>>>>>> t\n",
	}
	fs := Run(Conflicts, src, defaults())
	if got := rules(fs); got != "a.go=conflict-marker b.txt=conflict-marker" {
		t.Fatalf("got %q", got)
	}
	if fs[0].Line != 2 || fs[1].Line != 2 || !strings.Contains(fs[1].Message, "no end") {
		t.Fatalf("lines or messages are wrong: %+v", fs)
	}
}

func TestAR_AC_01322_PortabilityFindsNamesThatBreakOnSomePlatforms(t *testing.T) {
	src := mem{"README.md": "", "readme.md": "", "docs/aux.txt": "", "notes./a": "", "a:b.txt": "", "ok/name.go": "",
		strings.Repeat("d/", 101) + "f": ""}
	got := rules(Run(Portability, src, defaults()))
	for _, want := range []string{"readme.md=case-clash", "docs/aux.txt=reserved-name", "notes./a=trailing-dot-space",
		"a:b.txt=invalid-character", "=long-path"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %q", want, got)
		}
	}
	if strings.Contains(got, "ok/name.go") {
		t.Errorf("a portable name was reported: %q", got)
	}
}

func TestAR_AC_01323_TextFindsHygieneProblems(t *testing.T) {
	src := mem{
		"crlf.txt":   "a\r\nb\nc\n",
		"bom.txt":    "\xEF\xBB\xBFhello\n",
		"trail.py":   "x = 1  \ny = 2\n",
		"nonl.txt":   "no newline",
		"mixed.yaml": "a:\n\tb: 1\n  c: 2\n",
		"mixed.go":   "func f() {\n\tx()\n  // aligned\n}\n",
		"notes.md":   "line with a hard break  \n",
		"Makefile":   "all:\n\tgo build\n  # note\n",
		"bin.dat":    "\x00\x01 \n",
		"clean.txt":  "all good\n",
	}
	got := rules(Run(Text, src, defaults()))
	want := "bom.txt=bom crlf.txt=line-endings mixed.yaml=mixed-indent nonl.txt=final-newline trail.py=trailing-space"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	o := defaults()
	o.TextRules = []string{RuleBOM}
	if got := rules(Run(Text, src, o)); got != "bom.txt=bom" {
		t.Fatalf("only the chosen rules should run, got %q", got)
	}
}
