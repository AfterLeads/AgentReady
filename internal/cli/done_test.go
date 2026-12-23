package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/testkit"
)

// testName is a test name that carries a criterion identifier, the way a project names its tests.
func testName(ac string) string { return "Test" + strings.ReplaceAll(ac, "-", "_") + "_SessionStarts" }

// tap writes the check script the unit gate runs: TAP lines on standard output.
func tap(t *testing.T, dir string, lines ...string) {
	t.Helper()
	var b strings.Builder
	b.WriteString("echo '1.." + strconv.Itoa(len(lines)) + "'\n")
	for _, l := range lines {
		b.WriteString("echo '" + l + "'\n")
	}
	testkit.WriteFile(t, dir, "internal/auth/check.sh", b.String())
}

// commit commits every change with the task trailer. Without a task it is a commit a human makes with the hooks
// bypassed (git -c core.hooksPath=<null device>), which is the documented way round them for a person at a terminal.
func commit(t *testing.T, dir, msg, task string) {
	t.Helper()
	testkit.Git(t, dir, "add", "-A")
	if task == "" {
		testkit.Git(t, dir, "-c", "core.hooksPath="+os.DevNull, "commit", "-q", "--no-verify", "-m", msg)
		return
	}
	testkit.Git(t, dir, "commit", "-q", "-m", msg+"\n\nRefs: "+task)
}

// doneProject is a started task with a unit gate, a second criterion verified by manual check, and every step
// complete. Nothing is committed on the feature branch yet.
type doneProject struct {
	*project
	manual string // the criterion verified by manual check
}

func newDoneProject(t *testing.T, limits string, setup ...func(dir string)) *doneProject {
	t.Helper()
	return newDoneProjectApproved(t, limits, func(p *project) { testkit.ApprovePlan(t, p.dir, p.clock, p.plan) }, setup...)
}

// newDoneProjectApproved is newDoneProject with the plan approved by approve.
func newDoneProjectApproved(t *testing.T, limits string, approve func(p *project), setup ...func(dir string)) *doneProject {
	t.Helper()
	p := newProject(t, false)
	r := p.r
	req2, req2File := created(t, r.Must(t, "new", "req", "--title", "Readable sign-in", "--priority", "must",
		"--statement", "The sign-in screen shall be readable by a screen reader.", "--ac", "Given a screen reader, the sign-in form is announced.", "--json"))
	text := vaultFile(t, p.dir, req2File)
	writeVault(t, p.dir, req2File, strings.Replace(strings.Replace(text, "method: test", "method: manual", 1), "level: unit", "level: manual", 1))
	fill(t, p.dir, req2File, "status", "approved")
	manual := regexp.MustCompile(`AR-AC-\d+`).FindString(vaultFile(t, p.dir, req2File))
	fill(t, p.dir, p.featFile, "requirements", "["+p.req+", "+req2+"]")
	fill(t, p.dir, p.featFile, "acceptance", "["+p.ac+", "+manual+"]")
	fill(t, p.dir, p.taskFile, "acceptance", "["+p.ac+", "+manual+"]")
	fill(t, p.dir, p.taskFile, "gates", "[unit]")
	fill(t, p.dir, p.taskFile, "budget", "{attempts: 20, minutes: 90}")
	setTop(t, p.dir, "gates", `gates:
    - {id: unit, run: "sh internal/auth/check.sh", parser: tap, tags: [unit]}`)
	setTop(t, p.dir, "gate_profiles", "gate_profiles:\n    task: [unit]\n    feature: [unit]")
	if limits != "" {
		setTop(t, p.dir, "limits", limits)
	}
	for _, f := range setup {
		f(p.dir)
	}
	r.Must(t, "plan", "check")
	r.Must(t, "plan", "propose", "--reason", "first complete plan")
	approve(p)
	p.session(t)
	r.Must(t, "feature", "start", p.feat)
	r.Must(t, "task", "start", p.task)
	for _, s := range []string{"S1", "S2", "S3"} {
		r.Must(t, "step", "done", p.task, s)
	}
	return &doneProject{project: p, manual: manual}
}

