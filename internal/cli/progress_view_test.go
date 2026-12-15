package cli_test

import (
	"os"
	"strings"
	"testing"
)

// TestTheProgressPageKeepsItsLanguage writes the page in Arabic, checks that a later 'status' keeps the language,
// and that an unknown language is a usage error.
func TestTheProgressPageKeepsItsLanguage(t *testing.T) {
	p := newReviewProject(t, "")
	r := p.r
	d := data(t, r.Run("report", "view", "--lang", "ar", "--json"))
	path, _ := d["path"].(string)
	if d["language"] != "ar" || !strings.HasSuffix(path, "PROGRESS.html") {
		t.Fatalf("report view: %v", d)
	}
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if page := read(); !strings.Contains(page, `<html lang="ar" dir="rtl">`) || !strings.Contains(page, p.feat) {
		t.Fatal("the page is not in Arabic or lacks the feature")
	}
	r.Must(t, "status")
	if !strings.Contains(read(), `<html lang="ar" dir="rtl">`) {
		t.Fatal("status changed the page's language")
	}
	if d := data(t, r.Run("report", "view", "--lang", "en", "--json")); d["language"] != "en" {
		t.Fatalf("back to English: %v", d)
	}
	if res := r.Run("report", "view", "--lang", "fr"); res.Code != 2 || !strings.Contains(res.Stderr, "AR-E0005") {
		t.Fatalf("an unknown language: exit %d %s", res.Code, res.Stderr)
	}
}
