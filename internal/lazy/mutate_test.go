package lazy

import (
	"strings"
	"testing"
)

func TestMutantsSwapOperatorsOutsideStringsAndSpreadOverFiles(t *testing.T) {
	lines := []Line{
		{Path: "a.go", Num: 3, Text: `	if n == 0 && ok {`},
		{Path: "a.go", Num: 4, Text: `	msg := "a == b"`},                          // only inside a string
		{Path: "a.go", Num: 5, Text: `	// x == y is a comment`},                   // a comment
		{Path: "a.go", Num: 6, Text: `	trueValue := isTrue(x)`},                   // true is part of a word
		{Path: "b.py", Num: 1, Text: `    return total + tax if paid else False`}, // Python False is not lower case: no swap
		{Path: "c.js", Num: 9, Text: `  const done = count >= limit || failed;`},
	}
	ms := Mutants(lines, 10)
	got := []string{}
	for _, m := range ms {
		got = append(got, m.Path+":"+m.From+">"+m.To)
	}
	want := "a.go:==>!=,b.py:+>-,c.js:>=><,a.go:&&>||,c.js:||>&&"
	if strings.Join(got, ",") != want {
		t.Fatalf("mutants %s, want %s", strings.Join(got, ","), want)
	}
	if ms[0].Text != `	if n != 0 && ok {` {
		t.Fatalf("mutated line %q", ms[0].Text)
	}
	if n := len(Mutants(lines, 2)); n != 2 {
		t.Fatalf("the cap: %d", n)
	}
	if n := len(Mutants([]Line{{Path: "x.go", Num: 1, Text: `	fmt.Println("hi")`}}, 5)); n != 0 {
		t.Fatalf("nothing to swap: %d", n)
	}
}