// done runs task done with --json and returns the exit code, the error code and the refused condition.
func (p *doneProject) done(t *testing.T, args ...string) (int, string, map[string]any) {
	t.Helper()
	res := p.r.Run(append([]string{"task", "done", p.task, "--json"}, args...)...)
	env := res.JSON(t)
	d, _ := env["data"].(map[string]any)
	code := ""
	if e, ok := env["error"].(map[string]any); ok {
		code, _ = e["code"].(string)
		if msg, _ := e["message"].(string); msg != "" && d != nil {
			d["message"] = msg
		}
	}
	return res.Code, code, d
}

func refusedGroup(t *testing.T, d map[string]any) (float64, string) {
	t.Helper()
	r, ok := d["refused"].(map[string]any)
	if !ok {
		t.Fatalf("not refused: %v", d)
	}
	b, _ := json.Marshal(r["failures"])
	return r["group"].(float64), string(b)
}

func expectRefused(t *testing.T, p *doneProject, group float64, wants ...string) map[string]any {
	t.Helper()
	code, ecode, d := p.done(t)
	if code != 1 || ecode != "AR-E0830" {
		t.Fatalf("task done should be refused with D%v: exit %d %s %v", group, code, ecode, d)
	}
	g, failures := refusedGroup(t, d)
	cond := d["refused"].(map[string]any)["condition"].(string)
	if g != group || !strings.HasPrefix(cond, "D"+strings.TrimSuffix(strings.TrimSuffix(jsonNum(group), ".0"), ".")) {
		t.Fatalf("refused in group %v (%s), want D%v: %s", g, cond, group, failures)
	}
	for _, w := range wants {
		if !strings.Contains(failures, w) {
			t.Fatalf("D%v refusal does not name %q: %s", group, w, failures)
		}
	}
	return d
}

func jsonNum(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}

