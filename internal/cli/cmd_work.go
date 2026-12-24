package cli

import (
	"flag"
	"fmt"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/speccheck"
)

func init() {
	Register(
		&Command{Path: "plan propose", Args: "[plan]", Summary: "Run the plan checks and record a proposed revision",
			Help: "Runs lint, plan check, trace, spec check and spec score (refused below planning.min_completeness), then records the next revision of the plan: a manifest of the hashes of every item the " +
				"plan rests on, with the reason and the difference from the previous revision. The revision is tagged in the vault " +
				"repository, so its content can be shown later. Proposing again withdraws the earlier proposal. Once the plan has an approved " +
				"baseline it changes only through a change request: the command is refused and names 'pcr open'.",
			Examples: []string{"agentready plan propose --reason \"first complete plan\"", "agentready plan propose AR-PLAN-0001 --reason \"split the sign-in feature\" --json"},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "reason", "", "why this revision (required)") },
			Run:   runPlanPropose},
		&Command{Path: "plan status", Args: "[plan]", Summary: "Show a plan's lifecycle status, revisions and drift",
			Help: "The lifecycle status (draft, proposed, approved, active, paused, completed), the approved baseline, the revision awaiting " +
				"a decision, every revision with its reason, and the files that changed since the baseline was approved (drift). " +
				"Exit 1 when there is drift and no newer revision is proposed.",
			Examples: []string{"agentready plan status", "agentready plan status AR-PLAN-0001 --json"},
			Who:      WhoAny, Run: runPlanStatus},
		&Command{Path: "plan diff", Args: "[plan]", Summary: "Compare plan revisions, or a revision with the current files",
			Help: "Lists the item files added, removed and changed between two revisions. Without --to it compares with the current files; " +
				"without --from it starts at the approved baseline (or the latest revision). --patch adds the line changes.",
			Examples: []string{"agentready plan diff", "agentready plan diff AR-PLAN-0001 --from 1 --to 2 --patch"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.IntFlag(fs, "from", 0, "revision to compare from")
				c.IntFlag(fs, "to", 0, "revision to compare to (default: the current files)")
				c.BoolFlag(fs, "patch", "include the line changes")
			},
			Run: runPlanDiff},
		&Command{Path: "feature start", Args: "<feature>", Summary: "Create the feature branch from the tip of its base",
			Help: "Checks that the plan is approved, that nothing the feature rests on drifted and that its dependencies are merged; " +
				"requires a clean tree; fetches the base from the remote and fast-forwards it; then creates the declared branch from " +
				"the base tip and switches to it (or creates a worktree with --worktree). The branch name must match git.branch_pattern.",
			Examples: []string{"agentready feature start AR-FEAT-0001", "agentready feature start AR-FEAT-0002 --worktree"},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.BoolFlag(fs, "worktree", "create the branch in a new worktree") },
			Run:   runFeatureStart},
		&Command{Path: "task ready", Args: "<task>", Summary: "Evaluate a task's Definition of Ready",
			Help: "Lists every unmet condition R1 to R9 for the session in use, and the branch the task works on. Exit 1 when a " +
				"condition is unmet.",
			Examples: []string{"agentready task ready AR-TASK-0001", "agentready task ready AR-TASK-0001 --json"},
			Who:      WhoAny, Run: runTaskReady},
		&Command{Path: "task start", Args: "<task>", Summary: "Start a task: Definition of Ready, lease, reading list",
			Help: "Refuses with every unmet condition listed separately. When all are met it acquires the task's lease for the session " +
				"(renewed by the session's activity, limits.lease_minutes) and prints the steps, the scope and what to read first. " +
				"A lease held by another live session is a conflict (exit 7); an expired lease is taken over.",
			Examples: []string{"agentready task start AR-TASK-0001", "agentready task start AR-TASK-0001 --json"},
			Who:      WhoImplementer, Mutates: true, Run: runTaskStart},
		&Command{Path: "task show", Args: "<task>", Summary: "Show a task's facets, steps, lease and history",
			Help: "The four facets (implementation, review, approval, merge), the summary status, the steps with the resume point, the " +
				"lease and every recorded event of the task.",
			Examples: []string{"agentready task show AR-TASK-0001", "agentready task show AR-TASK-0001 --json"},
			Who:      WhoAny, Run: runTaskShow},
		&Command{Path: "step done", Args: "<task> <step>", Summary: "Complete a step of a task and record a checkpoint",
			Help: "Steps complete in order; a step after unfinished ones needs --skip-reason, which is recorded. The session must hold the " +
				"task's lease. A checkpoint with a work-in-progress snapshot is recorded.",
			Examples: []string{"agentready step done AR-TASK-0001 S1", "agentready step done AR-TASK-0001 S3 --skip-reason \"S2 moved to AR-TASK-0004\""},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "skip-reason", "", "complete out of order and record why")
				c.StrFlag(fs, "note", "", "a note for the checkpoint")
			},
			Run: runStepDone},
		&Command{Path: "checkpoint", Summary: "Record a resume point with a work-in-progress snapshot",
			Help: "Records branch, head, the changed files with their hashes, the task's resume cursor, the last run and the note. The " +
				"snapshot is a commit under refs/agentready/wip/ made with a temporary index: your index, files and branch are untouched.",
			Examples: []string{"agentready checkpoint", "agentready checkpoint --note \"parser half done, see TODO in lexer.go\""},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "note", "", "what the next session should know")
				c.StrFlag(fs, "task", "", "task (default: the one this session holds)")
			},
			Run: runCheckpoint},
		&Command{Path: "checkpoint list", Summary: "List the recorded checkpoints, newest first",
			Help: "Each checkpoint with its task, branch, commit, changed files, trigger and note. 'checkpoint restore' puts a " +
				"checkpoint's files back.",
			Examples: []string{"agentready checkpoint list", "agentready checkpoint list --task AR-TASK-0001 --json"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "task", "", "only this task's checkpoints")
				c.IntFlag(fs, "limit", 20, "at most this many")
			},
			Run: runCheckpointList},
		&Command{Path: "checkpoint restore", Args: "<checkpoint>", Summary: "Put a checkpoint's files back in the working tree",
			Help: "Writes the files as the checkpoint's snapshot holds them and removes files it does not have, on top of the same " +
				"commit: the worktree must be at the commit the checkpoint was taken at. A checkpoint of the files it replaces is " +
				"taken first, so 'agentready undo' puts them back. The index, the branch and ignored files are untouched.",
			Examples: []string{"agentready checkpoint restore AR-CKP-0012", "agentready checkpoint restore 12 --json"},
			Who:      WhoImplementer, Mutates: true,
			Run: runCheckpointRestore},
		&Command{Path: "run", Args: "-- <command…>", Summary: "Run a command and record it",
			Help: "Runs the command given after -- without a shell, passes its output through, and records the command, exit code, " +
				"duration and output (first and last 32 KiB of each stream) as a run. The exit code is the command's own.",
			Examples: []string{"agentready run -- go test ./...", "agentready run --task AR-TASK-0001 -- npm test"},
			Who:      WhoBoth, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "task", "", "task (default: the one this session holds)")
			},
			Run: runRun},
	)
}

