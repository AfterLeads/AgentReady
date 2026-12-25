package engine

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/hooks"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/plan"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/state"
	"github.com/afterleads/agentready/internal/vault"
)

// Results of a consistency check.
const (
	CheckOK        = "ok"        // consistent
	CheckInfo      = "info"      // worth knowing, not a mismatch
	CheckRepaired  = "repaired"  // resume repaired it (mechanical and safe)
	CheckFail      = "fail"      // a mismatch, with a repair hint
	CheckViolation = "violation" // an integrity violation: work stops until a human decides
)

// ConsistencyCheck is one row of the consistency check.
type ConsistencyCheck struct {
	ID     string   `json:"id"` // C1 … C13
	Name   string   `json:"name"`
	Result string   `json:"result"`
	Detail string   `json:"detail"`
	Do     string   `json:"do,omitempty"`
	Items  []string `json:"items,omitempty"`
}

// RecoveryFile is an uncommitted file compared with the last checkpoint.
type RecoveryFile struct {
	Path  string `json:"path"`
	State string `json:"state"` // new since the checkpoint, changed since the checkpoint, as at the checkpoint
}

// TaskRecovery is the recovery report of one task in progress.
type TaskRecovery struct {
	Task       string         `json:"task"`
	Feature    string         `json:"feature"`
	Branch     string         `json:"branch"`
	Class      string         `json:"class"` // clean, dirty, diverged, orphaned, corrupt
	Why        string         `json:"why"`
	Cursor     string         `json:"cursor"`    // the step to continue with
	LastDone   string         `json:"last_done"` // the last completed step
	Checkpoint string         `json:"checkpoint,omitempty"`
	Files      []RecoveryFile `json:"files"`
	Commits    []string       `json:"commits"` // since the last checkpoint, oldest first
	Verified   []string       `json:"verified"`
	Failed     []string       `json:"failed"`
	Commands   []string       `json:"commands"`
	Note       string         `json:"note,omitempty"`
	Recommend  string         `json:"recommend"`
}

// ResumeReport is what resume and resume --check report.
type ResumeReport struct {
	Consistent   bool               `json:"consistent"`
	Uncommitted  []string           `json:"uncommitted"`
	Unattributed []string           `json:"unattributed"`
	Checks       []ConsistencyCheck `json:"checks"`
	Repairs      []string           `json:"repairs"`
	TakenOver    []string           `json:"taken_over"`  // tasks whose expired lease the session in use took over
	Escalations  []string           `json:"escalations"` // open integrity escalations after the check
	Closed       []string           `json:"closed"`      // integrity escalations the check closed
	Checkpoint   string             `json:"checkpoint,omitempty"`
	Tasks        []TaskRecovery     `json:"tasks"`
	Planning     []StageView        `json:"planning"` // plans whose planning stopped between stages
	Recommend    string             `json:"recommend"`
}

// violation is an integrity violation found by C9 or C13.
type violation struct {
	Key    string // C13:<branch> or C9:<task>:<commit>
	Check  string
	Branch string
	Task   string
	Feat   string
	Commit string
	Cause  string
	Open   *core.Error // the remote that could settle it gave no answer: not a violation yet, and not cleared either
}