func TestAR_AC_03051_TaskDoneChecksEachConditionOfTheDefinitionOfDone(t *testing.T) {
	p := newDoneProject(t, "")
	r, dir := p.r, p.dir
	tap(t, dir, "ok 1 - "+testName(p.ac))
	testkit.WriteFile(t, dir, "internal/auth/session.go", "package auth\n\n// Start starts a session.\nfunc Start() {}\n")

	t.Run("AR_AC_04171 uncommitted changes are refused and named", func(t *testing.T) {
		expectRefused(t, p, 2, "internal/auth/check.sh", "internal/auth/session.go")
	})
	commit(t, dir, "feat(auth): start a session", "")

	t.Run("AR_AC_09061 no linked commit is refused", func(t *testing.T) {
		expectRefused(t, p, 3, "Refs: "+p.task)
	})
	testkit.WriteFile(t, dir, "outside.txt", "not in scope\n")
	commit(t, dir, "chore: outside the scope", p.task)
	t.Run("AR_AC_09061 a path outside the task and feature scope is refused", func(t *testing.T) {
		expectRefused(t, p, 4, "outside.txt is outside")
	})
	testkit.Git(t, dir, "reset", "-q", "--hard", "HEAD~1")
	r.Must(t, "task", "attribute", p.task, "HEAD")

	t.Run("D1 a session without the lease is refused", func(t *testing.T) {
		r.Must(t, "session", "end")
		p.session(t)
		expectRefused(t, p, 1, "does not hold the lease")
		r.Must(t, "task", "start", p.task)
	})

	t.Run("AR_AC_04173 a failing gate is refused with the gate and the failing tests", func(t *testing.T) {
		tap(t, dir, "not ok 1 - "+testName(p.ac))
		commit(t, dir, "test: break it", p.task)
		d := expectRefused(t, p, 5, "gate unit", testName(p.ac))
		if d["refused"].(map[string]any)["counted"] != true {
			t.Fatal("a gate failure counts as an attempt")
		}
		testkit.Git(t, dir, "reset", "-q", "--hard", "HEAD~1")
	})

	t.Run("AR_AC_04172 a criterion without a passing test is refused and named", func(t *testing.T) {
		tap(t, dir, "ok 1 - TestSomethingElse")
		commit(t, dir, "test: rename", p.task)
		expectRefused(t, p, 6, p.ac+" has no passing test")
		testkit.Git(t, dir, "reset", "-q", "--hard", "HEAD~1")
	})

	t.Run("D6 a manual criterion needs an evidence note", func(t *testing.T) {
		expectRefused(t, p, 6, p.manual+" (method manual) has no evidence note")
		if res := r.Run("evidence", "add", "--criterion", p.ac, "--note", "looked at it"); res.Code != 1 || !strings.Contains(res.Stderr, "verified by a test") {
			t.Fatalf("a test criterion is not satisfied by a note: %d %s", res.Code, res.Stderr)
		}
		r.Must(t, "evidence", "add", "--criterion", p.manual, "--note", "read the form with a screen reader")
	})

	t.Run("AR_AC_04251 no documentation change is refused", func(t *testing.T) {
		// the plan is approved: the waiver goes through a change request, and docs paths are open to every task
		expectRefused(t, p, 8, "no documentation path changed", "allowed in every task", "through a change request")
	})

	t.Run("AR_AC_04241 a placeholder or a newly skipped test is refused unless a tracked exception exists", func(t *testing.T) {
		testkit.WriteFile(t, dir, "internal/auth/expiry.go", "package auth\n\n// Expire is TODO(stub).\nfunc Expire() {}\n")
		commit(t, dir, "feat(auth): expiry stub", p.task)
		expectRefused(t, p, 7, "internal/auth/expiry.go:3 adds the placeholder")
		r.Must(t, "evidence", "add", "--exception", "internal/auth/expiry.go", "--note", "expiry lands in AR-TASK-0009")
		expectRefused(t, p, 8) // past D7 now
		testkit.WriteFile(t, dir, "internal/auth/session_test.go", "package auth\n\nimport \"testing\"\n\nfunc TestLater(t *testing.T) {\n\tt.Skip(\"later\")\n}\n")
		commit(t, dir, "test: skip", p.task)
		expectRefused(t, p, 7, "internal/auth/session_test.go:6 adds a skipped test")
		// A later commit that takes the skip out again clears it: only what stands at the head counts.
		testkit.WriteFile(t, dir, "internal/auth/session_test.go", "package auth\n\nimport \"testing\"\n\nfunc TestLater(t *testing.T) {}\n")
		commit(t, dir, "test: run it", p.task)
		expectRefused(t, p, 8)
		testkit.Git(t, dir, "reset", "-q", "--hard", "HEAD~2")
	})

	testkit.WriteFile(t, dir, "docs/auth.md", "# Sign-in\n\nA session starts when the user signs in.\n")
	commit(t, dir, "docs: sign-in", p.task)

	var doneData map[string]any
	t.Run("AR_AC_04174 a task meeting every condition is done with its evidence runs", func(t *testing.T) {
		code, ecode, d := p.done(t, "--note", "all green")
		if code != 0 || d["done"] != true {
			t.Fatalf("task done: %d %s %v", code, ecode, d)
		}
		doneData = d
		runs := d["runs"].([]any)
		if len(runs) != 1 || !strings.HasPrefix(runs[0].(string), "AR-RUN-") {
			t.Fatalf("evidence runs: %v", d)
		}
		show := data(t, r.Must(t, "task", "show", p.task, "--json"))
		impl := show["implementation"].(map[string]any)
		if impl["done"] != true || len(impl["evidence"].([]any)) != 1 || impl["evidence"].([]any)[0] != runs[0] || show["status"] != "done" {
			t.Fatalf("implementation facet: %v", show)
		}
		if show["lease"] != nil {
			t.Fatalf("the lease is released: %v", show["lease"])
		}
	})

	t.Run("AR_AC_04132 task done on a done task exits 0 with the same evidence and no new event", func(t *testing.T) {
		before := len(readEvents(t, dir))
		code, _, d := p.done(t)
		if code != 0 || d["already_done"] != true {
			t.Fatalf("again: %d %v", code, d)
		}
		a, _ := json.Marshal(d["runs"])
		b, _ := json.Marshal(doneData["runs"])
		if string(a) != string(b) {
			t.Fatalf("same evidence: %s vs %s", a, b)
		}
		if after := len(readEvents(t, dir)); after != before {
			t.Fatalf("no new event: %d → %d", before, after)
		}
	})

	t.Run("AR_AC_04081 task show lists the commits and changed files found through the trailers", func(t *testing.T) {
		show := data(t, r.Must(t, "task", "show", p.task, "--json"))
		commits := show["implementation"].(map[string]any)["commits"].([]any)
		files, _ := json.Marshal(show["files"])
		if len(commits) < 3 {
			t.Fatalf("commits: %v", commits)
		}
		for _, f := range []string{"internal/auth/session.go", "internal/auth/expiry.go", "docs/auth.md"} {
			if !strings.Contains(string(files), f) {
				t.Fatalf("files miss %s: %s", f, files)
			}
		}
	})

	t.Run("AR_AC_04111 refusals and failed gates are events with reasons, with the attempted-fix note", func(t *testing.T) {
		show := data(t, r.Must(t, "task", "show", p.task, "--json"))
		hist, _ := json.Marshal(show["history"])
		for _, want := range []string{`"type":"task.done.refused"`, "D5 the task", "gate unit: fail", `"type":"run.completed"`, `"type":"task.done"`, "note: all green", `"type":"commit.linked"`} {
			if !strings.Contains(string(hist), want) {
				t.Fatalf("history misses %s:\n%s", want, hist)
			}
		}
		out := r.Must(t, "task", "show", p.task).Stdout
		if !strings.Contains(out, "task.done.refused") {
			t.Fatalf("task show prints the history:\n%s", out)
		}
	})

	t.Run("AR_AC_03172 the trace links the task's commits, the passing tests and the evidence run", func(t *testing.T) {
		res := r.Run("trace", "--json")
		rows := data(t, res)["rows"].([]any)
		found := false
		for _, x := range rows {
			row := x.(map[string]any)
			if row["criterion"] != p.ac {
				continue
			}
			found = true
			b, _ := json.Marshal(row)
			if len(row["commits"].([]any)) < 3 || !strings.Contains(string(b), testName(p.ac)) || !strings.Contains(string(b), doneData["runs"].([]any)[0].(string)) || row["status"] != "done" {
				t.Fatalf("trace row: %s", b)
			}
		}
		if !found {
			t.Fatal("no trace row for the criterion")
		}
	})

	t.Run("AR_AC_09091 feature verify runs the feature profile and feature status lists the prerequisites", func(t *testing.T) {
		st := data(t, r.Run("feature", "status", p.feat, "--json"))
		pre := st["prerequisites"].([]any)
		if pre[0].(map[string]any)["id"] != "F1" || pre[0].(map[string]any)["pass"] != true ||
			pre[1].(map[string]any)["id"] != "F2" || pre[1].(map[string]any)["pass"] != false || pre[1].(map[string]any)["command"] != "agentready feature verify "+p.feat {
			t.Fatalf("before feature verify: %v", pre)
		}
		if res := r.Run("feature", "status", p.feat); res.Code != 1 || !strings.Contains(res.Stdout, "F2 FAIL") || !strings.Contains(res.Stdout, "do: agentready feature verify") {
			t.Fatalf("feature status text: %d\n%s", res.Code, res.Stdout)
		}
		testkit.WriteFile(t, dir, "scratch.txt", "x\n")
		if res := r.Run("feature", "verify", p.feat); res.Code != 1 || !strings.Contains(res.Stderr, "uncommitted") {
			t.Fatalf("a dirty tree is refused: %d %s", res.Code, res.Stderr)
		}
		_ = os.Remove(filepath.Join(dir, "scratch.txt"))
		rec := data(t, r.Must(t, "feature", "verify", p.feat, "--json"))
		if rec["profile"] != "feature" || rec["feature"] != p.feat || rec["dirty"] != false || rec["result"] != "pass" {
			t.Fatalf("feature verify: %v", rec)
		}
		st = data(t, r.Run("feature", "status", p.feat, "--json"))
		if pre := st["prerequisites"].([]any); pre[1].(map[string]any)["pass"] != true || pre[2].(map[string]any)["id"] != "F3" || st["eligible"] != false {
			t.Fatalf("after feature verify: %v", st)
		}
	})
}

