package checks

import (
	"strings"
	"testing"
	"time"
)

func TestAR_AC_01330_DocsChecksRequiredCouplingChangelogAndReviewDates(t *testing.T) {
	long := strings.Repeat("Words of the readme. ", 5)
	src := mem{"README.md": long, "CONTRIBUTING.md": "# Short\n",
		"docs/api.md":   "---\nlast_reviewed: 2026-01-02\n---\n# API\n",
		"docs/guide.md": "---\nlast_reviewed: \"2026-11-30\"\n---\n# Guide\n",
		"notes/old.md":  "---\nlast_reviewed: 2020-01-01\n---\n"}
	in := DocsInput{Required: []string{"README.md", "CONTRIBUTING.md", "SECURITY.md"}, MinBytes: 50,
		Coupling:  []Coupling{{When: []string{"src/api/**"}, Need: []string{"docs/api.md"}}, {When: []string{"cmd/**"}, Need: []string{"docs/cli.md"}}},
		NotNeeded: "Docs-Not-Needed", ChangelogFile: "CHANGELOG.md", ChangelogTypes: []string{"feat", "breaking"},
		StaleDays: 180, StaleKey: "last_reviewed", DocGlobs: []string{"docs/**"},
		Changed: []string{"src/api/users.go"}, Messages: []string{"fix(api): refuse empty names", "refactor!: rename the client\n\nRefs: T-1"},
		Today: time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC), Src: src, DependsOnChange: true}
	got := findingsText(Docs(in))
	for _, want := range []string{"CONTRIBUTING.md: required: has less than 50", "SECURITY.md: required: missing",
		"src/api/users.go: coupling", "CHANGELOG.md: changelog", "docs/api.md: stale: last_reviewed is 2026-01-02"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "docs/cli.md") || strings.Contains(got, "guide.md") || strings.Contains(got, "notes/") {
		t.Errorf("reported what it should not:\n%s", got)
	}

	in.Changed = append(in.Changed, "docs/api.md", "CHANGELOG.md")
	in.Required, in.StaleDays = []string{"README.md"}, 0
	if got := Docs(in); len(got) != 0 {
		t.Fatalf("with the documentation and changelog changed: %v", got)
	}
	in.Changed = []string{"src/api/users.go"}
	in.ChangelogTypes = nil
	in.Messages = []string{"fix(api): x\n\nDocs-Not-Needed: internal error text only"}
	if got := Docs(in); len(got) != 0 {
		t.Fatalf("a trailer with a reason excuses the coupling: %v", got)
	}
	in.Messages = []string{"fix(api): x\n\nDocs-Not-Needed: no"}
	if got := Docs(in); len(got) != 1 {
		t.Fatalf("a trailer without a reason does not: %v", got)
	}
	in.DependsOnChange = false
	if got := Docs(in); len(got) != 0 {
		t.Fatalf("with no range of work only required files and dates are checked: %v", got)
	}
}
