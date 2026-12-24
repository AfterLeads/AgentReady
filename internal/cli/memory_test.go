package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

func TestAR_AC_06021_TemplatesCreateTheStandardFilesAndFolders(t *testing.T) {
	p := newProject(t, false)
	for _, f := range []string{"PROJECT.md", "ARCHITECTURE.md", "CONVENTIONS.md", "DECISIONS.md", "LESSONS.md", "KNOWN-ISSUES.md", "OPEN-QUESTIONS.md"} {
		vaultFile(t, p.dir, "memory/"+f)
	}
	for _, d := range []string{"components", "integrations", "history"} {
		if st, err := os.Stat(filepath.Join(p.dir, ".agentready", "memory", d)); err != nil || !st.IsDir() {
			t.Errorf("memory/%s is missing: %v", d, err)
		}
	}
}

func TestAR_AC_06011_IndexListsEveryFileAndHoldsTheLoadingMap(t *testing.T) {
	p := newProject(t, false)
	idx := vaultFile(t, p.dir, "memory/INDEX.md")
	if !strings.HasPrefix(idx, "---\nmap:\n") || !strings.Contains(idx, "{when: always, read:") {
		t.Fatalf("the index holds the loading map:\n%s", idx)
	}
	p.r.Must(t, "memory", "lint")
	p.r.Must(t, "memory", "add", "--file", "components/auth.md", "--title", "Tokens live 15 minutes",
		"--body", "Access tokens expire after 15 minutes; refresh tokens after 30 days.", "--conf", "verified", "--src", "code:main.go")
	idx = vaultFile(t, p.dir, "memory/INDEX.md")
	if n := strings.Count(idx, "| components/auth.md |"); n != 1 {
		t.Fatalf("a new component file gets one index line, found %d:\n%s", n, idx)
	}
	p.r.Must(t, "memory", "lint")
	// A file nobody listed is a lint error.
	writeVault(t, p.dir, "memory/integrations/stripe.md", "# stripe\n")
	res := p.r.Run("memory", "lint")
	if res.Code != 1 || !strings.Contains(res.Stdout, "memory/integrations/stripe.md:1 MEM-INDEX") {
		t.Fatalf("an unlisted file fails lint: %d\n%s", res.Code, res.Stdout)
	}
}

func TestAR_AC_06051_MemoryAddRecordsIdentifierAndProvenance(t *testing.T) {
	p := newProject(t, false)
	d := data(t, p.r.Must(t, "memory", "add", "--file", "CONVENTIONS.md", "--section", "Code", "--title", "Use pnpm, never npm",
		"--body", "All package operations use pnpm 9.", "--conf", "verified", "--src", "code:package.json", "--tags", "build,Deps",
		"--key", "build.package_manager", "--json"))
	if ok, _ := regexp.MatchString(`^AR-MEM-[0-9]{4}$`, d["id"].(string)); !ok || d["src"] != "code:package.json" || d["at"] != "2026-12-11" || d["by"] == "" {
		t.Fatalf("entry: %v", d)
	}
	text := vaultFile(t, p.dir, "memory/CONVENTIONS.md")
	want := "## Code\n\n### " + d["id"].(string) + " — Use pnpm, never npm\nAll package operations use pnpm 9.\n<!-- ar: conf=verified src=code:package.json at=2026-12-11 by="
	if !strings.Contains(text, want) || !strings.Contains(text, "tags=build,deps key=build.package_manager -->") {
		t.Fatalf("CONVENTIONS.md:\n%s", text)
	}
	list := data(t, p.r.Must(t, "memory", "list", "--tag", "deps", "--json"))["entries"].([]any)
	if len(list) != 1 {
		t.Fatalf("list by tag: %v", list)
	}
	for _, args := range [][]string{
		{"--conf", "verified"},                       // no source
		{"--src", "code:x.go"},                       // no confidence
		{"--src", "somewhere", "--conf", "verified"}, // unknown source kind
	} {
		res := p.r.Run(append([]string{"memory", "add", "--file", "LESSONS.md", "--title", "T", "--json"}, args...)...)
		if res.Code != 2 {
			t.Errorf("%v: exit %d, want 2\n%s", args, res.Code, res.Stdout)
		}
	}
	// A hand-written entry without provenance is a lint error.
	writeVault(t, p.dir, "memory/LESSONS.md", "# Lessons\n\n### AR-MEM-0900 — Retry the flaky test\nIt fails on Mondays.\n")
	res := p.r.Run("memory", "lint")
	if res.Code != 1 || !strings.Contains(res.Stdout, "MEM-PROVENANCE AR-MEM-0900") {
		t.Fatalf("lint: %d\n%s", res.Code, res.Stdout)
	}
}

