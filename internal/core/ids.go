package core

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Kind is an identifier kind such as FEAT or TASK.
type Kind string

// Identifier kinds (docs/reference/identifiers.md).
const (
	KindREQ   Kind = "REQ"
	KindNFR   Kind = "NFR"
	KindAC    Kind = "AC"
	KindSPEC  Kind = "SPEC"
	KindADR   Kind = "ADR"
	KindASM   Kind = "ASM"
	KindQ     Kind = "Q"
	KindRISK  Kind = "RISK"
	KindPLAN  Kind = "PLAN"
	KindPHASE Kind = "PHASE"
	KindEPIC  Kind = "EPIC"
	KindFEAT  Kind = "FEAT"
	KindTASK  Kind = "TASK"
	KindPCR   Kind = "PCR"
	KindREV   Kind = "REV"
	KindFND   Kind = "FND"
	KindAPR   Kind = "APR"
	KindRQ    Kind = "RQ"
	KindESC   Kind = "ESC"
	KindSES   Kind = "SES"
	KindCKP   Kind = "CKP"
	KindRUN   Kind = "RUN"
	KindMEM   Kind = "MEM"
	KindHO    Kind = "HO"
)

// Kinds lists every identifier kind.
var Kinds = []Kind{KindREQ, KindNFR, KindAC, KindSPEC, KindADR, KindASM, KindQ, KindRISK, KindPLAN, KindPHASE,
	KindEPIC, KindFEAT, KindTASK, KindPCR, KindREV, KindFND, KindAPR, KindRQ, KindESC, KindSES, KindCKP, KindRUN,
	KindMEM, KindHO}

// IDPrefix is the prefix of every identifier; it mirrors brand.IDPrefix (core may not import brand's siblings, and
// brand is at the same layer, so the value is repeated and a test keeps them equal).
const IDPrefix = "AR"

var idRE = regexp.MustCompile(`^AR-([A-Z]+)-([0-9]{4,})$`)

// ID is a parsed identifier.
type ID struct {
	Kind Kind
	N    int
}

// String formats the identifier with at least four digits.
func (id ID) String() string { return FormatID(id.Kind, id.N) }

// FormatID formats kind and number as an identifier.
func FormatID(k Kind, n int) string { return fmt.Sprintf("%s-%s-%04d", IDPrefix, k, n) }

// ParseID parses an identifier and checks that its kind is known.
func ParseID(s string) (ID, bool) {
	m := idRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return ID{}, false
	}
	k := Kind(m[1])
	if !KnownKind(k) {
		return ID{}, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil || n <= 0 {
		return ID{}, false
	}
	return ID{Kind: k, N: n}, true
}

// KnownKind reports whether k is an identifier kind.
func KnownKind(k Kind) bool {
	for _, x := range Kinds {
		if x == k {
			return true
		}
	}
	return false
}

// KindOf returns the kind of an identifier string, or "" if it is not one.
func KindOf(s string) Kind {
	id, ok := ParseID(s)
	if !ok {
		return ""
	}
	return id.Kind
}

// IsKind reports whether s is a well-formed identifier of kind k.
func IsKind(s string, k Kind) bool { return KindOf(s) == k }

// IDsIn finds every well-formed identifier in text, in order of appearance, without duplicates.
func IDsIn(text string) []string {
	re := regexp.MustCompile(`AR-[A-Z]+-[0-9]{4,}`)
	seen := map[string]bool{}
	var out []string
	for _, m := range re.FindAllString(text, -1) {
		if _, ok := ParseID(m); ok && !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// Count writes a number with its noun in the right form: Count(1, "error") is "1 error", Count(2, "error") is
// "2 errors". Nouns ending in y after a consonant take ies ("entry", "entries"); plural gives an irregular form.
func Count(n int, noun string, plural ...string) string {
	if n == 1 {
		return strconv.Itoa(n) + " " + noun
	}
	if len(plural) > 0 {
		return strconv.Itoa(n) + " " + plural[0]
	}
	if strings.HasSuffix(noun, "y") && len(noun) > 1 && !strings.ContainsRune("aeiou", rune(noun[len(noun)-2])) {
		return strconv.Itoa(n) + " " + noun[:len(noun)-1] + "ies"
	}
	if strings.HasSuffix(noun, "s") || strings.HasSuffix(noun, "x") || strings.HasSuffix(noun, "ch") || strings.HasSuffix(noun, "sh") {
		return strconv.Itoa(n) + " " + noun + "es"
	}
	return strconv.Itoa(n) + " " + noun + "s"
}
