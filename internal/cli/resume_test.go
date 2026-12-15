package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/testkit"
)

// resumeReport runs resume (or resume --check) with --json and returns the exit code and the report.
func resumeReport(t *testing.T, r *testkit.Runner, args ...string) (int, map[string]any) {
	t.Helper()
	res := r.Run(append([]string{"resume", "--json"}, args...)...)
	d := data(t, res)
	if d == nil {
		t.Fatalf("resume %v: no report: %d\n%s\n%s", args, res.Code, res.Stdout, res.Stderr)
	}
	return res.Code, d
}

// check returns the first check of the report with the identifier and, if given, the result.
func check(d map[string]any, id string, result ...string) map[string]any {
	for _, c := range d["checks"].([]any) {
		m := c.(map[string]any)
		if m["id"] != id {
			continue
		}
		if len(result) == 0 || m["result"] == result[0] {
			return m
		}
	}
	return nil
}

func mustCheck(t *testing.T, d map[string]any, id, result string) map[string]any {
	t.Helper()
	c := check(d, id, result)
	if c == nil {
		b, _ := json.MarshalIndent(d["checks"], "", "  ")
		t.Fatalf("no %s check with result %s:\n%s", id, result, b)
	}
	return c
}

// recovery returns the recovery block of the task.
func recovery(t *testing.T, d map[string]any, task string) map[string]any {
	t.Helper()
	for _, x := range d["tasks"].([]any) {
		if m := x.(map[string]any); m["task"] == task {
			return m
		}
	}
	b, _ := json.MarshalIndent(d, "", "  ")
	t.Fatalf("no recovery block for %s:\n%s", task, b)
	return nil
}

// bypass commits a change on a branch the way a person with the hooks switched off would, and switches back.
func bypass(t *testing.T, dir, branch, file, msg string) string {
	t.Helper()
	back := strings.TrimSpace(testkit.Git(t, dir, "branch", "--show-current"))
	if branch != back {
		testkit.Git(t, dir, "switch", "-q", branch)
	}
	testkit.WriteFile(t, dir, file, msg+"\n")
	commit(t, dir, msg, "")
	oid := strings.TrimSpace(testkit.Git(t, dir, "rev-parse", "HEAD"))
	if branch != back {
		testkit.Git(t, dir, "switch", "-q", back)
	}
	return oid
}