func TestAR_AC_04121_AttemptLimitAndRepeatedFailureOpenAnEscalation(t *testing.T) {
	t.Run("the attempt limit", func(t *testing.T) {
		p := newDoneProject(t, "limits:\n    task_attempts: 3\n    review_rounds: 3\n    same_failure_repeats: 5\n    lock_wait_seconds: 30\n    lease_minutes: 30\n    checkpoint_minutes: 10")
		fill(t, p.dir, p.taskFile, "budget", "{attempts: 0, minutes: 90}")
		testkit.WriteFile(t, p.dir, "internal/auth/session.go", "package auth\n")
		for i, name := range []string{"TestA", "TestB", "TestC"} {
			tap(t, p.dir, "not ok 1 - "+name)
			commit(t, p.dir, "test: attempt", p.task)
			code, ecode, d := p.done(t)
			if code != 1 || ecode != "AR-E0830" {
				t.Fatalf("attempt %d: %d %s", i+1, code, ecode)
			}
			esc := d["refused"].(map[string]any)["escalation"]
			if (i < 2) != (esc == nil) {
				t.Fatalf("attempt %d escalation %v", i+1, esc)
			}
		}
		code, ecode, _ := p.done(t)
		if code != 5 || ecode != "AR-E0834" {
			t.Fatalf("the attempt after the limit waits for the human: %d %s", code, ecode)
		}
		show := data(t, p.r.Must(t, "task", "show", p.task, "--json"))
		if show["work"] != "blocked" || show["block_kind"] != "escalation" || !strings.HasPrefix(show["escalation"].(string), "AR-ESC-") {
			t.Fatalf("blocked by the escalation: %v", show)
		}
		if res := p.r.Run("task", "unblock", p.task); res.Code != 5 {
			t.Fatalf("only a human resolves it: %d %s", res.Code, res.Stderr)
		}
		next := p.r.Must(t, "next").Stdout
		if !strings.Contains(next, "a human resolves AR-ESC-") {
			t.Fatalf("next says why:\n%s", next)
		}
		st := data(t, p.r.Must(t, "status", "--json"))
		if b, _ := json.Marshal(st["pending"]); !strings.Contains(string(b), "resolve AR-ESC-") {
			t.Fatalf("status lists the escalation: %v", st["pending"])
		}
	})
	t.Run("the third identical failure", func(t *testing.T) {
		p := newDoneProject(t, "")
		testkit.WriteFile(t, p.dir, "internal/auth/session.go", "package auth\n")
		tap(t, p.dir, "not ok 1 - TestSame")
		commit(t, p.dir, "test: same failure", p.task)
		for i := 1; i <= 3; i++ {
			_, _, d := p.done(t)
			esc := d["refused"].(map[string]any)["escalation"]
			if (i < 3) != (esc == nil) {
				t.Fatalf("failure %d escalation %v", i, esc)
			}
		}
		esc := data(t, p.r.Must(t, "task", "show", p.task, "--json"))["escalation"].(string)
		events := readEvents(t, p.dir)
		cause := ""
		for _, ev := range events {
			if ev["type"] == "escalation.opened" {
				cause = ev["data"].(map[string]any)["cause"].(string)
			}
		}
		if esc == "" || !strings.Contains(cause, "the same failure repeated 3 times") {
			t.Fatalf("escalation %s cause %q", esc, cause)
		}
	})
}