func TestAR_AC_06061_ConfidenceMustBeOneOfFiveClasses(t *testing.T) {
	p := newProject(t, false)
	res := p.r.Run("memory", "add", "--file", "LESSONS.md", "--title", "T", "--src", "session", "--conf", "likely", "--json")
	if code, _ := errOf(t, res); res.Code != 2 || code != "AR-E0703" {
		t.Fatalf("an unknown class is refused: %d %s", res.Code, code)
	}
	writeVault(t, p.dir, "memory/LESSONS.md", "# Lessons\n\n### AR-MEM-0901 — X\n<!-- ar: conf=likely src=session at=2026-12-01 by=human:sam -->\n")
	res = p.r.Run("memory", "lint")
	if res.Code != 1 || !strings.Contains(res.Stdout, "MEM-CONFIDENCE AR-MEM-0901") {
		t.Fatalf("lint: %d\n%s", res.Code, res.Stdout)
	}
}

func TestMemoryAddRefusesSecretsAndOversizedEntries(t *testing.T) {
	p := newProject(t, false)
	res := p.r.Run("memory", "add", "--file", "LESSONS.md", "--title", "Deploy key", "--body", "token ghp_"+strings.Repeat("a1B2c3D4", 5),
		"--conf", "verified", "--src", "session", "--json")
	if code, _ := errOf(t, res); code != "AR-E0612" || strings.Contains(res.Stdout, "a1B2c3D4") {
		t.Fatalf("a secret is refused without echoing it: %s\n%s", code, res.Stdout)
	}
	res = p.r.Run("memory", "add", "--file", "LESSONS.md", "--title", "Long", "--body", strings.Repeat("word ", 200),
		"--conf", "verified", "--src", "session", "--json")
	if code, _ := errOf(t, res); code != "AR-E0611" {
		t.Fatalf("an entry over the budget is refused: %s", code)
	}
	if res := p.r.Run("memory", "add", "--file", "ACTIVE.md", "--title", "X", "--conf", "verified", "--src", "session", "--json"); res.Code != 2 {
		t.Fatalf("ACTIVE.md is generated: exit %d", res.Code)
	}
}

