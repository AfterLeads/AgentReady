package engine

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/memory/secrets"
	"github.com/afterleads/agentready/internal/plan"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/state"
	"github.com/afterleads/agentready/internal/verify"
)

// BlockKinds are the kinds of a task block; escalation blocks are opened by the engine only.
var BlockKinds = []string{"question", "request", "dependency", "environment"}

// BlockResult is the outcome of task block and task unblock.
type BlockResult struct {
	Task   string `json:"task"`
	Work   string `json:"work"`
	Reason string `json:"reason"`
	Kind   string `json:"kind,omitempty"`
	Until  string `json:"until,omitempty"`
}

// TaskBlock blocks a task with a reason, a kind and the condition that unblocks it; the lease is given up.
func (e *Engine) TaskBlock(id, reason, kind, until string) (*BlockResult, error) {
	ses, err := e.RequireSession("task block")
	if err != nil {
		return nil, err
	}
	if !contains(BlockKinds, kind) {
		return nil, core.M("AR-E0832", "{kind}", kind, "{kinds}", strings.Join(BlockKinds, ", "))
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	t, f, err := e.task(s, id)
	if err != nil {
		return nil, err
	}
	ts := e.State.Tasks[t.ID]
	if ts != nil && ts.Work == "done" {
		return nil, core.M("AR-E0708", "{id}", t.ID, "{status}", "done", "{why}", "a done task is not blocked", "{do}", "run 'agentready next' for the next task")
	}
	if ts != nil && ts.Lease != nil && ts.Lease.Session != ses.ID && plan.LeaseLive(ts.Lease, e.Now()) {
		return nil, core.M("AR-E0802", "{task}", t.ID, "{holder}", ts.Lease.Session, "{expires}", ts.Lease.Expires)
	}
	err = e.Mutate("task block", func(tx *Tx) error {
		subj := map[string]string{"task": t.ID, "feature": f.ID}
		if err := tx.Emit(eventlog.Event{Type: "task.blocked", Subject: subj, Data: map[string]any{"reason": reason, "kind": kind, "until": until}}); err != nil {
			return err
		}
		if ts != nil && ts.Lease != nil {
			if err := tx.Emit(eventlog.Event{Type: "lease.released", Subject: subj, Data: map[string]any{"session": ts.Lease.Session, "reason": "blocked"}}); err != nil {
				return err
			}
		}
		tx.Commit("task " + t.ID + " blocked (" + kind + "): " + firstLine(reason))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &BlockResult{Task: t.ID, Work: "blocked", Reason: reason, Kind: kind, Until: until}, e.WriteProgress()
}

// TaskUnblock restores a blocked task to the work status it had. A task blocked by an escalation waits for the human.
func (e *Engine) TaskUnblock(id, reason string) (*BlockResult, error) {
	if _, err := e.RequireSession("task unblock"); err != nil {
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
	ts := e.State.Tasks[t.ID]
	if ts == nil || ts.Work != "blocked" {
		return nil, core.M("AR-E0833", "{task}", t.ID)
	}
	if ts.Escalation != "" {
		if x := e.State.Escalations[ts.Escalation]; x == nil || x.Status == "open" {
			return nil, e.blockedError(t.ID, ts)
		}
	}
	res := &BlockResult{Task: t.ID, Reason: reason}
	err = e.Mutate("task unblock", func(tx *Tx) error {
		if err := tx.Emit(eventlog.Event{Type: "task.unblocked", Subject: map[string]string{"task": t.ID, "feature": f.ID}, Data: map[string]any{"reason": reason}}); err != nil {
			return err
		}
		res.Work = e.State.Tasks[t.ID].Work
		tx.Commit("task " + t.ID + " unblocked")
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, e.WriteProgress()
}

// ---- evidence ----

// EvidenceNote is the input of evidence add.
type EvidenceNote struct {
	Task      string
	Criterion string
	Fact      string
	Exception string
	Exit      string // an exit criterion of a phase: <phase>#<n>
	Text      string
	Source    string
}

// EvidenceAdd records a note: manual evidence for a criterion verified other than by a test, the source of a fact
// to verify, a tracked exception for a placeholder or a skipped test, or a remark on the task.
func (e *Engine) EvidenceAdd(n EvidenceNote) (*state.Note, error) {
	session := e.SessionID()
	if session != "" {
		if _, err := e.RequireSession("evidence add"); err != nil {
			return nil, err
		}
	}
	set := 0
	for _, x := range []string{n.Criterion, n.Fact, n.Exception, n.Exit} {
		if x != "" {
			set++
		}
	}
	if set > 1 {
		return nil, core.M("AR-E0835", "{why}", "one note records one thing")
	}
	if strings.TrimSpace(n.Text) == "" {
		return nil, core.M("AR-E0840", "{what}", "evidence add", "{need}", "--note", "{why}", "the note says what shows the evidence", "{do}", "pass --note \"<what shows it>\"")
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	if n.Task != "" {
		t, _, err := e.task(s, n.Task)
		if err != nil {
			return nil, err
		}
		n.Task = t.ID
	} else {
		n.Task = e.leasedTask(session)
	}
	note := &state.Note{Kind: "note", Text: n.Text, Source: n.Source, Task: n.Task}
	switch {
	case n.Criterion != "":
		id := s.Resolve(n.Criterion)
		cr := s.Criteria[id]
		if cr == nil {
			return nil, notFound(n.Criterion, "criterion", "run 'agentready trace' to list the criteria")
		}
		if cr.Verify.Method == "" || cr.Verify.Method == "test" {
			return nil, core.M("AR-E0836", "{criterion}", id)
		}
		note.Kind, note.Ref = "criterion", id
	case n.Fact != "":
		if n.Task == "" {
			return nil, core.M("AR-E0840", "{what}", "evidence add --fact", "{need}", "--task", "{why}", "a fact to verify belongs to a task", "{do}", "pass --task <task>")
		}
		if t := s.Tasks[n.Task]; t == nil || !contains(t.VerifyFacts, n.Fact) {
			facts := "none"
			if t != nil && len(t.VerifyFacts) > 0 {
				facts = strings.Join(t.VerifyFacts, "; ")
			}
			return nil, core.M("AR-E0840", "{what}", "evidence add --fact", "{need}", "a fact the task declares", "{why}", "the facts to verify of "+n.Task+" are: "+facts,
				"{do}", "pass one of them exactly as written in verify_facts")
		}
		if n.Source == "" {
			return nil, core.M("AR-E0840", "{what}", "evidence add --fact", "{need}", "--source", "{why}", "a fact is verified against a primary source", "{do}", "pass --source <url or document>")
		}
		note.Kind, note.Ref = "fact", n.Fact
	case n.Exit != "":
		ref, err := exitRef(s, n.Exit)
		if err != nil {
			return nil, err
		}
		note.Kind, note.Ref, note.Task = "exit", ref, "" // evidence for a phase belongs to no task
	case n.Exception != "":
		if n.Task == "" {
			return nil, core.M("AR-E0840", "{what}", "evidence add --exception", "{need}", "--task", "{why}", "an exception is tracked for one task", "{do}", "pass --task <task>")
		}
		note.Kind, note.Ref = "exception", filepath.ToSlash(n.Exception)
	default:
		if n.Task == "" {
			return nil, core.M("AR-E0835", "{why}", "a note without --criterion, --fact or --exception is a remark on a task, and no task is given or held")
		}
	}
	err = e.MutateDuringStop("evidence add", func(tx *Tx) error {
		subj := map[string]string{}
		if note.Task != "" {
			subj["task"] = note.Task
		}
		if err := tx.Emit(eventlog.Event{Type: "evidence.added", Subject: subj,
			Data: map[string]any{"kind": note.Kind, "ref": note.Ref, "text": note.Text, "source": note.Source}}); err != nil {
			return err
		}
		last := e.State.Notes[len(e.State.Notes)-1]
		*note = last
		tx.Commit("evidence " + note.Kind + " " + note.Ref)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return note, nil
}

// EvidenceRun is one run in the evidence list.
type EvidenceRun struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"` // verify, import, command
	Profile  string   `json:"profile,omitempty"`
	Result   string   `json:"result"`
	Task     string   `json:"task,omitempty"`
	Feature  string   `json:"feature,omitempty"`
	Head     string   `json:"head,omitempty"`
	Evidence bool     `json:"evidence"`
	Covered  []string `json:"covered"`
	At       string   `json:"at"`
}

// EvidenceList is the output of evidence list.
type EvidenceList struct {
	Task  string        `json:"task,omitempty"`
	Notes []state.Note  `json:"notes"`
	Runs  []EvidenceRun `json:"runs"`
}

// ListEvidence lists the notes and runs, of one task or of all.
func (e *Engine) ListEvidence(task string) (*EvidenceList, error) {
	out := &EvidenceList{Notes: []state.Note{}, Runs: []EvidenceRun{}}
	if task != "" {
		s, err := e.LoadItems()
		if err != nil {
			return nil, err
		}
		t, _, err := e.task(s, task)
		if err != nil {
			return nil, err
		}
		out.Task = t.ID
	}
	for _, n := range e.State.Notes {
		if out.Task == "" || n.Task == out.Task {
			out.Notes = append(out.Notes, n)
		}
	}
	err := e.Log.Each(func(ev eventlog.Event) error {
		if out.Task != "" && ev.Subject["task"] != out.Task {
			return nil
		}
		r := EvidenceRun{ID: ev.Subject["run"], Task: ev.Subject["task"], Feature: ev.Subject["feature"], At: ev.TS, Covered: ev.Strs("covered")}
		switch ev.Type {
		case "run.completed":
			r.Kind, r.Profile, r.Result, r.Head = "verify", ev.Str("profile"), ev.Str("result"), gitx.ShortOid(ev.Str("head"))
			r.Evidence, _ = ev.Data["evidence"].(bool)
		case "evidence.imported":
			r.Kind, r.Profile, r.Result = "import", ev.Str("gate"), ev.Str("result")
		case "cmd.recorded":
			r.Kind, r.Result = "command", "exit "+itoa(ev.Int("exit_code"))
		default:
			return nil
		}
		if r.Covered == nil {
			r.Covered = []string{}
		}
		out.Runs = append(out.Runs, r)
		return nil
	})
	return out, err
}

// ImportOptions is the input of evidence import.
type ImportOptions struct {
	File        string
	Parser      string
	Gate        string
	Environment string
	Task        string
	Level       string
	Head        string
}

// EvidenceImport stores a result file produced elsewhere (CI, another machine) as a run. Imported runs are evidence of
// that environment, not of the head: task done and feature verify always run the gates themselves.
func (e *Engine) EvidenceImport(o ImportOptions) (*VerifyRecord, error) {
	session := e.SessionID()
	if session != "" {
		if _, err := e.RequireSession("evidence import"); err != nil {
			return nil, err
		}
	}
	if o.Parser == "" {
		o.Parser = "junit"
	}
	if o.Gate == "" {
		o.Gate = "imported"
	}
	path := o.File
	if !filepath.IsAbs(path) {
		path = filepath.Join(e.Env.Cwd, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, core.M("AR-E0839", "{file}", o.File, "{parser}", o.Parser, "{reason}", err.Error())
	}
	if o.Parser == "none" {
		return nil, core.M("AR-E0839", "{file}", o.File, "{parser}", o.Parser, "{reason}", "an imported report is evidence only through the tests a parser reads in it")
	}
	results, err := verify.Parse(o.Parser, data)
	if err != nil {
		return nil, core.M("AR-E0839", "{file}", o.File, "{parser}", o.Parser, "{reason}", err.Error())
	}
	// A report without a test that ran (empty, or every test skipped) shows nothing: stored, it would pass the
	// levels and environments a phase requires.
	if c := verify.Count(results); c.Passed+c.Failed == 0 {
		return nil, core.M("AR-E0839", "{file}", o.File, "{parser}", o.Parser, "{reason}", "it holds no test that passed or failed")
	}
	if o.Level != "" && !contains(config.Levels, o.Level) {
		return nil, core.M("AR-E0005", "{value}", o.Level, "{name}", "--level", "{reason}", "it is not a test level", "{allowed}", strings.Join(config.Levels, ", "))
	}
	head := o.Head
	if head == "" {
		head = "HEAD"
	}
	commit, ok, err := e.Work.RevParse(head + "^{commit}")
	switch {
	case err != nil || (!ok && o.Head != ""):
		return nil, core.M("AR-E0005", "{value}", o.Head, "{name}", "--head", "{reason}", "it names no commit in this repository", "{allowed}", "a commit, a branch or a tag")
	case !ok:
		commit = ""
	}
	if o.Task != "" {
		s, err := e.LoadItems()
		if err != nil {
			return nil, err
		}
		t, _, err := e.task(s, o.Task)
		if err != nil {
			return nil, err
		}
		o.Task = t.ID
	}
	counts := verify.Count(results)
	g := &GateResult{ID: o.Gate, Result: verify.Pass, Parser: o.Parser, Tests: &counts, Failing: verify.Failing(results), Environment: o.Environment,
		Tags:     tagsOf(o.Level),
		Criteria: verify.MapCriteria(results, e.criterionPattern()), Summary: summaryOf(counts)}
	if counts.Failed > 0 {
		g.Result = verify.Fail
	}
	rec := &VerifyRecord{Kind: "import", Profile: "import", Result: g.Result, Gates: []*GateResult{g}, Criteria: g.Criteria, Task: o.Task, Head: commit,
		Session: session, Started: e.Stamp(), Finished: e.Stamp(), Environment: map[string]string{}, Tools: []ToolVersion{}}
	if o.Environment != "" {
		rec.Environment["environment"] = o.Environment
	}
	err = e.MutateDuringStop("evidence import", func(tx *Tx) error {
		id, err := e.V.Allocate(core.KindRUN)
		if err != nil {
			return err
		}
		rec.ID, rec.Dir = id, "state/runs/"+id
		if err := platform.MkdirAll(e.V.Path(rec.Dir)); err != nil {
			return err
		}
		if err := e.V.Write(rec.Dir+"/"+filepath.Base(o.File), []byte(secrets.Redact(string(data)))); err != nil {
			return err
		}
		if err := e.V.WriteJSON(rec.Dir+"/run.json", rec); err != nil {
			return err
		}
		subj := map[string]string{"run": id}
		if o.Task != "" {
			subj["task"] = o.Task
		}
		if err := tx.Emit(eventlog.Event{Type: "evidence.imported", Subject: subj, Data: map[string]any{"gate": o.Gate, "parser": o.Parser,
			"file": filepath.Base(o.File), "result": rec.Result, "covered": rec.Criteria.Covered, "environment": o.Environment,
			"level": o.Level, "head": commit}}); err != nil {
			return err
		}
		tx.Commit("evidence import " + id + " (" + o.Gate + "): " + rec.Result)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return rec, nil
}

func tagsOf(level string) []string {
	if level == "" {
		return nil
	}
	return []string{level}
}

func summaryOf(c verify.Counts) string {
	return itoa(c.Passed) + " passed, " + itoa(c.Failed) + " failed, " + itoa(c.Skipped) + " skipped"
}

func itoa(n int) string { return strconv.Itoa(n) }

// ---- task attribute ----

// TaskAttribute links a commit made on the feature branch without the trailer to a task.
func (e *Engine) TaskAttribute(id, commit string) (map[string]any, error) {
	if _, err := e.RequireSession("task attribute"); err != nil {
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
	fs := e.State.Features[f.ID]
	if fs == nil || fs.Branch == "" {
		return nil, core.M("AR-E0817", "{id}", f.ID, "{n}", "1", "{conditions}", "the feature is not started")
	}
	oid, ok, err := e.Work.RevParse(commit + "^{commit}")
	if err != nil {
		return nil, err
	}
	onBranch := false
	if ok {
		onBranch, err = e.Work.IsAncestor(oid, "refs/heads/"+fs.Branch)
		if err != nil {
			return nil, err
		}
		if onBranch && fs.BaseCommit != "" {
			inBase, err := e.Work.IsAncestor(oid, fs.BaseCommit)
			if err != nil {
				return nil, err
			}
			onBranch = !inBase
		}
	}
	if !onBranch {
		return nil, core.M("AR-E0838", "{commit}", commit, "{branch}", fs.Branch, "{base}", gitx.ShortOid(fs.BaseCommit))
	}
	files, err := e.Work.CommitFiles(oid)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(files))
	for _, x := range files {
		paths = append(paths, x.Path)
	}
	already := false
	if ts := e.State.Tasks[t.ID]; ts != nil && contains(ts.Commits, oid) {
		already = true
	}
	if !already {
		err = e.Mutate("task attribute", func(tx *Tx) error {
			if err := tx.Emit(eventlog.Event{Type: "commit.linked", Subject: map[string]string{"task": t.ID, "feature": f.ID},
				Data: map[string]any{"commit": oid, "files": paths, "how": "attribute"}}); err != nil {
				return err
			}
			tx.Commit("task " + t.ID + ": attributed " + gitx.ShortOid(oid))
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return map[string]any{"task": t.ID, "commit": oid, "files": paths, "already_linked": already}, nil
}

// ---- feature verify and status ----

// FeatureVerify runs the feature profile at head on a clean tree and records the result for the feature.
func (e *Engine) FeatureVerify(id string, progress func(config.Gate, *GateResult)) (*VerifyRecord, error) {
	if _, err := e.RequireSession("feature verify"); err != nil {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	f := s.Features[s.Resolve(id)]
	if f == nil {
		return nil, notFound(id, "feature", "run 'agentready plan show <plan>'")
	}
	fs := e.State.Features[f.ID]
	if fs == nil || fs.Branch == "" {
		return nil, core.M("AR-E0817", "{id}", f.ID, "{n}", "1", "{conditions}", "the feature is not started: run 'agentready feature start "+f.ID+"'")
	}
	if cur, _ := e.Work.Branch(); cur != fs.Branch {
		return nil, core.M("AR-E0837", "{current}", orNone(cur), "{branch}", fs.Branch, "{cmd}", "feature verify")
	}
	files, err := e.dirtyFiles()
	if err != nil {
		return nil, err
	}
	if len(files) > 0 {
		return nil, core.M("AR-E0804", "{cmd}", "feature verify", "{files}", strings.Join(files, ", ")).With("files", files)
	}
	rec, verr := e.Verify(VerifyOptions{Profile: "feature", Feature: f.ID, Progress: progress})
	if rec == nil {
		return nil, verr
	}
	err = e.Mutate("feature verify", func(tx *Tx) error {
		if err := tx.Emit(eventlog.Event{Type: "feature.verified", Subject: map[string]string{"feature": f.ID, "run": rec.ID},
			Data: map[string]any{"result": rec.Result, "head": rec.Head, "branch": rec.Branch}}); err != nil {
			return err
		}
		tx.Commit("feature " + f.ID + " verified: " + rec.Result + " (" + rec.ID + ")")
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := e.WriteProgress(); err != nil {
		return nil, err
	}
	return rec, verr
}

// Prerequisite is one merge-eligibility condition of a feature with the command that satisfies it.
type Prerequisite struct {
	ID      string   `json:"id"`
	Text    string   `json:"text"`
	Pass    bool     `json:"pass"`
	Detail  []string `json:"detail"`
	Command string   `json:"command,omitempty"`
}

// FeatureStatusView is feature status.
type FeatureStatusView struct {
	Feature       string         `json:"feature"`
	Title         string         `json:"title"`
	Branch        string         `json:"branch"`
	Head          string         `json:"head"`
	Status        string         `json:"status"`
	Tasks         map[string]int `json:"tasks"` // summary status → count
	Prerequisites []Prerequisite `json:"prerequisites"`
	Eligible      bool           `json:"eligible"`
	MergedInto    string         `json:"merged_into,omitempty"` // an integrated feature: the target
	MergeCommit   string         `json:"merge_commit,omitempty"`
	Conflicts     []Conflict     `json:"conflicts"`      // files a merge would conflict in, with the target and with other features in flight
	Overlaps      []Overlap      `json:"overlaps"`       // other features in flight that change some of the same files
	Lazy          *LazyVerdict   `json:"lazy,omitempty"` // profile lazy: what the mandate decides about the merge into the phase branch
}

// Conflict lists the files where merging a feature with another line of work would conflict.
type Conflict struct {
	With    string   `json:"with"`              // the target branch, or another feature
	Branch  string   `json:"branch"`            // the branch merged with
	Feature bool     `json:"feature,omitempty"` // With is a feature in flight
	Files   []string `json:"files"`
}

// FeatureStatus lists the merge-eligibility prerequisites known so far with pass or fail and the command
// that satisfies each.
func (e *Engine) FeatureStatus(id string) (*FeatureStatusView, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	f := s.Features[s.Resolve(id)]
	if f == nil {
		return nil, notFound(id, "feature", "run 'agentready plan show <plan>'")
	}
	v := &FeatureStatusView{Feature: f.ID, Title: f.Title, Branch: f.Branch, Status: "planned", Tasks: map[string]int{}, Prerequisites: []Prerequisite{}, Conflicts: []Conflict{}, Overlaps: []Overlap{}}
	fs := e.State.Features[f.ID]
	head := ""
	if fs != nil {
		if fs.Status != "" {
			v.Status = fs.Status
		}
		if fs.Status == "integrated" {
			v.MergedInto, v.MergeCommit = e.targetOf(fs), fs.MergeCommit
		}
		if fs.Branch != "" {
			v.Branch = fs.Branch
			head, _, _ = e.Work.RevParse("refs/heads/" + fs.Branch)
			v.Head = gitx.ShortOid(head)
		}
	}
	var tasks []string
	for _, tid := range sortedKeys(s.Tasks) {
		if s.Resolve(s.Tasks[tid].Feature) == f.ID {
			tasks = append(tasks, tid)
		}
	}
	// F1: every task done.
	f1 := Prerequisite{ID: "F1", Text: "every task is done", Pass: len(tasks) > 0, Detail: []string{}}
	for _, tid := range tasks {
		work := "todo"
		if ts := e.State.Tasks[tid]; ts != nil {
			work = ts.Work
		}
		v.Tasks[work]++
		if work != "done" {
			f1.Pass = false
			f1.Detail = append(f1.Detail, tid+" is "+work)
			if f1.Command == "" {
				f1.Command = "agentready task done " + tid
			}
		}
	}
	if len(tasks) == 0 {
		f1.Detail = append(f1.Detail, "the feature has no task")
		f1.Command = "agentready new task --feature " + f.ID
	}
	v.Prerequisites = append(v.Prerequisites, f1)
	// F2: a fresh feature verify passes at head on a clean tree.
	f2 := Prerequisite{ID: "F2", Text: "a feature verify passes at head on a clean tree", Detail: []string{}, Command: "agentready feature verify " + f.ID}
	switch {
	case fs == nil || fs.VerifyRun == "":
		f2.Detail = append(f2.Detail, "no feature verify yet")
	case fs.VerifiedAt != head:
		f2.Detail = append(f2.Detail, fs.VerifyRun+" ran at "+gitx.ShortOid(fs.VerifiedAt)+"; the head is now "+gitx.ShortOid(head))
	case !fs.VerifyOK:
		f2.Detail = append(f2.Detail, fs.VerifyRun+" failed at head")
	default:
		f2.Pass, f2.Command = true, ""
		f2.Detail = append(f2.Detail, fs.VerifyRun+" passed at "+gitx.ShortOid(head))
	}
	v.Prerequisites = append(v.Prerequisites, f2)
	// F3: the latest review round is PASS at head with no open blocker or major finding.
	v.Prerequisites = append(v.Prerequisites, e.reviewPrerequisite(f.ID, head))
	// F4: a valid approval covers the head and the plan revision. Under Lazy mode it is decided last, from the others.
	lazyF4 := fs != nil && IsIntegration(e.targetOf(fs)) && e.lazyOn()
	if lazyF4 {
		v.Prerequisites = append(v.Prerequisites, Prerequisite{ID: "F4"})
	} else if fs != nil && IsIntegration(e.targetOf(fs)) && e.integrationMode() {
		t := e.targetOf(fs)
		v.Prerequisites = append(v.Prerequisites, Prerequisite{ID: "F4", Text: "a valid approval covers the head and the plan revision", Pass: true,
			Detail: []string{"not required towards the integration branch " + t + ": one approval at the phase gate covers it (approval.granularity: phase)"}})
	} else {
		v.Prerequisites = append(v.Prerequisites, e.approvalPrerequisite(s, f.ID))
	}
	// F5: no open blocking request or escalation.
	f5 := Prerequisite{ID: "F5", Text: "no open blocking request or escalation", Pass: true, Detail: []string{}}
	for _, eid := range sortedKeys(e.State.Escalations) {
		x := e.State.Escalations[eid]
		if x.Status == "open" && (x.Subject == f.ID || contains(tasks, x.Subject)) {
			f5.Pass = false
			f5.Detail = append(f5.Detail, eid+" on "+x.Subject+": "+x.Cause)
			f5.Command = "a human runs 'agentready resolve " + eid + " --decision …'"
		}
		if x.Waiting && (x.Subject == f.ID || x.Feature == f.ID || contains(tasks, x.Subject)) {
			f5.Pass = false
			f5.Detail = append(f5.Detail, eid+": the human decided "+x.Decision+"; it waits for a new approved revision of the plan")
			f5.Command = "revise the plan, then 'agentready plan propose' and a human approval of the revision"
		}
	}
	for _, tid := range tasks {
		if t := e.State.Tasks[tid]; t != nil && t.Work == "blocked" && (t.BlockKind == "cancelled" || t.BlockKind == "replan") {
			f5.Pass = false
			f5.Detail = append(f5.Detail, tid+" is blocked: "+t.Blocked)
		}
	}
	v.Prerequisites = append(v.Prerequisites, f5)
	// F6: the trial merge into the target is clean; the merge profile on the merged tree runs at merge time.
	v.Prerequisites = append(v.Prerequisites, e.trialMergePrerequisite(fs, head))
	v.Conflicts = e.conflicts(fs, head)
	v.Overlaps = e.featureOverlaps(fs, head)
	// F7: the evidence that the feature's risk tags require exists.
	v.Prerequisites = append(v.Prerequisites, e.riskPrerequisite(f, tasks))
	if lazyF4 {
		var unmet []string
		at := 0
		for i, p := range v.Prerequisites {
			switch {
			case p.ID == "F4":
				at = i
			case !p.Pass && p.ID != "F6": // F6 is decided at merge time, as mergeEligible does
				unmet = append(unmet, p.ID+" "+p.Text+": "+strings.Join(p.Detail, "; "))
			}
		}
		v.Lazy = e.lazyVerdict(s, f, fs, head, unmet)
		v.Prerequisites[at] = e.lazyPrerequisite(s, f.ID, v.Lazy)
	}
	v.Eligible = true
	for _, p := range v.Prerequisites {
		v.Eligible = v.Eligible && p.Pass
	}
	sort.SliceStable(v.Prerequisites, func(i, j int) bool { return v.Prerequisites[i].ID < v.Prerequisites[j].ID })
	return v, nil
}

// trialMergePrerequisite is F6: `git merge-tree --write-tree` merges the branch into the target without touching any
// working tree. The merge profile on the merged tree can only run at merge time, inside 'agentready merge'.
func (e *Engine) trialMergePrerequisite(fs *state.Feature, head string) Prerequisite {
	p := Prerequisite{ID: "F6", Text: "the trial merge into the target is clean (the merge profile runs on the merged tree at merge time)", Detail: []string{}}
	if fs == nil || fs.Branch == "" || head == "" {
		p.Detail = append(p.Detail, "the feature is not started")
		return p
	}
	target := e.targetOf(fs)
	if fs.Status == "integrated" {
		p.Pass = true
		p.Detail = append(p.Detail, "merged into "+target+" by "+gitx.ShortOid(fs.MergeCommit))
		return p
	}
	files, err := e.mergeConflicts("refs/heads/"+target, head)
	switch {
	case err != nil:
		// The trial merge could not run (for example, unrelated histories): the merge itself checks.
		p.Pass = true
		p.Detail = append(p.Detail, "the trial merge runs at merge time ("+firstLine(err.Error())+")")
	case len(files) == 0:
		p.Pass = true
		p.Detail = append(p.Detail, "merges cleanly into "+target)
	default:
		p.Detail = append(p.Detail, "conflicts with "+target+" in "+strings.Join(files, ", "))
		p.Command = "agentready feature update " + fs.ID
	}
	return p
}

// mergeConflicts merges two commits in memory and returns the conflicting files, none when they merge cleanly.
// Nothing in any working tree, index or ref changes.
func (e *Engine) mergeConflicts(a, b string) ([]string, error) {
	return e.Work.TrialMerge(a, b)
}

// conflicts assesses a started feature against its target and against every other feature in flight:
// the files a merge of the two would conflict in. A feature in flight is started, not merged, and has its branch.
func (e *Engine) conflicts(fs *state.Feature, head string) []Conflict {
	out := []Conflict{}
	if fs == nil || head == "" || fs.Status == "integrated" {
		return out
	}
	target := e.targetOf(fs)
	if files, err := e.mergeConflicts("refs/heads/"+target, head); err == nil && len(files) > 0 {
		out = append(out, Conflict{With: target, Branch: target, Files: files})
	}
	for _, id := range sortedKeys(e.State.Features) {
		other := e.State.Features[id]
		if id == fs.ID || other.Branch == "" || other.StartedAt == "" || other.Status == "integrated" || other.Branch == fs.Branch {
			continue
		}
		tip, ok, err := e.Work.RevParse("refs/heads/" + other.Branch)
		if err != nil || !ok || tip == head {
			continue
		}
		if files, err := e.mergeConflicts(tip, head); err == nil && len(files) > 0 {
			out = append(out, Conflict{With: id, Branch: other.Branch, Feature: true, Files: files})
		}
	}
	return out
}

// riskPrerequisite is F7: a feature with risk high or the tag migration needs a note on one of its tasks that starts
// with "rollback:" or "migration:".
func (e *Engine) riskPrerequisite(f *items.Feature, tasks []string) Prerequisite {
	p := Prerequisite{ID: "F7", Text: "the evidence its risk tags require exists", Pass: true, Detail: []string{}}
	var tags []string
	if strings.EqualFold(f.Risk, "high") {
		tags = append(tags, "risk high")
	}
	for _, t := range f.Tags {
		if strings.EqualFold(t, "migration") || strings.EqualFold(t, "high-risk") {
			tags = append(tags, "tag "+strings.ToLower(t))
		}
	}
	if len(tags) == 0 {
		p.Detail = append(p.Detail, "no risk tag")
		return p
	}
	for _, n := range e.State.Notes {
		text := strings.ToLower(strings.TrimSpace(n.Text))
		if contains(tasks, n.Task) && (strings.HasPrefix(text, "rollback:") || strings.HasPrefix(text, "migration:")) {
			p.Detail = append(p.Detail, strings.Join(tags, ", ")+": "+n.Task+" records "+strings.SplitN(text, ":", 2)[0]+" evidence")
			return p
		}
	}
	p.Pass = false
	p.Detail = append(p.Detail, strings.Join(tags, ", ")+": no rollback or migration evidence on its tasks")
	first := "<task>"
	if len(tasks) > 0 {
		first = tasks[0]
	}
	p.Command = "agentready evidence add --task " + first + " --note \"rollback: <how the change is undone, and how that was tried>\""
	return p
}

// exitRef checks <phase>#<n> against the phase's exit criteria and returns it with the phase identifier resolved.
func exitRef(s *items.Set, ref string) (string, error) {
	id, num, ok := strings.Cut(ref, "#")
	n, err := strconv.Atoi(num)
	if !ok || err != nil {
		return "", core.M("AR-E0945", "{ref}", ref, "{why}", "an exit criterion is named by its phase and its number, as AR-PHASE-0001#2")
	}
	ph, _, _, ferr := findPhase(s, id)
	if ferr != nil {
		return "", ferr
	}
	if n < 1 || n > len(ph.ExitCriteria) {
		return "", core.M("AR-E0945", "{ref}", ref, "{why}", ph.Phase+" has "+strconv.Itoa(len(ph.ExitCriteria))+" exit criteria")
	}
	return ph.Phase + "#" + strconv.Itoa(n), nil
}
