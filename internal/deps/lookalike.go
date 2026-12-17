package deps

import (
	"embed"
	"strings"
	"sync"
)

// Look-alike package names: a name one small step from a popular package (a typo, other separators, a look-alike
// letter, an added word such as "js" or "py"). That is how typosquatting works, and how a name an assistant made up
// can lead to a package someone registered to catch it. The popular names ship with AgentReady, so the check works
// offline; deps.lookalike_protect adds the project's own names and deps.lookalike_ignore leaves names alone.

//go:embed popular/*.txt
var popularFS embed.FS

// Ecosystems with a list of popular names. Go module paths name their owner, so they are not checked.
const (
	Npm   = "npm"
	PyPI  = "pypi"
	Cargo = "cargo"
)

// Lookalike says how a name resembles a popular package.
type Lookalike struct {
	Name   string `json:"name"`
	Target string `json:"target"`
	How    string `json:"how"` // typo, separators, letters or affix
}

// Text says it in words.
func (l Lookalike) Text() string {
	how := map[string]string{
		"typo":       "one letter added, removed, changed or swapped",
		"separators": "only the separators differ",
		"letters":    "a look-alike letter",
		"affix":      "a word added to the name",
	}[l.How]
	return l.Name + " looks like the popular package " + l.Target + " (" + how + ")"
}

// affixes are words added to a popular name to make a convincing fake.
var affixes = []string{"js", "node", "py", "python", "lib", "rs", "official", "dev"}

var (
	popularOnce sync.Once
	popular     map[string][]string
)

func popularNames(eco string) []string {
	popularOnce.Do(func() {
		popular = map[string][]string{}
		for _, e := range []string{Npm, PyPI, Cargo} {
			b, err := popularFS.ReadFile("popular/" + e + ".txt")
			if err != nil {
				continue
			}
			for _, l := range strings.Split(string(b), "\n") {
				if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
					popular[e] = append(popular[e], strings.ToLower(l))
				}
			}
		}
	})
	return popular[eco]
}

// EcosystemOf names the ecosystem of a package manager program, or "" when it has no list.
func EcosystemOf(program string) string {
	switch program {
	case "npm", "pnpm", "yarn", "bun", "npx", "bunx":
		return Npm
	case "pip", "pip3", "uv", "uvx", "poetry", "pdm", "rye", "pipx":
		return PyPI
	case "cargo":
		return Cargo
	}
	return ""
}

// squash takes out case and separators, as registries compare names.
func squash(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch r {
		case '-', '_', '.', '@', '/':
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// letters replaces look-alike letters with the letter they imitate.
func letters(name string) string {
	s := strings.NewReplacer("rn", "m", "vv", "w", "cl", "d").Replace(squash(name))
	return strings.Map(func(r rune) rune {
		switch r {
		case '0':
			return 'o'
		case '1', 'i', '|':
			return 'l'
		case '5':
			return 's'
		case '3':
			return 'e'
		}
		return r
	}, s)
}

// within1 reports whether a and b are one edit apart: a letter added, removed or changed, or two neighbours swapped.
func within1(a, b []rune) bool {
	if a2, b2 := len(a), len(b); a2-b2 > 1 || b2-a2 > 1 {
		return false
	}
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	if i == len(a) && i == len(b) {
		return false // the same
	}
	switch {
	case len(a) == len(b):
		if string(a[i+1:]) == string(b[i+1:]) {
			return true
		}
		return i+1 < len(a) && a[i] == b[i+1] && a[i+1] == b[i] && string(a[i+2:]) == string(b[i+2:])
	case len(a) > len(b):
		return string(a[i+1:]) == string(b[i:])
	default:
		return string(a[i:]) == string(b[i+1:])
	}
}

func hasAffix(name, target string) bool {
	n, t := squash(name), squash(target)
	if len(t) < 4 {
		return false
	}
	for _, a := range affixes {
		if strings.TrimPrefix(n, a) == t && strings.HasPrefix(n, a) || strings.TrimSuffix(n, a) == t && strings.HasSuffix(n, a) {
			return true
		}
	}
	return false
}

// pyName is a Python project name as PyPI compares it.
func pyName(s string) string {
	return strings.NewReplacer("_", "-", ".", "-").Replace(strings.ToLower(s))
}

// FindLookalike reports the popular (or protected) package a name resembles. A name that is popular itself,
// protected or ignored is not a look-alike.
func FindLookalike(eco, name string, protect, ignore []string) (Lookalike, bool) {
	list := popularNames(eco)
	if len(list) == 0 || name == "" {
		return Lookalike{}, false
	}
	lower := strings.ToLower(name)
	if eco == PyPI {
		lower = pyName(name)
	}
	for _, i := range ignore {
		if strings.EqualFold(i, name) {
			return Lookalike{}, false
		}
	}
	own := map[string]bool{}
	for _, p := range protect {
		own[strings.ToLower(p)] = true
	}
	targets := append([]string{}, list...)
	for _, t := range list {
		if t == lower || (eco == PyPI && pyName(t) == lower) {
			return Lookalike{}, false
		}
	}
	for p := range own {
		if p == lower {
			return Lookalike{}, false
		}
		targets = append(targets, p)
	}
	sq, lk := squash(lower), letters(lower)
	chars := []rune(sq)
	rank := map[string]int{"separators": 0, "letters": 1, "affix": 2, "typo": 3}
	var best Lookalike
	found := false
	for _, t := range targets {
		how := ""
		switch {
		case squash(t) == sq:
			if eco == Npm { // crates.io and PyPI treat these as one name
				how = "separators"
			}
		case letters(t) == lk:
			how = "letters"
		case hasAffix(lower, t):
			how = "affix"
		default:
			// short names are one letter from many others, so only longer ones count as typos
			if tc := []rune(squash(t)); len(tc) >= 5 && len(chars) >= 5 && within1(chars, tc) {
				how = "typo"
			}
		}
		if how != "" && (!found || rank[how] < rank[best.How] || rank[how] == rank[best.How] && t < best.Target) {
			best, found = Lookalike{Name: name, Target: t, How: how}, true
		}
	}
	return best, found
}
