package engine

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/plan"
	"github.com/afterleads/agentready/internal/state"
	"github.com/afterleads/agentready/internal/verify"
)

// DoD groups in the order task done evaluates them.
var dodConditions = map[int]string{
	0:  "the task is blocked",
	1:  "D1 the session holds the lease and every step is complete",
	2:  "D2 the working tree is clean",
	3:  "D3 a commit on the feature branch is linked to the task",
	4:  "D4 the changed paths lie inside the scope and the size limits hold",
	5:  "D5 the task's gates pass at head",
	6:  "D6 every criterion is covered",
	7:  "D7 no placeholder and no newly skipped test is added",
	8:  "D8 the documentation condition is met",
	9:  "D9 every fact to verify has a source note",
	10: "D10 no budget is exceeded",
}

// DoneRefusal describes the group that stopped task done.
type DoneRefusal struct {
	Group      int      `json:"group"`
	Condition  string   `json:"condition"`
	Failures   []string `json:"failures"`
	Counted    bool     `json:"counted"`
	Attempt    int      `json:"attempt,omitempty"`
	Limit      int      `json:"limit,omitempty"`
	Run        string   `json:"run,omitempty"`
	Escalation string   `json:"escalation,omitempty"`
}

// TaskDoneResult is the outcome of task done.
type TaskDoneResult struct {
	Task     string              `json:"task"`
	Feature  string              `json:"feature"`
	Done     bool                `json:"done"`
	Already  bool                `json:"already_done"`
	Runs     []string            `json:"runs"`
	Commits  []string            `json:"commits"`
	Files    []string            `json:"files"`
	Tests    map[string][]string `json:"tests"`
	Docs     string              `json:"docs,omitempty"`
	Warnings []string            `json:"warnings"`
	Refused  *DoneRefusal        `json:"refused,omitempty"`
}

// Linked is what the trailers and attributions tie to a task on its feature branch.
type Linked struct {
	Branch  string
	Base    string
	Commits []gitx.Commit
	Files   []gitx.FileChange // per path, summed over the commits
	New     []gitx.Commit     // linked by trailer and not yet recorded
}

// Lines is the sum of added and deleted lines.
func (l *Linked) Lines() int {
	n := 0
	for _, f := range l.Files {
		if f.Added > 0 {
			n += f.Added
		}
		if f.Deleted > 0 {
			n += f.Deleted
		}
	}
	return n
}

// Paths lists the changed paths.
func (l *Linked) Paths() []string {
	out := make([]string, 0, len(l.Files))
	for _, f := range l.Files {
		out = append(out, f.Path)
	}
	return out
}

// Oids lists the linked commits.
func (l *Linked) Oids() []string {
	out := make([]string, 0, len(l.Commits))
	for _, c := range l.Commits {
		out = append(out, c.Oid)
	}
	return out
}

