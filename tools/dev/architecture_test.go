package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTree lays out a synthetic module under dir.
func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const mod = "github.com/AfterLeads/AgentReady"

// AR-AC-00141: the architecture test fails on a forbidden package import and on a panic outside the
// allowed places.
func TestAR_AC_00141_ArchitectureTestFailsOnForbiddenImportAndPanic(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod": "module " + mod + "\n\ngo 1.27\n",
		// clean pair: layer 1 imports layer 0
		"internal/brand/brand.go": "package brand\n",
		"internal/vault/v.go":     "package vault\n\nimport \"" + mod + "/internal/brand\"\n",
		// forbidden: layer 0 imports layer 2
		"internal/brand/bad.go": "package brand\n\nimport \"" + mod + "/internal/state\"\n",
		// forbidden same-layer: vault may not import gitx
		"internal/vault/bad.go": "package vault\n\nimport \"" + mod + "/internal/gitx\"\n",
		// allowed same-layer: trace may import state
		"internal/trace/trace.go": "package trace\n\nimport \"" + mod + "/internal/state\"\n",
		// unknown package: not in the layer table
		"internal/nonsense/n.go": "package nonsense\n",
		// panic without and with the invariant comment
		"internal/core/panic.go":      "package core\n\nfunc f() { panic(\"x\") }\n",
		"internal/core/invariant.go":  "package core\n\nfunc g() { panic(\"proven\") // invariant: reached only before any write\n}\n",
		"internal/core/core_test.go":  "package core\n\nimport \"testing\"\n\nfunc TestP(t *testing.T) { panic(\"in test\") }\n",
		"cmd/agentready/panicmain.go": "package main\n\nfunc h() { panic(\"main may\") }\n",
		"tools/dev/panicool.go":       "package main\n\nfunc k() { panic(\"tools may not\") }\n",
	})

	violations := checkArchitecture(root)
	joined := strings.Join(violations, "\n")
	for _, want := range []string{
		"internal/brand (layer 0) imports internal/state (layer 2)",
		"internal/vault may not import internal/gitx",
		"internal/nonsense is not in the layer table",
		"panic in internal/core/panic.go",
		"panic in tools/dev/panicool.go",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("violations lack %q:\n%s", want, joined)
		}
	}
	for _, notWant := range []string{
		"internal/vault imports internal/brand", // legal: layer 1 over layer 0
		"trace",                                 // legal same-layer extra
		"invariant.go",                          // panic with the invariant comment
		"core_test.go",                          // tests may panic
		"panicmain.go",                          // cmd/agentready may panic
	} {
		if strings.Contains(joined, notWant) {
			t.Fatalf("violations must not contain %q:\n%s", notWant, joined)
		}
	}
}

// A data package under assets/ is layer 0 (02 §3): one package directly under assets/ per kind of
// embedded data, importing embed only and panicking nowhere. A package above layer 0 may import
// it; a package of layer 0 may not, as with any other package of its own layer.
func TestDataPackagesUnderAssetsAreDataNotCode(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":                   "module " + mod + "\n\ngo 1.27\n",
		"assets/messages/embed.go": "package messages\n\nimport _ \"embed\"\n",
		"assets/rules/bad.go":      "package rules\n\nimport \"fmt\"\n",
		"assets/rules/deep/x.go":   "package deep\n",
		"assets/rules/panic.go":    "package rules\n\nfunc f() { panic(\"data does not\") }\n",
		"internal/brand/data.go":   "package brand\n\nimport \"" + mod + "/assets/messages\"\n",
		"internal/vault/v.go":      "package vault\n\nimport \"" + mod + "/assets/messages\"\n",
	})
	violations := checkArchitecture(root)
	joined := strings.Join(violations, "\n")
	for _, want := range []string{
		"assets/rules imports fmt",
		"assets/rules/deep: a data package lies directly under assets/",
		"panic in assets/rules/panic.go",
		"internal/brand (layer 0) may not import the data package assets/messages",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("violations lack %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "internal/vault") {
		t.Fatalf("a package above layer 0 may import a data package:\n%s", joined)
	}
}

// The live scan must stay clean on this repository itself.
func TestArchitectureLiveScanIsClean(t *testing.T) {
	if violations := checkArchitecture("../.."); len(violations) != 0 {
		t.Fatalf("architecture violations in this repository:\n  - %s", strings.Join(violations, "\n  - "))
	}
}

func TestLoadThresholdsReadsAndValidatesTheConfiguredFile(t *testing.T) {
	dir := t.TempDir()
	path := mustWrite(t, dir, "thresholds.txt", "# comment\ntotal=60\n"+mod+"/internal/eventlog=90\n")
	tm, err := loadThresholds(path)
	if err != nil {
		t.Fatalf("a well-formed file must load: %v", err)
	}
	if tm["total"] != 60 || tm[mod+"/internal/eventlog"] != 90 {
		t.Fatalf("unexpected thresholds: %v", tm)
	}
	if _, err := loadThresholds(filepath.Join(dir, "missing.txt")); err == nil {
		t.Fatal("a missing thresholds file must be an error")
	}
	if _, err := loadThresholds(mustWrite(t, dir, "empty.txt", "# only comments\n")); err == nil {
		t.Fatal("thresholds without a total entry must be an error")
	}
	if _, err := loadThresholds(mustWrite(t, dir, "range.txt", "total=101\n")); err == nil {
		t.Fatal("a threshold outside 0..100 must be an error")
	}
	if _, err := loadThresholds(mustWrite(t, dir, "junk.txt", "total=60\nbroken line\n")); err == nil {
		t.Fatal("a malformed line must be an error, not silently skipped")
	}
}

func mustWrite(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}
