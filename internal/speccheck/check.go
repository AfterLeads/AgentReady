package speccheck

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/items"
)

// Requirement styles (planning.requirement_style).
const (
	StyleRFC2119 = "rfc2119"
	StyleEARS    = "ears"
)

// Modal keywords count in any case; REQUIRED, RECOMMENDED and OPTIONAL count only in capitals, because in lower case
// they are ordinary adjectives (RFC 8174). "MUST NOT", "SHALL NOT" and "SHOULD NOT" are one keyword.
var (
	modalRE   = regexp.MustCompile(`(?i)\b(must|shall|should|may)(\s+not)?\b`)
	capitalRE = regexp.MustCompile(`\b(NOT REQUIRED|REQUIRED|RECOMMENDED|NOT RECOMMENDED|OPTIONAL)\b`)
	codeSpan  = regexp.MustCompile("`[^`]*`")
)

// Keywords returns the normative keywords of a statement in the order they appear. Both styles count the same
// keywords, so that a statement with two obligations is compound in either; EARS then asks that the one keyword be
// "shall".
func Keywords(statement, _ string) []string {
	text := codeSpan.ReplaceAllString(templateToken.ReplaceAllString(statement, " "), " ")
	type hit struct {
		at int
		kw string
	}
	var hits []hit
	for _, m := range modalRE.FindAllStringIndex(text, -1) {
		hits = append(hits, hit{m[0], strings.Join(strings.Fields(strings.ToUpper(text[m[0]:m[1]])), " ")})
	}
	for _, m := range capitalRE.FindAllStringIndex(text, -1) {
		hits = append(hits, hit{m[0], text[m[0]:m[1]]})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].at < hits[j].at })
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.kw
	}
	return out
}

var (
	earsIf   = regexp.MustCompile(`^(?i)if\b`)
	earsThen = regexp.MustCompile(`(?i)[,\s]then\b`)
	earsBare = regexp.MustCompile(`^(?i)(the\s+)?shall\b`)
)

// Syntax reports each requirement statement that does not have exactly one normative keyword (SYN-01, SYN-02) and,
// in the EARS style, each that does not follow its pattern (SYN-03): the keyword is "shall", a subject comes before
// it, and an "If" trigger has its "then".
func Syntax(sel Selection, style string) []items.Diag {
	if style == "" {
		style = StyleRFC2119
	}
	var out []items.Diag
	for _, r := range sel.Requirements {
		st := strings.TrimSpace(r.Statement)
		if st == "" {
			continue
		}
		d := func(rule, msg string) {
			out = append(out, items.Diag{Rule: rule, Severity: items.Warn, File: r.File, Line: r.Line("statement"), Item: r.ID, Message: msg})
		}
		kws := Keywords(st, style)
		switch {
		case len(kws) == 0 && style == StyleEARS:
			d("SYN-01", "no normative keyword; an EARS statement reads \"[When|While|Where|If … then] the <system> shall <response>\"")
		case len(kws) == 0:
			d("SYN-01", "no normative keyword; use exactly one of MUST, MUST NOT, SHALL, SHOULD, MAY (RFC 2119)")
		case len(kws) > 1:
			d("SYN-02", strconv.Itoa(len(kws))+" normative keywords ("+strings.Join(kws, ", ")+"); split the statement into one requirement per obligation")
		}
		if style != StyleEARS || len(kws) == 0 {
			continue
		}
		var why []string
		if kws[0] != "SHALL" && kws[0] != "SHALL NOT" {
			why = append(why, "the keyword is "+kws[0]+", EARS uses shall")
		}
		if earsBare.MatchString(st) {
			why = append(why, "no subject before shall")
		}
		if earsIf.MatchString(st) && !earsThen.MatchString(st) {
			why = append(why, "an If trigger needs its then")
		}
		if len(why) > 0 {
			d("SYN-03", "not an EARS statement: "+strings.Join(why, "; "))
		}
	}
	return out
}

// Words that are capitalised for grammar, not because they name a term.
var commonCapitals = map[string]bool{
	"i": true, "a": true, "an": true, "the": true, "given": true, "when": true, "then": true, "and": true, "but": true,
	"while": true, "where": true, "if": true, "each": true, "every": true, "no": true, "all": true, "any": true,
	"monday": true, "tuesday": true, "wednesday": true, "thursday": true, "friday": true, "saturday": true, "sunday": true,
	"january": true, "february": true, "march": true, "april": true, "may": true, "june": true, "july": true,
	"august": true, "september": true, "october": true, "november": true, "december": true,
}

