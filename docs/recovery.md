# Recovery: session end, handoff, resume and the consistency check

An agent session can end at any moment: a crash, a closed terminal, a context limit. A session that ends cleanly
leaves a handoff for the next one; after a hard stop, `agentready resume` rebuilds the same picture from the worklog
and the last checkpoint. Either way the next session knows exactly where the work stands and what to do first, and
nothing is lost.

## Ending a session

```sh
agentready session end --note "S2 needs the token fixture"
```

`session end`, in one change:

1. takes a checkpoint of every task the session holds, with a work-in-progress snapshot of uncommitted files;
2. releases their leases;
3. writes a handoff record `records/handoffs/AR-HO-*.md` with the feature, task, last step done, next step, branch,
   head, last known good, the checkpoint, what waits on a human and the note;
4. regenerates `memory/ACTIVE.md` and adds a line to the session digest `memory/history/YYYY-MM.md`;
5. commits the vault.

The working tree, the index and `HEAD` are left exactly as they were.

## memory/ACTIVE.md

`memory/ACTIVE.md` is the first thing an agent reads. It is generated from the state at every checkpoint and when a
session ends, carries a marker that says so, and must not be edited by hand. It shows the active plan, every task in
progress with its feature, branch, step, lease, last known good and blocker, the next action, and what waits on a
human.

## Taking over

A lease that expired on work in this worktree is taken over by the session that runs `resume`, and the takeover is
recorded (`lease.expired`, `lease.takeover`). A live lease, or a lease held in another worktree, is never touched;
`task start` in that worktree takes it over there.

## resume

```sh
agentready resume            # check, repair what is safe, report every task in progress
agentready resume --check    # check only; repairs nothing; exits 1 unless everything is consistent
agentready resume --json     # the same report as JSON for a tool
```

When planning was interrupted, the report also lists each plan whose planning stopped between stages (recorded with
`agentready plan stage`) and recommends the next stage.

## What resume shows first

Uncommitted files and commits linked to no task come before anything else, because they are the work a resumed
agent must not lose or overwrite.

## The consistency check

| Check | Looks at | When it fails, what to do |
|---|---|---|
| C1 locks | a vault or merge lock left by a process that no longer runs on this machine | `agentready resume` takes it over |
| C2 worklog | the hash chain; an interrupted last line | `resume` removes an interrupted line; a broken chain needs a human to restore it from the vault history |
| C3 snapshot | `state.json` against the worklog: its position, and its content against a rebuild, so a hand edit that kept the sequence number is caught | `resume` rebuilds it from the worklog |
| C4 unfinished operations | a merge that started without an outcome | `resume` marks it abandoned when the target is unchanged; otherwise a human records the outcome |
| C5 git operation | a merge, rebase, cherry-pick, revert or bisect in progress | a human finishes or aborts it; AgentReady does not touch it |
| C6 branch | a task held in this worktree whose feature branch is not checked out | `git switch <branch>` |
| C7 leases | expired leases (information) | `agentready task start <task>` takes the task over |
| C8 task links | commits on a feature branch without a task trailer | `agentready task attribute <task> <commit>` |
| C9 linked commits | a linked commit that is no longer on its branch | integrity violation (below) |
| C10 working tree | uncommitted files (information) | see the task blocks |
| C11 baseline | approved items changed since their baseline | restore the approved text or change it through a plan change request |
| C12 pending items | stale reviews, items waiting on a human, recorded worktrees git no longer lists | as named in the report |
| C13 protected branches | commits on a protected branch that no engine merge, protection base or remote-tracking ref accounts for | integrity violation (below) |

The exit code is 0 only when nothing fails. Information rows (C7, C10, C12 pending items) do not fail the check.

## What resume repairs, and what it never does

Before it reconciles anything, `resume` records a checkpoint with a work-in-progress snapshot of the task held by the
session and any uncommitted files. It then repairs only what is mechanical and safe: a stale lock, an interrupted
worklog line, the snapshot, an interrupted merge whose target did not move.

It never runs `git reset`, `git checkout -- <path>`, `git restore`, `git clean` or `git stash`, and it never deletes a
file. A test audits every command the recovery flow runs.

`--check` changes nothing. While an interrupted worklog line or a stale lock is there, it does not even record the
integrity escalations; the repairing run does.

## Where each task stands

For every task in progress the report gives:

- its class: **clean**, **dirty** (uncommitted changes inside its scope), **diverged** (changes outside its scope, or
  commits linked to no task), **orphaned** (its lease expired or was released elsewhere) or **corrupt** (a linked
  commit is gone or the worklog chain is broken);
- the step to continue with and the last step done;
- the uncommitted files, each marked new, changed or as at the last checkpoint;
- the commits since the last checkpoint;
- the last passing gate run, the last failing one with its failing tests, and the last recorded commands;
- one recommended command.

## Integrity escalations

A commit that reached a protected branch while the hooks were not in force (C13), or a linked commit that left its
branch (C9), opens an integrity escalation. While it is open, `task start`, `feature start` and `merge` refuse with
exit code 5 and name it, and `session start` names it in its orientation.

A human then does one of two things:

- restores the repository (for example moves the branch back with the hooks bypassed); the next `resume` or
  `resume --check` sees the violation gone and closes the escalation; or
- accepts the state with `agentready resolve <escalation> --decision accept` at an interactive terminal. For a
  protected-branch commit this moves the protection base to the branch tip; for a linked commit it removes the link
  and reopens the task.

## Choices made

- The checks run in a fixed order (C1 to C13); violations are listed after the regular rows.
- `--check` works while work is stopped; the repairing `resume` does not.
- History brought in by another remote counts as accounted for when any remote-tracking ref of that branch contains it.
- The handoff names the first task the session held; every released task is listed under `released`.
- The handoff is a convenience: a hard stop skips it, and the checkpoint alone is enough for `resume`.
