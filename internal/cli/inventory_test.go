package cli_test

import (
	"strings"
	"testing"
)

func TestAR_AC_02051_InventoryNeedsEvidenceAndARebuildNeedsAReason(t *testing.T) {
	p := newProject(t, false)
	writeVault(t, p.dir, "specs/registers/inventory.yaml", `- id: CAP-SIGNIN
  capability: Sign in with a password
  classification: existing
- id: CAP-EXPORT
  capability: Export sessions
  classification: unknown
`)
	res := p.r.Run("lint")
	for _, want := range []string{"INV-EVIDENCE CAP-SIGNIN", "ITM-ENUM CAP-EXPORT"} {
		if !strings.Contains(res.Stdout, want) {
			t.Fatalf("lint: missing %q (exit %d)\n%s", want, res.Code, res.Stdout)
		}
	}
	// With evidence the entry is valid; the feature that closes its requirement rebuilds it.
	writeVault(t, p.dir, "specs/registers/inventory.yaml", `- id: CAP-SIGNIN
  capability: Sign in with a password
  classification: existing
  evidence: [internal/auth/signin.go, internal/auth/signin_test.go]
  requirements: [`+p.req+`]
`)
	p.r.Must(t, "lint")
	res = p.r.Run("plan", "check")
	if res.Code != 1 || !strings.Contains(res.Stdout, "PLC-07 "+p.feat) || !strings.Contains(res.Stdout, "CAP-SIGNIN") {
		t.Fatalf("plan check flags the rebuild: %d\n%s", res.Code, res.Stdout)
	}
	fill(t, p.dir, p.featFile, "human_test", `{none: "covered by the integration test"}`+"\nrebuild_reason: \"the stored hashes use MD5; the rebuild moves them to Argon2id\"")
	if res := p.r.Run("plan", "check"); res.Code != 0 || strings.Contains(res.Stdout, "PLC-07") {
		t.Fatalf("a recorded reason allows it: %d\n%s", res.Code, res.Stdout)
	}
}
