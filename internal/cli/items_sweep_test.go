package cli_test

import (
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

func TestAR_AC_01091_IdentifiersAreUniqueUnderConcurrencyNeverReusedAndAliasesResolve(t *testing.T) {
	testkit.Isolate(t)
	r := &testkit.Runner{Dir: t.TempDir()}
	r.Must(t, "init")
	const procs = 8
	ids := make([]string, procs)
	codes := make([]int, procs)
	var wg sync.WaitGroup
	for i := range procs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := r.Run("question", "add", "--question", "Question "+itoa(i)+"?", "--json")
			codes[i] = res.Code
			if res.Code == 0 {
				ids[i], _ = data(t, res)["id"].(string)
			}
		}()
	}
	wg.Wait()
	seen := map[string]bool{}
	for i, id := range ids {
		if codes[i] != 0 || id == "" || seen[id] {
			t.Fatalf("process %d: exit %d, id %q (all: %v)", i, codes[i], id, ids)
		}
		seen[id] = true
	}
	// Removing the item does not free its identifier.
	q := vaultFile(t, r.Dir, "specs/registers/questions.yaml")
	cut := strings.Index(q, "- id: AR-Q-0008")
	if cut < 0 {
		t.Fatalf("the eighth question is missing:\n%s", q)
	}
	writeVault(t, r.Dir, "specs/registers/questions.yaml", q[:cut])
	if res := r.Must(t, "question", "add", "--question", "Another?", "--json"); data(t, res)["id"] != "AR-Q-0009" {
		t.Fatalf("a removed identifier was issued again: %v", data(t, res)["id"])
	}
	if res := r.Run("lint"); res.Code != 3 || !strings.Contains(res.Stdout, "ITM-PERM") {
		t.Fatalf("lint must report the removed item: %d\n%s", res.Code, res.Stdout)
	}
	now := vaultFile(t, r.Dir, "specs/registers/questions.yaml")
	writeVault(t, r.Dir, "specs/registers/questions.yaml", q+now[cut:])
	// An alias resolves to its item.
	r.Must(t, "new", "req", "--title", "Sign in", "--statement", "The system shall let a user sign in.",
		"--ac", "Given an account, when the user signs in, then the home page opens.")
	rel := "specs/requirements/AR-REQ-0001-sign-in.md"
	req := vaultFile(t, r.Dir, rel)
	writeVault(t, r.Dir, rel, strings.Replace(req, "kind: functional\n", "kind: functional\naliases: [OLD-7]\n", 1))
	r.Must(t, "lint")
	res := r.Must(t, "impact", "OLD-7", "--json")
	if !strings.Contains(res.Stdout, "AR-REQ-0001") {
		t.Fatalf("the alias did not resolve:\n%s", res.Stdout)
	}
}

func TestAR_AC_03161_ARiskWithoutLikelihoodImpactOrMitigationIsALintError(t *testing.T) {
	testkit.Isolate(t)
	r := &testkit.Runner{Dir: t.TempDir()}
	r.Must(t, "init")
	r.Must(t, "risk", "add", "--description", "Rate limits", "--likelihood", "high", "--impact", "high", "--mitigation", "queue")
	full := vaultFile(t, r.Dir, "specs/registers/risks.yaml")
	for _, field := range []string{"likelihood", "impact", "mitigation"} {
		var kept []string
		for _, line := range strings.Split(full, "\n") {
			if !strings.HasPrefix(strings.TrimSpace(line), field+":") {
				kept = append(kept, line)
			}
		}
		writeVault(t, r.Dir, "specs/registers/risks.yaml", strings.Join(kept, "\n"))
		res := r.Run("lint")
		if res.Code != 3 || !strings.Contains(res.Stdout+res.Stderr, "AR-RISK-0001") {
			t.Errorf("without %s: exit %d\n%s%s", field, res.Code, res.Stdout, res.Stderr)
		}
	}
	writeVault(t, r.Dir, "specs/registers/risks.yaml", full)
	r.Must(t, "lint")
}

