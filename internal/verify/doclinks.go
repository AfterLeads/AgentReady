package verify

import (
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// BuiltinDocsLinks is the run of a gate that checks the documentation's links with DocLinks.
const BuiltinDocsLinks = "builtin:docs-links"

// BrokenLink is a relative Markdown link whose file or anchor does not resolve.
type BrokenLink struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Target string `json:"target"`
	Reason string `json:"reason"`
}

// String is "file:line: target: reason".
func (b BrokenLink) String() string {
	return b.File + ":" + strconv.Itoa(b.Line) + ": " + b.Target + ": " + b.Reason
}

var (
	inlineLinkRE = regexp.MustCompile(`!?\[[^\]]*\]\(\s*(<[^>]*>|[^)\s]+)(?:\s+(?:"[^"]*"|'[^']*'|\([^)]*\)))?\s*\)`)
	refDefRE     = regexp.MustCompile(`^\s{0,3}\[[^\]]+\]:\s*(<[^>]*>|\S+)`)
	headingRE    = regexp.MustCompile(`^\s{0,3}(#{1,6})\s+(.*?)(?:\s+#+)?\s*$`)
	htmlIDRE     = regexp.MustCompile(`(?i)<[a-z][^>]*\s(?:id|name)\s*=\s*["']([^"']+)["']`)
	schemeRE     = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
	fenceRE      = regexp.MustCompile("^\\s{0,3}(`{3,}|~{3,})")
	codeSpanRE   = regexp.MustCompile("`+[^`]*`+")
	mdLinkTextRE = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	htmlTagRE    = regexp.MustCompile(`<[^>]+>`)
)

// DocLinks checks the relative links and anchors of Markdown files. docs maps each file's path,
// relative to the repository root with forward slashes, to its content; exists reports whether a path relative to the
// root exists (a file or a directory). Links with a scheme (https:, mailto:) or a protocol-relative host are not
// checked, nor are links inside fenced code blocks or code spans. An anchor is checked only in a Markdown file of docs:
// against its headings as GitHub names them (lower case, punctuation dropped, spaces as hyphens, -1, -2 for repeats)
// and against explicit id or name attributes.
func DocLinks(docs map[string][]byte, exists func(string) bool) []BrokenLink {
	anchors := map[string]map[string]bool{}
	anchorsOf := func(file string) map[string]bool {
		if a, ok := anchors[file]; ok {
			return a
		}
		a := Anchors(docs[file])
		anchors[file] = a
		return a
	}
	files := make([]string, 0, len(docs))
	for f := range docs {
		files = append(files, f)
	}
	sort.Strings(files)
	var out []BrokenLink
	for _, file := range files {
		for _, l := range links(docs[file]) {
			target := l.target
			if target == "" || schemeRE.MatchString(target) || strings.HasPrefix(target, "//") {
				continue
			}
			p, frag, _ := strings.Cut(target, "#")
			if q, _, found := strings.Cut(p, "?"); found {
				p = q
			}
			if dec, err := url.PathUnescape(p); err == nil {
				p = dec
			}
			resolved := file
			if p != "" {
				if strings.HasPrefix(p, "/") {
					resolved = path.Clean(strings.TrimLeft(p, "/"))
				} else {
					resolved = path.Join(path.Dir(file), p)
				}
				if resolved == ".." || strings.HasPrefix(resolved, "../") {
					out = append(out, BrokenLink{file, l.line, target, "points outside the repository"})
					continue
				}
				if _, ok := docs[resolved]; !ok && !exists(resolved) {
					out = append(out, BrokenLink{file, l.line, target, "no file " + resolved})
					continue
				}
			}
			if frag == "" {
				continue
			}
			if _, ok := docs[resolved]; !ok {
				continue // anchors are checked in Markdown files only
			}
			if dec, err := url.PathUnescape(frag); err == nil {
				frag = dec
			}
			if !anchorsOf(resolved)[strings.ToLower(frag)] {
				out = append(out, BrokenLink{file, l.line, target, "no heading or anchor #" + frag + " in " + resolved})
			}
		}
	}
	return out
}

type link struct {
	line   int
	target string
}

// links lists the link targets of a Markdown file outside fenced code blocks and code spans.
func links(data []byte) []link {
	var out []link
	fence := ""
	for i, line := range strings.Split(string(data), "\n") {
		if m := fenceRE.FindStringSubmatch(line); m != nil {
			switch {
			case fence == "":
				fence = m[1]
			case m[1][0] == fence[0] && len(m[1]) >= len(fence):
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		line = codeSpanRE.ReplaceAllString(line, "")
		if m := refDefRE.FindStringSubmatch(line); m != nil {
			out = append(out, link{i + 1, strings.Trim(m[1], "<>")})
			continue
		}
		for _, m := range inlineLinkRE.FindAllStringSubmatch(line, -1) {
			out = append(out, link{i + 1, strings.Trim(m[1], "<>")})
		}
	}
	return out
}

// Anchors lists, in lower case, the anchors a Markdown file defines: GitHub's heading identifiers and explicit id or
// name attributes.
func Anchors(data []byte) map[string]bool {
	out := map[string]bool{}
	seen := map[string]int{}
	fence := ""
	for _, line := range strings.Split(string(data), "\n") {
		if m := fenceRE.FindStringSubmatch(line); m != nil {
			switch {
			case fence == "":
				fence = m[1]
			case m[1][0] == fence[0] && len(m[1]) >= len(fence):
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		for _, m := range htmlIDRE.FindAllStringSubmatch(line, -1) {
			out[strings.ToLower(m[1])] = true
		}
		m := headingRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		slug := Slug(m[2])
		if n, dup := seen[slug]; dup {
			seen[slug] = n + 1
			slug += "-" + strconv.Itoa(n+1)
		} else {
			seen[slug] = 0
		}
		out[slug] = true
	}
	return out
}

// Slug is the identifier GitHub gives a heading: its text without markup, in lower case, with every character other
// than a letter, a digit, a space, a hyphen or an underscore dropped and each space turned into a hyphen.
func Slug(heading string) string {
	text := mdLinkTextRE.ReplaceAllString(heading, "$1")
	text = htmlTagRE.ReplaceAllString(text, "")
	var b strings.Builder
	for _, r := range strings.ToLower(text) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || unicode.Is(unicode.Mn, r):
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	return b.String()
}
