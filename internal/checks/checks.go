// Package checks holds the repository checks the engine runs as built-in gates: file size and forbidden files,
// conflict markers, names that do not work on every platform, and text hygiene. Each check reads the project's
// files through a Source and reports findings; it changes nothing and makes no network call.
package checks

import (
	"bytes"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/afterleads/agentready/internal/core"
)

// The built-in gates of this package, as a gate's run names them.
const (
	Files       = "builtin:files"
	Conflicts   = "builtin:conflicts"
	Portability = "builtin:portability"
	Text        = "builtin:text"
)

// Builtins lists the gates of this package.
var Builtins = []string{Files, Conflicts, Portability, Text, Workflows}

// The text rules.
const (
	RuleLineEndings  = "line-endings"   // CRLF and LF mixed in one file
	RuleBOM          = "bom"            // a byte-order mark at the start
	RuleTrailing     = "trailing-space" // spaces or tabs at the end of a line
	RuleFinalNewline = "final-newline"  // the last line has no newline
	RuleMixedIndent  = "mixed-indent"   // lines indented with tabs and lines indented with spaces
)

// TextRules lists the text rules, in the order they are reported.
var TextRules = []string{RuleLineEndings, RuleBOM, RuleTrailing, RuleFinalNewline, RuleMixedIndent}

// Finding is one problem a check found.
type Finding struct {
	Check   string `json:"check"`
	Rule    string `json:"rule"`
	File    string `json:"file"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

// String is "file:line: rule: message".
func (f Finding) String() string {
	where := f.File
	if f.Line > 0 {
		where += ":" + strconv.Itoa(f.Line)
	}
	return where + ": " + f.Rule + ": " + f.Message
}

// Source gives a check the project's files: their paths relative to the root with forward slashes, their sizes and
// their content (read only when a check needs it).
type Source interface {
	Paths() []string
	Size(p string) int64
	Read(p string) ([]byte, bool)
}

// Options are the settings of the checks (the checks section of config.yaml).
type Options struct {
	MaxKB     int      // files larger than this are reported by builtin:files; 0 turns the size check off
	Forbidden []string // globs of files that must not be in the repository
	TextRules []string // the text rules builtin:text applies
	Ignore    []string // globs of files every check leaves alone
	// PinActions asks builtin:workflows for every action and reusable workflow pinned to a full commit hash.
	PinActions bool
}

// Run runs one built-in gate.
func Run(gate string, src Source, o Options) []Finding {
	var paths []string
	for _, p := range src.Paths() {
		if !core.GlobAny(o.Ignore, p) {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	var out []Finding
	switch gate {
	case Files:
		out = files(paths, src, o)
	case Conflicts:
		out = conflicts(paths, src)
	case Portability:
		out = portability(paths)
	case Text:
		out = text(paths, src, o.TextRules)
	case Workflows:
		out = workflows(paths, src, o.PinActions)
	}
	return out
}

func files(paths []string, src Source, o Options) []Finding {
	var out []Finding
	for _, p := range paths {
		if core.GlobAny(o.Forbidden, p) || core.GlobAny(o.Forbidden, path.Base(p)) {
			out = append(out, Finding{Check: Files, Rule: "forbidden", File: p, Message: "matches checks.files.forbidden; keep it out of the repository"})
			continue
		}
		if o.MaxKB > 0 {
			if n := src.Size(p); n > int64(o.MaxKB)*1024 {
				out = append(out, Finding{Check: Files, Rule: "large", File: p,
					Message: strconv.FormatInt((n+1023)/1024, 10) + " KB, more than checks.files.max_kb (" + strconv.Itoa(o.MaxKB) + ")"})
			}
		}
	}
	return out
}

// binary reports whether content looks binary: a NUL byte in its first 8000 bytes, as git decides.
func binary(b []byte) bool {
	if len(b) > 8000 {
		b = b[:8000]
	}
	return bytes.IndexByte(b, 0) >= 0
}

func lines(b []byte) []string { return strings.Split(string(b), "\n") }

func conflicts(paths []string, src Source) []Finding {
	var out []Finding
	for _, p := range paths {
		b, ok := src.Read(p)
		if !ok || binary(b) {
			continue
		}
		open := 0
		for i, l := range lines(b) {
			l = strings.TrimRight(l, "\r")
			switch {
			case strings.HasPrefix(l, "<<<<<<< ") || l == "<<<<<<<":
				open = i + 1
			case (strings.HasPrefix(l, ">>>>>>> ") || l == ">>>>>>>") && open > 0:
				out = append(out, Finding{Check: Conflicts, Rule: "conflict-marker", File: p, Line: open,
					Message: "an unresolved merge conflict (lines " + strconv.Itoa(open) + " to " + strconv.Itoa(i+1) + ")"})
				open = 0
			}
		}
		if open > 0 {
			out = append(out, Finding{Check: Conflicts, Rule: "conflict-marker", File: p, Line: open, Message: "a conflict marker with no end"})
		}
	}
	return out
}

// reserved are the names Windows keeps for devices, with or without an extension.
var reserved = map[string]bool{"con": true, "prn": true, "aux": true, "nul": true, "conin$": true, "conout$": true}

func init() {
	for i := 1; i <= 9; i++ {
		reserved["com"+strconv.Itoa(i)] = true
		reserved["lpt"+strconv.Itoa(i)] = true
	}
}

// MaxPath is the longest relative path builtin:portability accepts: Windows' 260 characters, less room for the
// folder a project is cloned into.
const MaxPath = 200

func portability(paths []string) []Finding {
	var out []Finding
	seen := map[string]string{}
	for _, p := range paths {
		if other, ok := seen[strings.ToLower(p)]; ok {
			out = append(out, Finding{Check: Portability, Rule: "case-clash", File: p, Message: "differs from " + other + " only in case; one replaces the other on Windows and macOS"})
		} else {
			seen[strings.ToLower(p)] = p
		}
		if n := utf8.RuneCountInString(p); n > MaxPath {
			out = append(out, Finding{Check: Portability, Rule: "long-path", File: p, Message: strconv.Itoa(n) + " characters; Windows may not check out paths this long"})
		}
		for _, part := range strings.Split(p, "/") {
			base := strings.ToLower(part)
			if i := strings.IndexByte(base, '.'); i >= 0 {
				base = base[:i]
			}
			switch {
			case reserved[strings.TrimRight(base, " ")]:
				out = append(out, Finding{Check: Portability, Rule: "reserved-name", File: p, Message: part + " is a device name on Windows"})
			case strings.HasSuffix(part, ".") || strings.HasSuffix(part, " "):
				out = append(out, Finding{Check: Portability, Rule: "trailing-dot-space", File: p, Message: "Windows drops the dot or space at the end of " + strconv.Quote(part)})
			case strings.ContainsAny(part, `<>:"|?*\`) || strings.IndexFunc(part, func(r rune) bool { return r < 32 }) >= 0:
				out = append(out, Finding{Check: Portability, Rule: "invalid-character", File: p, Message: strconv.Quote(part) + " has a character Windows does not allow in names"})
			default:
				continue
			}
			break
		}
	}
	return out
}

