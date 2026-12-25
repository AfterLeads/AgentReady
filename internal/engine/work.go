package engine

import (
	"errors"
	"io"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/memory/secrets"
	"github.com/afterleads/agentready/internal/plan"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/state"
)

// ReadyEnv is the readiness environment of the acting session.
func (e *Engine) ReadyEnv(s *items.Set) plan.Env {
	return plan.Env{Session: e.SessionID(), Now: e.Now(), Drift: e.DriftFunc(s), Change: e.UnderChangeFunc(s)}
}

// NextWork computes ready work with lease expiry and drift taken into account.
func (e *Engine) NextWork(parallel int) (plan.NextResult, error) {
	s, err := e.LoadItems()
	if err != nil {
		return plan.NextResult{}, err
	}
	return plan.NextWith(s, e.State, e.ReadyEnv(s), parallel), nil
}

func (e *Engine) leaseExpiry() string {
	return core.FormatTime(e.Now().Add(time.Duration(e.Cfg.Limits.LeaseMinutes) * time.Minute))
}

func notFound(id, what, do string) error {
	return core.M("AR-E0702", "{id}", id, "{what}", what, "{do}", do)
}

func (e *Engine) task(s *items.Set, id string) (*items.Task, *items.Feature, error) {
	t := s.Tasks[s.Resolve(id)]
	if t == nil {
		return nil, nil, notFound(id, "task", "run 'agentready next' or 'agentready plan show <plan>'")
	}
	f := s.Features[s.Resolve(t.Feature)]
	if f == nil {
		return nil, nil, notFound(t.Feature, "feature", "fix the feature of "+t.ID)
	}
	return t, f, nil
}

func (e *Engine) dirtyFiles() ([]string, error) {
	st, err := e.Dirty()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(st))
	for _, x := range st {
		out = append(out, x.Path)
	}
	return out, nil
}

// ---- feature start ----

// FeatureStarted is the result of feature start.
type FeatureStarted struct {
	Feature    string `json:"feature"`
	Branch     string `json:"branch"`
	Base       string `json:"base"`
	BaseCommit string `json:"base_commit"`
	Worktree   string `json:"worktree,omitempty"`
	Fetched    bool   `json:"fetched"`
	Updated    bool   `json:"base_updated"`
	Already    bool   `json:"already_started"`
	// Integration-branch mode: the feature branches from its phase's integration branch, created on first use.
	Integration        string `json:"integration,omitempty"`
	IntegrationCreated bool   `json:"integration_created,omitempty"`
}

// defaultBase is the branch features start from.
func (e *Engine) defaultBase() string {
	if e.State.DefaultBranch != "" {
		return e.State.DefaultBranch
	}
	return "main"
}

// worktreePath is where the engine creates a product worktree.
func (e *Engine) worktreePath(branch string) string {
	slug := strings.NewReplacer("/", "-", "\\", "-").Replace(branch)
	if e.Cfg.Worktrees.Location == "sibling" {
		return filepath.Join(filepath.Dir(e.V.Root), filepath.Base(e.V.Root)+".worktrees", slug)
	}
	return e.V.Path("worktrees", slug)
}

