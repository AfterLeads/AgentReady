package engine

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"testing"
)

func samplePage(t *testing.T, lang string) string {
	t.Helper()
	p := &Progress{Updated: "2026-12-14T09:00:00.000Z", Totals: map[string]int{"planned": 2, "merged": 1},
		Plans:  []ProgressGroup{{ID: "AR-PLAN-0001", Title: "Core </script><script>alert(1)</script>", Status: "active", Counts: map[string]int{"merged": 1}, Total: 3}},
		Phases: []ProgressGroup{}, Features: []ProgressGroup{},
		Pending: []string{"approve AR-FEAT-0001"}, Blocked: []string{}, Recent: []Activity{}}
	b, err := RenderProgressPage(p, lang)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestTheProgressPageIsSelfContainedAndRunsOnlyItsOwnCode checks the page's promises: no address outside the file,
// a Content-Security-Policy whose hashes match the inline style and script, and data that cannot close its tag.
func TestTheProgressPageIsSelfContainedAndRunsOnlyItsOwnCode(t *testing.T) {
	page := samplePage(t, "en")
	if m := regexp.MustCompile(`(?i)(src|href)\s*=\s*["']?(https?:)?//`).FindString(page); m != "" {
		t.Fatalf("the page loads something from elsewhere: %s", m)
	}
	if strings.Contains(page, "http://") || strings.Contains(page, "https://") {
		t.Fatal("the page names a network address")
	}
	style := regexp.MustCompile(`(?s)<style>(.*?)</style>`).FindStringSubmatch(page)
	script := regexp.MustCompile(`(?s)<script>(.*?)</script>`).FindStringSubmatch(page)
	if style == nil || script == nil {
		t.Fatal("no inline style or script")
	}
	// The browser decodes the attribute, so the policy is compared as it reads it ("&#43;" is "+").
	policy := html.UnescapeString(regexp.MustCompile(`http-equiv="Content-Security-Policy" content="([^"]*)"`).FindStringSubmatch(page)[1])
	for what, body := range map[string]string{"style-src": style[1], "script-src": script[1]} {
		if !strings.Contains(policy, what+" 'sha256-"+cspHash(body)+"'") {
			t.Errorf("the policy's %s hash does not match the inline code", what)
		}
	}
	if !strings.Contains(page, "default-src 'none'") {
		t.Error("the policy does not refuse everything by default")
	}
	data := regexp.MustCompile(`(?s)<script type="application/json" id="data">(.*?)</script>`).FindStringSubmatch(page)
	if data == nil {
		t.Fatal("no data block")
	}
	var back Progress
	if err := json.Unmarshal([]byte(data[1]), &back); err != nil || back.Plans[0].Title != "Core </script><script>alert(1)</script>" {
		t.Fatalf("the data does not read back: %v %+v", err, back.Plans)
	}
	if strings.Count(page, "<script") != 2 {
		t.Fatal("a title broke out of the data block")
	}
}

// TestTheLanguageSwitchStaysPutInBothDirections checks that the page opens in the asked language and direction, and
// that the switch is pinned to one physical corner, so changing the language never moves it.
func TestTheLanguageSwitchStaysPutInBothDirections(t *testing.T) {
	for lang, dir := range map[string]string{"en": "ltr", "ar": "rtl", "fr": "ltr"} {
		want := lang
		if lang == "fr" {
			want = "en"
		}
		if page := samplePage(t, lang); !strings.Contains(page, `<html lang="`+want+`" dir="`+dir+`">`) {
			t.Errorf("%s: the page does not open in %s/%s", lang, want, dir)
		}
	}
	rule := regexp.MustCompile(`\.lang\{([^}]*)\}`).FindStringSubmatch(pageStyle)
	if rule == nil {
		t.Fatal("no rule for the switch")
	}
	for _, d := range []string{"position:fixed", "top:12px", "right:12px", "left:auto", "direction:ltr"} {
		if !strings.Contains(rule[1], d) {
			t.Errorf("the switch's rule lacks %s: %s", d, rule[1])
		}
	}
	for _, d := range []string{"inset-inline", "margin-inline", "padding-inline", "float:"} {
		if strings.Contains(rule[1], d) {
			t.Errorf("the switch's rule uses %s, which follows the text direction", d)
		}
	}
	for _, k := range []string{`ar: {`, `en: {`, `"agentready.lang"`} {
		if !strings.Contains(pageScript, k) {
			t.Errorf("the script lacks %s", k)
		}
	}
}