func TestAR_AC_04151_TaskBlockRecordsReasonKindAndCondition(t *testing.T) {
	p := newProject(t, true)
	r := p.r
	p.session(t)
	r.Must(t, "feature", "start", p.feat)
	r.Must(t, "task", "start", p.task)
	if res := r.Run("task", "block", p.task, "--reason", "x", "--kind", "mood", "--until", "y"); res.Code != 2 {
		t.Fatalf("an unknown kind: %d %s", res.Code, res.Stderr)
	}
	if res := r.Run("task", "block", p.task, "--reason", "x"); res.Code != 2 {
		t.Fatalf("kind and condition are required: %d %s", res.Code, res.Stderr)
	}
	r.Must(t, "task", "block", p.task, "--kind", "question", "--reason", "token lifetime unknown", "--until", "the question is answered")
	show := data(t, r.Must(t, "task", "show", p.task, "--json"))
	if show["work"] != "blocked" || show["blocked"] != "token lifetime unknown" || show["block_kind"] != "question" || show["block_until"] != "the question is answered" || show["lease"] != nil {
		t.Fatalf("blocked: %v", show)
	}
	next := data(t, r.Must(t, "next", "--json"))
	b, _ := json.Marshal(next)
	if !strings.Contains(string(b), "blocked (question): token lifetime unknown; unblocked when the question is answered") {
		t.Fatalf("next skips the task and says why: %s", b)
	}
	if res := r.Run("task", "start", p.task); res.Code != 1 || !strings.Contains(res.Stderr+res.Stdout, "blocked (question)") {
		t.Fatalf("a blocked task does not start: %d %s %s", res.Code, res.Stderr, res.Stdout)
	}
	r.Must(t, "task", "unblock", p.task, "--reason", "answered: one hour")
	if w := data(t, r.Must(t, "task", "show", p.task, "--json"))["work"]; w != "active" {
		t.Fatalf("restored to active: %v", w)
	}
	if res := r.Run("task", "unblock", p.task); res.Code != 3 {
		t.Fatalf("nothing to unblock: %d", res.Code)
	}
	r.Must(t, "task", "start", p.task)
}

