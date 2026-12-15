package memory

import (
	"strings"
	"testing"
)

const sample = "# Conventions\n\n## Code\n\n" +
	"### AR-MEM-0042 — Use pnpm, never npm\nAll package operations use pnpm 9.\n" +
	"<!-- ar: conf=verified src=code:package.json at=2026-11-11 by=AR-SES-0031 tool=opencode tags=build,deps key=build.package_manager review=2027-05-11 -->\n\n" +
	"```markdown\n### AR-MEM-0099 — An illustration\n```\n\n" +
	"### AR-MEM-0043 — No provenance\nText only.\n\n" +
	"### AR-MEM-0044 — Bad confidence\n<!-- ar: conf=probably src=user:call at=2026-11-12 by=human:sam -->\n"

func TestAR_AC_06041_MemoryIsPlainMarkdownReadableWithoutTheEngine(t *testing.T) {
	es, probs := Parse("CONVENTIONS.md", []byte(sample))
	if len(probs) != 0 || len(es) != 3 {
		t.Fatalf("entries %+v problems %+v", es, probs)
	}
	e := es[0]
	if e.ID != "AR-MEM-0042" || e.Title != "Use pnpm, never npm" || e.Body != "All package operations use pnpm 9." || e.Section != "Code" ||
		e.Conf != "verified" || e.Src != "code:package.json" || e.At != "2026-11-11" || e.By != "AR-SES-0031" || e.Tool != "opencode" ||
		strings.Join(e.Tags, ",") != "build,deps" || e.Key != "build.package_manager" || e.Review != "2027-05-11" || e.Line != 5 {
		t.Fatalf("entry = %+v", e)
	}
	// Format and Parse are inverse, so engine-written entries read back the same way.
	back, _ := Parse("X.md", []byte(Format(e)))
	if back[0].Body != e.Body || back[0].Key != e.Key || strings.Join(back[0].Tags, ",") != "build,deps" {
		t.Fatalf("round trip: %+v", back[0])
	}
}

func TestAR_AC_06051_AnEntryWithoutProvenanceIsALintError(t *testing.T) {
	es, _ := Parse("CONVENTIONS.md", []byte(sample))
	var rules []string
	for _, p := range Check(es) {
		rules = append(rules, p.ID+" "+p.Rule)
	}
	got := strings.Join(rules, "; ")
	if !strings.Contains(got, "AR-MEM-0043 MEM-PROVENANCE") || strings.Contains(got, "AR-MEM-0042") {
		t.Fatalf("problems: %s", got)
	}
}

func TestAR_AC_06061_AnEntryNeedsOneOfTheFiveConfidenceClasses(t *testing.T) {
	es, _ := Parse("CONVENTIONS.md", []byte(sample))
	probs := Check(es)
	found := false
	for _, p := range probs {
		if p.ID == "AR-MEM-0044" && p.Rule == "MEM-CONFIDENCE" && strings.Contains(p.Msg, "probably") {
			found = true
		}
	}
	if !found || len(Confidences) != 5 {
		t.Fatalf("problems: %+v", probs)
	}
}

func TestInsertIntoSection(t *testing.T) {
	got := string(Insert([]byte("# C\n\n## Code\n\n## Tests\n"), "code", "### AR-MEM-0001 — X\n"))
	if got != "# C\n\n## Code\n\n### AR-MEM-0001 — X\n\n## Tests\n" {
		t.Fatalf("%q", got)
	}
	got = string(Insert([]byte("# C\n"), "", "### AR-MEM-0002 — Y\n"))
	if got != "# C\n\n### AR-MEM-0002 — Y\n" {
		t.Fatalf("%q", got)
	}
}

func TestRemoveCutsOneEntry(t *testing.T) {
	text := "# C\n\n### AR-MEM-0001 — A\na\n<!-- ar: conf=verified src=session at=2026-12-01 by=x -->\n\n### AR-MEM-0002 — B\nb\n<!-- ar: conf=verified src=session at=2026-12-01 by=x -->\n"
	got, block, ok := Remove([]byte(text), "C.md", "AR-MEM-0001")
	if !ok || !strings.HasPrefix(block, "### AR-MEM-0001 — A\na\n<!-- ar:") || string(got) != "# C\n\n### AR-MEM-0002 — B\nb\n<!-- ar: conf=verified src=session at=2026-12-01 by=x -->\n" {
		t.Fatalf("got %q block %q", got, block)
	}
}

func TestReadInboxFoldsTriage(t *testing.T) {
	ns := ReadInbox([]byte(`{"id":"N1","text":"a","tags":["x"]}
{"id":"N2","text":"b"}
{"id":"N1","triaged":"promoted","entry":"AR-MEM-0003"}
not json
`))
	if len(ns) != 2 || ns[0].Triaged != "promoted" || ns[0].Text != "a" || len(Untriaged(ns)) != 1 || Untriaged(ns)[0].ID != "N2" {
		t.Fatalf("%+v", ns)
	}
}