// setSteps gives the task n steps, S1 … Sn.
func setSteps(t *testing.T, p *project, n int) {
	t.Helper()
	text := vaultFile(t, p.dir, p.taskFile)
	var b strings.Builder
	b.WriteString("steps:\n")
	for i := 1; i <= n; i++ {
		b.WriteString("  - {id: S" + itoa(i) + ", text: \"Step " + itoa(i) + ".\"}\n")
	}
	re := regexp.MustCompile(`(?s)steps:\n.*?\ngates:`)
	if !re.MatchString(text) {
		t.Fatalf("the task has no steps block:\n%s", text)
	}
	writeVault(t, p.dir, p.taskFile, re.ReplaceAllLiteralString(text, b.String()+"gates:"))
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func strList(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestAR_AC_05011_ResumeReportsCursorFilesCommitsRunsAndOneCommand(t *testing.T) {
	p := newProject(t, false)
	r, dir := p.r, p.dir
	setSteps(t, p, 14)
	fill(t, dir, p.taskFile, "gates", "[unit]")
	fill(t, dir, p.taskFile, "budget", "{attempts: 20, minutes: 90}")
	setTop(t, dir, "gates", `gates:
    - {id: unit, run: "sh internal/auth/check.sh", parser: tap, tags: [unit]}`)
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [unit]\n    feature: [unit]")
	r.Must(t, "plan", "check")
	r.Must(t, "plan", "propose", "--reason", "first complete plan")
	testkit.ApprovePlan(t, dir, p.clock, p.plan)
	p.session(t)
	r.Must(t, "feature", "start", p.feat)
	r.Must(t, "task", "start", p.task)

	// A passing run, then a failing one, then a recorded command.
	tap(t, dir, "ok 1 - "+testName(p.ac))
	testkit.WriteFile(t, dir, "internal/auth/session.go", "package auth\n")
	commit(t, dir, "feat(auth): a session", p.task)
	r.Must(t, "verify", "--task", p.task)
	tap(t, dir, "not ok 1 - "+testName(p.ac))
	commit(t, dir, "test: a failing case", p.task)
	if res := r.Run("verify", "--task", p.task); res.Code == 0 {
		t.Fatalf("the failing gate passed:\n%s", res.Stdout)
	}
	r.Must(t, "run", "--", "git", "status", "--short")
	for i := 1; i <= 12; i++ {
		r.Must(t, "step", "done", p.task, "S"+itoa(i))
	}
	// One commit after the checkpoint, then step 13 is interrupted with four modified files.
	testkit.WriteFile(t, dir, "internal/auth/token.go", "package auth\n")
	commit(t, dir, "feat(auth): a token", p.task)
	testkit.WriteFile(t, dir, "internal/auth/session.go", "package auth\n\n// Start starts a session.\nfunc Start() {}\n")
	for _, f := range []string{"a.go", "b.go", "c.go"} {
		testkit.WriteFile(t, dir, "internal/auth/"+f, "package auth\n")
	}

	code, d := resumeReport(t, r)
	if code != 0 || d["consistent"] != true {
		t.Fatalf("resume: exit %d %v", code, d)
	}
	x := recovery(t, d, p.task)
	if x["cursor"] != "S13" || x["last_done"] != "S12" || x["class"] != "dirty" {
		t.Fatalf("cursor %v, last done %v, class %v", x["cursor"], x["last_done"], x["class"])
	}
	var files []string
	for _, f := range x["files"].([]any) {
		files = append(files, f.(map[string]any)["path"].(string))
	}
	sort.Strings(files)
	if strings.Join(files, " ") != "internal/auth/a.go internal/auth/b.go internal/auth/c.go internal/auth/session.go" {
		t.Fatalf("files: %v", files)
	}
	if commits := strList(x["commits"]); len(commits) != 1 || !strings.Contains(commits[0], "a token") {
		t.Fatalf("commits since the checkpoint: %v", commits)
	}
	if v := strList(x["verified"]); len(v) == 0 || !strings.HasPrefix(v[0], "unit at ") {
		t.Fatalf("last passing run: %v", v)
	}
	if f := strList(x["failed"]); len(f) == 0 || !strings.Contains(f[0], testName(p.ac)) {
		t.Fatalf("last failing run: %v", f)
	}
	if c := strList(x["commands"]); len(c) == 0 || !strings.HasPrefix(c[0], "git status --short (exit 0") {
		t.Fatalf("commands: %v", c)
	}
	rec, _ := x["recommend"].(string)
	if !strings.HasPrefix(rec, "agentready verify --task "+p.task) || !strings.Contains(rec, "S13") || d["recommend"] != rec {
		t.Fatalf("recommended: %q, report %q", rec, d["recommend"])
	}
	// The text report names the same, with one recommended command.
	out := r.Must(t, "resume").Stdout
	for _, want := range []string{"continue at : S13 (last done S12)", "internal/auth/a.go", "a token", "Recommended: agentready verify --task " + p.task} {
		if !strings.Contains(out, want) {
			t.Fatalf("the report does not show %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "Recommended:") != 1 {
		t.Fatalf("more than one recommended command:\n%s", out)
	}
}

func TestAR_AC_05012_ResumeClassifiesCleanDirtyDivergedOrphanedAndCorrupt(t *testing.T) {
	cases := []struct {
		class, rec string
		code       int
		set        func(t *testing.T, p *project)
	}{
		{"clean", "agentready task show ", 0, func(t *testing.T, p *project) {}},
		{"dirty", "agentready verify --task ", 0, func(t *testing.T, p *project) {
			testkit.WriteFile(t, p.dir, "internal/auth/x.go", "package auth\n")
		}},
		{"diverged", "agentready task show ", 0, func(t *testing.T, p *project) {
			testkit.WriteFile(t, p.dir, "outside.txt", "not in scope\n")
		}},
		{"diverged", "agentready task attribute ", 1, func(t *testing.T, p *project) {
			bypass(t, p.dir, p.branch, "internal/auth/y.go", "feat(auth): no trailer")
		}},
		{"orphaned", "agentready task start ", 0, func(t *testing.T, p *project) {
			p.r.Must(t, "session", "end")
		}},
		{"corrupt", "", 1, func(t *testing.T, p *project) {
			testkit.WriteFile(t, p.dir, "internal/auth/z.go", "package auth\n")
			commit(t, p.dir, "feat(auth): linked", p.task)
			testkit.Git(t, p.dir, "reset", "-q", "--hard", "HEAD~1")
		}},
	}
	for _, c := range cases {
		t.Run(c.class+" "+strings.TrimSpace(c.rec), func(t *testing.T) {
			p := workProject(t)
			c.set(t, p)
			code, d := resumeReport(t, p.r)
			x := recovery(t, d, p.task)
			if code != c.code || x["class"] != c.class {
				t.Fatalf("exit %d class %v (%v), want exit %d class %s", code, x["class"], x["why"], c.code, c.class)
			}
			if rec, _ := x["recommend"].(string); !strings.HasPrefix(rec, c.rec) {
				t.Fatalf("recommended %q, want %q…", rec, c.rec)
			}
		})
	}
}

func TestAR_AC_05021_AR_AC_05091_EachMismatchIsReportedWithARepairHint(t *testing.T) {
	p := workProject(t)
	r, dir := p.r, p.dir
	consistent := func(t *testing.T) {
		t.Helper()
		if code, d := resumeReport(t, r, "--check"); code != 0 || d["consistent"] != true {
			b, _ := json.MarshalIndent(d["checks"], "", "  ")
			t.Fatalf("not consistent: exit %d\n%s", code, b)
		}
	}
	fails := func(t *testing.T, id, result, hint string) map[string]any {
		t.Helper()
		code, d := resumeReport(t, r, "--check")
		c := mustCheck(t, d, id, result)
		if code != 1 || d["consistent"] != false || !strings.Contains(c["do"].(string), hint) || d["recommend"] == "" {
			t.Fatalf("%s: exit %d, do %q, want %q; recommended %q", id, code, c["do"], hint, d["recommend"])
		}
		return d
	}
	consistent(t)

	t.Run("C2 an interrupted worklog line", func(t *testing.T) {
		var last string
		_ = filepath.WalkDir(filepath.Join(dir, ".agentready", "state", "events"), func(path string, e os.DirEntry, err error) error {
			if err == nil && !e.IsDir() && strings.HasSuffix(path, ".jsonl") && path > last {
				last = path
			}
			return nil
		})
		f, err := os.OpenFile(last, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(`{"seq":99999,"ty`)
		_ = f.Close()
		fails(t, "C2", "fail", "agentready resume")
		if _, d := resumeReport(t, r); check(d, "C2", "repaired") == nil {
			t.Fatalf("resume did not repair the line: %v", d["checks"])
		}
		consistent(t)
	})
	t.Run("C3 a stale snapshot", func(t *testing.T) {
		path := filepath.Join(dir, ".agentready", "state", "state.json")
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		m["last_seq"] = m["last_seq"].(float64) - 1
		b, _ = json.Marshal(m)
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		fails(t, "C3", "fail", "agentready resume (rebuilds it)")
		if _, d := resumeReport(t, r); check(d, "C3", "repaired") == nil {
			t.Fatalf("resume did not rebuild the snapshot: %v", d["checks"])
		}
		consistent(t)
	})
	t.Run("C5 a git operation in progress", func(t *testing.T) {
		head := strings.TrimSpace(testkit.Git(t, dir, "rev-parse", "HEAD"))
		// The markers git leaves while each operation waits.
		for _, op := range []struct{ marker, name string }{{"MERGE_HEAD", "merge"}, {"rebase-merge/", "rebase"},
			{"rebase-apply/", "rebase"}, {"CHERRY_PICK_HEAD", "cherry-pick"}, {"REVERT_HEAD", "revert"}, {"BISECT_LOG", "bisect"}} {
			path := filepath.Join(dir, ".git", strings.TrimSuffix(op.marker, "/"))
			var err error
			if strings.HasSuffix(op.marker, "/") {
				err = os.Mkdir(path, 0o700)
			} else {
				err = os.WriteFile(path, []byte(head+"\n"), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			d := fails(t, "C5", "fail", "finishes or aborts the "+op.name)
			if c := mustCheck(t, d, "C5", "fail"); c["detail"] != "a "+op.name+" is in progress" {
				t.Fatalf("%s: %v", op.marker, c["detail"])
			}
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
		}
		consistent(t)
	})
	t.Run("C6 the worktree on another branch", func(t *testing.T) {
		testkit.Git(t, dir, "switch", "-q", "main")
		d := fails(t, "C6", "fail", "switch to the task's branch")
		if items := strList(mustCheck(t, d, "C6", "fail")["items"]); len(items) != 1 || !strings.Contains(items[0], "git switch "+p.branch) {
			t.Fatalf("C6 items: %v", items)
		}
		testkit.Git(t, dir, "switch", "-q", p.branch)
		consistent(t)
	})
	t.Run("C8 a commit linked to no task", func(t *testing.T) {
		oid := bypass(t, dir, p.branch, "internal/auth/n.go", "feat(auth): no trailer")
		d := fails(t, "C8", "fail", "agentready task attribute")
		if u := strList(d["unattributed"]); len(u) != 1 || !strings.Contains(u[0], oid[:7]) {
			t.Fatalf("unattributed: %v", u)
		}
		r.Must(t, "task", "attribute", p.task, oid)
		consistent(t)
	})
	t.Run("C11 an approved item changed since its baseline", func(t *testing.T) {
		text := vaultFile(t, dir, p.reqFile)
		writeVault(t, dir, p.reqFile, strings.Replace(text, "The system shall let a user sign in.", "The system shall let any user sign in.", 1))
		d := fails(t, "C11", "fail", "plan change request")
		if items := strList(mustCheck(t, d, "C11", "fail")["items"]); len(items) == 0 {
			t.Fatalf("C11 names no item")
		}
		writeVault(t, dir, p.reqFile, text)
		consistent(t)
	})
}

func TestAR_AC_04083_TaskAttributeLinksACommitWithoutTheTrailer(t *testing.T) {
	p := workProject(t)
	oid := bypass(t, p.dir, p.branch, "internal/auth/n.go", "feat(auth): made without the trailer")
	if code, d := resumeReport(t, p.r, "--check"); code != 1 || len(strList(d["unattributed"])) != 1 {
		t.Fatalf("the commit is not reported: exit %d %v", code, d["unattributed"])
	}
	p.r.Must(t, "task", "attribute", p.task, oid)
	if code, d := resumeReport(t, p.r, "--check"); code != 0 || len(d["unattributed"].([]any)) != 0 {
		t.Fatalf("still reported after attribute: exit %d %v", code, d["unattributed"])
	}
	if out := p.r.Must(t, "task", "show", p.task).Stdout; !strings.Contains(out, oid[:7]) {
		t.Fatalf("task show does not list %s:\n%s", oid[:7], out)
	}
}

func TestAR_AC_05022_AProtectedBranchCommitIsAnIntegrityViolation(t *testing.T) {
	t.Run("resume --check, session start and feature start", func(t *testing.T) {
		p := newProject(t, true)
		oid := bypass(t, p.dir, "main", "hotfix.txt", "fix: straight on main")
		code, d := resumeReport(t, p.r, "--check")
		c := mustCheck(t, d, "C13", "violation")
		if code != 1 || !strings.Contains(c["detail"].(string), oid[:7]) || len(strList(d["escalations"])) != 1 {
			t.Fatalf("resume --check: exit %d %v %v", code, c, d["escalations"])
		}
		esc := strings.SplitN(strList(d["escalations"])[0], ":", 2)[0]
		res := p.r.Must(t, "session", "start", "--tool", "t", "--model", "m", "--role", "implementer", "--json")
		if got := strList(data(t, res)["integrity"]); len(got) != 1 || got[0] != esc {
			t.Fatalf("session start orientation: %v, want %s", got, esc)
		}
		res = p.r.Run("feature", "start", p.feat, "--json")
		if res.Code != 5 || errCode(t, res) != "AR-E0981" || !strings.Contains(res.Stdout+res.Stderr, esc) {
			t.Fatalf("feature start: exit %d %s\n%s%s", res.Code, errCode(t, res), res.Stdout, res.Stderr)
		}
	})
	t.Run("feature start finds it first", func(t *testing.T) {
		p := newProject(t, true)
		p.session(t)
		oid := bypass(t, p.dir, "main", "hotfix.txt", "fix: straight on main")
		res := p.r.Run("feature", "start", p.feat, "--json")
		if res.Code != 5 || errCode(t, res) != "AR-E0982" || !strings.Contains(res.Stdout+res.Stderr, oid[:7]) {
			t.Fatalf("feature start: exit %d %s\n%s%s", res.Code, errCode(t, res), res.Stdout, res.Stderr)
		}
	})
	t.Run("merge refuses", func(t *testing.T) {
		p := newMergeProject(t)
		oid := bypass(t, p.dir, "main", "hotfix.txt", "fix: straight on main")
		res := p.impl.Run("merge", p.feat, "--json")
		if res.Code != 5 || errCode(t, res) != "AR-E0982" || !strings.Contains(res.Stdout+res.Stderr, oid[:7]) {
			t.Fatalf("merge: exit %d %s\n%s%s", res.Code, errCode(t, res), res.Stdout, res.Stderr)
		}
	})
	t.Run("an engine merge, the protection base and a remote-tracking ref are not reported", func(t *testing.T) {
		p := newMergeProject(t)
		p.onMain(t, func(dir string) { testkit.WriteFile(t, dir, "upstream.txt", "from the remote\n") }, "chore: from the remote")
		if code, d := resumeReport(t, p.r, "--check"); code != 0 {
			t.Fatalf("history in a remote-tracking ref is reported: %v", d["checks"])
		}
		if res := p.impl.Run("merge", p.feat, "--json"); res.Code != 0 {
			t.Fatalf("merge: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
		}
		if code, d := resumeReport(t, p.r, "--check"); code != 0 {
			t.Fatalf("the engine merge is reported: %v", d["checks"])
		}
	})
}

func TestAR_AC_05023_AnOpenIntegrityEscalationStopsWorkUntilRestoredOrAccepted(t *testing.T) {
	p := newMergeProject(t)
	before := p.git(t, "rev-parse", "main")
	bypass(t, p.dir, "main", "hotfix.txt", "fix: straight on main")
	_, d := resumeReport(t, p.r, "--check")
	esc := strings.SplitN(strList(d["escalations"])[0], ":", 2)[0]
	for _, args := range [][]string{{"task", "start", p.task}, {"merge", p.feat}} {
		res := p.impl.Run(append(args, "--json")...)
		if res.Code != 5 || errCode(t, res) != "AR-E0981" || !strings.Contains(res.Stdout+res.Stderr, esc) {
			t.Fatalf("%v: exit %d %s\n%s%s", args, res.Code, errCode(t, res), res.Stdout, res.Stderr)
		}
	}
	// The human restores the branch; the next check closes the escalation.
	p.git(t, "-c", "core.hooksPath="+os.DevNull, "update-ref", "refs/heads/main", before)
	code, d := resumeReport(t, p.r, "--check")
	if code != 0 || len(strList(d["closed"])) != 1 || strList(d["closed"])[0] != esc || len(d["escalations"].([]any)) != 0 {
		t.Fatalf("after the restore: exit %d closed %v open %v", code, d["closed"], d["escalations"])
	}
	// Again, and this time the human accepts the state: the protection base moves to the tip.
	bypass(t, p.dir, "main", "hotfix.txt", "fix: straight on main, kept")
	_, d = resumeReport(t, p.r, "--check")
	esc = strings.SplitN(strList(d["escalations"])[0], ":", 2)[0]
	if res := p.human().RunHuman("resolve", esc, "--decision", "accept"); res.Code != 0 {
		t.Fatalf("resolve --decision accept: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	if code, d := resumeReport(t, p.r, "--check"); code != 0 || len(d["escalations"].([]any)) != 0 {
		t.Fatalf("after accept: exit %d %v", code, d["checks"])
	}
	if ev := lastEvent(t, p.r, "protection.started"); !strings.Contains(compact(toJSON(ev)), p.git(t, "rev-parse", "main")) {
		t.Fatalf("the protection base did not move to the tip: %v", ev)
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestAR_AC_05101_RecoveryIssuesNoDestructiveGitCommandAndCheckpointsFirst(t *testing.T) {
	p := workProject(t)
	testkit.WriteFile(t, p.dir, "internal/auth/x.go", "package auth\n")
	testkit.WriteFile(t, p.dir, "outside.txt", "kept as it is\n")
	var mu sync.Mutex
	var seen [][]string
	stop := platform.ObserveCommands(func(args []string) {
		mu.Lock()
		seen = append(seen, append([]string{}, args...))
		mu.Unlock()
	})
	_, d := resumeReport(t, p.r)
	resumeReport(t, p.r, "--check")
	stop()
	mu.Lock()
	defer mu.Unlock()
	if len(seen) == 0 {
		t.Fatal("no command was observed")
	}
	for _, args := range seen {
		joined := " " + strings.Join(args, " ") + " "
		for _, bad := range []string{" reset ", " restore ", " clean ", " stash "} {
			if strings.Contains(joined, bad) {
				t.Fatalf("recovery ran %q", joined)
			}
		}
		if strings.Contains(joined, " checkout ") && strings.Contains(joined, " -- ") {
			t.Fatalf("recovery ran %q", joined)
		}
	}
	ck, _ := d["checkpoint"].(string)
	if ck == "" {
		t.Fatalf("no checkpoint before reconciling: %v", d)
	}
	ev := lastEvent(t, p.r, "checkpoint.created")
	if s := toJSON(ev); !strings.Contains(s, ck) || !strings.Contains(s, `"trigger":"resume"`) {
		t.Fatalf("the checkpoint event: %s", s)
	}
	for _, f := range []string{"internal/auth/x.go", "outside.txt"} {
		if _, err := os.Stat(filepath.Join(p.dir, f)); err != nil {
			t.Fatalf("%s was touched: %v", f, err)
		}
	}
}

func TestAR_AC_09072_ResumeShowsUncommittedAndUnattributedChangesFirst(t *testing.T) {
	p := workProject(t)
	bypass(t, p.dir, p.branch, "internal/auth/n.go", "feat(auth): no trailer")
	testkit.WriteFile(t, p.dir, "internal/auth/x.go", "package auth\n")
	res := p.r.Run("resume")
	lines := strings.Split(res.Stdout, "\n")
	if len(lines) < 4 || !strings.HasPrefix(lines[0], "Uncommitted changes (1):") || !strings.Contains(lines[1], "internal/auth/x.go") ||
		!strings.HasPrefix(lines[2], "Commits linked to no task (1):") || !strings.Contains(lines[3], "no trailer") {
		t.Fatalf("resume does not open with the changes:\n%s", res.Stdout)
	}
	if strings.Index(res.Stdout, "Consistency check:") < strings.Index(res.Stdout, "no trailer") {
		t.Fatalf("the check comes first:\n%s", res.Stdout)
	}
}