func TestAR_AC_04181_ExceededBudgetsWarnOrBlockAsConfigured(t *testing.T) {
	p := newDoneProject(t, "")
	r, dir := p.r, p.dir
	setTop(t, dir, "budgets", "budgets:\n    mode: warn\n    minutes: 120\n    commands: 2\n    changed_files: 40\n    changed_lines: 1500")
	r.Must(t, "run", "--", "true")
	r.Must(t, "run", "--", "true")
	res := r.Must(t, "run", "--", "true")
	if !strings.Contains(res.Stderr, "is over its command budget: 3 of 2 (budgets.commands; mode warn)") {
		t.Fatalf("command budget warning:\n%s", res.Stderr)
	}
	// Time: the task's own budget is 90 minutes.
	p.clock.T = p.clock.T.Add(2 * time.Hour)
	r.Must(t, "task", "start", p.task) // renew the lease after the clock moved
	tap(t, dir, "ok 1 - "+testName(p.ac))
	testkit.WriteFile(t, dir, "internal/auth/session.go", "package auth\n\nfunc Start() {}\n\nfunc Stop() {}\n")
	testkit.WriteFile(t, dir, "docs/auth.md", "# Sign-in\n")
	commit(t, dir, "feat(auth): session", p.task)
	r.Must(t, "evidence", "add", "--criterion", p.manual, "--note", "checked by hand")
	// Lines in block mode: task done is refused in D10.
	setTop(t, dir, "budgets", "budgets:\n    mode: block\n    minutes: 120\n    commands: 200\n    changed_files: 40\n    changed_lines: 3")
	res = r.Run("task", "done", p.task, "--json")
	env := res.JSON(t)
	warns, _ := json.Marshal(env["warnings"])
	if res.Code != 1 || !strings.Contains(string(warns), "time budget: 120 of 90") {
		t.Fatalf("time warning: %d %s", res.Code, warns)
	}
	d := data(t, res)
	if g, failures := refusedGroup(t, d); g != 10 || !strings.Contains(failures, "changed lines budget") {
		t.Fatalf("block mode refuses in D10: %v %s", g, failures)
	}
	show := data(t, r.Must(t, "task", "show", p.task, "--json"))
	if b, _ := json.Marshal(show["budgets_exceeded"]); !strings.Contains(string(b), "command") || !strings.Contains(string(b), "time") || !strings.Contains(string(b), "changed lines") {
		t.Fatalf("budget.exceeded recorded: %s", b)
	}
	// Block mode also blocks the task and opens a budget escalation; a human accepts the budgets and the task finishes.
	esc, _ := show["escalation"].(string)
	if show["work"] != "blocked" || esc == "" {
		t.Fatalf("block mode blocks the task with an escalation: %v %v", show["work"], show["escalation"])
	}
	human := &testkit.Runner{Dir: dir, Clock: p.clock}
	if res := human.RunHuman("resolve", esc, "--decision", "extend:2"); res.Code == 0 {
		t.Fatal("a budget escalation is not extended by attempts")
	}
	if res := human.RunHuman("resolve", esc, "--decision", "accept"); res.Code != 0 {
		t.Fatalf("accept: %d %s", res.Code, res.Stderr)
	}
	r.Must(t, "task", "start", p.task)
	if code, ecode, d := p.done(t); code != 0 {
		t.Fatalf("accepted budgets warn but no longer block: %d %s %v", code, ecode, d)
	}
}