func TestAR_AC_06161_SeedTurnsInventoryFactsIntoVerifiedEntries(t *testing.T) {
	p := newProject(t, false)
	testkit.WriteFile(t, p.dir, "internal/auth/signin.go", "package auth\n")
	writeVault(t, p.dir, "specs/registers/inventory.yaml", `- id: CAP-SIGNIN
  capability: Sign in with a password
  classification: existing
  evidence: [internal/auth/signin.go, internal/auth/gone.go]
  notes: Hashes use bcrypt.
- id: CAP-EXPORT
  capability: Export sessions
  classification: partial
  evidence: [internal/export/none.go]
- id: CAP-SSO
  capability: Single sign-on
  classification: missing
`)
	dry := data(t, p.r.Must(t, "memory", "seed", "--dry-run", "--json"))
	if len(dry["added"].([]any)) == 0 || strings.Contains(vaultFile(t, p.dir, "memory/INDEX.md"), "components/signin.md") {
		t.Fatalf("a dry run writes nothing: %v", dry)
	}
	d := data(t, p.r.Must(t, "memory", "seed", "--json"))
	byKey := map[string]map[string]any{}
	for _, x := range d["added"].([]any) {
		m := x.(map[string]any)
		byKey[m["key"].(string)] = m
		if m["conf"] != "verified" || !strings.HasPrefix(m["src"].(string), "code:") {
			t.Errorf("seeded entries are verified and cite code: %v", m)
		}
		if src := strings.TrimPrefix(m["src"].(string), "code:"); src != ".git" {
			if _, err := os.Stat(filepath.Join(p.dir, src)); err != nil {
				t.Errorf("%s cites a path that does not exist: %s", m["key"], src)
			}
		}
	}
	cap := byKey["inventory.CAP-SIGNIN"]
	if cap == nil || cap["file"] != "components/signin.md" || !strings.Contains(cap["body"].(string), "`internal/auth/signin.go`") ||
		strings.Contains(cap["body"].(string), "gone.go") {
		t.Fatalf("the capability entry cites only existing paths: %v", cap)
	}
	if byKey["project.languages"] == nil || byKey["inventory.CAP-EXPORT"] != nil || byKey["inventory.CAP-SSO"] != nil {
		t.Fatalf("seeded keys: %v", byKey)
	}
	if !strings.Contains(strings.Join(anyStrings(d["skipped"]), ";"), "CAP-EXPORT: no evidence path exists") {
		t.Errorf("skipped: %v", d["skipped"])
	}
	p.r.Must(t, "memory", "lint")
	again := data(t, p.r.Must(t, "memory", "seed", "--json"))
	if len(again["added"].([]any)) != 0 {
		t.Fatalf("seeding again adds nothing: %v", again["added"])
	}
}

func anyStrings(v any) []string {
	var out []string
	xs, _ := v.([]any)
	for _, x := range xs {
		out = append(out, x.(string))
	}
	return out
}

func TestMemoryStatsAndTagVocabulary(t *testing.T) {
	p := newProject(t, false)
	res := p.r.Run("memory", "add", "--file", "LESSONS.md", "--title", "T", "--conf", "verified", "--src", "session", "--tags", "frontend", "--json")
	if code, _ := errOf(t, res); code != "AR-E0614" {
		t.Fatalf("a tag outside the vocabulary is refused: %s", code)
	}
	p.r.Must(t, "memory", "add", "--file", "LESSONS.md", "--title", "Flaky test", "--body", "The export test times out on CI.",
		"--conf", "uncertain", "--src", "session", "--tags", "tests", "--review", "2026-12-01")
	st := data(t, p.r.Must(t, "memory", "stats", "--json"))
	if st["entries"] != float64(1) || st["due"] != float64(1) || st["by_conf"].(map[string]any)["uncertain"] != float64(1) {
		t.Fatalf("stats: %v", st)
	}
	res = p.r.Must(t, "memory", "lint")
	if !strings.Contains(res.Stdout, "MEM-REVIEW") || !strings.Contains(res.Stdout, "0 problems, 1 due") {
		t.Fatalf("lint lists the due entry without failing:\n%s", res.Stdout)
	}
}

// An identifier written by hand in a memory file, live or in the history, is never given to a new entry.
func TestMemoryAddNeverReusesAnIdentifierWrittenByHand(t *testing.T) {
	p := newProject(t, false)
	writeVault(t, p.dir, "memory/LESSONS.md", "# Lessons\n\n### AR-MEM-0001 — Retry the flaky test\nIt fails on Mondays.\n"+
		"<!-- ar: conf=verified src=session at=2026-12-01 by=AR-SES-0001 -->\n")
	writeVault(t, p.dir, "memory/history/superseded-2026.md", "# Superseded\n\n### AR-MEM-0002 — Old fact\nGone.\n"+
		"<!-- ar: conf=verified src=session at=2026-12-01 by=AR-SES-0001 -->\n")
	d := data(t, p.r.Must(t, "memory", "add", "--file", "CONVENTIONS.md", "--title", "Use make", "--body", "Run make.",
		"--conf", "verified", "--src", "session", "--json"))
	if d["id"] != "AR-MEM-0003" {
		t.Fatalf("the new entry took %v", d["id"])
	}
	if res := p.r.Run("memory", "lint"); strings.Contains(res.Stdout, "MEM-ID") {
		t.Fatalf("two entries share an identifier:\n%s", res.Stdout)
	}
}
