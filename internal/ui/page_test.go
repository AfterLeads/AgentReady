package ui

import (
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/adapter"
)

// TestChatUsesAndToolsInArabic: the page explains every form of every chat command, every agent tool and every
// optional part in Arabic too, and holds no text for one that no longer exists.
func TestChatUsesAndToolsInArabic(t *testing.T) {
	forms := map[string]bool{}
	for _, u := range ChatUses() {
		forms[u.Form] = true
		if u.What.EN == "" || u.What.AR == "" {
			t.Errorf("%s: missing a language: %+v", u.Form, u.What)
		}
	}
	for f := range chatArabic {
		if !forms[f] {
			t.Errorf("Arabic text for %q, which is no form of a command", f)
		}
	}
	tools := map[string]bool{}
	for _, name := range adapter.ToolNames() {
		tools[name] = true
		spec, _ := adapter.LookupTool(name)
		for o := range spec.Options {
			tools[name+":"+o] = true
		}
	}
	for k := range tools {
		if ToolText[k] == "" {
			t.Errorf("no Arabic text for the tool or part %s", k)
		}
	}
	for k := range ToolText {
		if !tools[k] {
			t.Errorf("Arabic text for %s, which is no tool or part", k)
		}
	}
}

// TestPageTextsInBothLanguages: the page's own texts have the same names in English and Arabic, and the script uses
// none that is missing.
func TestPageTextsInBothLanguages(t *testing.T) {
	names := func(from, to string) map[string]bool {
		i := strings.Index(pageScript, from)
		j := strings.Index(pageScript[i:], to)
		if i < 0 || j < 0 {
			t.Fatalf("no texts between %q and %q", from, to)
		}
		out := map[string]bool{}
		for _, m := range regexp.MustCompile(`(?m)(?:^\s*|[",\d]\s*,\s*|\{\s*)([A-Za-z]\w*): "`).FindAllStringSubmatch(pageScript[i+len(from):i+j], -1) {
			out[m[1]] = true
		}
		return out
	}
	en, ar := names("\n    en: {", "\n    ar: {"), names("\n    ar: {", "\n  };")
	if len(en) < 50 {
		t.Fatalf("only %d texts found", len(en))
	}
	var bad []string
	for k := range en {
		if !ar[k] {
			bad = append(bad, k+" (no Arabic)")
		}
	}
	for k := range ar {
		if !en[k] {
			bad = append(bad, k+" (no English)")
		}
	}
	for _, m := range regexp.MustCompile(`\bt\("(\w+)"`).FindAllStringSubmatch(pageScript, -1) {
		if !en[m[1]] {
			bad = append(bad, m[1]+" (used, not there)")
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Fatalf("%v", bad)
	}
}