// FeatureStart checks the feature's prerequisites, fetches and fast-forwards the base, and creates the feature
// branch from the base tip.
func (e *Engine) FeatureStart(id string, worktree bool) (*FeatureStarted, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	f := s.Features[s.Resolve(id)]
	if f == nil {
		return nil, notFound(id, "feature", "run 'agentready plan show <plan>'")
	}
	if fs := e.State.Features[f.ID]; fs != nil && fs.StartedAt != "" {
		return &FeatureStarted{Feature: f.ID, Branch: fs.Branch, Base: fs.Base, BaseCommit: fs.BaseCommit, Worktree: fs.Worktree, Already: true}, nil
	}
	// The branch name is checked first: a bad name is a fix in the feature file, whatever else is unmet.
	branch := f.Branch
	if re, err := regexp.Compile(e.Cfg.Git.BranchPattern); err == nil && !re.MatchString(branch) {
		return nil, core.M("AR-E0805", "{branch}", branch, "{why}", "it does not match git.branch_pattern", "{feature}", f.ID, "{pattern}", e.Cfg.Git.BranchPattern)
	}
	if !e.Repo.CheckRefName(branch) {
		return nil, core.M("AR-E0805", "{branch}", branch, "{why}", "git does not accept it as a branch name", "{feature}", f.ID, "{pattern}", e.Cfg.Git.BranchPattern)
	}
	// C13 on the base before anything else.
	if err := e.integrityGuard("feature start "+f.ID, e.defaultBase()); err != nil {
		return nil, err
	}
	var conds []string
	ps := e.State.Plans[f.Plan]
	if ps == nil || !plan.Working(ps.Status) {
		st := "draft"
		if ps != nil {
			st = ps.Status
		}
		conds = append(conds, "R1 plan "+f.Plan+" is "+st+": work starts under an approved revision")
	}
	for _, file := range e.DriftFunc(s)(f.ID, "") {
		conds = append(conds, "R1 "+file+" changed since the approved revision (drift)")
	}
	if pcr, files := e.UnderChangeFunc(s)(f.ID, ""); len(files) > 0 {
		conds = append(conds, "R1 "+strings.Join(files, ", ")+" under change in "+pcr+": work waits for its decision")
	}
	for _, d := range f.DependsOn {
		d = s.Resolve(d)
		switch core.KindOf(d) {
		case core.KindFEAT:
			if x := e.State.Features[d]; x == nil || (x.MergedAt == "" && x.Status != "integrated") {
				conds = append(conds, "R2 waits for "+d+" to be merged")
			}
		case core.KindPHASE:
			if x := e.State.Phases[d]; x == nil || x.Status != "closed" {
				conds = append(conds, "R2 waits for phase "+d+" to be closed")
			}
		}
	}
	if len(conds) > 0 {
		return nil, core.M("AR-E0817", "{id}", f.ID, "{n}", strconv.Itoa(len(conds)), "{conditions}", strings.Join(conds, "; ")).With("conditions", conds)
	}
	integration := ""
	if e.integrationMode() {
		if integration, err = e.featureIntegration(s, f); err != nil {
			return nil, err
		}
	} else if f.Phase != "" {
		if ib, err := e.featureIntegration(s, f); err == nil && e.phaseIntegrates(s, f.Phase, ib) {
			integration = ib
		}
	}
	if ok, err := e.Repo.BranchExists(branch); err != nil {
		return nil, err
	} else if ok {
		return nil, core.M("AR-E0806", "{branch}", branch)
	}
	if !worktree {
		dirty, err := e.dirtyFiles()
		if err != nil {
			return nil, err
		}
		if len(dirty) > 0 {
			return nil, core.M("AR-E0804", "{cmd}", "feature start", "{files}", strings.Join(dirty, ", ")).With("files", dirty)
		}
	}
	base := e.defaultBase()
	res := &FeatureStarted{Feature: f.ID, Branch: branch, Base: base}
	remote := e.Cfg.Git.Remote
	if e.Repo.HasRemote(remote) {
		if err := e.Repo.Fetch(remote, base); err != nil {
			return nil, core.M("AR-E0807", "{base}", base, "{remote}", remote, "{reason}", firstLine(err.Error()))
		}
		res.Fetched = true
		updated, err := e.followRemote(e.Repo, remote, base)
		if err != nil {
			var ge *gitx.Error
			if errors.As(err, &ge) {
				return nil, core.M("AR-E0808", "{base}", base, "{remote}", remote)
			}
			return nil, err
		}
		res.Updated = updated
	}
	baseCommit, ok, err := e.Repo.RevParse("refs/heads/" + base)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, notFound(base, "base branch", "create the default branch first")
	}
	res.BaseCommit = baseCommit
	from := ""
	if integration != "" {
		res.Integration = integration
		tip, ok, err := e.Repo.RevParse("refs/heads/" + integration)
		if err != nil {
			return nil, err
		}
		if ok {
			res.Base, res.BaseCommit = integration, tip
		} else {
			from, res.IntegrationCreated = base, true
			res.Base = integration
		}
	}
	err = e.Mutate("feature start", func(t *Tx) error {
		if res.IntegrationCreated {
			if _, err := e.Repo.Run("branch", "--no-track", integration, baseCommit); err != nil {
				return gitx.Wrap(err)
			}
			if err := t.Emit(eventlog.Event{Type: "integration.created", Subject: map[string]string{"phase": s.Resolve(f.Phase), "plan": f.Plan},
				Data: map[string]any{"branch": integration, "from": from, "commit": baseCommit}}); err != nil {
				return err
			}
		}
		baseCommit := res.BaseCommit
		if worktree {
			res.Worktree = e.worktreePath(branch)
			if err := e.Repo.WorktreeAdd(res.Worktree, branch, baseCommit); err != nil {
				return err
			}
		} else if err := e.Work.SwitchNew(branch, baseCommit); err != nil {
			return err
		}
		if err := t.Emit(eventlog.Event{Type: "feature.started", Subject: map[string]string{"feature": f.ID},
			Data: map[string]any{"branch": branch, "base": res.Base, "base_commit": baseCommit, "worktree": res.Worktree}}); err != nil {
			return err
		}
		t.Commit("feature " + f.ID + " started on " + branch)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// ---- tasks ----

// StepView is one step of a task.
type StepView struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	Done    bool   `json:"done"`
	Skipped string `json:"skipped,omitempty"`
}

// LeaseView is a task lease with its liveness.
type LeaseView struct {
	state.Lease
	Live bool `json:"live"`
}

// HistoryEntry is one event of a task.
type HistoryEntry struct {
	Seq     int64  `json:"seq"`
	TS      string `json:"ts"`
	Type    string `json:"type"`
	By      string `json:"by"`
	Summary string `json:"summary"`
}

// TaskView is task show: the four facets, the summary status and the work in progress.
type TaskView struct {
	Task           string         `json:"task"`
	Title          string         `json:"title"`
	Feature        string         `json:"feature"`
	Plan           string         `json:"plan"`
	Status         string         `json:"status"`
	Implementation Implementation `json:"implementation"`
	Review         ReviewFacet    `json:"review"`
	Approval       ApprovalFacet  `json:"approval"`
	Merge          MergeFacet     `json:"merge"`
	Work           string         `json:"work"`
	Steps          []StepView     `json:"steps"`
	Cursor         string         `json:"cursor"`    // the last completed step
	NextStep       string         `json:"next_step"` // the resume point: the first incomplete step
	Lease          *LeaseView     `json:"lease"`
	Attempts       int            `json:"attempts"`
	Blocked        string         `json:"blocked,omitempty"`
	LastRun        string         `json:"last_run,omitempty"`
	StartedAt      string         `json:"started_at,omitempty"`
	DoneAt         string         `json:"done_at,omitempty"`
	Scope          []string       `json:"scope"`
	Acceptance     []string       `json:"acceptance"`
	Unmet          []string       `json:"unmet"`
	Files          []string       `json:"files"`
	BlockKind      string         `json:"block_kind,omitempty"`
	BlockUntil     string         `json:"block_until,omitempty"`
	Escalation     string         `json:"escalation,omitempty"`
	Refusals       int            `json:"refusals"`
	Exceeded       []string       `json:"budgets_exceeded"`
	Notes          []state.Note   `json:"notes"`
	History        []HistoryEntry `json:"history"`
}

// Implementation is the implementation facet.
type Implementation struct {
	Done     bool     `json:"done"`
	Evidence []string `json:"evidence"`
	Commits  []string `json:"commits"`
}

// ReviewFacet is the review facet.
type ReviewFacet struct {
	Status string `json:"status"`
	Review string `json:"review,omitempty"`
}

// ApprovalFacet is the approval facet.
type ApprovalFacet struct {
	Approved bool   `json:"approved"`
	Approval string `json:"approval,omitempty"`
}

// MergeFacet is the merge facet.
type MergeFacet struct {
	Eligible bool `json:"eligible"`
	Merged   bool `json:"merged"`
}

// ShowTask builds the task view.
func (e *Engine) ShowTask(id string) (*TaskView, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	t, f, err := e.task(s, id)
	if err != nil {
		return nil, err
	}
	v := &TaskView{Task: t.ID, Title: t.Title, Feature: f.ID, Plan: f.Plan, Work: "todo", Scope: t.Scope.Paths, Acceptance: t.Acceptance,
		Steps: []StepView{}, Unmet: []string{}, History: []HistoryEntry{}, Files: []string{}, Exceeded: []string{}, Notes: []state.Note{},
		Implementation: Implementation{Evidence: []string{}, Commits: []string{}}, Review: ReviewFacet{Status: "none"}}
	if v.Scope == nil {
		v.Scope = []string{}
	}
	if v.Acceptance == nil {
		v.Acceptance = []string{}
	}
	ts := e.State.Tasks[t.ID]
	done := map[string]bool{}
	if ts != nil {
		v.Work, v.Cursor, v.Attempts, v.Blocked, v.LastRun, v.StartedAt, v.DoneAt = ts.Work, ts.Cursor, ts.Attempts, ts.Blocked, ts.LastRun, ts.StartedAt, ts.DoneAt
		for _, x := range ts.Steps {
			done[x] = true
		}
		if ts.Lease != nil {
			v.Lease = &LeaseView{Lease: *ts.Lease, Live: plan.LeaseLive(ts.Lease, e.Now())}
		}
		v.Implementation.Done = ts.Work == "done"
		if ts.Commits != nil {
			v.Implementation.Commits = ts.Commits
		}
		if ts.Review != "" {
			v.Review.Status = ts.Review
		}
		if v.Implementation.Done {
			v.Implementation.Evidence = orEmpty(ts.Runs)
		}
		v.BlockKind, v.BlockUntil, v.Escalation, v.Refusals = ts.BlockKind, ts.BlockUntil, ts.Escalation, ts.Refusals
		v.Exceeded = orEmpty(ts.Exceeded)
	}
	for _, n := range e.State.Notes {
		if n.Task == t.ID {
			v.Notes = append(v.Notes, n)
		}
	}
	// The commits found through the trailers, with the files they changed.
	if l, err := e.linked(s, t, f); err == nil && l != nil {
		for _, c := range l.Oids() {
			if !contains(v.Implementation.Commits, c) {
				v.Implementation.Commits = append(v.Implementation.Commits, c)
			}
		}
		v.Files = orEmpty(l.Paths())
	}
	for _, st := range t.Steps {
		sv := StepView{ID: st.ID, Text: st.Text, Done: done[st.ID]}
		if ts != nil {
			sv.Skipped = ts.Skipped[st.ID]
		}
		v.Steps = append(v.Steps, sv)
		if !sv.Done && v.NextStep == "" {
			v.NextStep = st.ID
		}
	}
	if ts != nil && ts.Approved {
		v.Approval.Approval = ts.Approval
		if strings.HasPrefix(ts.Approval, PRApprovalPrefix) {
			// The human approved by merging the pull request at the reviewed head; pr sync checked that and recorded it.
			v.Approval.Approved = true
		} else {
			v.Approval.Approved, _ = e.approvalHolds(s, ts.Approval)
		}
	}
	if fs := e.State.Features[f.ID]; fs != nil && fs.MergedAt != "" {
		v.Merge.Merged = true
	}
	v.Status = summaryStatus(v)
	if v.Work == "todo" {
		v.Unmet = plan.Readiness(s, e.State, t.ID, e.ReadyEnv(s))
		if len(v.Unmet) == 0 {
			v.Status = "ready"
		}
	}
	err = e.Log.Each(func(ev eventlog.Event) error {
		if ev.Subject["task"] == t.ID {
			by := ev.Actor.Session
			if by == "" {
				by = ev.Actor.Role
			}
			v.History = append(v.History, HistoryEntry{Seq: ev.Seq, TS: ev.TS, Type: ev.Type, By: by, Summary: historySummary(ev)})
		}
		return nil
	})
	return v, err
}

// summaryStatus is the highest facet reached that is still valid.
func summaryStatus(v *TaskView) string {
	switch {
	case v.Merge.Merged:
		return "merged"
	case v.Approval.Approved:
		return "approved"
	case v.Review.Status == "passed":
		return "reviewed"
	case v.Implementation.Done:
		return "done"
	case v.Work == "blocked":
		return "blocked"
	case v.Work == "active":
		return "in_progress"
	}
	return "planned"
}

func historySummary(ev eventlog.Event) string {
	switch ev.Type {
	case "task.step.completed":
		s := "step " + ev.Str("step")
		if r := ev.Str("skip_reason"); r != "" {
			s += " (skipped " + strings.Join(ev.Strs("skipped"), ", ") + ": " + r + ")"
		}
		return s
	case "lease.acquired", "lease.takeover":
		return ev.Str("session") + " until " + ev.Str("expires")
	case "lease.released", "lease.expired":
		return ev.Str("session")
	case "checkpoint.created":
		return ev.Subject["checkpoint"] + " (" + ev.Str("trigger") + ")"
	case "cmd.recorded":
		return ev.Subject["run"] + " exit " + strconv.Itoa(ev.Int("exit_code"))
	case "run.completed":
		return ev.Subject["run"] + " " + ev.Str("profile") + " " + ev.Str("result")
	case "task.done.refused":
		s := ev.Str("condition")
		if f := ev.Strs("failures"); len(f) > 0 {
			s += ": " + strings.Join(f, "; ")
		}
		if n := ev.Str("note"); n != "" {
			s += " (note: " + n + ")"
		}
		return s
	case "task.done":
		s := "evidence " + strings.Join(ev.Strs("runs"), ", ")
		if n := ev.Str("note"); n != "" {
			s += " (note: " + n + ")"
		}
		return s
	case "task.blocked":
		return ev.Str("kind") + ": " + ev.Str("reason") + "; unblocked when " + ev.Str("until")
	case "commit.linked":
		return gitx.ShortOid(ev.Str("commit")) + " " + ev.Str("subject") + " (" + ev.Str("how") + ")"
	case "budget.exceeded":
		return ev.Str("budget") + " " + strconv.Itoa(ev.Int("value")) + " of " + strconv.Itoa(ev.Int("limit"))
	case "evidence.added":
		return ev.Str("kind") + " " + ev.Str("ref") + ": " + ev.Str("text")
	case "escalation.opened":
		return ev.Subject["escalation"] + ": " + ev.Str("cause")
	}
	if r := ev.Str("reason"); r != "" {
		return r
	}
	return ""
}

// TaskStarted is the result of task start.
type TaskStarted struct {
	Task     string   `json:"task"`
	Feature  string   `json:"feature"`
	Branch   string   `json:"branch"`
	Lease    string   `json:"lease_expires"`
	NextStep string   `json:"next_step"`
	Steps    []string `json:"steps"`
	Scope    []string `json:"scope"`
	Criteria []string `json:"acceptance"`
	Read     []string `json:"read"`
	Already  bool     `json:"already_started"`
	TookOver string   `json:"took_over_from,omitempty"`
}

// TaskReady evaluates the Definition of Ready of a task for the acting session, including the branch it works on.
func (e *Engine) TaskReady(id string) (*items.Task, []string, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, nil, err
	}
	t, f, err := e.task(s, id)
	if err != nil {
		return nil, nil, err
	}
	unmet := plan.Readiness(s, e.State, t.ID, e.ReadyEnv(s))
	if fs := e.State.Features[f.ID]; fs != nil && fs.StartedAt != "" {
		if cur, _ := e.Work.Branch(); cur != fs.Branch {
			where := "git switch " + fs.Branch
			if fs.Worktree != "" {
				where = "cd " + fs.Worktree
			}
			unmet = append(unmet, "R2 the working tree is on "+orNone(cur)+", not "+fs.Branch+" ("+where+")")
		}
	}
	return t, unmet, nil
}

