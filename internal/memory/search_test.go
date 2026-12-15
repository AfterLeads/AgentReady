package memory

import (
	"reflect"
	"testing"
)

func fixture() []Entry {
	return []Entry{
		{ID: "AR-MEM-0001", Title: "Release checklist", Body: "Tag, build, sign and publish the release.", Conf: "verified", Tags: []string{"ops"}},
		{ID: "AR-MEM-0002", Title: "Stripe webhooks", Body: "Check the webhook signature before parsing the release event.", Conf: "verified", Tags: []string{"integration:stripe", "api"}},
		{ID: "AR-MEM-0003", Title: "Flaky release test", Body: "The export test times out on a busy runner.", Conf: "observed", Tags: []string{"tests", "ops"}},
		{ID: "AR-MEM-0004", Title: "Old release freeze", Body: "No releases until the 5th.", Conf: "instruction", Tags: []string{"ops"}, Expires: "2026-12-05"},
		{ID: "AR-MEM-0005", Title: "Database backups", Body: "Nightly at 02:00 UTC.", Conf: "verified", Tags: []string{"data", "ops"}},
	}
}

func ids(hs []Hit) []string {
	out := []string{}
	for _, h := range hs {
		out = append(out, h.Entry.ID)
	}
	return out
}

func TestAR_AC_06121_SearchRanksAndFilters(t *testing.T) {
	es := fixture()
	today := "2026-12-11"
	// Title matches outrank body matches; the expired entry is left out; non-matching entries are not hits.
	if got := ids(Search(es, "release", SearchFilter{Today: today})); !reflect.DeepEqual(got, []string{"AR-MEM-0001", "AR-MEM-0003", "AR-MEM-0002"}) {
		t.Fatalf("release: %v", got)
	}
	// Plurals fold, so "releases" finds the same entries; without a day the expired entry counts too.
	if got := ids(Search(es, "releases", SearchFilter{})); len(got) != 4 {
		t.Fatalf("releases with expired: %v", got)
	}
	// A rare word ranks its entry first.
	if got := ids(Search(es, "release signature", SearchFilter{Today: today})); got[0] != "AR-MEM-0002" {
		t.Fatalf("release signature: %v", got)
	}
	// Every given tag is required; any given class is accepted.
	if got := ids(Search(es, "release", SearchFilter{Today: today, Tags: []string{"ops", "tests"}})); !reflect.DeepEqual(got, []string{"AR-MEM-0003"}) {
		t.Fatalf("tags ops+tests: %v", got)
	}
	if got := ids(Search(es, "release", SearchFilter{Today: today, Confs: []string{"observed", "instruction"}})); !reflect.DeepEqual(got, []string{"AR-MEM-0003"}) {
		t.Fatalf("conf observed|instruction: %v", got)
	}
	// Stop words alone match nothing; the limit holds; an identifier finds its entry.
	if got := Search(es, "the and of", SearchFilter{Today: today}); len(got) != 0 {
		t.Fatalf("stop words: %v", ids(got))
	}
	if got := Search(es, "release", SearchFilter{Today: today, Limit: 1}); len(got) != 1 {
		t.Fatalf("limit: %v", ids(got))
	}
	if got := ids(Search(es, "AR-MEM-0005", SearchFilter{Today: today})); !reflect.DeepEqual(got, []string{"AR-MEM-0005"}) {
		t.Fatalf("identifier: %v", got)
	}
}

func TestResolveLoadingMap(t *testing.T) {
	ix := ParseIndex([]byte("---\nmap:\n  - {when: always, read: [\"PROJECT.md#essentials\", \"ACTIVE.md\"]}\n" +
		"  - {when: {role: reviewer}, read: [\"KNOWN-ISSUES.md\"]}\n  - {when: {component: \"*\"}, read: [\"components/{component}.md\"]}\n" +
		"  - {when: {tag: \"integration:*\"}, read: [\"integrations/{name}.md\"]}\n  - {when: {activity: debugging}, read: [\"ACTIVE.md\", \"LESSONS.md\"]}\n---\n# Memory index\n"))
	got := Resolve(ix.Map, Subject{Role: "reviewer", Activity: "debugging", Components: []string{"auth"}, Tags: []string{"integration:stripe", "ops"}})
	var files []string
	for _, r := range got {
		files = append(files, r.File+"|"+r.Section+"|"+r.Why)
	}
	want := []string{"PROJECT.md|essentials|always", "ACTIVE.md||always", "KNOWN-ISSUES.md||role reviewer",
		"components/auth.md||component auth", "integrations/stripe.md||tag integration:stripe", "LESSONS.md||activity debugging"}
	if !reflect.DeepEqual(files, want) {
		t.Fatalf("resolve:\n%v\nwant\n%v", files, want)
	}
	if s, ok := Section([]byte("# P\n\n## Essentials\nGo 1.27\n\n## Goals\nx\n"), "essentials"); !ok || s != "## Essentials\nGo 1.27\n" {
		t.Fatalf("section: %q %v", s, ok)
	}
	if _, ok := Section([]byte("# P\n"), "Goals"); ok {
		t.Fatal("a missing section is reported")
	}
}
