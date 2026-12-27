# Doing the work

This page follows a plan from its first revision to a task in progress. Planning itself (requirements, features,
tasks and the Definition of Ready) is described in [planning.md](planning.md).

## Plan revisions

A plan is worked on only under an approved revision. A revision is a manifest of the hashes of every file the plan
rests on (`plan.yaml`, its features and tasks, and the requirements and specifications under `specs/`), with the
reason for the revision and its difference from the previous one.

```sh
agentready plan propose --reason "first complete plan"   # lint, plan check, trace, spec check and spec score must pass first
agentready plan status                                    # lifecycle, revisions, drift
agentready plan diff --from 1 --to 2 --patch              # what changed between two revisions
agentready plan show AR-PLAN-0001 --rev 1 --file <file>   # a file as it was in revision 1
```

- Every revision needs `--reason`. Proposing with nothing changed is refused.
- Proposing again withdraws the earlier, undecided proposal. Once a plan has an approved baseline, `plan propose`
  is refused and names `pcr open`: the baseline changes only through a change request (below).
- Revisions are stored as `revisions/rNNNN.json` in the plan's folder and tagged `plan/<plan>/rNNNN` in the vault
  repository, so earlier content can always be shown.
- Approving a revision is a human decision: a plan review of the revision must pass, then `approval request --plan`
  and the human's `approve` (see [approval.md](approval.md)).

The plan's lifecycle is `draft → proposed → approved → active ⇄ paused → completed`, and a plan can be `cancelled`
or `superseded` from any open status. A rejected proposal returns the plan to draft. Any other move is refused
with the moves that are allowed. The first `task start` makes an approved plan active.

### Drift

When a file of the approved baseline changes without a new revision, that is drift. `plan status` lists the
drifted files and exits 1 until a newer revision is proposed. Drift blocks only the work that rests on a drifted file: the affected features and
tasks report `R1 <file> changed since the approved revision (drift)`, while unrelated work continues. Restore the
file, or open a change request.

### Change requests

```sh
agentready pcr open --plan AR-PLAN-0001 --reason "the session limit becomes 3"
# edit the requirements, features or tasks
agentready pcr propose                      # checks, diff against the base revision, impact, the record
agentready review request --plan AR-PLAN-0001
agentready approval request --plan AR-PLAN-0001   # after the plan review passed
agentready pcr show                         # the record: diff, checks, impact and decision
agentready pcr cancel AR-PCR-0001 --reason "not needed"
```

- `pcr open` records the approved revision as the base. Every edit to the plan's files, those that already differ
  from the baseline and those made while the request is open, belongs to it. One change request per plan is open at
  a time; a second `pcr open` exits 7.
- The files it changes are *under change*, not drift: `plan status` lists them under `under_change`. Tasks and
  features that rest on them neither start nor finish (`task start`, `step done`, `task done` and `feature start`
  are refused and name the request) until the decision. Unrelated work continues.
- `pcr propose` runs the same checks as `plan propose`, computes the difference from the base revision and the
  impact of the changed items (`agentready impact`), writes `plans/<plan>/changes/AR-PCR-NNNN.md` and records the
  proposed revision.
- The plan review of that revision covers the changed files and their impact set (requirements, criteria and
  tasks); `approval request --plan` is refused until it has passed. The approval binds the revision's hash.
- Approval makes the revision the baseline. A denial restores the base content of every changed file (added files
  are deleted); the rejected edits stay in the vault history. `pcr cancel` does the same without a decision.

## Starting a feature

```sh
agentready feature start AR-FEAT-0001             # branch in this working tree
agentready feature start AR-FEAT-0001 --worktree  # branch in a separate worktree
```

`feature start` checks, in this order:

1. The branch name in the feature file matches `git.branch_pattern` and is a valid git reference name.
2. The plan is approved, the feature's files have not drifted, and its dependencies are merged (other features)
   or closed (phases).
3. The branch does not exist yet, and the working tree is clean (not needed with `--worktree`).

When the configured remote exists, the base branch is fetched and fast-forwarded to the remote's tip first; a base
that has diverged is refused rather than merged. The branch is created from that tip, and the base commit is
recorded. Worktrees go to `.agentready/worktrees/<branch>/` (`worktrees.location: inside`) or next to the
repository in `../<repository>.worktrees/<branch>/` (`sibling`), with the `/` of the branch name written as `-`.

## Worktrees and parallel work

```sh
agentready next --parallel 2            # independent units with disjoint scopes
agentready worktree add AR-FEAT-0002    # start the feature in its own worktree, or add one for its branch
agentready worktree list                # feature, uncommitted files, merged or not, sessions, leases
agentready worktree retire AR-FEAT-0002 # remove it once its work is merged
```

Every worktree shares the one vault, worklog and lock of the main working tree, so each command anywhere sees the same
plan and state. Each worktree runs its own implementer session (`session start` inside it), and leases name the
worktree they were taken in, so two sessions work on two units side by side without getting in each other's way.

`worktree add` on a feature that is not started yet does what `feature start --worktree` does. On a started feature it
adds a worktree for the existing branch; git checks a branch out in one place at a time, so a branch checked out
elsewhere is refused with the command that frees it.

