package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestProtectionBadges: a setting shows the protection badge exactly when the approval policy watches it, so nobody
// meets the code in the terminal unannounced, and nothing claims a protection it does not have.
func TestProtectionBadges(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "config", "policy.go"))
	if err != nil {
		t.Fatal(err)
	}
	_, body, _ := strings.Cut(string(src), "\nfunc Weakenings(")
	watched := map[string]bool{}
	for _, m := range regexp.MustCompile(`"([a-z][a-z_]*(?:\.[a-z][a-z0-9_]*)*)`).FindAllStringSubmatch(body, -1) {
		watched[m[1]] = true
	}
	for _, s := range Schema() {
		for _, f := range s.Fields {
			if f.Kind == KindGates || f.Kind == KindAdapters {
				continue
			}
			want := watched[f.Key]
			for k := f.Key; !want && strings.Contains(k, "."); { // the policy may watch a whole group
				k = k[:strings.LastIndex(k, ".")]
				want = strings.Contains(k, ".") && watched[k]
			}
			if f.Guards != want {
				t.Errorf("%s: badge %v, watched by the policy %v", f.Key, f.Guards, want)
			}
		}
	}
}