// conditions prints the unmet conditions a refusal carries, one per line.
func conditions(c *Ctx, err error) error {
	if ce := core.As(err); ce != nil {
		if list, ok := ce.Details["conditions"].([]string); ok {
			for _, x := range list {
				c.Printf("  - %s\n", x)
			}
		}
		if list, ok := ce.Details["files"].([]string); ok {
			for _, x := range list {
				c.Printf("  - %s\n", x)
			}
		}
	}
	return err
}

func runPlanPropose(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	planID := ""
	if len(c.Args) > 0 {
		planID = c.Args[0]
	}
	res, err := e.Propose(planID, c.String("reason"))
	if err != nil {
		if res != nil && len(res.Diags) > 0 {
			printDiags(c, res.Diags)
			return res, err
		}
		return nil, err
	}
	m := res.Manifest
	if res.Withdrew > 0 {
		c.Printf("Revision %d withdrawn\n", res.Withdrew)
	}
	c.Printf("%s revision %d proposed (%s, %s)\n", m.Plan, m.Revision, core.Count(len(m.Items), "item"), m.Hash[:19])
	if res.Score != nil {
		c.Printf("  completeness %s (minimum %d)\n", speccheck.FormatScore(res.Score.Score), res.Score.Min)
	}
	if m.Diff != nil {
		c.Printf("  since revision %d: %d added, %d removed, %d changed\n", m.Previous, len(m.Diff.Added), len(m.Diff.Removed), len(m.Diff.Changed))
	}
	c.Printf("Next: a review of the plan, then a human approval of revision %d\n", m.Revision)
	return res, nil
}

