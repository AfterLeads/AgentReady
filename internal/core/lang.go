package core

import (
	_ "embed"
	"strings"
)

// catalogArabic holds the Arabic texts of the catalog: per code a line with the code, then " W ", " Y " and " D "
// lines for what, why and do. Placeholders and commands stay as in English.
//
//go:embed catalog_ar.txt
var catalogArabic string

var translations = map[string]map[string]Msg{"ar": parseTranslations(catalogArabic)}

// Languages lists the languages messages can be shown in, English first.
func Languages() []string { return []string{"en", "ar"} }

// Translation returns the texts of a catalog entry in lang; ok is false when there is none.
func Translation(lang, code string) (Msg, bool) {
	m, ok := translations[lang][code]
	if ok {
		m.Category = catalog[code].Category
	}
	return m, ok
}

// In returns the error with its texts in lang, filled from the placeholder values it was built with. English, an
// unknown language or a code without a translation return the error as it is.
func (e *Error) In(lang string) *Error {
	if e == nil {
		return nil
	}
	m, ok := Translation(lang, e.Code)
	if !ok {
		return e
	}
	var kv []string
	for k, v := range e.Details {
		if s, isText := v.(string); isText {
			kv = append(kv, "{"+k+"}", s)
		}
	}
	r := strings.NewReplacer(kv...)
	c := *e
	c.What, c.Why, c.Do = r.Replace(m.What), r.Replace(m.Why), r.Replace(m.Do)
	return &c
}

// parseTranslations reads the line format of catalog_ar.txt.
func parseTranslations(text string) map[string]Msg {
	out := map[string]Msg{}
	code := ""
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "AR-"):
			code = strings.TrimSpace(line)
			out[code] = Msg{}
		case code == "" || len(line) < 3:
		case strings.HasPrefix(line, " W "):
			m := out[code]
			m.What = line[3:]
			out[code] = m
		case strings.HasPrefix(line, " Y "):
			m := out[code]
			m.Why = line[3:]
			out[code] = m
		case strings.HasPrefix(line, " D "):
			m := out[code]
			m.Do = line[3:]
			out[code] = m
		}
	}
	return out
}
