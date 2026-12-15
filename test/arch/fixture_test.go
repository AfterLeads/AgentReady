package arch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAR_AC_00141_TheArchitectureTestFailsOnAForbiddenImportAndAPanic runs the checks on a small source tree that
// breaks each rule once, and on a clean one.
func TestAR_AC_00141_TheArchitectureTestFailsOnAForbiddenImportAndAPanic(t *testing.T) {
	write := func(root, rel, src string) {
		t.Helper()
		p := filepath.Join(root, "internal", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bad := t.TempDir()
	write(bad, "vault/v.go", "package vault\n\nimport _ \""+module+"/internal/cli\"\n")
	write(bad, "items/i.go", "package items\n\nimport _ \"os/exec\"\n")
	write(bad, "core/c.go", "package core\n\nfunc F() { panic(\"boom\") }\n")
	write(bad, "core/ok.go", "package core\n\nfunc G() { panic(\"x\") } // invariant: never reached\n")
	b := strings.Join(boundaryProblems(packages(t, bad)), "\n")
	for _, want := range []string{"internal/vault (layer 1) must not import internal/cli (layer 5)", "internal/items imports os/exec; only platform may"} {
		if !strings.Contains(b, want) {
			t.Errorf("the boundary check missed %q:\n%s", want, b)
		}
	}
	p := panicProblems(packages(t, bad))
	if len(p) != 1 || !strings.Contains(p[0], "c.go") {
		t.Errorf("the panic check must report exactly the unmarked panic: %v", p)
	}

	good := t.TempDir()
	write(good, "vault/v.go", "package vault\n\nimport _ \""+module+"/internal/core\"\n")
	write(good, "core/ok.go", "package core\n\nfunc G() { panic(\"x\") } // invariant: never reached\n")
	if got := append(boundaryProblems(packages(t, good)), panicProblems(packages(t, good))...); len(got) != 0 {
		t.Errorf("a clean tree must pass: %v", got)
	}
}