func planArg(c *Ctx) string {
	if len(c.Args) > 0 {
		return c.Args[0]
	}
	return ""
}

func runPlanStatus(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	st, err := e.PlanStatus(planArg(c))
	if err != nil {
		return nil, err
	}
	c.Printf("%s %s: %s", st.Plan, st.Title, st.Status)
	if st.Baseline > 0 {
		c.Printf(", baseline revision %d", st.Baseline)
	}
	if st.Proposed > 0 {
		c.Printf(", revision %d proposed", st.Proposed)
	}
	c.Println()
	for _, r := range st.Revisions {
		c.Printf("  r%d %-10s %s  %s (%d changed)\n", r.Revision, r.Status, r.Created, r.Reason, r.Changed)
	}
	if len(st.Drift) > 0 {
		c.Printf("Drift (%s changed since the baseline):\n", core.Count(len(st.Drift), "file"))
		for _, f := range st.Drift {
			c.Printf("  - %s\n", f)
		}
	}
	c.Printf("Next: %s\n", st.Next)
	if len(st.Drift) > 0 && st.Proposed == 0 {
		return st, core.M("AR-E0803", "{n}", strconv.Itoa(len(st.Drift)), "{rev}", strconv.Itoa(st.Baseline), "{plan}", st.Plan, "{files}", strings.Join(st.Drift, ", ")).With("files", st.Drift)
	}
	return st, nil
}

func runPlanDiff(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	d, err := e.DiffPlan(planArg(c), c.Int("from"), c.Int("to"), c.Bool("patch"))
	if err != nil {
		return nil, err
	}
	to := "the current files"
	if d.To > 0 {
		to = "revision " + strconv.Itoa(d.To)
	}
	c.Printf("%s: revision %d → %s\n", d.Plan, d.From, to)
	if d.Diff.Empty() {
		c.Println("  no differences")
	}
	for _, f := range d.Diff.Added {
		c.Printf("  added    %s\n", f)
	}
	for _, f := range d.Diff.Removed {
		c.Printf("  removed  %s\n", f)
	}
	for _, f := range d.Diff.Changed {
		c.Printf("  changed  %s\n", f)
	}
	if d.Patch != "" {
		c.Println()
		c.Println(d.Patch)
	}
	return d, nil
}

// RevisionShow is plan show --rev.
type RevisionShow struct {
	Revision any    `json:"revision"`
	File     string `json:"file"`
	Content  string `json:"content"`
}

func runPlanShowRevision(c *Ctx, e *engine.Engine, id string) (any, error) {
	m, file, b, err := e.RevisionContent(id, c.Int("rev"), c.String("file"))
	if err != nil {
		return nil, err
	}
	c.Printf("%s revision %d (%s, %s): %s\n", m.Plan, m.Revision, m.Status, m.Created, m.Reason)
	c.Printf("--- %s at revision %d\n", file, m.Revision)
	c.Printf("%s", b)
	return RevisionShow{Revision: m, File: file, Content: string(b)}, nil
}

func runFeatureStart(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<feature>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, err := e.FeatureStart(id, c.Bool("worktree"))
	if err != nil {
		return nil, conditions(c, err)
	}
	switch {
	case res.Already:
		c.Printf("%s is already started on %s (base %s at %s)\n", res.Feature, res.Branch, res.Base, short(res.BaseCommit))
	case res.Worktree != "":
		c.Printf("%s started: branch %s from %s at %s in %s\n", res.Feature, res.Branch, res.Base, short(res.BaseCommit), res.Worktree)
	default:
		c.Printf("%s started: switched to %s, created from %s at %s\n", res.Feature, res.Branch, res.Base, short(res.BaseCommit))
	}
	if res.IntegrationCreated {
		c.Printf("  created the integration branch %s for the phase; its features merge into it after review\n", res.Integration)
	}
	if res.Fetched {
		c.Printf("  base fetched; fast-forwarded: %v\n", res.Updated)
	}
	if res.Worktree != "" {
		c.Printf("Next: cd %s, start a session there ('agentready session start …'), then 'agentready next'\n", res.Worktree)
		return res, nil
	}
	c.Println("Next: agentready next")
	return res, nil
}

