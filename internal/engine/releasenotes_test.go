package engine

import (
	"strings"
	"testing"
)

func TestAR_AC_09131_ReleaseNotesGroupByKindInMergeOrder(t *testing.T) {
	entry := func(kind string, pos int, id string) releaseEntry {
		return releaseEntry{kind: kind, pos: pos, f: ReleaseFeature{ID: id, Commit: strings.Repeat(string(rune('a'+pos)), 40), Requirements: []string{}}}
	}
	groups := groupRelease([]releaseEntry{
		entry("fix", 3, "AR-FEAT-0004"), entry("spike", 0, "AR-FEAT-0005"), entry("feat", 2, "AR-FEAT-0002"),
		entry("chore", 4, "AR-FEAT-0006"), entry("feat", 1, "AR-FEAT-0001"), entry("experiment", 5, "AR-FEAT-0007"),
	})
	var got []string
	for _, g := range groups {
		var ids []string
		for _, f := range g.Features {
			ids = append(ids, f.ID)
		}
		got = append(got, g.Heading+": "+strings.Join(ids, " "))
	}
	want := []string{"Features: AR-FEAT-0001 AR-FEAT-0002", "Fixes: AR-FEAT-0004", "Maintenance: AR-FEAT-0006",
		"Experiment: AR-FEAT-0007", "Spike: AR-FEAT-0005"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("groups:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	n := &ReleaseNotes{From: "v1.0.0", To: "v1.1.0", FromCommit: strings.Repeat("1", 40), ToCommit: strings.Repeat("2", 40), Groups: groups, Count: 6}
	md := n.render()
	if !strings.Contains(md, "6 features merged between v1.0.0 (1111111) and v1.1.0 (2222222).") ||
		strings.Index(md, "## Features") > strings.Index(md, "## Fixes") || !strings.Contains(md, "- AR-FEAT-0001 (merge bbbbbbb)") {
		t.Fatalf("markdown:\n%s", md)
	}
}
