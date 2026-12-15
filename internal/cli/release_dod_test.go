package cli_test

import (
	"strings"
	"testing"
)

func TestAR_AC_03054_TheReleaseDefinitionOfDoneFailsUntilEveryConditionHolds(t *testing.T) {
	p := newReviewProject(t, "")
	r := p.r
	unmet := func(want ...string) string {
		t.Helper()
		res := r.Run("report", "dod", "--level", "release")
		if res.Code != 1 || !strings.Contains(res.Stderr, "AR-E0983") {
			t.Fatalf("exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
		}
		for _, id := range want {
			if !strings.Contains(res.Stdout, "✗ "+id+" ") {
				t.Fatalf("%s should fail:\n%s", id, res.Stdout)
			}
		}
		return res.Stdout
	}
	out := unmet("R1", "R3", "R4")
	if !strings.Contains(out, p.req+" is ") || !strings.Contains(out, "no operations specification") {
		t.Fatalf("the details name the unverified requirement and the missing specification:\n%s", out)
	}
	if !strings.Contains(out, "✓ R5 ") {
		t.Fatalf("nothing is open yet:\n%s", out)
	}

	// The checklist of the operations specification: an unticked line fails R4, ticking it passes R4.
	_, rel := created(t, r.Must(t, "new", "spec", "--type", "operations", "--title", "Operations", "--json"))
	text := vaultFile(t, p.dir, rel)
	for _, s := range []string{"environments", "configuration", "observability", "backup and recovery", "rollback"} {
		text = strings.Replace(text, "<"+s+">", "Described.", 1)
	}
	text = strings.Replace(text, "<build and release>", "- [x] Checksums published\n- [ ] Install script tested on Windows", 1)
	writeVault(t, p.dir, rel, text)
	r.Must(t, "lint")
	if out := unmet("R4"); !strings.Contains(out, "Install script tested on Windows") || !strings.Contains(out, "[x] Checksums published") {
		t.Fatalf("R4 names the open line and lists the checklist:\n%s", out)
	}
	writeVault(t, p.dir, rel, strings.Replace(text, "- [ ] Install", "- [x] Install", 1))
	if out := r.Run("report", "dod", "--level", "release").Stdout; !strings.Contains(out, "✓ R4 ") {
		t.Fatalf("a ticked checklist passes R4:\n%s", out)
	}

	// An open blocker finding fails R5, in the JSON error too.
	id := p.request(t)
	start(t, p.rev, id)
	p.rev.Must(t, "review", "finding", "add", "--severity", "blocker", "--lens", "spec", "--file", "internal/auth/session.go", "--text", "no session is stored")
	unmet("R5")
	res := r.Run("report", "dod", "--level", "release", "--json")
	if res.Code != 1 || !strings.Contains(res.Stdout, `"code": "AR-E0983"`) || !strings.Contains(res.Stdout, "R5 no open blocker finding") {
		t.Fatalf("json: %d\n%s", res.Code, res.Stdout)
	}
	if res := r.Run("report", "dod", "--level", "everything"); res.Code != 2 {
		t.Fatalf("an unknown level: %d", res.Code)
	}
}