var (
	capWord   = regexp.MustCompile(`^[A-Z][a-z][A-Za-z0-9'-]*$`)
	tokenRE   = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9'_./-]*|[.!?:;]`)
	quotedRE  = regexp.MustCompile(`"[^"]*"|“[^”]*”`)
	identLike = regexp.MustCompile(`^[A-Z]{2,}-`)
)

func norm(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }

// Glossary reports conflicting glossary definitions (error) and repeated identical ones (warning), then every
// capitalised term in a requirement statement or criterion that the glossary does not define (CNS-11, warning). A
// term is capitalised when its words start with a capital letter in the middle of a sentence; acronyms, identifiers,
// quoted and code text, and the words of the EARS and Given/When/Then patterns do not count.
func Glossary(s *items.Set, sel Selection) []items.Diag {
	file := items.RegistersDir + "/" + items.GlossaryFile
	var out []items.Diag
	defined := map[string]*items.Term{}
	for _, t := range s.Glossary {
		names := append([]string{t.Term}, t.Aliases...)
		for _, n := range names {
			k := norm(n)
			if k == "" {
				continue
			}
			prev := defined[k]
			if prev == nil {
				defined[k] = t
				continue
			}
			if prev == t {
				continue
			}
			if norm(prev.Definition) == norm(t.Definition) {
				out = append(out, items.Diag{Rule: "CNS-11", Severity: items.Warn, File: file, Line: t.Line, Item: n,
					Message: "\"" + n + "\" is defined twice with the same definition (line " + strconv.Itoa(prev.Line) + "); keep one entry"})
				continue
			}
			out = append(out, items.Diag{Rule: "CNS-11", Severity: items.Error, File: file, Line: t.Line, Item: n,
				Message: "conflicting definitions of \"" + n + "\": line " + strconv.Itoa(prev.Line) + " says \"" + prev.Definition +
					"\", line " + strconv.Itoa(t.Line) + " says \"" + t.Definition + "\""})
		}
	}
	type use struct {
		file string
		line int
		item string
	}
	first := map[string]use{}
	var order []string
	scan := func(text, file string, line int, item string) {
		for _, term := range capitalised(text) {
			if isDefined(term, defined) {
				continue
			}
			k := norm(term)
			if _, ok := first[k]; !ok {
				first[k] = use{file, line, item}
				order = append(order, term)
			}
		}
	}
	for _, r := range sel.Requirements {
		scan(r.Statement, r.File, r.Line("statement"), r.ID)
		for _, c := range r.Acceptance {
			scan(c.Text, r.File, r.Line("acceptance"), c.ID)
		}
	}
	for _, term := range order {
		u := first[norm(term)]
		out = append(out, items.Diag{Rule: "CNS-11", Severity: items.Warn, File: u.file, Line: u.line, Item: u.item,
			Message: "\"" + term + "\" is capitalised as a term but the glossary does not define it; add it to " + file + " or write it in lower case"})
	}
	return out
}

func isDefined(term string, defined map[string]*items.Term) bool {
	k := norm(term)
	if defined[k] != nil {
		return true
	}
	for _, suf := range []string{"s", "es", "'s"} {
		if strings.HasSuffix(k, suf) && defined[strings.TrimSuffix(k, suf)] != nil {
			return true
		}
	}
	return false
}

// capitalised returns the runs of capitalised words of a text that are not at the start of a sentence.
func capitalised(text string) []string {
	text = templateToken.ReplaceAllString(text, " . ")
	text = codeSpan.ReplaceAllString(text, " . ")
	text = quotedRE.ReplaceAllString(text, " x ")
	var out, run []string
	flush := func() {
		if len(run) > 0 {
			out = append(out, strings.Join(run, " "))
			run = nil
		}
	}
	start := true
	for _, tok := range tokenRE.FindAllString(text, -1) {
		if strings.ContainsAny(tok, ".!?:;") && len(tok) == 1 {
			flush()
			start = true
			continue
		}
		word := strings.TrimRight(tok, ".")
		isCap := capWord.MatchString(word) && !identLike.MatchString(word) && !commonCapitals[strings.ToLower(word)]
		if isCap && !start {
			run = append(run, word)
		} else {
			flush()
		}
		start = strings.HasSuffix(tok, ".") && len(tok) > 1 && !strings.Contains(strings.TrimSuffix(tok, "."), ".")
	}
	flush()
	return out
}