// linked finds the commits of the feature branch that belong to the task: those whose trailer names it and those
// attributed to it with task attribute.
func (e *Engine) linked(s *items.Set, t *items.Task, f *items.Feature) (*Linked, error) {
	fs := e.State.Features[f.ID]
	if fs == nil || fs.Branch == "" {
		return &Linked{}, nil
	}
	l := &Linked{Branch: fs.Branch, Base: fs.BaseCommit}
	if ok, err := e.Work.BranchExists(fs.Branch); err != nil || !ok {
		return l, err
	}
	trailer := e.Cfg.Git.Commit.Trailer
	if trailer == "" {
		trailer = "Refs"
	}
	commits, err := e.Work.Log(fs.BaseCommit, fs.Branch, trailer)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	if ts := e.State.Tasks[t.ID]; ts != nil {
		for _, c := range ts.Commits {
			known[c] = true
		}
	}
	sums := map[string]*gitx.FileChange{}
	for _, c := range commits {
		byTrailer := false
		for _, v := range c.Trailers {
			if s.Resolve(v) == t.ID {
				byTrailer = true
			}
		}
		if !byTrailer && !known[c.Oid] {
			continue
		}
		l.Commits = append(l.Commits, c)
		if byTrailer && !known[c.Oid] {
			l.New = append(l.New, c)
		}
		files, err := e.Work.CommitFiles(c.Oid)
		if err != nil {
			return nil, err
		}
		for _, fc := range files {
			x := sums[fc.Path]
			if x == nil {
				x = &gitx.FileChange{Path: fc.Path}
				sums[fc.Path] = x
			}
			if fc.Added < 0 {
				x.Added, x.Deleted = -1, -1
			} else if x.Added >= 0 {
				x.Added += fc.Added
				x.Deleted += fc.Deleted
			}
		}
	}
	for _, p := range sortedKeys(sums) {
		l.Files = append(l.Files, *sums[p])
	}
	return l, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (e *Engine) emitLinks(tx *Tx, t *items.Task, f *items.Feature, l *Linked) error {
	for _, c := range l.New {
		files, err := e.Work.CommitFiles(c.Oid)
		if err != nil {
			return err
		}
		paths := make([]string, 0, len(files))
		for _, x := range files {
			paths = append(paths, x.Path)
		}
		if err := tx.Emit(eventlog.Event{Type: "commit.linked", Subject: map[string]string{"task": t.ID, "feature": f.ID},
			Data: map[string]any{"commit": c.Oid, "subject": c.Subject, "files": paths, "how": "trailer"}}); err != nil {
			return err
		}
	}
	return nil
}

// TaskDone evaluates the Definition of Done of a task. On success the implementation facet is set and the
// lease is released; a refusal is recorded with the group that failed, and refusals in D5 to D7 count as attempts.
func (e *Engine) TaskDone(id, note string, progress func(config.Gate, *GateResult)) (*TaskDoneResult, error) {
	ses, err := e.RequireSession("task done")
	if err != nil {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	t, f, err := e.task(s, id)
	if err != nil {
		return nil, err
	}
	res := &TaskDoneResult{Task: t.ID, Feature: f.ID, Runs: []string{}, Commits: []string{}, Files: []string{}, Tests: map[string][]string{}, Warnings: []string{}}
	ts := e.State.Tasks[t.ID]
	if ts != nil && ts.Work == "done" {
		res.Done, res.Already = true, true
		res.Runs = orEmpty(ts.Runs)
		res.Commits = orEmpty(ts.Commits)
		if ts.Tests != nil {
			res.Tests = ts.Tests
		}
		res.Docs = ts.Docs
		return res, nil
	}
	if err := e.requireNotUnderChange(s, f.ID, t.ID); err != nil {
		return res, err
	}
	if ts != nil && ts.Work == "blocked" {
		r := &DoneRefusal{Group: 0, Condition: dodConditions[0], Failures: []string{ts.Blocked + " (" + ts.BlockKind + ")"}}
		if err := e.refuse(t, f, nil, r, note, "", res); err != nil {
			return res, err
		}
		return res, e.blockedError(t.ID, ts)
	}
	l, err := e.linked(s, t, f)
	if err != nil {
		return nil, err
	}
	res.Commits, res.Files = l.Oids(), l.Paths()
	// Groups 1 to 4 need no run.
	for g := 1; g <= 4; g++ {
		failures, err := e.dodGroup(g, s, t, f, ts, ses.ID, l)
		if err != nil {
			return nil, err
		}
		if len(failures) > 0 {
			return res, e.refuse(t, f, l, &DoneRefusal{Group: g, Condition: dodConditions[g], Failures: failures}, note, "", res)
		}
	}
	// Group 5: the engine runs the task's gates at head on the clean tree.
	gates := union(e.Cfg.GateProfiles.Task, t.Gates)
	var rec *VerifyRecord
	var failures []string
	signature := ""
	if len(gates) == 0 {
		failures = []string{"no gate is configured for tasks: add the project's checks to gates and gate_profiles.task of config.yaml"}
		signature = "D5:no-gates"
	} else {
		rec, err = e.Verify(VerifyOptions{Profile: "task", Gates: gates, Task: t.ID, Progress: progress})
		if rec == nil {
			return nil, err
		}
		res.Runs = append(res.Runs, rec.ID)
		if err != nil && !isCode(err, "AR-E0822") {
			return nil, err
		}
		var sig []string
		for _, g := range rec.Gates {
			if g.Result == verify.Pass {
				continue
			}
			msg := "gate " + g.ID + ": " + g.Result
			if g.Summary != "" {
				msg += " (" + g.Summary + ")"
			}
			if len(g.Failing) > 0 {
				msg += "; failing tests: " + strings.Join(g.Failing, ", ")
			}
			failures = append(failures, msg)
			sig = append(sig, g.ID+"["+strings.Join(g.Failing, ",")+"]")
		}
		signature = "D5:" + strings.Join(sig, ";")
	}
	if len(failures) > 0 {
		r := &DoneRefusal{Group: 5, Condition: dodConditions[5], Failures: failures, Counted: true}
		if rec != nil {
			r.Run = rec.ID
		}
		return res, e.refuse(t, f, l, r, note, signature, res)
	}
	res.Tests = rec.Criteria.Tests
	if res.Tests == nil {
		res.Tests = map[string][]string{}
	}
	for g := 6; g <= 10; g++ {
		failures, err := e.dodGroupAfterRun(g, s, t, rec, l, res)
		if err != nil {
			return nil, err
		}
		if len(failures) > 0 {
			r := &DoneRefusal{Group: g, Condition: dodConditions[g], Failures: failures, Counted: g <= 7, Run: rec.ID}
			return res, e.refuse(t, f, l, r, note, refusalSignature(g, failures, rec.ID), res)
		}
	}
	res.Docs = "done"
	if t.DocsWaiver() != "" && !anyDocs(e.Cfg.Docs.Globs, l.Paths()) {
		res.Docs = "waived"
	}
	err = e.Mutate("task done", func(tx *Tx) error {
		if err := e.emitLinks(tx, t, f, l); err != nil {
			return err
		}
		if _, err := e.budgets(tx, t, f.ID, l, res); err != nil {
			return err
		}
		if rec != nil {
			if err := e.consumeWaivers(tx, rec.Waived, "task done "+t.ID); err != nil {
				return err
			}
		}
		subj := map[string]string{"task": t.ID, "feature": f.ID}
		if err := tx.Emit(eventlog.Event{Type: "task.done", Subject: subj, Data: map[string]any{
			"runs": res.Runs, "commits": res.Commits, "tests": res.Tests, "files": res.Files, "docs": res.Docs, "note": note}}); err != nil {
			return err
		}
		if err := tx.Emit(eventlog.Event{Type: "lease.released", Subject: subj, Data: map[string]any{"session": ses.ID, "reason": "task done"}}); err != nil {
			return err
		}
		tx.Commit("task " + t.ID + " done: " + strings.Join(res.Runs, ", "))
		return nil
	})
	if err != nil {
		return nil, err
	}
	res.Done = true
	// git.push: auto pushes the feature branch after every done task; a failed push is a warning.
	if e.Cfg.Git.Push == "auto" && e.Repo.HasRemote(e.Cfg.Git.Remote) && l.Branch != "" {
		if err := e.pushBranch(l.Branch, f.ID, "task done"); err != nil {
			res.Warnings = append(res.Warnings, "the push of "+l.Branch+" failed: "+firstLine(err.Error())+"; run 'agentready push' later")
		}
	}
	return res, e.WriteProgress()
}

// shortOidNote is the "(3f2a91c)" a D7 failure ends with: the commit that added the line.
var shortOidNote = regexp.MustCompile(` \([0-9a-f]{7}\)$`)

// refusalSignature identifies a refusal of groups 6 to 10 across attempts: the failures without the run they were
// judged in and the commit that added a line, both of which change at every attempt, so that the same failure
// repeated is seen as one (limits.same_failure_repeats).
func refusalSignature(group int, failures []string, run string) string {
	parts := make([]string, 0, len(failures))
	for _, f := range failures {
		if run != "" {
			f = strings.ReplaceAll(f, run, "the run")
		}
		parts = append(parts, shortOidNote.ReplaceAllString(f, ""))
	}
	return fmt.Sprintf("D%d:%s", group, strings.Join(parts, "|"))
}

func orEmpty(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

func union(a, b []string) []string {
	out := append([]string{}, a...)
	for _, x := range b {
		if !contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

func isCode(err error, code string) bool {
	var ce *core.Error
	return errors.As(err, &ce) && ce.Code == code
}

func (e *Engine) blockedError(task string, ts *state.Task) error {
	if ts.Escalation != "" {
		cause := ""
		if x := e.State.Escalations[ts.Escalation]; x != nil {
			cause = x.Cause
		}
		return core.M("AR-E0834", "{task}", task, "{escalation}", ts.Escalation, "{cause}", cause)
	}
	return core.M("AR-E0831", "{task}", task, "{reason}", ts.Blocked, "{kind}", orDash(ts.BlockKind), "{until}", orDash(ts.BlockUntil),
		"{do}", "meet the condition, then run 'agentready task unblock "+task+"'")
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// dodGroup evaluates groups 1 to 4.
func (e *Engine) dodGroup(g int, s *items.Set, t *items.Task, f *items.Feature, ts *state.Task, session string, l *Linked) ([]string, error) {
	var out []string
	switch g {
	case 1:
		if ts == nil || ts.Lease == nil || ts.Lease.Session != session || !plan.LeaseLive(ts.Lease, e.Now()) {
			out = append(out, "this session does not hold the lease of "+t.ID+": run 'agentready task start "+t.ID+"'")
		}
		for _, st := range t.Steps {
			if ts == nil || !contains(ts.Steps, st.ID) {
				out = append(out, "step "+st.ID+" ("+st.Text+") is not complete: 'agentready step done "+t.ID+" "+st.ID+"'")
			}
		}
	case 2:
		files, err := e.dirtyFiles()
		if err != nil {
			return nil, err
		}
		for _, p := range files {
			out = append(out, "uncommitted: "+p)
		}
	case 3:
		cur, _ := e.Work.Branch()
		if l.Branch == "" {
			out = append(out, "feature "+f.ID+" is not started: 'agentready feature start "+f.ID+"'")
			break
		}
		if cur != l.Branch {
			out = append(out, "the working tree is on "+orNone(cur)+", not on "+l.Branch+": 'git switch "+l.Branch+"'")
			break
		}
		if len(l.Commits) == 0 {
			trailer := e.Cfg.Git.Commit.Trailer
			if trailer == "" {
				trailer = "Refs"
			}
			out = append(out, "no commit on "+l.Branch+" carries the trailer '"+trailer+": "+t.ID+"': add it to the task's commits, "+
				"or link a commit with 'agentready task attribute "+t.ID+" <commit>'")
		}
	case 4:
		allowed := append(append(append([]string{}, t.Scope.Paths...), f.Scope...), e.Cfg.Docs.Globs...)
		allowed = append(append(allowed, e.approvedExtensions(t.ID)...), e.scopeExtensions(f.ID)...)
		for _, fc := range l.Files {
			if !core.GlobAny(allowed, fc.Path) {
				out = append(out, "path "+fc.Path+" is outside the task and feature scope: revert it, or ask for more scope: 'agentready request scope "+fc.Path+" --reason \"…\"'")
			}
		}
		if t.Scope.MaxFiles > 0 && len(l.Files) > t.Scope.MaxFiles {
			out = append(out, strconv.Itoa(len(l.Files))+" files changed, over the task's max_files of "+strconv.Itoa(t.Scope.MaxFiles)+": split the task through a change request")
		}
		if n := l.Lines(); t.Scope.MaxLines > 0 && n > t.Scope.MaxLines {
			out = append(out, strconv.Itoa(n)+" lines changed, over the task's max_lines of "+strconv.Itoa(t.Scope.MaxLines)+": split the task through a change request")
		}
	}
	return out, nil
}

// approvedExtensions are the paths of approved scope requests for the task.
func (e *Engine) approvedExtensions(task string) []string {
	var out []string
	for _, id := range sortedKeys(e.State.Approvals) {
		r := e.State.Approvals[id]
		if r.Request == "scope" && r.Status == "approved" && r.Subject == task && r.Target != "" {
			out = append(out, strings.Split(r.Target, ",")...)
		}
	}
	return out
}

// dodGroupAfterRun evaluates groups 6 to 10 with the run of group 5.
func (e *Engine) dodGroupAfterRun(g int, s *items.Set, t *items.Task, rec *VerifyRecord, l *Linked, res *TaskDoneResult) ([]string, error) {
	var out []string
	switch g {
	case 6:
		for _, raw := range t.Acceptance {
			id := s.Resolve(raw)
			method := "test"
			if cr := s.Criteria[id]; cr != nil && cr.Verify.Method != "" {
				method = cr.Verify.Method
			}
			if method != "test" {
				if e.note("criterion", id, "") == nil {
					out = append(out, id+" (method "+method+") has no evidence note: 'agentready evidence add --criterion "+id+" --note \"<what shows it>\"'")
				}
				continue
			}
			switch {
			case contains(rec.Criteria.Failing, id):
				out = append(out, id+": a test named after it failed in "+rec.ID)
			case !contains(rec.Criteria.Covered, id):
				out = append(out, id+" has no passing test named after it in "+rec.ID+": name a test after it")
			}
		}
	case 7:
		found, err := e.forbiddenAdditions(t, l)
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	case 8:
		if t.DocsWaiver() == "" && !anyDocs(e.Cfg.Docs.Globs, l.Paths()) {
			out = append(out, "no documentation path changed (docs.globs: "+strings.Join(e.Cfg.Docs.Globs, ", ")+"): update the documentation "+
				"(these paths are allowed in every task, whatever its scope), or record in the task docs: {none: \"<reason>\"}"+e.approvedTaskNote(t))
		}
	case 9:
		for _, fact := range t.VerifyFacts {
			if n := e.note("fact", fact, t.ID); n == nil || n.Source == "" {
				out = append(out, "fact \""+fact+"\" has no source note: 'agentready evidence add --task "+t.ID+" --fact \""+fact+"\" --source <url or document> --note \"<what it says>\"'")
			}
		}
	case 10:
		exceeded := e.measureBudgets(t, l)
		for _, b := range exceeded {
			res.Warnings = append(res.Warnings, b.message(t.ID, e.Cfg.Budgets.Mode))
		}
		if e.Cfg.Budgets.Mode == "block" {
			ts := e.State.Tasks[t.ID]
			for _, b := range exceeded {
				if b.Name != "attempts" && (ts == nil || !contains(ts.Accepted, b.Name)) {
					out = append(out, b.message(t.ID, "block"))
				}
			}
		}
	}
	return out, nil
}

func anyDocs(globs, paths []string) bool {
	for _, p := range paths {
		if core.GlobAny(globs, p) {
			return true
		}
	}
	return false
}

// note returns the latest evidence note of a kind for a reference; task "" matches any task.
func (e *Engine) note(kind, ref, task string) *state.Note {
	for i := len(e.State.Notes) - 1; i >= 0; i-- {
		n := &e.State.Notes[i]
		if n.Kind == kind && n.Ref == ref && (task == "" || n.Task == "" || n.Task == task) {
			return n
		}
	}
	return nil
}

// skipPatterns recognise a test being skipped in the common test frameworks.
var skipPatterns = regexp.MustCompile(`\bt\.Skip(Now|f)?\(|@pytest\.mark\.skip|\bpytest\.skip\(|@unittest\.skip|\b(it|test|describe|context|suite)\.skip(\.each)?\s*[(\x60]|\bx(it|describe|test)(\.each)?\s*[(\x60]|\bthis\.skip\(|@Disabled\b|@Ignore\b|\[(Fact|Theory)\(Skip\s*=|\[Ignore\b|#\[ignore\b|\bskip\s*\(\s*["']`)

// forbiddenAdditions scans the lines the task's commits added for placeholders and newly skipped tests (D7).
func (e *Engine) forbiddenAdditions(t *items.Task, l *Linked) ([]string, error) {
	var res []*regexp.Regexp
	for _, p := range e.Cfg.DoD.Placeholders {
		re, err := regexp.Compile(p)
		if err != nil {
			continue // config validation reports it
		}
		res = append(res, re)
	}
	var exceptions []string
	for _, n := range e.State.Notes {
		if n.Kind == "exception" && n.Task == t.ID {
			exceptions = append(exceptions, n.Ref)
		}
	}
	var out []string
	// A line a commit added and a later commit took out again is no longer in the work: only what stands at the head
	// counts.
	atHead := map[string]map[string]bool{}
	standing := func(path, text string) bool {
		m, ok := atHead[path]
		if !ok {
			m = map[string]bool{}
			if body, err := e.Work.Run("show", "HEAD:"+path); err == nil {
				for _, l := range strings.Split(body, "\n") {
					m[strings.TrimRight(l, "\r")] = true
				}
			}
			atHead[path] = m
		}
		return m[strings.TrimRight(text, "\r")]
	}
	for _, c := range l.Commits {
		lines, err := e.Work.AddedLines(c.Oid)
		if err != nil {
			return nil, err
		}
		for _, ln := range lines {
			if core.GlobAny(exceptions, ln.Path) || !standing(ln.Path, ln.Text) {
				continue
			}
			where := ln.Path + ":" + strconv.Itoa(ln.Line)
			for _, re := range res {
				if m := re.FindString(ln.Text); m != "" {
					out = append(out, where+" adds the placeholder \""+m+"\" ("+gitx.ShortOid(c.Oid)+")")
					break
				}
			}
			if e.Cfg.DoD.ForbidNewSkips && e.isTestFile(ln.Path) && skipPatterns.MatchString(ln.Text) {
				out = append(out, where+" adds a skipped test ("+gitx.ShortOid(c.Oid)+")")
			}
		}
	}
	if len(out) > 0 {
		out = append(out, "remove them, or record a tracked exception: 'agentready evidence add --task "+t.ID+" --exception <path> --note \"<why, with its tracking reference>\"'")
	}
	return out, nil
}

func (e *Engine) isTestFile(p string) bool {
	if len(e.Cfg.Tests.Globs) > 0 {
		return core.GlobAny(e.Cfg.Tests.Globs, p)
	}
	return true
}

// refuse records a refused task done, counts the attempt and opens an escalation when a limit is reached.
func (e *Engine) refuse(t *items.Task, f *items.Feature, l *Linked, r *DoneRefusal, note, signature string, res *TaskDoneResult) error {
	res.Refused = r
	limit := t.Budget.Attempts
	if limit <= 0 {
		limit = e.Cfg.Limits.TaskAttempts
	}
	limit += e.extraAttempts(t.ID)
	err := e.Mutate("task done", func(tx *Tx) error {
		if l != nil {
			if err := e.emitLinks(tx, t, f, l); err != nil {
				return err
			}
		}
		subj := map[string]string{"task": t.ID, "feature": f.ID}
		attempt := 0
		if ts := e.State.Tasks[t.ID]; ts != nil {
			attempt = ts.Attempts
		}
		if r.Counted {
			attempt++
			r.Attempt, r.Limit = attempt, limit
		}
		if err := tx.Emit(eventlog.Event{Type: "task.done.refused", Subject: subj, Data: map[string]any{
			"group": r.Group, "condition": r.Condition, "failures": r.Failures, "counted": r.Counted, "signature": signature,
			"attempt": attempt, "run": r.Run, "note": note}}); err != nil {
			return err
		}
		if l != nil {
			if _, err := e.budgets(tx, t, f.ID, l, res); err != nil {
				return err
			}
		}
		ts := e.State.Tasks[t.ID]
		if r.Counted && ts != nil && (ts.Attempts >= limit || ts.Repeats >= e.Cfg.Limits.SameFailureRepeats) {
			cause := strconv.Itoa(ts.Attempts) + " refused attempts reached the limit of " + strconv.Itoa(limit)
			if ts.Repeats >= e.Cfg.Limits.SameFailureRepeats {
				cause = "the same failure repeated " + strconv.Itoa(ts.Repeats) + " times in a row"
			}
			esc, err := e.V.Allocate(core.KindESC)
			if err != nil {
				return err
			}
			r.Escalation = esc
			if err := tx.Emit(eventlog.Event{Type: "escalation.opened", Subject: map[string]string{"escalation": esc, "task": t.ID, "feature": f.ID},
				Data: map[string]any{"cause": cause, "kind": "attempts", "detail": r.Condition + ": " + strings.Join(r.Failures, "; ")}}); err != nil {
				return err
			}
			if err := tx.Emit(eventlog.Event{Type: "task.blocked", Subject: map[string]string{"task": t.ID, "feature": f.ID, "escalation": esc},
				Data: map[string]any{"reason": cause, "kind": "escalation", "until": "a human resolves " + esc}}); err != nil {
				return err
			}
			if ts.Lease != nil {
				if err := tx.Emit(eventlog.Event{Type: "lease.released", Subject: subj, Data: map[string]any{"session": ts.Lease.Session, "reason": "escalation " + esc}}); err != nil {
					return err
				}
			}
		}
		tx.Commit("task " + t.ID + " done refused: " + r.Condition)
		return nil
	})
	if err != nil {
		return err
	}
	if err := e.WriteProgress(); err != nil {
		return err
	}
	if r.Group == 0 {
		return nil
	}
	do := doFor(r.Group, t.ID)
	if r.Escalation != "" {
		do = "stop: " + r.Escalation + " was opened and the task is blocked until a human resolves it"
	} else if r.Counted {
		do += " (attempt " + strconv.Itoa(r.Attempt) + " of " + strconv.Itoa(r.Limit) + ")"
	}
	return core.M("AR-E0830", "{task}", t.ID, "{condition}", r.Condition, "{failures}", strings.Join(r.Failures, "; "), "{do}", do).
		With("conditions", r.Failures).With("group", r.Group)
}

func doFor(group int, task string) string {
	switch group {
	case 1:
		return "complete what is listed, then run 'agentready task done " + task + "' again"
	case 2:
		return "commit the changes with the trailer of the task, then run 'agentready task done " + task + "' again"
	case 5:
		return "fix the failing gates (the run's logs show why), commit, then run 'agentready task done " + task + "' again"
	}
	return "fix what is listed, commit, then run 'agentready task done " + task + "' again"
}

// ---- budgets ----

type budget struct {
	Name  string
	Limit int
	Value int
	Key   string
}

func (b budget) message(task, mode string) string {
	verb := "over"
	if b.Name == "attempts" {
		verb = "at"
	}
	return fmt.Sprintf("%s is %s its %s budget: %d of %d (%s; mode %s)", task, verb, b.Name, b.Value, b.Limit, b.Key, mode)
}

// measureBudgets compares a task's counters with its budgets.
func (e *Engine) measureBudgets(t *items.Task, l *Linked) []budget {
	ts := e.State.Tasks[t.ID]
	if ts == nil {
		return nil
	}
	var out []budget
	attempts, akey := t.Budget.Attempts, "budget.attempts of the task"
	if attempts <= 0 {
		attempts, akey = e.Cfg.Limits.TaskAttempts, "limits.task_attempts"
	}
	if ts.Attempts >= attempts {
		out = append(out, budget{"attempts", attempts, ts.Attempts, akey})
	}
	minutes, mkey := t.Budget.Minutes, "budget.minutes of the task"
	if minutes <= 0 {
		minutes, mkey = e.Cfg.Budgets.Minutes, "budgets.minutes"
	}
	if start, err := time.Parse(time.RFC3339Nano, ts.StartedAt); err == nil && minutes > 0 {
		if m := int(e.Now().Sub(start).Minutes()); m > minutes {
			out = append(out, budget{"time", minutes, m, mkey})
		}
	}
	if n := e.commandCount(t.ID); e.Cfg.Budgets.Commands > 0 && n > e.Cfg.Budgets.Commands {
		out = append(out, budget{"command", e.Cfg.Budgets.Commands, n, "budgets.commands"})
	}
	if l != nil {
		if n := len(l.Files); e.Cfg.Budgets.ChangedFiles > 0 && n > e.Cfg.Budgets.ChangedFiles {
			out = append(out, budget{"changed files", e.Cfg.Budgets.ChangedFiles, n, "budgets.changed_files"})
		}
		if n := l.Lines(); e.Cfg.Budgets.ChangedLines > 0 && n > e.Cfg.Budgets.ChangedLines {
			out = append(out, budget{"changed lines", e.Cfg.Budgets.ChangedLines, n, "budgets.changed_lines"})
		}
	}
	return out
}

// commandCount counts the commands recorded for a task: run and the gates of verify.
func (e *Engine) commandCount(task string) int {
	n := 0
	_ = e.Log.Each(func(ev eventlog.Event) error {
		if ev.Subject["task"] != task {
			return nil
		}
		switch ev.Type {
		case "cmd.recorded":
			n++
		case "run.started":
			n += len(ev.Strs("gates"))
		}
		return nil
	})
	return n
}

// budgets records each budget a task newly exceeded and returns the warnings.
func (e *Engine) budgets(tx *Tx, t *items.Task, feature string, l *Linked, res *TaskDoneResult) ([]string, error) {
	ts := e.State.Tasks[t.ID]
	var warnings, blocking []string
	for _, b := range e.measureBudgets(t, l) {
		msg := b.message(t.ID, e.Cfg.Budgets.Mode)
		if res != nil && !contains(res.Warnings, msg) {
			res.Warnings = append(res.Warnings, msg)
		}
		warnings = append(warnings, msg)
		if ts != nil && contains(ts.Exceeded, b.Name) {
			continue
		}
		if err := tx.Emit(eventlog.Event{Type: "budget.exceeded", Subject: map[string]string{"task": t.ID, "feature": feature},
			Data: map[string]any{"budget": b.Name, "limit": b.Limit, "value": b.Value, "mode": e.Cfg.Budgets.Mode}}); err != nil {
			return nil, err
		}
		if b.Name != "attempts" && e.Cfg.Budgets.Mode == "block" && (ts == nil || !contains(ts.Accepted, b.Name)) {
			blocking = append(blocking, msg)
		}
	}
	if len(blocking) > 0 {
		if err := e.budgetEscalation(tx, t.ID, feature, blocking); err != nil {
			return nil, err
		}
	}
	return warnings, nil
}

// budgetEscalation blocks a task that went over a budget in block mode and opens an escalation of kind budget, unless
// the task is already blocked. The human accepts the budgets, extends nothing, replans, takes over or
// cancels.
func (e *Engine) budgetEscalation(tx *Tx, task, feature string, msgs []string) error {
	ts := e.State.Tasks[task]
	if ts != nil && ts.Work == "blocked" {
		return nil
	}
	esc, err := e.V.Allocate(core.KindESC)
	if err != nil {
		return err
	}
	cause := "the task went over its budget in block mode"
	subj := map[string]string{"task": task, "feature": feature}
	if err := tx.Emit(eventlog.Event{Type: "escalation.opened", Subject: map[string]string{"escalation": esc, "task": task, "feature": feature},
		Data: map[string]any{"cause": cause, "kind": "budget", "detail": strings.Join(msgs, "; ")}}); err != nil {
		return err
	}
	if err := tx.Emit(eventlog.Event{Type: "task.blocked", Subject: map[string]string{"task": task, "feature": feature, "escalation": esc},
		Data: map[string]any{"reason": cause, "kind": "escalation", "until": "a human resolves " + esc}}); err != nil {
		return err
	}
	if ts != nil && ts.Lease != nil {
		return tx.Emit(eventlog.Event{Type: "lease.released", Subject: subj, Data: map[string]any{"session": ts.Lease.Session, "reason": "escalation " + esc}})
	}
	return nil
}

// CommandBudget checks a task's budgets after a recorded command and returns the warnings.
func (e *Engine) CommandBudget(taskID string) []string {
	if taskID == "" {
		return nil
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil
	}
	t := s.Tasks[taskID]
	if t == nil {
		return nil
	}
	var out []string
	_ = e.Mutate("budget", func(tx *Tx) error {
		w, err := e.budgets(tx, t, s.Resolve(t.Feature), nil, nil)
		out = w
		return err
	})
	return out
}

// WarnBudget is the warning code of an exceeded budget.
const WarnBudget = "AR-W0830"

// RecordUsage adds token usage that the tool reported to a session. AgentReady never estimates tokens.
func (e *Engine) RecordUsage(session string, in, out int, source string) error {
	return e.MutateDuringStop("session usage", func(tx *Tx) error {
		s, ok := e.State.Sessions[session]
		if !ok {
			return core.M("AR-E0502", "{id}", session)
		}
		if s.Ended != "" {
			return core.M("AR-E0505", "{id}", session)
		}
		data := map[string]any{"input_tokens": in, "output_tokens": out}
		if source != "" {
			data["source"] = source
		}
		if err := tx.Emit(eventlog.Event{Type: "session.usage", Subject: map[string]string{"session": session}, Data: data}); err != nil {
			return err
		}
		tx.Commit("session usage " + session)
		return nil
	})
}

// approvedTaskNote says that a task of an approved plan changes only through a change request, so the waiver in
// the D8 refusal is not an edit the agent can simply make (the guard denies it: GR-APPROVED).
func (e *Engine) approvedTaskNote(t *items.Task) string {
	if ps := e.State.Plans[t.Plan]; ps != nil && ps.Baseline > 0 && ps.Change == "" {
		return " through a change request ('agentready pcr open'), since " + t.Plan + " is approved"
	}
	return ""
}
