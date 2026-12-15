package cli_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// declareFacts adds verify_facts to the one task whose gates are [unit], before the plan is approved.
func declareFacts(t *testing.T, facts ...string) func(dir string) {
	return func(dir string) {
		t.Helper()
		found := 0
		_ = filepath.WalkDir(filepath.Join(dir, ".agentready"), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(p, ".md") {
				return nil
			}
			b, _ := os.ReadFile(p)
			if !strings.Contains(string(b), "\ngates: [unit]\n") {
				return nil
			}
			found++
			list := `["` + strings.Join(facts, `", "`) + `"]`
			return os.WriteFile(p, []byte(strings.Replace(string(b), "\ngates: [unit]\n", "\ngates: [unit]\nverify_facts: "+list+"\n", 1)), 0o644)
		})
		if found != 1 {
			t.Fatalf("found %d task files with gates [unit]", found)
		}
	}
}

func TestAR_AC_10161_ATaskWithFactsToVerifyNeedsASourceNoteForEach(t *testing.T) {
	facts := []string{"tokens expire after 3600 s", "the provider allows 10 sign-ins a minute"}
	p := newDoneProject(t, "", declareFacts(t, facts...))
	r, dir := p.r, p.dir
	tap(t, dir, "ok 1 - "+testName(p.ac))
	testkit.WriteFile(t, dir, "internal/auth/session.go", "package auth\n\n// Start starts a session.\nfunc Start() {}\n")
	testkit.WriteFile(t, dir, "docs/auth.md", "# Sign-in\n\nA session lasts an hour.\n")
	commit(t, dir, "feat(auth): sessions", p.task)
	r.Must(t, "evidence", "add", "--criterion", p.manual, "--note", "read the form with a screen reader")

	expectRefused(t, p, 9, facts[0], facts[1], "has no source note")
	if res := r.Run("evidence", "add", "--fact", facts[0], "--note", "no source given"); res.Code == 0 {
		t.Fatal("a fact note needs its source")
	}
	if res := r.Run("evidence", "add", "--fact", "an undeclared fact", "--source", "https://example.com", "--note", "x"); res.Code == 0 {
		t.Fatal("only a fact the task declares can be noted")
	}
	r.Must(t, "evidence", "add", "--fact", facts[0], "--source", "https://example.com/docs/tokens", "--note", "stated in the token reference")
	d := expectRefused(t, p, 9, facts[1])
	if _, failures := refusedGroup(t, d); strings.Contains(failures, facts[0]) {
		t.Fatalf("the noted fact is no longer named: %s", failures)
	}
	r.Must(t, "evidence", "add", "--fact", facts[1], "--source", "provider rate-limit page, 2026-12-01", "--note", "10 per minute per user")
	if code, ecode, d := p.done(t); code != 0 || d["done"] != true {
		t.Fatalf("with a source note for each fact the task is done: %d %s %v", code, ecode, d)
	}
}
