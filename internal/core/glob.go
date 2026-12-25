package core

import (
	"path"
	"strings"
)

// GlobMatch reports whether a slash-separated path matches a pattern. A "**" segment matches zero or more whole
// segments; every other segment is matched with path.Match. A pattern ending in "/" matches everything below it.
func GlobMatch(pattern, name string) bool {
	pattern = strings.TrimPrefix(strings.TrimSpace(pattern), "./")
	name = strings.TrimPrefix(name, "./")
	if strings.HasSuffix(pattern, "/") {
		pattern += "**"
	}
	return matchSegs(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

// matchSegs matches the segments of a pattern against those of a path. Only the last "**" seen is ever tried again with
// one more segment: what an earlier one could still take, the later one can take too. So the work grows with the
// product of the two lengths, however many "**" a pattern holds.
func matchSegs(pat, name []string) bool {
	p, n := 0, 0
	star, from := -1, 0 // the last "**" and the first segment it does not take yet
	for n < len(name) {
		if p < len(pat) && pat[p] == "**" {
			star, from = p, n
			p++
			continue
		}
		if p < len(pat) {
			if ok, err := path.Match(pat[p], name[n]); err == nil && ok {
				p, n = p+1, n+1
				continue
			}
		}
		if star < 0 {
			return false
		}
		from++
		p, n = star+1, from
	}
	for p < len(pat) && pat[p] == "**" {
		p++
	}
	return p == len(pat)
}

// GlobAny reports whether the path matches any of the patterns.
func GlobAny(patterns []string, name string) bool {
	for _, p := range patterns {
		if GlobMatch(p, name) {
			return true
		}
	}
	return false
}