func orNone(s string) string {
	if s == "" {
		return "a detached head"
	}
	return s
}

// TaskStart evaluates the Definition of Ready, acquires the lease and records the start.
func (e *Engine) TaskStart(id string) (*TaskStarted, error) {
	ses, err := e.RequireSession("task start")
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
	if err := e.integrityGuard("task start " + t.ID); err != nil {
		return nil, err
	}
	ts := e.State.Tasks[t.ID]
	if ts != nil && ts.Work == "done" {
		return nil, core.M("AR-E0708", "{id}", t.ID, "{status}", "done", "{why}", "a done task is not started again", "{do}", "run 'agentready next' for the next task")
	}
	if ts != nil && ts.Lease != nil && ts.Lease.Session != ses.ID && plan.LeaseLive(ts.Lease, e.Now()) {
		return nil, core.M("AR-E0802", "{task}", t.ID, "{holder}", ts.Lease.Session, "{expires}", ts.Lease.Expires)
	}
	_, unmet, err := e.TaskReady(t.ID)
	if err != nil {
		return nil, err
	}
	if len(unmet) > 0 {
		return nil, core.M("AR-E0801", "{id}", t.ID, "{n}", strconv.Itoa(len(unmet)), "{conditions}", strings.Join(unmet, "; "),
			"{cmd}", "agentready task start "+t.ID).With("conditions", unmet)
	}
	fs := e.State.Features[f.ID]
	res := &TaskStarted{Task: t.ID, Feature: f.ID, Branch: fs.Branch, Scope: t.Scope.Paths, Criteria: t.Acceptance, Steps: []string{}}
	for _, st := range t.Steps {
		res.Steps = append(res.Steps, st.ID+" "+st.Text)
		if res.NextStep == "" && (ts == nil || !contains(ts.Steps, st.ID)) {
			res.NextStep = st.ID
		}
	}
	res.Read = readingList(s, t, f)
	err = e.Mutate("task start", func(tx *Tx) error {
		ts := e.State.Tasks[t.ID]
		expires := e.leaseExpiry()
		res.Lease = expires
		subj := map[string]string{"task": t.ID, "feature": f.ID}
		worktree := e.WorktreeName()
		switch {
		case ts != nil && ts.Lease != nil && ts.Lease.Session == ses.ID:
			res.Already = ts.Work == "active"
			if err := tx.Emit(eventlog.Event{Type: "lease.renewed", Subject: subj, Data: map[string]any{"session": ses.ID, "expires": expires}}); err != nil {
				return err
			}
		case ts != nil && ts.Lease != nil:
			res.TookOver = ts.Lease.Session
			if err := tx.Emit(eventlog.Event{Type: "lease.expired", Subject: subj, Data: map[string]any{"session": ts.Lease.Session, "expired_at": ts.Lease.Expires}}); err != nil {
				return err
			}
			if err := tx.Emit(eventlog.Event{Type: "lease.takeover", Subject: subj, Data: map[string]any{"session": ses.ID, "from": res.TookOver, "worktree": worktree, "expires": expires}}); err != nil {
				return err
			}
		default:
			if err := tx.Emit(eventlog.Event{Type: "lease.acquired", Subject: subj, Data: map[string]any{"session": ses.ID, "worktree": worktree, "expires": expires}}); err != nil {
				return err
			}
		}
		if !res.Already {
			ps := e.State.Plans[f.Plan]
			if err := tx.Emit(eventlog.Event{Type: "task.started", Subject: subj, Data: map[string]any{"plan": f.Plan, "revision": ps.Baseline}}); err != nil {
				return err
			}
			if ps.Status == plan.StatusApproved {
				if err := e.TransitionPlan(tx, f.Plan, plan.StatusActive, map[string]any{"revision": ps.Baseline}); err != nil {
					return err
				}
			}
		}
		tx.Commit("task " + t.ID + " started by " + ses.ID)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func contains(list []string, x string) bool {
	for _, y := range list {
		if y == x {
			return true
		}
	}
	return false
}

// readingList is what to read before working on a task: the task, its feature and the requirements of its criteria.
func readingList(s *items.Set, t *items.Task, f *items.Feature) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(file string) {
		if file != "" && !seen[file] {
			seen[file] = true
			out = append(out, brand.VaultDir+"/"+file)
		}
	}
	add(t.File)
	add(f.File)
	for _, a := range t.Acceptance {
		if c := s.Criteria[s.Resolve(a)]; c != nil {
			if r := s.Requirements[c.Requirement]; r != nil {
				add(r.File)
			}
		}
	}
	return out
}

// heldLease returns the task state when the session holds its lease.
func (e *Engine) heldLease(taskID, session string) (*state.Task, error) {
	ts := e.State.Tasks[taskID]
	if ts == nil || ts.Lease == nil || ts.Lease.Session != session {
		return nil, core.M("AR-E0809", "{task}", taskID)
	}
	return ts, nil
}

// StepResult is the result of step done.
type StepResult struct {
	Task       string      `json:"task"`
	Step       string      `json:"step"`
	Skipped    []string    `json:"skipped,omitempty"`
	NextStep   string      `json:"next_step"`
	Checkpoint *Checkpoint `json:"checkpoint"`
	Already    bool        `json:"already_done"`
}

// StepDone records a step in order (or with a skip reason) and creates a checkpoint.
func (e *Engine) StepDone(taskID, step, skipReason, note string) (*StepResult, error) {
	ses, err := e.RequireSession("step done")
	if err != nil {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	t, f, err := e.task(s, taskID)
	if err != nil {
		return nil, err
	}
	ts, err := e.heldLease(t.ID, ses.ID)
	if err != nil {
		return nil, err
	}
	if err := e.requireNoDrift(s, f.ID, t.ID); err != nil {
		return nil, err
	}
	idx := -1
	var ids []string
	for i, st := range t.Steps {
		ids = append(ids, st.ID)
		if strings.EqualFold(st.ID, step) {
			idx, step = i, st.ID
		}
	}
	if idx < 0 {
		return nil, core.M("AR-E0811", "{task}", t.ID, "{step}", step, "{steps}", strings.Join(ids, ", "))
	}
	res := &StepResult{Task: t.ID, Step: step}
	next := func(doneNow []string) string {
		for _, id := range ids {
			if !contains(doneNow, id) {
				return id
			}
		}
		return ""
	}
	if contains(ts.Steps, step) {
		res.Already, res.NextStep = true, next(ts.Steps)
		return res, nil
	}
	var missing []string
	for _, id := range ids[:idx] {
		if !contains(ts.Steps, id) {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 && strings.TrimSpace(skipReason) == "" {
		return nil, core.M("AR-E0810", "{step}", step, "{missing}", strings.Join(missing, ", "), "{first}", missing[0])
	}
	if len(missing) > 0 {
		res.Skipped = missing
	}
	err = e.Mutate("step done", func(tx *Tx) error {
		subj := map[string]string{"task": t.ID, "feature": f.ID}
		data := map[string]any{"step": step}
		if len(missing) > 0 {
			data["skipped"], data["skip_reason"] = missing, skipReason
		}
		if err := tx.Emit(eventlog.Event{Type: "task.step.completed", Subject: subj, Data: data}); err != nil {
			return err
		}
		ck, err := e.checkpoint(tx, ses.ID, t.ID, "step", note)
		if err != nil {
			return err
		}
		res.Checkpoint = ck
		if err := e.renewLeases(tx, ses.ID); err != nil {
			return err
		}
		res.NextStep = next(e.State.Tasks[t.ID].Steps)
		tx.Commit("task " + t.ID + " step " + step + " done")
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// renewLeases extends every lease the session holds.
func (e *Engine) renewLeases(tx *Tx, session string) error {
	if session == "" {
		return nil
	}
	expires := e.leaseExpiry()
	for _, id := range sortedTaskIDs(e.State.Tasks) {
		ts := e.State.Tasks[id]
		if ts.Lease != nil && ts.Lease.Session == session {
			if err := tx.Emit(eventlog.Event{Type: "lease.renewed", Subject: map[string]string{"task": id}, Data: map[string]any{"session": session, "expires": expires}}); err != nil {
				return err
			}
		}
	}
	return nil
}

func sortedTaskIDs(m map[string]*state.Task) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// leasedTask returns the task the session holds a lease on, when exactly one.
func (e *Engine) leasedTask(session string) string {
	found := ""
	for _, id := range sortedTaskIDs(e.State.Tasks) {
		if l := e.State.Tasks[id].Lease; l != nil && l.Session == session {
			if found != "" {
				return ""
			}
			found = id
		}
	}
	return found
}

// ---- checkpoints ----

// DirtyFile is a changed file at a checkpoint.
type DirtyFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Hash   string `json:"hash,omitempty"`
}

// Checkpoint is a resume point.
type Checkpoint struct {
	ID        string      `json:"id"`
	Session   string      `json:"session"`
	Task      string      `json:"task,omitempty"`
	Trigger   string      `json:"trigger"` // step, session-end, request, interval
	Branch    string      `json:"branch"`
	Head      string      `json:"head"`
	WIPRef    string      `json:"wip_ref,omitempty"`
	WIPCommit string      `json:"wip_commit,omitempty"`
	Dirty     []DirtyFile `json:"dirty"`
	Cursor    string      `json:"cursor,omitempty"`
	NextStep  string      `json:"next_step,omitempty"`
	LastRun   string      `json:"last_run,omitempty"`
	Note      string      `json:"note,omitempty"`
	Created   string      `json:"created"`
}

// checkpoint records a resume point with a work-in-progress snapshot inside a change.
func (e *Engine) checkpoint(tx *Tx, session, taskID, trigger, note string) (*Checkpoint, error) {
	id, err := e.V.Allocate(core.KindCKP)
	if err != nil {
		return nil, err
	}
	ck := &Checkpoint{ID: id, Session: session, Task: taskID, Trigger: trigger, Note: note, Created: e.Stamp(), Dirty: []DirtyFile{}}
	ck.Branch, _ = e.Work.Branch()
	if ck.Head, err = e.Work.Head(); err != nil {
		return nil, err
	}
	st, err := e.Dirty()
	if err != nil {
		return nil, err
	}
	for _, x := range st {
		d := DirtyFile{Path: x.Path, Status: strings.TrimSpace(x.XY)}
		if p := filepath.Join(e.Work.Dir, filepath.FromSlash(x.Path)); platform.Exists(p) && !platform.IsDir(p) {
			d.Hash, _ = e.Work.HashObject(x.Path)
		}
		ck.Dirty = append(ck.Dirty, d)
	}
	if taskID != "" {
		if ts := e.State.Tasks[taskID]; ts != nil {
			ck.Cursor, ck.LastRun = ts.Cursor, ts.LastRun
		}
		if s, err := e.LoadItems(); err == nil {
			if t := s.Tasks[taskID]; t != nil {
				var done []string
				if ts := e.State.Tasks[taskID]; ts != nil {
					done = ts.Steps
				}
				for _, stp := range t.Steps {
					if !contains(done, stp.ID) {
						ck.NextStep = stp.ID
						break
					}
				}
			}
		}
	}
	owner := session
	if owner == "" {
		owner = "human"
	}
	if ck.Head != "" {
		if err := platform.MkdirAll(e.V.Path("tmp")); err != nil {
			return nil, err
		}
		n := strings.TrimLeft(strings.TrimPrefix(id, "AR-CKP-"), "0")
		ck.WIPRef = brand.RefPrefix + "wip/" + owner + "/" + n
		msg := "agentready checkpoint " + id + "\n\nsession: " + owner + "\ntask: " + taskID + "\ntrigger: " + trigger + "\n"
		index := e.V.Path("tmp", "wip-index-"+strconv.Itoa(platform.PID()))
		if ck.WIPCommit, err = e.Work.WIPSnapshot(index, ck.WIPRef, msg, []string{brand.VaultDir}); err != nil {
			return nil, err
		}
	}
	if err := e.V.WriteJSON("state/checkpoints/"+id+".json", ck); err != nil {
		return nil, err
	}
	tx.refreshActive = true // memory/ACTIVE.md is regenerated at every checkpoint
	dirty := make([]string, 0, len(ck.Dirty))
	for _, d := range ck.Dirty {
		dirty = append(dirty, d.Path)
	}
	subj := map[string]string{"checkpoint": id}
	if taskID != "" {
		subj["task"] = taskID
	}
	err = tx.Emit(eventlog.Event{Type: "checkpoint.created", Subject: subj,
		Data: map[string]any{"trigger": trigger, "branch": ck.Branch, "head": ck.Head, "wip_ref": ck.WIPRef, "dirty": dirty,
			"cursor": ck.Cursor, "last_run": ck.LastRun, "note": note}})
	return ck, err
}

// Checkpoint records a resume point on request.
func (e *Engine) Checkpoint(taskID, note string) (*Checkpoint, error) {
	session := e.SessionID()
	if session != "" {
		if _, err := e.RequireSession("checkpoint"); err != nil {
			return nil, err
		}
	}
	var ck *Checkpoint
	err := e.MutateDuringStop("checkpoint", func(tx *Tx) error {
		task := taskID
		if task == "" {
			task = e.leasedTask(session)
		} else if s, err := e.LoadItems(); err == nil {
			if t := s.Tasks[s.Resolve(task)]; t != nil {
				task = t.ID
			} else {
				return notFound(taskID, "task", "run 'agentready next'")
			}
		}
		var err error
		if ck, err = e.checkpoint(tx, session, task, "request", note); err != nil {
			return err
		}
		if err := e.renewLeases(tx, session); err != nil {
			return err
		}
		tx.Commit("checkpoint " + ck.ID)
		return nil
	})
	return ck, err
}

// EndSessionWork checkpoints and releases every task the ending session holds (called inside session end).
func (e *Engine) EndSessionWork(tx *Tx, session string) ([]string, error) {
	var released []string
	for _, id := range sortedTaskIDs(e.State.Tasks) {
		ts := e.State.Tasks[id]
		if ts.Lease == nil || ts.Lease.Session != session {
			continue
		}
		if _, err := e.checkpoint(tx, session, id, "session-end", ""); err != nil {
			return nil, err
		}
		if err := tx.Emit(eventlog.Event{Type: "lease.released", Subject: map[string]string{"task": id, "feature": ts.Feature},
			Data: map[string]any{"session": session, "reason": "session ended"}}); err != nil {
			return nil, err
		}
		released = append(released, id)
	}
	return released, nil
}

// ---- run ----

// OutputCap is the most output `run` keeps per stream (head and tail).
const OutputCap = 64 * 1024

// RunRecord is a command recorded by run.
type RunRecord struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"` // command
	Task       string   `json:"task,omitempty"`
	Session    string   `json:"session,omitempty"`
	Argv       []string `json:"argv"`
	Dir        string   `json:"dir"`
	ExitCode   int      `json:"exit_code"`
	TimedOut   bool     `json:"timed_out"`
	DurationMS int64    `json:"duration_ms"`
	Started    string   `json:"started"`
	Branch     string   `json:"branch"`
	Head       string   `json:"head"`
	Dirty      bool     `json:"dirty"`
	Bytes      int64    `json:"output_bytes"`
	Truncated  bool     `json:"truncated"`
	Output     string   `json:"output_file"`
	Warnings   []string `json:"warnings,omitempty"`
}

// RunCommand runs a command, passes its output through and records it with capped output.
func (e *Engine) RunCommand(taskID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (*RunRecord, error) {
	if len(argv) == 0 {
		return nil, core.M("AR-E0815")
	}
	session := e.SessionID()
	if session != "" {
		if _, err := e.RequireSession("run"); err != nil {
			return nil, err
		}
	}
	if taskID != "" {
		s, err := e.LoadItems()
		if err != nil {
			return nil, err
		}
		t := s.Tasks[s.Resolve(taskID)]
		if t == nil {
			return nil, notFound(taskID, "task", "run 'agentready next'")
		}
		taskID = t.ID
	} else {
		taskID = e.leasedTask(session)
	}
	return e.runCommandAt(taskID, argv, e.Env.Cwd, stdin, stdout, stderr)
}

// runCommandAt runs argv in dir without a shell and records it as a run of taskID.
func (e *Engine) runCommandAt(taskID string, argv []string, dir string, stdin io.Reader, stdout, stderr io.Writer) (*RunRecord, error) {
	session := e.SessionID()
	// The record and the log land in the vault's history: a secret on the command line or in the output is redacted
	// there, as in gate logs and events. The command itself runs with its real arguments.
	stored := make([]string, len(argv))
	for i, a := range argv {
		stored[i] = secrets.Redact(a)
	}
	rec := &RunRecord{Kind: "command", Task: taskID, Session: session, Argv: stored, Dir: dir, Started: e.Stamp()}
	g := e.GitInfo()
	rec.Branch, rec.Head, rec.Dirty = g.Branch, g.Head, g.Dirty
	res, err := platform.Run(platform.Cmd{Args: argv, Dir: dir, Stdin: stdin, Stdout: stdout, Stderr: stderr, Cap: OutputCap})
	if errors.Is(err, platform.ErrNotFound) {
		return nil, core.M("AR-E0816", "{program}", argv[0])
	}
	if err != nil {
		return nil, core.Internal(err)
	}
	rec.ExitCode, rec.TimedOut, rec.DurationMS = res.ExitCode, res.TimedOut, res.Duration.Milliseconds()
	rec.Bytes, rec.Truncated = res.OutputBytes, res.Truncated
	err = e.MutateDuringStop("run", func(tx *Tx) error {
		id, err := e.V.Allocate(core.KindRUN)
		if err != nil {
			return err
		}
		rec.ID = id
		dir := "state/runs/" + id
		rec.Output = dir + "/output.log"
		out := append(append([]byte{}, res.Stdout...), res.Stderr...)
		if err := e.V.Write(rec.Output, []byte(secrets.Redact(string(out)))); err != nil {
			return err
		}
		if err := e.V.WriteJSON(dir+"/run.json", rec); err != nil {
			return err
		}
		subj := map[string]string{"run": id}
		if taskID != "" {
			subj["task"] = taskID
		}
		if err := tx.Emit(eventlog.Event{Type: "cmd.recorded", Subject: subj,
			Data: map[string]any{"argv": stored, "exit_code": rec.ExitCode, "duration_ms": rec.DurationMS, "timed_out": rec.TimedOut, "truncated": rec.Truncated}}); err != nil {
			return err
		}
		if err := e.renewLeases(tx, session); err != nil {
			return err
		}
		tx.Commit("run " + id + ": " + firstLine(strings.Join(stored, " ")))
		return nil
	})
	if err != nil {
		return nil, err
	}
	rec.Warnings = e.CommandBudget(taskID)
	return rec, nil
}
