package memory

import (
	"strings"
	"testing"
)

const index = "---\nmap:\n  - {when: always, read: [\"PROJECT.md\"]}\ntags: [build, deps, \"integration:*\"]\n---\n# Memory index\n\n| File | Holds |\n|---|---|\n| PROJECT.md | p |\n| CONVENTIONS.md | c |\n"

func entry(id, title, body, meta string) string {
	return "### " + id + " — " + title + "\n" + body + "\n<!-- ar: conf=verified src=session at=2026-12-01 by=human:sam " + meta + " -->\n\n"
}

func lint(t *testing.T, files map[string]string, b Budgets) LintReport {
	t.Helper()
	in := LintInput{Lines: map[string]int{"INDEX.md": strings.Count(index, "\n")}, Index: []byte(index), Today: "2026-12-11", Budgets: b,
		Path:   func(p string) bool { return p == "internal/auth/signin.go" || p == "docs" },
		Memory: func(p string) bool { return p == "PROJECT.md" || p == "CONVENTIONS.md" },
		Item: func(id string) string {
			switch id {
			case "AR-REQ-0001":
				return ""
			case "AR-REQ-0002":
				return "deprecated"
			}
			return "missing"
		}}
	for f, text := range files {
		es, ps := Parse(f, []byte(text))
		in.Entries, in.Problems = append(in.Entries, es...), append(in.Problems, ps...)
		in.Lines[f] = strings.Count(text, "\n")
	}
	return Lint(in)
}

func has(r LintReport, rule, id string) bool {
	for _, p := range append(r.Problems, r.Due...) {
		if p.Rule == rule && (id == "" || p.ID == id) {
			return true
		}
	}
	return false
}

func TestAR_AC_06071_ContradictionsDuplicatesAndStaleReferencesAreReported(t *testing.T) {
	// The files are parsed in map order, which changes from run to run; the findings must not.
	for range 20 {
		checkContradictionsDuplicatesAndStale(t)
	}
}

func checkContradictionsDuplicatesAndStale(t *testing.T) {
	t.Helper()
	r := lint(t, map[string]string{
		"PROJECT.md": "# Project\n\n" +
			entry("AR-MEM-0001", "Package manager", "Use pnpm.", "key=build.pm") +
			entry("AR-MEM-0002", "Package manager is npm", "Use npm.", "key=build.pm") +
			entry("AR-MEM-0003", "Sign-in lives in auth", "See `internal/auth/signin.go` and `internal/auth/gone.go`.", "") +
			entry("AR-MEM-0004", "Old export", "Covers AR-REQ-0002 and AR-REQ-0001; see AR-REQ-0999.", ""),
		"CONVENTIONS.md": "# Conventions\n\n" + entry("AR-MEM-0005", "package MANAGER", "Duplicate title.", ""),
	}, Budgets{})
	for _, want := range []struct{ rule, id string }{
		{"MEM-CONTRADICTION", "AR-MEM-0002"}, {"MEM-DUPLICATE", "AR-MEM-0005"}, {"MEM-PATH", "AR-MEM-0003"}, {"MEM-STALE", "AR-MEM-0004"},
	} {
		if !has(r, want.rule, want.id) {
			t.Errorf("missing %s for %s: %+v", want.rule, want.id, r.Problems)
		}
	}
	var stale []string
	for _, p := range r.Problems {
		if p.Rule == "MEM-STALE" || p.Rule == "MEM-PATH" {
			stale = append(stale, p.Msg)
		}
	}
	got := strings.Join(stale, "; ")
	if !strings.Contains(got, "AR-REQ-0002, which is deprecated") || !strings.Contains(got, "AR-REQ-0999, which is missing") ||
		strings.Contains(got, "AR-REQ-0001") || !strings.Contains(got, "internal/auth/gone.go") || strings.Contains(got, "signin.go") {
		t.Fatalf("stale references: %s", got)
	}
}

func TestAR_AC_06101_DueAndExpiredEntries(t *testing.T) {
	r := lint(t, map[string]string{"PROJECT.md": "# Project\n\n" +
		entry("AR-MEM-0001", "Review me", "x", "review=2026-12-01") +
		entry("AR-MEM-0002", "Later", "x", "review=2027-06-01") +
		entry("AR-MEM-0003", "Freeze until Friday", "x", "expires=2026-12-10"), "CONVENTIONS.md": "# Conventions\n"}, Budgets{})
	if !has(r, "MEM-REVIEW", "AR-MEM-0001") || has(r, "MEM-REVIEW", "AR-MEM-0002") || !has(r, "MEM-EXPIRED", "AR-MEM-0003") {
		t.Fatalf("due: %+v", r.Due)
	}
	if len(r.Problems) != 0 {
		t.Fatalf("due entries do not fail lint: %+v", r.Problems)
	}
	es, _ := Parse("P.md", []byte(entry("AR-MEM-0003", "Freeze", "x", "expires=2026-12-10")))
	if Live(es[0], "2026-12-11") || !Live(es[0], "2026-12-10") {
		t.Fatal("an expired entry is not live, so context output leaves it out")
	}
}

func TestAR_AC_06131_MalformedEntryBrokenLinkUnknownTagAndUnlistedFile(t *testing.T) {
	r := lint(t, map[string]string{
		"PROJECT.md": "# Project\n\n### AR-MEM-1 — too short an id\nx\n\n" +
			entry("AR-MEM-0002", "Links", "See [conventions](CONVENTIONS.md), [gone](components/gone.md) and [site](https://example.com).", "tags=build,frontend,integration:stripe"),
		"components/billing.md": "# billing\n",
	}, Budgets{})
	for _, want := range []struct{ rule, id string }{{"MEM-FORMAT", ""}, {"MEM-LINK", "AR-MEM-0002"}, {"MEM-TAG", "AR-MEM-0002"}, {"MEM-INDEX", ""}} {
		if !has(r, want.rule, want.id) {
			t.Errorf("missing %s: %+v", want.rule, r.Problems)
		}
	}
	for _, p := range r.Problems {
		if p.Rule == "MEM-LINK" && !strings.Contains(p.Msg, "components/gone.md") {
			t.Errorf("only the broken link is reported: %s", p.Msg)
		}
		if p.Rule == "MEM-TAG" && !strings.Contains(p.Msg, "frontend") {
			t.Errorf("only the unknown tag is reported: %s", p.Msg)
		}
	}
}

func TestAR_AC_06151_BudgetsFailWithAConsolidationHint(t *testing.T) {
	long := "# Conventions\n" + strings.Repeat("filler\n", 30)
	r := lint(t, map[string]string{
		"CONVENTIONS.md": long,
		"PROJECT.md":     "# Project\n\n" + entry("AR-MEM-0001", "Long", strings.Repeat("word ", 30), ""),
	}, Budgets{FileLines: 20, EntryChars: 100, IndexLines: 5})
	var hints []string
	for _, p := range r.Problems {
		if p.Rule == "MEM-BUDGET" {
			hints = append(hints, p.File+": "+p.Msg)
		}
	}
	got := strings.Join(hints, "\n")
	if len(hints) != 3 || !strings.Contains(got, "CONVENTIONS.md: the file has 31 lines, over the limit of 20; consolidate") ||
		!strings.Contains(got, "INDEX.md: the index has") || !strings.Contains(got, "over the limit of 100; keep the fact") {
		t.Fatalf("budgets:\n%s", got)
	}
}