func short(oid string) string {
	if len(oid) > 12 {
		return oid[:12]
	}
	return oid
}

// TaskReadyData is task ready.
type TaskReadyData struct {
	Task  string   `json:"task"`
	Ready bool     `json:"ready"`
	Unmet []string `json:"unmet"`
}

func runTaskReady(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<task>")
	if err != nil {
		return nil, err
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	t, unmet, err := e.TaskReady(id)
	if err != nil {
		return nil, err
	}
	data := TaskReadyData{Task: t.ID, Ready: len(unmet) == 0, Unmet: unmet}
	if data.Unmet == nil {
		data.Unmet = []string{}
	}
	if data.Ready {
		c.Printf("%s is ready: agentready task start %s\n", t.ID, t.ID)
		return data, nil
	}
	err = core.M("AR-E0801", "{id}", t.ID, "{n}", strconv.Itoa(len(unmet)), "{conditions}", strings.Join(unmet, "; "), "{cmd}", "agentready task ready "+t.ID).With("conditions", unmet)
	return data, conditions(c, err)
}

func runTaskStart(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<task>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, err := e.TaskStart(id)
	if err != nil {
		return nil, conditions(c, err)
	}
	switch {
	case res.Already:
		c.Printf("%s is already in progress; lease renewed until %s\n", res.Task, res.Lease)
	case res.TookOver != "":
		c.Printf("%s started on %s; the expired lease of %s was taken over (until %s)\n", res.Task, res.Branch, res.TookOver, res.Lease)
	default:
		c.Printf("%s started on %s; leased until %s\n", res.Task, res.Branch, res.Lease)
	}
	c.Println("Read first:")
	for _, f := range res.Read {
		c.Printf("  %s\n", f)
	}
	c.Println("Steps:")
	for _, s := range res.Steps {
		c.Printf("  %s\n", s)
	}
	c.Printf("Scope: %s\n", strings.Join(res.Scope, ", "))
	c.Printf("Criteria: %s\n", strings.Join(res.Criteria, ", "))
	if res.NextStep != "" {
		c.Printf("Next: work on %s, then 'agentready step done %s %s'\n", res.NextStep, res.Task, res.NextStep)
	}
	return res, nil
}

func runTaskShow(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<task>")
	if err != nil {
		return nil, err
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.ShowTask(id)
	if err != nil {
		return nil, err
	}
	c.Printf("%s %s [%s]\n", v.Task, v.Title, v.Status)
	c.Printf("  feature %s · plan %s · attempts %d\n", v.Feature, v.Plan, v.Attempts)
	c.Printf("  implementation: done=%v · review: %s · approval: %v · merge: merged=%v\n", v.Implementation.Done, v.Review.Status, v.Approval.Approved, v.Merge.Merged)
	if v.Lease != nil {
		live := "live"
		if !v.Lease.Live {
			live = "expired"
		}
		c.Printf("  lease: %s until %s (%s)\n", v.Lease.Session, v.Lease.Expires, live)
	}
	if v.Blocked != "" {
		c.Printf("  blocked: %s\n", v.Blocked)
	}
	c.Println("  steps:")
	for _, s := range v.Steps {
		mark := "[ ]"
		if s.Done {
			mark = "[x]"
		}
		extra := ""
		if s.Skipped != "" {
			extra = " (skipped: " + s.Skipped + ")"
		}
		if s.ID == v.NextStep {
			extra += "  ← next"
		}
		c.Printf("    %s %s %s%s\n", mark, s.ID, s.Text, extra)
	}
	for _, u := range v.Unmet {
		c.Printf("  not ready: %s\n", u)
	}
	if len(v.History) > 0 {
		c.Println("  history:")
		for _, h := range v.History {
			c.Printf("    %s %-20s %s %s\n", h.TS, h.Type, h.By, h.Summary)
		}
	}
	return v, nil
}

func runStepDone(c *Ctx) (any, error) {
	task, err := c.Arg(0, "<task>")
	if err != nil {
		return nil, err
	}
	step, err := c.Arg(1, "<step>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, err := e.StepDone(task, step, c.String("skip-reason"), c.String("note"))
	if err != nil {
		return nil, conditions(c, err)
	}
	if res.Already {
		c.Printf("%s %s was already done\n", res.Task, res.Step)
	} else {
		c.Printf("%s %s done; checkpoint %s\n", res.Task, res.Step, res.Checkpoint.ID)
		if len(res.Skipped) > 0 {
			c.Printf("  skipped: %s\n", strings.Join(res.Skipped, ", "))
		}
	}
	if res.NextStep != "" {
		c.Printf("Next: %s\n", res.NextStep)
	} else {
		c.Printf("Every step is done. Next: agentready task done %s\n", res.Task)
	}
	return res, nil
}

func runCheckpoint(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	ck, err := e.Checkpoint(c.String("task"), c.String("note"))
	if err != nil {
		return nil, err
	}
	c.Printf("Checkpoint %s on %s at %s (%d changed files)\n", ck.ID, orDetached(ck.Branch), short(ck.Head), len(ck.Dirty))
	if ck.WIPRef != "" {
		c.Printf("  snapshot %s → %s\n", ck.WIPRef, short(ck.WIPCommit))
	}
	if ck.NextStep != "" {
		c.Printf("  resume at %s %s\n", ck.Task, ck.NextStep)
	}
	return ck, nil
}

func runCheckpointList(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	list, err := e.CheckpointList(c.String("task"))
	if err != nil {
		return nil, err
	}
	if n := c.Int("limit"); n > 0 && len(list) > n {
		list = list[:n]
	}
	if len(list) == 0 {
		c.Printf("No checkpoints yet. 'agentready checkpoint' records one.\n")
	}
	for _, ck := range list {
		task := ck.Task
		if task == "" {
			task = "no task"
		}
		c.Printf("%s  %s  %s  %s at %s, %d changed file(s), %s\n", ck.ID, ck.Created, task, orDetached(ck.Branch), short(ck.Head),
			len(ck.Dirty), ck.Trigger)
		if ck.Note != "" {
			c.Printf("    %s\n", ck.Note)
		}
	}
	return map[string]any{"checkpoints": list}, nil
}

func runCheckpointRestore(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<checkpoint>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	res, err := e.CheckpointRestore(id)
	if err != nil {
		return nil, err
	}
	c.Printf("Restored %s: %d file(s) put back. The files it replaced are in %s; 'agentready undo' puts them back.\n",
		res.Checkpoint, len(res.Files), res.Backup)
	for _, f := range res.Files {
		c.Printf("  %s\n", f)
	}
	return res, nil
}

func orDetached(b string) string {
	if b == "" {
		return "a detached head"
	}
	return b
}

func runRun(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	stdout, stderr := c.IO.Stdout, c.IO.Stderr
	if c.G.JSON {
		stdout, stderr = nil, nil // the output is in the record; the envelope stays the only standard output
	}
	rec, err := e.RunCommand(c.String("task"), c.Args, c.IO.Stdin, stdout, stderr)
	if err != nil {
		return nil, err
	}
	if !c.G.Quiet && !c.G.JSON {
		fmt.Fprintf(c.IO.Stderr, "agentready: recorded %s (exit %d, %d ms)\n", rec.ID, rec.ExitCode, rec.DurationMS)
	}
	for _, w := range rec.Warnings {
		c.Warn(engine.WarnBudget, w)
	}
	switch {
	case rec.TimedOut:
		c.ExitCode = 124
	case rec.ExitCode < 0:
		c.ExitCode = 1 // ended by a signal: no exit code of its own, and not a timeout
	case rec.ExitCode != 0:
		c.ExitCode = rec.ExitCode
	}
	return rec, nil
}