func TestAR_AC_04061_SessionsRecordToolModelRoleAndHostAndEveryEventInBetweenNamesTheSession(t *testing.T) {
	testkit.Isolate(t)
	r := &testkit.Runner{Dir: t.TempDir()}
	r.Must(t, "init")
	r.Must(t, "session", "start", "--tool", "claude-code", "--model", "m-1", "--role", "implementer")
	r.Must(t, "question", "add", "--question", "Which database?")
	r.Must(t, "risk", "add", "--description", "Rate limits", "--likelihood", "low", "--impact", "low", "--mitigation", "queue")
	r.Must(t, "session", "end")
	res := r.Must(t, "session", "show", "AR-SES-0001")
	for _, want := range []string{"claude-code", "m-1", "implementer", "Host"} {
		if !strings.Contains(res.Stdout, want) {
			t.Fatalf("session show lacks %q:\n%s", want, res.Stdout)
		}
	}
	in := false
	n := 0
	b, err := os.ReadFile(lastEventFile(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		switch {
		case strings.Contains(line, `"type":"session.started"`):
			in = true
			if !strings.Contains(line, `"host":`) {
				t.Fatalf("no host: %s", line)
			}
			continue
		case strings.Contains(line, `"type":"session.ended"`):
			in = false
		}
		if in {
			n++
			if !strings.Contains(line, `"session":"AR-SES-0001"`) {
				t.Fatalf("an event inside the session does not name it: %s", line)
			}
		}
	}
	if n < 2 {
		t.Fatalf("expected the events in between, found %d", n)
	}
}

func TestAR_AC_01071_ConfigErrorsNameFileLineAndColumnAndOmittedKeysTakeTheirDefaults(t *testing.T) {
	testkit.Isolate(t)
	r := &testkit.Runner{Dir: t.TempDir()}
	r.Must(t, "init")
	writeVault(t, r.Dir, "config.yaml", "profile: guarded\ngit:\n  pushh: auto\n")
	res := r.Run("config", "validate")
	if res.Code != 3 || !strings.Contains(res.Stderr, "unknown configuration key pushh at config.yaml:3:3") {
		t.Fatalf("unknown key: exit %d\n%s", res.Code, res.Stderr)
	}
	writeVault(t, r.Dir, "config.yaml", "profile: guarded\nlimits:\n  task_attempts: [1\n")
	if res := r.Run("config", "validate"); res.Code != 3 || !strings.Contains(res.Stderr, "config.yaml:3:") {
		t.Fatalf("syntax error: exit %d\n%s", res.Code, res.Stderr)
	}
	writeVault(t, r.Dir, "config.yaml", "profile: guarded\nlimits:\n  task_attempts: 0\n")
	if res := r.Run("config", "validate"); res.Code != 3 || !strings.Contains(res.Stderr, "limits.task_attempts") {
		t.Fatalf("invalid value: exit %d\n%s", res.Code, res.Stderr)
	}
	writeVault(t, r.Dir, "config.yaml", "profile: guarded\n")
	r.Must(t, "config", "validate")
	if res := r.Must(t, "config", "get", "limits.task_attempts"); strings.TrimSpace(res.Stdout) == "" {
		t.Fatal("an omitted key has no default")
	}
	golden(t, "config-explain.golden.txt", r.Must(t, "config", "explain").Stdout)
}

// specSections scaffolds a specification of the given type, checks that lint names every required section
// while it is a placeholder, then fills them and expects a clean lint.
func specSections(t *testing.T, typ, title, file string, sections []string) {
	t.Helper()
	testkit.Isolate(t)
	r := &testkit.Runner{Dir: t.TempDir()}
	r.Must(t, "init")
	r.Must(t, "new", "spec", "--type", typ, "--title", title)
	rel := "specs/design/" + file
	text := vaultFile(t, r.Dir, rel)
	res := r.Run("lint")
	if res.Code != 3 {
		t.Fatalf("lint of the placeholders: exit %d", res.Code)
	}
	for _, s := range sections {
		if !strings.Contains(text, "## "+s+"\n") {
			t.Errorf("the %s template lacks the section %s", typ, s)
		}
		if !strings.Contains(res.Stdout, "SPC-SECTION") || !strings.Contains(res.Stdout, "'"+s+"'") {
			t.Errorf("lint does not name the empty section %s:\n%s", s, res.Stdout)
		}
		text = strings.Replace(text, "<"+strings.ToLower(s)+">", "Written for the "+s+" section.", 1)
	}
	writeVault(t, r.Dir, rel, text)
	if res := r.Run("lint"); res.Code != 0 {
		t.Fatalf("lint after filling: exit %d\n%s", res.Code, res.Stdout)
	}
}

func TestAR_AC_03101_AnAPISpecificationHasItsRequiredSectionsAndLintEnforcesThem(t *testing.T) {
	specSections(t, "api", "Orders API", "AR-SPEC-0001-orders-api.md",
		[]string{"Operations", "Inputs", "Outputs", "Errors", "Authorisation", "Versioning", "Examples"})
}

func TestAR_AC_03111_AUISpecificationHasItsRequiredSectionsAndLintEnforcesThem(t *testing.T) {
	specSections(t, "ui", "Home screen", "AR-SPEC-0001-home-screen.md",
		[]string{"Screens", "States", "Navigation", "Interactions", "Responsive behaviour", "Accessibility"})
}