`worktree retire <feature|branch|path>` refuses the main working tree, a worktree with uncommitted or untracked files,
one whose head is not merged into the feature's target, and one where a live session works or a task is leased. Work is
never discarded: the removal is `git worktree remove` without `--force`, and the branch always stays. What happens then
depends on `worktrees.cleanup`:

| `worktrees.cleanup` | `worktree retire` |
| --- | --- |
| `after-merge` (default) | removes the worktree at once and records `worktree.retired` |
| `request` | files a `worktree-remove` request; after the human approves it, `request run <RQ>` checks that nothing changed and removes it |

`feature status <feature>` lists, besides the merge prerequisites, the files a merge would conflict in: with the
target and with each other feature in flight (started, not merged). The check is an in-memory merge
(`git merge-tree --write-tree`) that touches no working tree, index or branch.

## Working on a task

```sh
agentready session start --tool <tool> --model <model> --role implementer
agentready task ready AR-TASK-0001      # Definition of Ready, every unmet condition named
agentready task start AR-TASK-0001      # lease, reading list, first step
agentready step done AR-TASK-0001 S1    # in order, or with --skip-reason to skip a step
agentready task show AR-TASK-0001       # facets, steps, lease and history
agentready task done AR-TASK-0001       # the Definition of Done, see completion.md
```

- `task start` needs a session. It names every unmet Definition-of-Ready condition (R1 to R9) and refuses with
  exit 1, or starts the task: it takes the lease, prints the files to read first and the next step.
- A **lease** gives one session the task for `limits.lease_minutes` (default 30). `step done`, `checkpoint` and `run` by
  that session renew it. Another session starting the same task is refused with exit 7 naming the holder and the expiry;
  once the lease has expired, it may take the task over (with `task start`, or `resume` in the same worktree), and
  the takeover is recorded. `session end` releases the session's leases and writes a handoff record; see
  [recovery.md](recovery.md).
- **Steps** are completed in order. A step can be skipped only with a reason, which stays on the record.
- A task has four facets that change only through their own gate: implementation (finished by `task done`, see
  [completion.md](completion.md)), review, approval and merge. `task show` prints them with one summary status.

## Checkpoints

A checkpoint is a resume point: the branch, the head, every changed file with its hash, the task's step cursor, the
last recorded run and an optional note. One is written when a step is completed, when a session ends, and on
request. Every checkpoint also regenerates `memory/ACTIVE.md`:

```sh
agentready checkpoint --note "parser half done, see TODO in lexer.go"
```

Each checkpoint also saves the work in progress as a commit under `refs/agentready/wip/<session>/<n>`, made with a
temporary index and AgentReady's own identity. Your index, working tree and branch are not touched, ignored files
and the vault are left out, and it works even when git has no user configured. These references are local: they are
never part of your branches.

### Going back to a checkpoint

```sh
agentready checkpoint list
agentready checkpoint restore AR-CKP-0012
```

`checkpoint list` shows the checkpoints, newest first, with their task, commit, changed files and note.
`checkpoint restore` puts the files back as the checkpoint's snapshot holds them, and removes files the snapshot does
not have. It works on top of the same commit, so the worktree must be at the commit the checkpoint was taken at
(`AR-E0991` otherwise): nothing committed since is lost. Before it writes anything it takes a checkpoint of the
files it is about to replace, and `agentready undo` puts those back while nothing has changed since. The index, the
branch and ignored files are untouched.

### Trace notes

With `evidence.trace_notes` on (the default), every commit made in an agent session gets a git note under
`refs/notes/agentready` with the session, tool, model, role, branch, feature and task. It holds identifiers, never
item titles. Read them with `git log --notes=agentready`; like all notes they stay local unless you push that
reference.

## Recording commands

```sh
agentready run -- go test ./...
```

`run` executes the command given after `--` directly, without a shell, and passes its output through. It records
the command, the working directory, the exit code, the duration and the output as a run under
`state/runs/<run>/`; for each stream the first and last 32 KiB are kept. The exit code is the command's own (124
when it timed out, 1 when a signal ended it), so `run` can be used in scripts. The project's checks themselves run through `agentready
verify`, described in [verification.md](verification.md).

## Exit codes

| Code | When |
|---|---|
| 1 | Not ready (`task start`, `feature start`), drift (`plan status`), `plan propose` on an approved baseline, work on items under change |
| 2 | Missing `--reason`, unknown flag |
| 3 | Nothing changed since the last revision; a branch name that the pattern or git refuses |
| 4 | A program `run` cannot find; a git failure |
| 6 | The base branch could not be fetched |
| 7 | Leased by another session; the branch exists; the base has diverged; a second open change request |
| 9 | Unknown task, step or revision |

## Choices made where the design left room

- `plan status` exits 1 when there is drift and no newer proposal, so scripts notice drift.
- Change control covers every file the manifest hashes, task bodies included, because drift is judged per file.
- `pcr cancel` restores the base content like a denial, so that a cancelled request leaves no drift behind; the
  edits are committed to the vault history first. Identifiers created under the request whose files the restore
  removes are retired: the counters do not go back, so they are never reused, and lint no longer expects them.
- The manifest covers every file under `specs/` and the plan's own folder; drift is then judged per feature or task
  from the files that feature or task rests on.
- The branch name is checked before the other conditions of `feature start`, since a bad name is fixed in the
  feature file whatever else is unmet.
- A work-in-progress reference is named after the session that took it, so two sessions never overwrite each
  other's snapshots.
