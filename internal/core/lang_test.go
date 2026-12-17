package core

import (
	"regexp"
	"sort"
	"strings"
	"testing"
)

var (
	placeholderRe = regexp.MustCompile(`\{[a-z_]+\}`)
	commandRe     = regexp.MustCompile(`'agentready[^']*'`)
)

func setOf(re *regexp.Regexp, s string) string {
	list := re.FindAllString(s, -1)
	sort.Strings(list)
	return strings.Join(list, " ")
}

// TestAR_AC_01360_EveryMessageHasAnArabicText: every catalog entry has Arabic what, why and do, with the same
// placeholders and the same quoted commands as the English, and no translation exists for a code the catalog lacks.
func TestAR_AC_01360_EveryMessageHasAnArabicText(t *testing.T) {
	for _, code := range CatalogCodes() {
		en := catalog[code]
		ar, ok := Translation("ar", code)
		if !ok {
			t.Errorf("%s has no Arabic text", code)
			continue
		}
		for _, p := range [][3]string{{"what", en.What, ar.What}, {"why", en.Why, ar.Why}, {"do", en.Do, ar.Do}} {
			if strings.TrimSpace(p[2]) == "" {
				t.Errorf("%s: the Arabic %s is empty", code, p[0])
				continue
			}
			if a, b := setOf(placeholderRe, p[1]), setOf(placeholderRe, p[2]); a != b {
				t.Errorf("%s %s: placeholders %q in English, %q in Arabic", code, p[0], a, b)
			}
			if a, b := setOf(commandRe, p[1]), setOf(commandRe, p[2]); a != b {
				t.Errorf("%s %s: commands %q in English, %q in Arabic", code, p[0], a, b)
			}
		}
	}
	for code := range translations["ar"] {
		if _, ok := catalog[code]; !ok {
			t.Errorf("the Arabic text of %s has no catalog entry", code)
		}
	}
}

func TestErrorInFillsTheArabicTextAndKeepsEnglishOtherwise(t *testing.T) {
	e := M("AR-E0001", "{cmd}", "frobnicate")
	ar := e.In("ar")
	if !strings.Contains(ar.What, "frobnicate") || ar.What == e.What || ar.Code != e.Code || ar.Category != e.Category {
		t.Fatalf("arabic: %+v", ar)
	}
	if e.In("en") != e || e.In("") != e || e.In("fr") != e {
		t.Fatal("English, no language and an unknown language keep the error")
	}
	if (*Error)(nil).In("ar") != nil {
		t.Fatal("nil stays nil")
	}
	if _, ok := Translation("ar", "AR-E9999"); ok {
		t.Fatal("no text for an unknown code")
	}
	if got := parseTranslations("noise\nAR-X\r\n W a\r\n Y b\r\n D c\r\nshort\n"); got["AR-X"].Do != "c" {
		t.Fatalf("parse: %+v", got)
	}
	if strings.Join(Languages(), ",") != "en,ar" {
		t.Fatal(Languages())
	}
}