func text(paths []string, src Source, rules []string) []Finding {
	on := map[string]bool{}
	for _, r := range rules {
		on[r] = true
	}
	var out []Finding
	add := func(rule, p string, line int, msg string) {
		out = append(out, Finding{Check: Text, Rule: rule, File: p, Line: line, Message: msg})
	}
	for _, p := range paths {
		b, ok := src.Read(p)
		if !ok || len(b) == 0 || binary(b) {
			continue
		}
		if on[RuleBOM] && bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
			add(RuleBOM, p, 1, "starts with a byte-order mark")
		}
		ls := lines(b)
		crlf, lf, tabs, spaces, firstTrailing := 0, 0, 0, 0, 0
		for i, l := range ls {
			if i < len(ls)-1 {
				if strings.HasSuffix(l, "\r") {
					crlf++
				} else {
					lf++
				}
			}
			l = strings.TrimSuffix(l, "\r")
			if firstTrailing == 0 && l != strings.TrimRight(l, " \t") {
				firstTrailing = i + 1
			}
			switch {
			case strings.HasPrefix(l, "\t"):
				tabs++
			case strings.HasPrefix(l, "  ") && strings.TrimSpace(l) != "":
				spaces++
			}
		}
		if on[RuleLineEndings] && crlf > 0 && lf > 0 {
			add(RuleLineEndings, p, 0, strconv.Itoa(crlf)+" lines end in CRLF and "+strconv.Itoa(lf)+" in LF")
		}
		if on[RuleTrailing] && firstTrailing > 0 && !strings.HasSuffix(strings.ToLower(p), ".md") {
			add(RuleTrailing, p, firstTrailing, "spaces or tabs at the end of the line")
		}
		if on[RuleFinalNewline] && !bytes.HasSuffix(b, []byte("\n")) {
			add(RuleFinalNewline, p, len(ls), "the last line has no newline")
		}
		if on[RuleMixedIndent] && tabs > 0 && spaces > 0 && !tabsMeanSomething(p) {
			add(RuleMixedIndent, p, 0, strconv.Itoa(tabs)+" lines are indented with tabs and "+strconv.Itoa(spaces)+" with spaces")
		}
	}
	return out
}

// tabsMeanSomething reports files whose format decides indentation itself: Go (gofmt), Markdown (lists and code
// blocks) and makefiles (recipes need tabs).
func tabsMeanSomething(p string) bool {
	base := strings.ToLower(path.Base(p))
	return strings.HasSuffix(base, ".go") || strings.HasSuffix(base, ".md") || base == "makefile" || base == "gnumakefile" ||
		strings.HasSuffix(base, ".mk")
}
