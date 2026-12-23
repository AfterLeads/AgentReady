package lazy

import (
	"sort"
	"strings"
)

// Line is one line a change added to a source file.
type Line struct {
	Path string
	Num  int // 1-based
	Text string
}

// Mutant is one fault planted on purpose: a line with one operator swapped. Tests that still pass with it in place
// did not check what that line does.
type Mutant struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	From string `json:"from"`
	To   string `json:"to"`
	Text string `json:"text"` // the mutated line
}

// swaps are the operators a mutant changes, each into a value that breaks the logic. They are matched only outside
// string literals and with the spaces most formatters put around them, so a hyphen in a word is never touched.
var swaps = [][2]string{
	{" == ", " != "}, {" != ", " == "}, {" <= ", " > "}, {" >= ", " < "}, {" < ", " >= "}, {" > ", " <= "},
	{" && ", " || "}, {" || ", " && "}, {" + ", " - "}, {" - ", " + "},
	{"true", "false"}, {"false", "true"},
}

// commentPrefixes start lines that are comments in the common languages.
var commentPrefixes = []string{"//", "#", "/*", "*", "--", ";", "<!--"}

// Mutants plants at most max faults in the added lines, spread over the files and lines so that one long file does
// not take them all: the first swap of each line in turn, then the second, and so on.
func Mutants(lines []Line, max int) []Mutant {
	type site struct {
		l     Line
		swaps []Mutant
	}
	var sites []site
	for _, l := range lines {
		t := strings.TrimSpace(l.Text)
		if t == "" || hasPrefix(t, commentPrefixes) {
			continue
		}
		var ms []Mutant
		for _, sw := range swaps {
			if i := outsideStrings(l.Text, sw[0]); i >= 0 {
				if (sw[0] == "true" || sw[0] == "false") && !word(l.Text, i, len(sw[0])) {
					continue
				}
				ms = append(ms, Mutant{Path: l.Path, Line: l.Num, From: strings.TrimSpace(sw[0]), To: strings.TrimSpace(sw[1]),
					Text: l.Text[:i] + sw[1] + l.Text[i+len(sw[0]):]})
			}
		}
		if len(ms) > 0 {
			sites = append(sites, site{l, ms})
		}
	}
	sort.SliceStable(sites, func(i, j int) bool {
		if sites[i].l.Path != sites[j].l.Path {
			return sites[i].l.Path < sites[j].l.Path
		}
		return sites[i].l.Num < sites[j].l.Num
	})
	// Round-robin over files, then over lines, then over the swaps of a line.
	byFile := map[string][]site{}
	var files []string
	for _, s := range sites {
		if _, ok := byFile[s.l.Path]; !ok {
			files = append(files, s.l.Path)
		}
		byFile[s.l.Path] = append(byFile[s.l.Path], s)
	}
	var out []Mutant
	for depth := 0; len(out) < max; depth++ {
		added := false
		for line := 0; ; line++ {
			any := false
			for _, f := range files {
				ss := byFile[f]
				if line < len(ss) {
					any = true
					if depth < len(ss[line].swaps) && len(out) < max {
						out = append(out, ss[line].swaps[depth])
						added = true
					}
				}
			}
			if !any {
				break
			}
		}
		if !added {
			break
		}
	}
	return out
}

func hasPrefix(s string, ps []string) bool {
	for _, p := range ps {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// outsideStrings is the index of the first occurrence of sub outside "…", '…' and `…` literals, or -1.
func outsideStrings(s, sub string) int {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote != '`' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' || c == '`' {
			quote = c
			continue
		}
		if strings.HasPrefix(s[i:], sub) {
			return i
		}
	}
	return -1
}

func word(s string, i, n int) bool {
	isWord := func(b byte) bool {
		return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
	}
	return (i == 0 || !isWord(s[i-1])) && (i+n >= len(s) || !isWord(s[i+n]))
}