// Resume runs the consistency check and, unless checkOnly, repairs what is mechanical and safe, takes a checkpoint
// before anything else and reports every task in progress. It never discards work: it issues no
// reset, checkout of paths, restore or clean.
func (e *Engine) Resume(checkOnly bool) (*ResumeReport, error) {
	if !checkOnly {
		if err := e.Stopped(); err != nil {
			return nil, err // only the check runs while work is stopped
		}
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	rep := &ResumeReport{Uncommitted: []string{}, Unattributed: []string{}, Checks: []ConsistencyCheck{}, Repairs: []string{}, TakenOver: []string{},
		Escalations: []string{}, Closed: []string{}, Tasks: []TaskRecovery{}}
	add := func(c ConsistencyCheck) { rep.Checks = append(rep.Checks, c) }
	repair := !checkOnly

	// C1: stale locks. The vault lock is taken over by the change below; the merge lock is removed here.
	staleLocks := map[string]vault.LockInfo{}
	for _, name := range []string{"lock", "merge.lock"} {
		h, held := e.V.ReadLock(name)
		if !held {
			continue
		}
		if h.Host == platform.Hostname() && h.PID != platform.PID() && !platform.ProcessAlive(h.PID) {
			staleLocks[name] = h
		}
	}
	switch {
	case len(staleLocks) == 0:
		add(ConsistencyCheck{ID: "C1", Name: "locks", Result: CheckOK, Detail: "no lock is left by a process that no longer runs"})
	case repair:
		add(ConsistencyCheck{ID: "C1", Name: "locks", Result: CheckRepaired, Detail: "taken over: " + strings.Join(sortedKeys(staleLocks), ", ")})
	default:
		add(ConsistencyCheck{ID: "C1", Name: "locks", Result: CheckFail, Detail: "left by a process that no longer runs: " + strings.Join(sortedKeys(staleLocks), ", "),
			Do: "agentready resume (takes them over)"})
	}

	// C2: the worklog chain; a torn last line is repaired by the change below.
	chainOK, tornTail := true, false
	v, verr := e.Log.Verify()
	switch {
	case verr != nil:
		chainOK = false
		add(ConsistencyCheck{ID: "C2", Name: "worklog", Result: CheckFail, Detail: verr.Error(), Do: "a human restores the worklog from the vault history (git -C .agentready log)"})
	case len(v.Problems) == 1 && strings.Contains(v.Problems[0].Reason, "incomplete"):
		tornTail = true
		if repair {
			add(ConsistencyCheck{ID: "C2", Name: "worklog", Result: CheckRepaired, Detail: "an interrupted last line was removed"})
		} else {
			add(ConsistencyCheck{ID: "C2", Name: "worklog", Result: CheckFail, Detail: v.Problems[0].Reason, Do: "agentready resume (removes the interrupted line)"})
		}
	case len(v.Problems) > 0:
		chainOK = false
		add(ConsistencyCheck{ID: "C2", Name: "worklog", Result: CheckFail, Detail: fmt.Sprintf("%d integrity problems, first at event %d: %s", len(v.Problems), v.Problems[0].Seq, v.Problems[0].Reason),
			Do: "a human restores the worklog from the vault history (git -C .agentready log)"})
	default:
		add(ConsistencyCheck{ID: "C2", Name: "worklog", Result: CheckOK, Detail: fmt.Sprintf("%d events, chain intact", v.Events)})
	}

	// C3: the snapshot on disk against the worklog. A worklog that fails its check is not rebuilt from: the rebuild
	// would take in whatever was changed in it, so the snapshot stays as it is until a human restores the worklog.
	disk := state.New()
	snapshotStale := false
	snapshotDetail, snapshotEdited := "", false
	if !chainOK {
		add(ConsistencyCheck{ID: "C3", Name: "snapshot", Result: CheckFail, Detail: "not compared with a rebuild: the worklog fails its integrity check (C2), so a rebuild from it is not trusted",
			Do: "a human restores the worklog from the vault history (git -C .agentready log); the snapshot is kept until then"})
	} else if ok, _ := e.V.ReadJSON("state/state.json", disk); ok {
		switch {
		case disk.LastSeq != e.State.LastSeq || disk.LastHash != e.State.LastHash:
			snapshotStale, snapshotDetail = true, fmt.Sprintf("snapshot at event %d, worklog at %d", disk.LastSeq, e.State.LastSeq)
		case !e.snapshotMatchesLog(disk):
			snapshotStale, snapshotEdited = true, true
			snapshotDetail = fmt.Sprintf("the snapshot at event %d differs from a rebuild from the worklog", disk.LastSeq)
		}
	}
	switch {
	case !chainOK:
	case !snapshotStale:
		add(ConsistencyCheck{ID: "C3", Name: "snapshot", Result: CheckOK, Detail: fmt.Sprintf("agrees with the worklog at event %d", e.State.LastSeq)})
	case repair:
		add(ConsistencyCheck{ID: "C3", Name: "snapshot", Result: CheckRepaired, Detail: "rebuilt from the worklog"})
	default:
		add(ConsistencyCheck{ID: "C3", Name: "snapshot", Result: CheckFail, Detail: snapshotDetail,
			Do: "agentready resume (rebuilds it)"})
	}

	// C4: merge intents without an outcome.
	open, err := e.openMergeIntents()
	if err != nil {
		return nil, err
	}
	var abandon []mergeIntent
	if len(open) == 0 {
		add(ConsistencyCheck{ID: "C4", Name: "unfinished operations", Result: CheckOK, Detail: "every recorded merge has an outcome"})
	}
	for _, m := range open {
		in, _ := e.Work.IsAncestor(m.Head, "refs/heads/"+m.Target)
		switch {
		case in:
			add(ConsistencyCheck{ID: "C4", Name: "unfinished operations", Result: CheckFail,
				Detail: "the merge of " + m.Feature + " reached " + m.Target + " but its outcome was not recorded",
				Do:     "a human checks " + m.Target + " and records the outcome with 'agentready resolve' on the escalation that 'agentready merge " + m.Feature + "' opens"})
		case repair:
			abandon = append(abandon, m)
			add(ConsistencyCheck{ID: "C4", Name: "unfinished operations", Result: CheckRepaired, Detail: "the interrupted merge of " + m.Feature + " was marked abandoned; " + m.Target + " is unchanged"})
		default:
			add(ConsistencyCheck{ID: "C4", Name: "unfinished operations", Result: CheckFail, Detail: "the merge of " + m.Feature + " was interrupted; " + m.Target + " is unchanged",
				Do: "agentready resume (marks it abandoned), then 'agentready merge " + m.Feature + "' again"})
		}
	}

	// C5: a git operation in progress in this worktree.
	if op := e.gitOperation(); op == "" {
		add(ConsistencyCheck{ID: "C5", Name: "git operation", Result: CheckOK, Detail: "no merge, rebase, cherry-pick, revert or bisect in progress"})
	} else {
		do := "a human finishes or aborts the " + op + "; AgentReady does not touch it"
		if op == "merge" && len(open) > 0 {
			do = "git merge --abort (the merge was AgentReady's own), then 'agentready resume'"
		}
		add(ConsistencyCheck{ID: "C5", Name: "git operation", Result: CheckFail, Detail: "a " + op + " is in progress", Do: do})
	}

	// C6, C7: the active tasks against the branch and their leases.
	cur, _ := e.Work.Branch()
	wt := e.WorktreeName()
	var wrongBranch, expired []string
	for _, id := range sortedKeys(e.State.Tasks) {
		t := e.State.Tasks[id]
		if t.Work != "active" {
			continue
		}
		fs := e.State.Features[t.Feature]
		if t.Lease != nil && !plan.LeaseLive(t.Lease, e.Now()) {
			expired = append(expired, id+" (held by "+t.Lease.Session+" in "+t.Lease.Worktree+", expired "+t.Lease.Expires+")")
		}
		if fs != nil && fs.Branch != "" && t.Lease != nil && t.Lease.Worktree == wt && fs.Branch != cur {
			wrongBranch = append(wrongBranch, id+" works on "+fs.Branch+": git switch "+fs.Branch)
		}
	}
	if len(wrongBranch) == 0 {
		add(ConsistencyCheck{ID: "C6", Name: "branch", Result: CheckOK, Detail: "the tasks held in this worktree work on " + orNone(cur)})
	} else {
		add(ConsistencyCheck{ID: "C6", Name: "branch", Result: CheckFail, Detail: "this worktree is on " + orNone(cur) + ", not on the branch of its task", Items: wrongBranch,
			Do: "switch to the task's branch with the command shown"})
	}
	if len(expired) == 0 {
		add(ConsistencyCheck{ID: "C7", Name: "leases", Result: CheckOK, Detail: "every lease of an active task is live"})
	} else {
		add(ConsistencyCheck{ID: "C7", Name: "leases", Result: CheckInfo, Detail: "expired leases: the task can be taken over", Items: expired,
			Do: "agentready task start <task> in the worktree where the work is"})
	}

	// C8, C9: commits of started features against the task links.
	var violations []violation
	unattributed := map[string][]string{} // feature → commits
	for _, fid := range sortedKeys(e.State.Features) {
		fs := e.State.Features[fid]
		if fs.Branch == "" || fs.Status == "integrated" {
			continue
		}
		if ok, _ := e.Work.BranchExists(fs.Branch); !ok {
			continue
		}
		linked := map[string]string{}
		for _, tid := range sortedKeys(e.State.Tasks) {
			t := e.State.Tasks[tid]
			if t.Feature != fid {
				continue
			}
			for _, c := range t.Commits {
				linked[c] = tid
				if on, err := e.Work.IsAncestor(c, "refs/heads/"+fs.Branch); err == nil && !on {
					violations = append(violations, violation{Key: "C9:" + tid + ":" + c, Check: "C9", Task: tid, Feat: fid, Commit: c, Branch: fs.Branch,
						Cause: "the commit " + gitx.ShortOid(c) + " linked to " + tid + " is no longer on " + fs.Branch})
				}
			}
		}
		base := fs.BaseCommit
		if base == "" {
			continue
		}
		commits, err := e.Work.Log(base, "refs/heads/"+fs.Branch, "")
		if err != nil {
			continue
		}
		for _, c := range commits {
			if linked[c.Oid] != "" || len(c.Parents) > 1 { // a merge brings in commits that are already accounted for
				continue
			}
			unattributed[fid] = append(unattributed[fid], gitx.ShortOid(c.Oid)+" "+c.Subject)
		}
	}
	if len(unattributed) == 0 {
		add(ConsistencyCheck{ID: "C8", Name: "task links", Result: CheckOK, Detail: "every commit on a feature branch is linked to a task"})
	} else {
		var list []string
		for _, fid := range sortedKeys(unattributed) {
			for _, c := range unattributed[fid] {
				list = append(list, fid+": "+c)
				rep.Unattributed = append(rep.Unattributed, fid+": "+c)
			}
		}
		add(ConsistencyCheck{ID: "C8", Name: "task links", Result: CheckFail, Detail: fmt.Sprintf("%d commits on feature branches are linked to no task", len(list)), Items: list,
			Do: "agentready task attribute <task> <commit>"})
	}
	c9 := 0
	for _, x := range violations {
		if x.Check == "C9" {
			c9++
		}
	}
	if c9 == 0 {
		add(ConsistencyCheck{ID: "C9", Name: "linked commits", Result: CheckOK, Detail: "every linked commit is still on its branch"})
	}

	// C10: uncommitted files in this worktree.
	dirty, err := e.dirtyFiles()
	if err != nil {
		return nil, err
	}
	rep.Uncommitted = append(rep.Uncommitted, dirty...)
	if len(dirty) == 0 {
		add(ConsistencyCheck{ID: "C10", Name: "working tree", Result: CheckOK, Detail: "clean"})
	} else {
		add(ConsistencyCheck{ID: "C10", Name: "working tree", Result: CheckInfo, Detail: fmt.Sprintf("%d uncommitted files; see the tasks below", len(dirty)), Items: dirty})
	}

	// C11: approved items against the baseline.
	drift := map[string]bool{}
	df := e.DriftFunc(s)
	for _, fid := range sortedKeys(e.State.Features) {
		if fs := e.State.Features[fid]; fs.StartedAt == "" || fs.Status == "integrated" {
			continue
		}
		for _, f := range df(fid, "") {
			drift[f] = true
		}
	}
	if len(drift) == 0 {
		add(ConsistencyCheck{ID: "C11", Name: "baseline", Result: CheckOK, Detail: "the approved items of started features match their baseline"})
	} else {
		add(ConsistencyCheck{ID: "C11", Name: "baseline", Result: CheckFail, Detail: "approved items changed since their baseline (drift)", Items: sortedKeys(drift),
			Do: "restore the approved text, or change it through a plan change request"})
	}

	// C12: stale reviews and approvals, pending human items, the stop sentinel and recorded worktrees.
	var c12 []string
	for _, id := range sortedKeys(e.State.Reviews) {
		r := e.State.Reviews[id]
		if r.Status != "stale" && r.Status != "superseded" && e.isStale(r) {
			c12 = append(c12, id+" no longer covers the head of its subject")
		}
	}
	c12 = append(c12, e.pendingHuman(s)...)
	missingWT := e.missingWorktrees()
	if len(missingWT) == 0 && len(c12) == 0 {
		add(ConsistencyCheck{ID: "C12", Name: "pending items", Result: CheckOK, Detail: "nothing waits on a human and every recorded worktree exists"})
	} else if len(c12) > 0 {
		add(ConsistencyCheck{ID: "C12", Name: "pending items", Result: CheckInfo, Detail: fmt.Sprintf("%d items", len(c12)), Items: c12})
	}
	if len(missingWT) > 0 {
		add(ConsistencyCheck{ID: "C12", Name: "worktrees", Result: CheckFail, Detail: "recorded worktrees that git no longer lists", Items: missingWT,
			Do: "git worktree prune, then 'agentready feature start <feature> --worktree' to make one again"})
	}

	// C13: protected branches.
	c13 := e.protectedViolations(e.protectedBranches())
	violations = append(violations, c13...)
	if len(c13) == 0 {
		add(ConsistencyCheck{ID: "C13", Name: "protected branches", Result: CheckOK, Detail: "every commit on a protected branch is accounted for"})
	}
	for _, x := range violations {
		id := x.Check
		if x.Open != nil {
			add(ConsistencyCheck{ID: id, Name: "protected branches", Result: CheckFail, Detail: x.Cause, Do: x.Open.Do})
			continue
		}
		name := map[string]string{"C9": "linked commits", "C13": "protected branches"}[id]
		add(ConsistencyCheck{ID: id, Name: name, Result: CheckViolation, Detail: x.Cause,
			Do: "a human restores the repository, or accepts the state with 'agentready resolve <escalation> --decision accept'"})
	}

	// Record: violations open escalations, restored ones close; resume also repairs and takes a checkpoint first.
	// --check repairs nothing: every change takes the vault lock and trims a torn worklog line, so while a torn line or a
	// stale lock is there the check records nothing and leaves both to the repairing run.
	session := e.SessionID()
	record := (*Engine).MutateDuringStop
	if checkOnly && (tornTail || len(staleLocks) > 0) {
		record = func(*Engine, string, func(*Tx) error) error { return nil }
	}
	err = record(e, "resume", func(tx *Tx) error {
		if repair && snapshotEdited {
			// The snapshot was changed by hand with its sequence number kept, so catching up kept the edit: the state
			// is rebuilt from the worklog, which is the record.
			s, err := state.Rebuild(e.Log)
			if err != nil {
				return err
			}
			e.State = s
			if err := e.SaveState(); err != nil {
				return err
			}
		}
		takeover := e.expiredHere(session)
		if repair && e.State.Stop == nil {
			// Reconciliation rule 1: a work-in-progress snapshot before anything else is touched.
			task := e.leasedTask(session)
			if task == "" && len(takeover) > 0 {
				task = takeover[0]
			}
			if task != "" || len(dirty) > 0 {
				ck, err := e.checkpoint(tx, session, task, "resume", "before reconciling")
				if err != nil {
					return err
				}
				rep.Checkpoint = ck.ID
			}
		}
		opened, closed, err := e.recordViolations(tx, violations)
		if err != nil {
			return err
		}
		rep.Closed = closed
		_ = opened // the escalations are listed from the state below
		if repair && e.State.Stop == nil {
			// An expired lease on work in this worktree is taken over by the session in use, with an event; a live
			// lease is never touched.
			for _, id := range takeover {
				t := e.State.Tasks[id]
				subj := map[string]string{"task": id, "feature": t.Feature}
				expires := e.leaseExpiry()
				if t.Lease.Session == session {
					if err := tx.Emit(eventlog.Event{Type: "lease.renewed", Subject: subj, Data: map[string]any{"session": session, "expires": expires}}); err != nil {
						return err
					}
					rep.Repairs = append(rep.Repairs, "renewed the expired lease of "+id)
					continue
				}
				from := t.Lease.Session
				if err := tx.Emit(eventlog.Event{Type: "lease.expired", Subject: subj, Data: map[string]any{"session": from, "expired_at": t.Lease.Expires}}); err != nil {
					return err
				}
				if err := tx.Emit(eventlog.Event{Type: "lease.takeover", Subject: subj, Data: map[string]any{"session": session, "from": from, "worktree": e.WorktreeName(), "expires": expires}}); err != nil {
					return err
				}
				rep.TakenOver = append(rep.TakenOver, id)
				rep.Repairs = append(rep.Repairs, "took over the expired lease of "+id+" from "+from)
			}
		}
		if repair {
			for _, m := range abandon {
				if err := tx.Emit(eventlog.Event{Type: "merge.aborted", Subject: map[string]string{"feature": m.Feature},
					Data: map[string]any{"branch": m.Branch, "target": m.Target, "stage": "interrupted", "reason": "the merge was interrupted; resume marked it abandoned"}}); err != nil {
					return err
				}
				rep.Repairs = append(rep.Repairs, "marked the interrupted merge of "+m.Feature+" abandoned")
			}
			for _, name := range sortedKeys(staleLocks) {
				if name == "merge.lock" {
					if err := e.V.RemoveStaleLock(name, staleLocks[name]); err != nil {
						return err
					}
				}
				rep.Repairs = append(rep.Repairs, "took over the "+name+" left by a process that no longer runs")
			}
		}
		if len(tx.Events()) > 0 || rep.Checkpoint != "" {
			tx.Commit("resume: consistency check")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if repair {
		if tornTail {
			rep.Repairs = append(rep.Repairs, "removed an interrupted last line of the worklog")
		}
		if snapshotStale {
			rep.Repairs = append(rep.Repairs, "rebuilt the snapshot from the worklog")
		}
	}
	for _, id := range sortedKeys(e.State.Escalations) {
		if x := e.State.Escalations[id]; x.Status == "open" && x.Kind == "integrity" {
			rep.Escalations = append(rep.Escalations, id+": "+x.Cause)
		}
	}

	rep.Consistent = true
	for _, c := range rep.Checks {
		if c.Result == CheckFail || c.Result == CheckViolation {
			rep.Consistent = false
		}
	}
	if checkOnly {
		rep.Recommend = e.recommendAfterCheck(rep)
		return rep, nil
	}

	// The recovery report.
	corruptTasks := map[string]bool{}
	for _, x := range violations {
		if x.Task != "" {
			corruptTasks[x.Task] = true
		}
	}
	for _, id := range sortedKeys(e.State.Tasks) {
		t := e.State.Tasks[id]
		if t.Work != "active" {
			continue
		}
		rep.Tasks = append(rep.Tasks, e.recoverTask(s, t, dirty, unattributed, corruptTasks[id] || !chainOK))
	}
	rep.Planning = e.PlanningProgress()
	if rep.Planning == nil {
		rep.Planning = []StageView{}
	}
	rep.Recommend = e.recommendAfterCheck(rep)
	if rep.Recommend == "" && len(rep.Tasks) > 0 {
		rep.Recommend = rep.Tasks[0].Recommend
	}
	if rep.Recommend == "" && len(rep.Planning) > 0 {
		p := rep.Planning[0]
		rep.Recommend = "continue planning " + p.Plan + " at stage " + strconv.Itoa(stageNumber(p.Next)) + " (" + p.Next +
			"), then 'agentready plan stage " + p.Next + " --plan " + p.Plan + "'"
	}
	if rep.Recommend == "" {
		rep.Recommend = "agentready next"
	}
	return rep, nil
}

// recommendAfterCheck names the one command that comes before any task work, or "".
func (e *Engine) recommendAfterCheck(rep *ResumeReport) string {
	for _, c := range rep.Checks {
		if c.Result == CheckViolation {
			return "a human decides on " + firstWord(rep.Escalations) + " (see the violation above)"
		}
	}
	for _, c := range rep.Checks {
		if c.Result == CheckFail && c.Do != "" {
			return c.Do
		}
	}
	return ""
}

func firstWord(l []string) string {
	if len(l) == 0 {
		return "the integrity escalation"
	}
	return strings.SplitN(l[0], ":", 2)[0]
}

// recoverTask classifies one task in progress and gathers what resuming it needs.
func (e *Engine) recoverTask(s *items.Set, t *state.Task, dirty []string, unattributed map[string][]string, corrupt bool) TaskRecovery {
	r := TaskRecovery{Task: t.ID, Feature: t.Feature, LastDone: t.Cursor, Files: []RecoveryFile{}, Commits: []string{}, Verified: []string{}, Failed: []string{}, Commands: []string{}}
	fs := e.State.Features[t.Feature]
	if fs != nil {
		r.Branch = fs.Branch
	}
	it := s.Tasks[t.ID]
	var scope []string
	if it != nil {
		for _, st := range it.Steps {
			if !contains(t.Steps, st.ID) {
				r.Cursor = st.ID
				break
			}
		}
		scope = append(append([]string{}, it.Scope.Paths...), e.Cfg.Docs.Globs...)
		if f := s.Features[t.Feature]; f != nil {
			scope = append(scope, f.Scope...)
		}
		scope = append(scope, e.approvedExtensions(t.ID)...)
	}
	ck := e.lastCheckpoint(t.ID)
	if ck != nil {
		r.Checkpoint = ck.ID
		if r.Note == "" {
			r.Note = ck.Note
		}
	}
	// Uncommitted files belong to the task when it is worked on in this worktree.
	cur, _ := e.Work.Branch()
	here := fs != nil && fs.Branch != "" && fs.Branch == cur
	var outside []string
	if here {
		at := map[string]DirtyFile{}
		if ck != nil {
			for _, d := range ck.Dirty {
				at[d.Path] = d
			}
		}
		for _, p := range dirty {
			st := "new since the checkpoint"
			if d, ok := at[p]; ok {
				st = "changed since the checkpoint"
				if h, _ := e.Work.HashObject(p); h != "" && h == d.Hash {
					st = "as at the checkpoint"
				}
			}
			r.Files = append(r.Files, RecoveryFile{Path: p, State: st})
			if len(scope) > 0 && !core.GlobAny(scope, p) {
				outside = append(outside, p)
			}
		}
		from := ""
		if ck != nil {
			from = ck.Head
		} else if fs != nil {
			from = fs.BaseCommit
		}
		if from != "" {
			if cs, err := e.Work.Log(from, "HEAD", ""); err == nil {
				for _, c := range cs {
					r.Commits = append(r.Commits, gitx.ShortOid(c.Oid)+" "+c.Subject)
				}
			}
		}
	}
	// What is verified and what failed last, from the task's own runs.
	if runs := e.verifyRuns(func(v *VerifyRecord) bool { return v.Task == t.ID }); len(runs) > 0 {
		for _, v := range runs {
			if v.Result == "pass" {
				for _, g := range v.Gates {
					r.Verified = append(r.Verified, g.ID+" at "+gitx.ShortOid(v.Head)+" ("+v.ID+")")
				}
				break
			}
		}
		for _, v := range runs {
			if v.Result != "pass" {
				for _, g := range v.Gates {
					if g.Result == "pass" {
						continue
					}
					line := g.ID + " " + g.Result + " at " + gitx.ShortOid(v.Head) + " (" + v.ID + ")"
					if len(g.Failing) > 0 {
						n := len(g.Failing)
						if n > 3 {
							n = 3
						}
						line += ": " + strings.Join(g.Failing[:n], ", ")
					}
					r.Failed = append(r.Failed, line)
				}
				break
			}
		}
	}
	r.Commands = e.lastCommands(t.ID, 3)
	for i := len(e.State.Notes) - 1; i >= 0; i-- {
		if n := e.State.Notes[i]; n.Task == t.ID {
			r.Note = n.Text
			break
		}
	}

	// The classification decides the one recommended command.
	expired := t.Lease == nil || !plan.LeaseLive(t.Lease, e.Now())
	switch {
	case corrupt:
		r.Class, r.Why = "corrupt", "linked history is missing or the worklog is damaged"
		r.Recommend = "stop: a human decides (agentready resume --check names what is wrong)"
	case expired && (t.Lease == nil || t.Lease.Worktree != e.WorktreeName()):
		r.Class = "orphaned"
		r.Why = "its lease expired"
		if t.Lease != nil {
			r.Why += " in the worktree " + t.Lease.Worktree
		}
		r.Recommend = "agentready task start " + t.ID + " (in the worktree where the work is)"
	case len(outside) > 0:
		r.Class, r.Why = "diverged", "changes outside the task scope: "+strings.Join(outside, ", ")
		r.Recommend = "agentready task show " + t.ID + " (keep " + outside[0] + ": a human extends the scope, or it moves to its own task through a change request)"
	case fs != nil && len(unattributed[t.Feature]) > 0:
		c := strings.Fields(unattributed[t.Feature][0])[0]
		r.Class, r.Why = "diverged", "commits on "+fs.Branch+" are linked to no task"
		r.Recommend = "agentready task attribute " + t.ID + " " + c
	case len(r.Files) > 0:
		r.Class, r.Why = "dirty", "uncommitted changes inside the task scope"
		r.Recommend = "agentready verify --task " + t.ID + " (re-run the task gates, then continue at " + orDash(r.Cursor) + ")"
	default:
		r.Class, r.Why = "clean", "the tree is clean"
		if ck != nil {
			r.Why += " at checkpoint " + ck.ID
		}
		if r.Cursor != "" {
			r.Recommend = "agentready task show " + t.ID + " (continue at " + r.Cursor + ")"
		} else {
			r.Recommend = "agentready task done " + t.ID
		}
	}
	return r
}

// lastCheckpoint returns the newest checkpoint of a task, or nil.
func (e *Engine) lastCheckpoint(task string) *Checkpoint {
	ents, err := platform.ListDir(e.V.Path("state", "checkpoints"))
	if err != nil {
		return nil
	}
	var names []string
	for _, ent := range ents {
		if strings.HasSuffix(ent.Name(), ".json") {
			names = append(names, ent.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for _, n := range names {
		var ck Checkpoint
		if ok, err := e.V.ReadJSON("state/checkpoints/"+n, &ck); err == nil && ok && ck.Task == task && ck.Trigger != "resume" {
			return &ck
		}
	}
	return nil
}

// lastCommands returns the newest recorded commands of a task, newest first.
func (e *Engine) lastCommands(task string, n int) []string {
	out := []string{}
	ents, err := platform.ListDir(e.V.Path("state", "runs"))
	if err != nil {
		return out
	}
	var names []string
	for _, ent := range ents {
		if ent.IsDir() && strings.HasPrefix(ent.Name(), "AR-RUN-") {
			names = append(names, ent.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for _, name := range names {
		var r RunRecord
		if ok, err := e.V.ReadJSON("state/runs/"+name+"/run.json", &r); err != nil || !ok || r.Kind != "command" || r.Task != task {
			continue
		}
		out = append(out, fmt.Sprintf("%s (exit %d, %s)", strings.Join(r.Argv, " "), r.ExitCode, r.ID))
		if len(out) == n {
			break
		}
	}
	return out
}

// mergeIntent is a merge.started without merge.completed or merge.aborted.
type mergeIntent struct {
	Feature, Branch, Target, Head string
}

func (e *Engine) openMergeIntents() ([]mergeIntent, error) {
	open := map[string]mergeIntent{}
	err := e.Log.Each(func(ev eventlog.Event) error {
		f := ev.Subject["feature"]
		switch ev.Type {
		case "merge.started":
			open[f] = mergeIntent{Feature: f, Branch: ev.Str("branch"), Target: ev.Str("target"), Head: ev.Str("head")}
		case "merge.completed", "merge.aborted":
			delete(open, f)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]mergeIntent, 0, len(open))
	for _, k := range sortedKeys(open) {
		out = append(out, open[k])
	}
	return out, nil
}

// gitOperation names the git operation in progress in this worktree, or "".
func (e *Engine) gitOperation() string {
	dir, err := e.Work.GitDir()
	if err != nil {
		return ""
	}
	for _, x := range []struct{ file, op string }{{"MERGE_HEAD", "merge"}, {"rebase-merge", "rebase"}, {"rebase-apply", "rebase"},
		{"CHERRY_PICK_HEAD", "cherry-pick"}, {"REVERT_HEAD", "revert"}, {"BISECT_LOG", "bisect"}} {
		if platform.Exists(filepath.Join(dir, x.file)) {
			return x.op
		}
	}
	return ""
}

// missingWorktrees lists the feature worktrees AgentReady recorded that git no longer lists.
func (e *Engine) missingWorktrees() []string {
	var out []string
	listed, err := e.Repo.Run("worktree", "list", "--porcelain")
	if err != nil {
		return nil
	}
	have := map[string]bool{}
	for _, l := range strings.Split(listed, "\n") {
		if p, ok := strings.CutPrefix(l, "worktree "); ok {
			have[filepath.Clean(p)] = true
		}
	}
	for _, id := range sortedKeys(e.State.Features) {
		fs := e.State.Features[id]
		if fs.Worktree == "" || fs.Status == "integrated" {
			continue
		}
		if !have[filepath.Clean(fs.Worktree)] {
			out = append(out, id+": "+fs.Worktree)
		}
	}
	return out
}

// protectedViolations runs C13 over the given protected branches: one first-parent walk from the tip down to the
// protection base, skipping engine merges and what a trusted remote confirms it has on the branch.
func (e *Engine) protectedViolations(branches []string) []violation {
	var out []violation
	for _, b := range branches {
		tip, ok, err := e.Work.RevParse("refs/heads/" + b)
		if err != nil || !ok {
			continue
		}
		c, d := e.unaccounted(b, hooks.PushUpdate{LocalOid: tip, RemoteOid: strings.Repeat("0", len(tip))}, true)
		if c == "" {
			continue
		}
		v := violation{Key: "C13:" + b, Check: "C13", Branch: b, Commit: c,
			Cause: "the commit " + gitx.ShortOid(c) + " reached the protected branch " + b + " while the hooks were not in force"}
		if d != nil && d.Open {
			v.Open, v.Cause = d.Err, "the commit "+gitx.ShortOid(c)+" on the protected branch "+b+" is not confirmed: "+d.Text
		} else if d != nil {
			v.Cause += "; " + d.Text
		}
		out = append(out, v)
	}
	return out
}

// recordViolations opens an integrity escalation for each new violation and closes the open ones whose violation is
// gone (the human restored the repository).
func (e *Engine) recordViolations(tx *Tx, vs []violation) (opened, closed []string, err error) {
	present := map[string]bool{}
	for _, x := range vs {
		present[x.Key] = true
	}
	openByKey := map[string]*state.Escalation{}
	for _, id := range sortedKeys(e.State.Escalations) {
		if x := e.State.Escalations[id]; x.Status == "open" && x.Kind == "integrity" {
			openByKey[x.Key] = x
		}
	}
	for _, key := range sortedKeys(openByKey) {
		if present[key] {
			continue
		}
		x := openByKey[key]
		if err := tx.Emit(eventlog.Event{Type: "escalation.resolved", Subject: map[string]string{"escalation": x.ID},
			Data: map[string]any{"decision": "restored", "note": "the consistency check passes again", "channel": "check"}}); err != nil {
			return nil, nil, err
		}
		closed = append(closed, x.ID)
	}
	for _, x := range vs {
		if openByKey[x.Key] != nil || x.Open != nil {
			continue
		}
		subj := map[string]string{}
		if x.Branch != "" {
			subj["branch"] = x.Branch
		}
		if x.Task != "" {
			subj["task"], subj["feature"] = x.Task, x.Feat
		}
		if err := tx.Emit(eventlog.Event{Type: "integrity.violation", Subject: subj,
			Data: map[string]any{"check": x.Check, "key": x.Key, "commit": x.Commit, "cause": x.Cause}}); err != nil {
			return nil, nil, err
		}
		esc, err := e.V.Allocate(core.KindESC)
		if err != nil {
			return nil, nil, err
		}
		// The escalation concerns every task and feature, so it names no single subject.
		if err := tx.Emit(eventlog.Event{Type: "escalation.opened", Subject: map[string]string{"escalation": esc},
			Data: map[string]any{"cause": x.Cause, "kind": "integrity", "key": x.Key,
				"detail": "nothing starts and nothing merges until a human restores the repository or accepts the state"}}); err != nil {
			return nil, nil, err
		}
		opened = append(opened, esc)
	}
	return opened, closed, nil
}

// integrityEscalation returns the first open integrity escalation, or nil.
func (e *Engine) integrityEscalation() *state.Escalation {
	for _, id := range sortedKeys(e.State.Escalations) {
		if x := e.State.Escalations[id]; x.Status == "open" && x.Kind == "integrity" {
			return x
		}
	}
	return nil
}

// integrityGuard refuses a command while an integrity escalation is open, and runs C13 over the given protected
// branches first: a new violation is recorded and refuses the command too.
func (e *Engine) integrityGuard(cmd string, branches ...string) error {
	if x := e.integrityEscalation(); x != nil {
		return core.M("AR-E0981", "{cmd}", cmd, "{escalation}", x.ID, "{cause}", x.Cause)
	}
	var check []string
	for _, b := range branches {
		if b != "" && e.protected(b) {
			check = append(check, b)
		}
	}
	vs := e.protectedViolations(check)
	if len(vs) == 0 {
		return nil
	}
	i := slices.IndexFunc(vs, func(v violation) bool { return v.Open == nil })
	if i < 0 {
		return vs[0].Open
	}
	vs = vs[i:]
	var opened []string
	err := e.MutateDuringStop(cmd, func(tx *Tx) error {
		var err error
		opened, _, err = e.recordViolations(tx, vs)
		if err != nil {
			return err
		}
		tx.Commit(cmd + ": integrity violation on " + vs[0].Branch)
		return nil
	})
	if err != nil {
		return err
	}
	esc := ""
	if len(opened) > 0 {
		esc = opened[0]
	} else if x := e.integrityEscalation(); x != nil {
		esc = x.ID
	}
	return core.M("AR-E0982", "{cmd}", cmd, "{cause}", vs[0].Cause, "{escalation}", esc)
}

// ScanProtected runs C13 over every protected branch inside a change (session start) and opens an escalation for a
// new violation; it returns the open integrity escalations.
func (e *Engine) ScanProtected(tx *Tx) ([]string, error) {
	if _, _, err := e.recordViolations(tx, e.protectedViolations(e.protectedBranches())); err != nil {
		return nil, err
	}
	var out []string
	for _, id := range sortedKeys(e.State.Escalations) {
		if x := e.State.Escalations[id]; x.Status == "open" && x.Kind == "integrity" {
			out = append(out, id)
		}
	}
	return out, nil
}

// acceptIntegrity applies the human's accept to an integrity escalation: for C13 the protection base of the branch
// moves to its tip; for C9 the lost link is dropped and its task loses the implementation facet.
func (e *Engine) acceptIntegrity(tx *Tx, x *state.Escalation) error {
	parts := strings.Split(x.Key, ":")
	switch {
	case len(parts) == 2 && parts[0] == "C13":
		tip, ok, err := e.Work.RevParse("refs/heads/" + parts[1])
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		return tx.Emit(eventlog.Event{Type: "protection.started", Subject: map[string]string{"branch": parts[1]},
			Data: map[string]any{"base": tip, "escalation": x.ID}})
	case len(parts) == 3 && parts[0] == "C9":
		subj := map[string]string{"task": parts[1]}
		if t := e.State.Tasks[parts[1]]; t != nil {
			subj["feature"] = t.Feature
		}
		return tx.Emit(eventlog.Event{Type: "commit.unlinked", Subject: subj, Data: map[string]any{"commit": parts[2], "escalation": x.ID}})
	}
	return nil
}

// expiredHere lists the active tasks whose lease expired in this worktree, when a live session is in use to take
// them over. A lease that is still live, or that was taken in another worktree, is left alone.
func (e *Engine) expiredHere(session string) []string {
	ses := e.State.Sessions[session]
	if session == "" || ses == nil || ses.Ended != "" {
		return nil
	}
	var out []string
	wt := e.WorktreeName()
	for _, id := range sortedTaskIDs(e.State.Tasks) {
		t := e.State.Tasks[id]
		if t.Work == "active" && t.Lease != nil && t.Lease.Worktree == wt && !plan.LeaseLive(t.Lease, e.Now()) {
			out = append(out, id)
		}
	}
	return out
}