func TestAR_AC_03173_ExistingBehaviourIsVerifiedByATestAtTheProtectedHead(t *testing.T) {
	r, dir := verifyProject(t)
	_, reqFile := created(t, r.Must(t, "new", "req", "--title", "Existing export", "--priority", "must",
		"--statement", "The system shall export reports.", "--ac", "Given a report, export writes a file.", "--json"))
	fill(t, dir, reqFile, "baseline", "existing")
	fill(t, dir, reqFile, "status", "approved")
	ac := regexp.MustCompile(`AR-AC-\d+`).FindString(vaultFile(t, dir, reqFile))
	gap := func() bool {
		res := r.Run("trace", "--json")
		b, _ := json.Marshal(data(t, res)["gaps"])
		return strings.Contains(string(b), ac+" describes existing behaviour")
	}
	if !gap() {
		t.Fatal("existing behaviour without a test is a gap")
	}
	testkit.WriteFile(t, dir, "reports/export.tap", "1..1\nok 1 - "+testName(ac)+"\n")
	commit(t, dir, "test: export", "")
	setTop(t, dir, "gates", `gates:
    - {id: unit, run: "cat reports/export.tap", parser: tap}`)
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [unit]")
	// A dirty tree is not evidence.
	testkit.WriteFile(t, dir, "scratch.txt", "x\n")
	r.Must(t, "verify")
	if !gap() {
		t.Fatal("a run on a dirty tree decides nothing")
	}
	_ = os.Remove(filepath.Join(dir, "scratch.txt"))
	r.Must(t, "verify")
	if gap() {
		t.Fatal("a passing test at the protected head closes the gap")
	}
	rows := data(t, r.Run("trace", "--json"))["rows"].([]any)
	for _, x := range rows {
		if row := x.(map[string]any); row["criterion"] == ac && row["status"] != "verified" {
			t.Fatalf("verified: %v", row)
		}
	}
	testkit.WriteFile(t, dir, "reports/export.tap", "1..1\nnot ok 1 - "+testName(ac)+"\n")
	commit(t, dir, "test: export breaks", "")
	_ = r.Run("verify")
	if !gap() {
		t.Fatal("a failing test reopens the gap")
	}
}

func TestAR_AC_04161_StatusAndProgressMatchTheGoldenOutput(t *testing.T) {
	p := newProject(t, false)
	r := p.r
	t2, t2File := created(t, r.Must(t, "new", "task", "--feature", p.feat, "--title", "Session expiry", "--json"))
	fill(t, p.dir, t2File, "acceptance", "["+p.ac+"]")
	fill(t, p.dir, t2File, "scope", `{paths: ["internal/auth/**"], max_files: 12, max_lines: 400}`)
	r.Must(t, "plan", "propose", "--reason", "two tasks")
	testkit.ApprovePlan(t, p.dir, p.clock, p.plan)
	p.session(t)
	r.Must(t, "feature", "start", p.feat)
	r.Must(t, "task", "start", p.task)
	r.Must(t, "task", "block", t2, "--kind", "dependency", "--reason", "needs the session store", "--until", p.task+" is done")
	res := r.Must(t, "status", "--json")
	var env map[string]any
	if err := json.Unmarshal([]byte(res.Stdout), &env); err != nil {
		t.Fatal(err)
	}
	d := env["data"].(map[string]any)
	d["head"], d["project"] = "<head>", "<project>"
	for _, s := range d["sessions"].([]any) {
		s.(map[string]any)["worktree"] = "<worktree>"
		s.(map[string]any)["host"] = "<host>"
	}
	got, _ := json.MarshalIndent(d, "", "  ")
	golden(t, "status.golden.json", string(got)+"\n")
	golden(t, "progress.golden.md", vaultFile(t, p.dir, "views/PROGRESS.md"))
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Fatalf("%s differs (go test ./internal/cli -run 04161 -update):\n%s", path, got)
	}
}
