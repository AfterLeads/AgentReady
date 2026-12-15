package cli_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

func TestAR_AC_08084_AnApprovedWaiverSkipsOneGateOnceAtTheRecordedHead(t *testing.T) {
	p := newRequestProject(t, func(dir string) {
		setTop(t, dir, "gates", `gates:
    - {id: unit, run: "sh internal/auth/check.sh", parser: tap, tags: [unit]}
    - {id: lint, run: "sh internal/auth/lint.sh", tags: [lint]}`)
		setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [unit, lint]\n    feature: [unit]")
	})
	tap(t, p.dir, "ok 1 - "+testName(p.ac))
	p.r.Must(t, "evidence", "add", "--criterion", p.manual, "--note", "read the form with a screen reader")
	commitWork := func(file, text, msg string) {
		t.Helper()
		testkit.WriteFile(t, p.dir, file, text)
		commit(t, p.dir, msg, p.task)
	}
	commitWork("internal/auth/session.go", "package auth\n\n// Start starts a session.\nfunc Start() {}\n", "feat(auth): start a session")
	commitWork("internal/auth/lint.sh", "echo 'the linter crashed' >&2\nexit 3\n", "chore(auth): the lint wrapper")
	commitWork("docs/auth.md", "# Sign-in\n\nA session starts when the user signs in.\n", "docs(auth): sign-in")
	if code, _, d := p.done(t); code == 0 {
		t.Fatal("task done passed with a failing lint gate")
	} else if g, failures := refusedGroup(t, d); g != 5 || !strings.Contains(failures, "gate lint") {
		t.Fatalf("refused: %v %s", g, failures)
	}
	if res := p.r.Run("request", "waiver", "--reason", "x", "--json"); errCode(t, res) != "AR-E0940" {
		t.Fatalf("a waiver without a gate: %d %s", res.Code, errCode(t, res))
	}
	old, card := p.file(t, "waiver", "--gate", "lint", "--task", p.task, "--reason", "the linter crashes on this repository")
	head := strings.TrimSpace(testkit.Git(t, p.dir, "rev-parse", "HEAD"))
	if !strings.Contains(card, "skip the gate lint in the next 'agentready task done "+p.task+"' at "+head[:7]) {
		t.Fatalf("card:\n%s", card)
	}
	if s := p.status(t, old); s != "pending" {
		t.Fatalf("the new waiver: %s", s)
	}
	p.approve(t, old)
	// A new commit voids it.
	commitWork("docs/auth.md", "# Sign-in\n\nA session starts when the user signs in, and ends when they sign out.\n", "docs(auth): sign-out")
	code, _, _ := p.done(t)
	if code == 0 {
		t.Fatal("a waiver from an older head skipped the gate")
	}
	started := lastEvent(t, p.r, "run.started")["data"].(map[string]any)
	if started["waived"] != nil {
		t.Fatalf("the run used a void waiver: %v", started["waived"])
	}
	if s := p.status(t, old); s != "approved" {
		t.Fatalf("the void waiver: %s", s)
	}
	// A waiver at the head lets this one task done pass without the gate, records it in the run, and is used up.
	id, _ := p.file(t, "waiver", "--gate", "lint", "--task", p.task, "--reason", "the linter crashes on this repository")
	p.approve(t, id)
	code, ecode, d := p.done(t)
	if code != 0 {
		t.Fatalf("task done with the waiver: %d %s %v", code, ecode, d)
	}
	run := lastEvent(t, p.r, "run.started")["data"].(map[string]any)
	if w := toJSON(run["waived"]); w != `[{"gate":"lint","request":"`+id+`"}]` {
		t.Fatalf("the run records %s", w)
	}
	if gates := toStrings(run["gates"]); strings.Join(gates, ",") != "unit" {
		t.Fatalf("the run ran %v", gates)
	}
	if s := p.status(t, id); s != "consumed" {
		t.Fatalf("the used waiver: %s", s)
	}
	if res := p.r.Run("request", "run", id); res.Code != 1 {
		t.Fatalf("request run on a waiver: %d", res.Code)
	}
}
