package cli_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// TestAR_AC_01360_RefusalsShowInArabicAtTheTerminal: with AGENTREADY_LANG=ar a refusal is shown in Arabic with its
// values filled in and its code; --json stays in English; explain shows and returns the Arabic text.
func TestAR_AC_01360_RefusalsShowInArabicAtTheTerminal(t *testing.T) {
	r := &testkit.Runner{Dir: t.TempDir(), Env: map[string]string{"AGENTREADY_LANG": "ar"}}
	res := r.Run("frobnicate")
	if res.Code != 2 || !strings.Contains(res.Stderr, "أمر غير معروف frobnicate") || !strings.Contains(res.Stderr, "(AR-E0001)") ||
		!strings.Contains(res.Stderr, "'agentready help'") {
		t.Fatalf("arabic refusal: %d\n%s", res.Code, res.Stderr)
	}
	js := r.Run("frobnicate", "--json")
	if !strings.Contains(js.Stdout, "unknown command frobnicate") || strings.Contains(js.Stdout, "أمر") {
		t.Fatalf("--json stays in English:\n%s", js.Stdout)
	}
	ex := r.Must(t, "explain", "AR-E0988")
	if !strings.Contains(ex.Stdout, "لا يمكن التراجع عن") || strings.Contains(ex.Stdout, "what:") {
		t.Fatalf("explain in Arabic:\n%s", ex.Stdout)
	}
	d := data(t, r.Must(t, "explain", "0988", "--json"))
	if ar, _ := d["ar"].(map[string]any); ar == nil || !strings.Contains(ar["what"].(string), "التراجع") {
		t.Fatalf("explain --json carries the Arabic text: %v", d)
	}
	en := &testkit.Runner{Dir: t.TempDir(), Env: map[string]string{"AGENTREADY_LANG": "en"}}
	if res := en.Run("frobnicate"); !strings.Contains(res.Stderr, "What: unknown command frobnicate") {
		t.Fatalf("english refusal:\n%s", res.Stderr)
	}
}
