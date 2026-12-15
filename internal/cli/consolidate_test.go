package cli_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

func TestAR_AC_06081_SupersedeMovesTheOldEntryToHistoryWithALink(t *testing.T) {
	p := newProject(t, false)
	old := data(t, p.r.Must(t, "memory", "add", "--file", "CONVENTIONS.md", "--section", "Code", "--title", "Use pnpm 9",
		"--body", "All package operations use pnpm 9.", "--conf", "verified", "--src", "code:go.mod", "--key", "build.pm", "--tags", "build", "--json"))["id"].(string)
	d := data(t, p.r.Must(t, "memory", "supersede", old, "--title", "Use pnpm 10", "--body", "Upgraded in December.",
		"--conf", "verified", "--src", "code:go.mod", "--json"))
	succ := d["new"].(string)
	conv := vaultFile(t, p.dir, "memory/CONVENTIONS.md")
	if strings.Contains(conv, "### "+old) || !strings.Contains(conv, "### "+succ+" — Use pnpm 10") || !strings.Contains(conv, "key=build.pm supersedes="+old) {
		t.Fatalf("CONVENTIONS.md:\n%s", conv)
	}
	hist := vaultFile(t, p.dir, "memory/history/superseded-2026.md")
	if !strings.Contains(hist, "### "+old+" — Use pnpm 9") || !strings.Contains(hist, "Superseded by "+succ+" on 2026-12-11 (was in CONVENTIONS.md") {
		t.Fatalf("history:\n%s", hist)
	}
	// The vault's history shows the change, and the memory is consistent again.
	log := testkit.Git(t, p.dir+"/.agentready", "log", "--format=%s", "-3")
	if !strings.Contains(log, "memory supersede "+old+" by "+succ) {
		t.Fatalf("vault log:\n%s", log)
	}
	p.r.Must(t, "memory", "lint")
	// An existing successor can be named instead.
	other := data(t, p.r.Must(t, "memory", "add", "--file", "LESSONS.md", "--title", "Pin tools", "--conf", "decision", "--src", "adr:AR-ADR-0001", "--json"))["id"].(string)
	third := data(t, p.r.Must(t, "memory", "add", "--file", "LESSONS.md", "--title", "Pin every tool", "--conf", "decision", "--src", "adr:AR-ADR-0001", "--json"))["id"].(string)
	p.r.Must(t, "memory", "supersede", other, "--by", third)
	if hist = vaultFile(t, p.dir, "memory/history/superseded-2026.md"); !strings.Contains(hist, "Superseded by "+third) {
		t.Fatalf("history:\n%s", hist)
	}
	if res := p.r.Run("memory", "supersede", third, "--json"); res.Code != 2 {
		t.Fatalf("a supersede without a successor is refused: %d", res.Code)
	}
}

func TestAR_AC_06091_NotesArePromotedWithProvenanceAndSessionEndReportsTheRest(t *testing.T) {
	p := workProject(t)
	a := data(t, p.r.Must(t, "memory", "note", "the export test times out when the runner is busy", "--tags", "tests,flaky", "--json"))["id"].(string)
	b := data(t, p.r.Must(t, "memory", "note", "billing uses the EU account", "--json"))["id"].(string)
	c := data(t, p.r.Must(t, "memory", "note", "remember to rename the config", "--json"))["id"].(string)
	if list := data(t, p.r.Must(t, "memory", "candidates", "--json"))["notes"].([]any); len(list) != 3 {
		t.Fatalf("candidates: %v", list)
	}
	if res := p.r.Run("memory", "promote", a, "--file", "KNOWN-ISSUES.md", "--json"); res.Code != 2 {
		t.Fatalf("promotion needs a confidence class: %d", res.Code)
	}
	d := data(t, p.r.Must(t, "memory", "promote", a, "--file", "KNOWN-ISSUES.md", "--conf", "uncertain", "--json"))
	ent := d["entry"].(map[string]any)
	if ent["body"] != "the export test times out when the runner is busy" || ent["src"] != "session" || ent["at"] != "2026-12-11" ||
		!strings.HasPrefix(ent["by"].(string), "AR-SES-") || strList(ent["tags"])[0] != "tests" || strList(d["dropped_tags"])[0] != "flaky" {
		t.Fatalf("promoted entry: %v", d)
	}
	if res := p.r.Run("memory", "promote", a, "--file", "KNOWN-ISSUES.md", "--conf", "uncertain", "--json"); res.Code != 7 {
		t.Fatalf("a note is promoted once: %d", res.Code)
	}
	p.r.Must(t, "memory", "discard", c, "--reason", "done already")
	res := p.r.Must(t, "session", "end", "--json")
	notes := data(t, res)["untriaged_notes"].([]any)
	if len(notes) != 1 || notes[0].(map[string]any)["id"] != b || !strings.Contains(res.Stdout, "AR-W0610") {
		t.Fatalf("session end reports the untriaged note:\n%s", res.Stdout)
	}
}

func TestAR_AC_06171_SessionEndAppendsADigestOfThreeToEightLines(t *testing.T) {
	p := workProject(t)
	p.r.Must(t, "step", "done", p.task, "S1")
	p.r.Must(t, "memory", "note", "check the retry budget")
	p.r.Must(t, "session", "end", "--note", "S2 needs the fixture")
	hist := vaultFile(t, p.dir, "memory/history/2026-12.md")
	blocks := regexp.MustCompile(`(?m)^### `).Split(hist, -1)
	if len(blocks) != 2 {
		t.Fatalf("one digest per session:\n%s", hist)
	}
	digest := "### " + strings.TrimRight(blocks[1], "\n")
	lines := strings.Split(digest, "\n")
	if len(lines) < 3 || len(lines) > 8 {
		t.Fatalf("the digest has %d lines:\n%s", len(lines), digest)
	}
	for _, want := range []string{"- Task: " + p.task + " after S1, next S2 (" + p.feat + ")", "- Code: " + p.branch + " at ",
		"- Inbox: 1 untriaged notes", "- Note: S2 needs the fixture", "- Handoff: AR-HO-"} {
		if !strings.Contains(digest, want) {
			t.Errorf("digest lacks %q:\n%s", want, digest)
		}
	}
}
