# Finishing a task

`agentready task done <task>` is the only way a task becomes done. It checks the Definition of Done in a fixed
order, stops at the first group that fails, records why, and says what to do next. A task that passes is done with
the evidence run that proved it.

## The Definition of Done

The conditions are checked in this order; each refusal names the condition and everything wrong with it.

| | Condition | How to meet it |
|---|---|---|
| D1 | This session holds the task's lease and every step is done or skipped with a reason | `task start`, `step done` |
| D2 | The working tree is clean (the vault does not count) | commit or remove the named files |
| D3 | The feature is started, the feature branch is checked out, and at least one commit on it is linked to the task | a `Refs: AR-TASK-…` trailer, or `task attribute` |
| D4 | Every changed path lies in the task scope, the feature scope, the documentation globs or an approved scope request, and the size limits hold | revert the path, or ask for more scope |
| D5 | The task's gates pass at head | the run names each failing gate and test |
| D6 | Every acceptance criterion of the task is covered: a passing test named after it (method `test`) or an evidence note (other methods) | name a test after the criterion, or `evidence add --criterion` |
| D7 | No linked commit adds a placeholder (`dod.placeholders`) or a newly skipped test (`dod.forbid_new_skips`) | remove it, or record a tracked exception |
| D8 | A documentation path changed (`docs.globs`), or the task records `docs: {none: "<reason>"}` | update the docs |
| D9 | Every fact the task must verify (`verify_facts`) has an evidence note with its source | `evidence add --fact … --source …` |
| D10 | No budget is exceeded, when `budgets.mode` is `block` | see Budgets |

D1 to D4 are checked without running anything. D5 runs the gates of the task profile (`gate_profiles.task`) together
with the task's own `gates`; D6 to D10 are judged against that run. When everything passes, the task is done, its
lease is released, and `task show` lists the evidence run, the linked commits and the changed files.

Running `task done` on a task that is already done exits 0, prints the same evidence and records nothing.

```sh
agentready task done AR-TASK-0001 --note "renamed the session test after the criterion"
```

`--note` says what was tried since the last refusal; it is kept with the refusal or the success in the task history.

## Linking commits

A commit belongs to a task when its message has the trailer `Refs: AR-TASK-0001` (several tasks may be listed,
separated by commas or spaces) and it lies on the feature branch after its base. A commit without the trailer can be
linked explicitly:

```sh
agentready task attribute AR-TASK-0001 4381ba2
```

The commit must be on the feature branch and not on its base. When the task is done, the commits linked at that
moment replace the ones seen along the way, so a commit that was reset away is not part of the task.

## Evidence

Evidence is either a run or a note. Runs come from `verify`, `task done`, `feature verify` and `evidence import`;
notes come from `evidence add`:

```sh
agentready evidence add --criterion AR-AC-0002 --note "read the form with a screen reader"
agentready evidence add --task AR-TASK-0001 --fact "tokens expire after one hour" --source "RFC 6749 §4.2.2"
agentready evidence add --task AR-TASK-0001 --exception internal/auth/expiry.go --note "expiry lands in AR-TASK-0009"
agentready evidence add --task AR-TASK-0001 --note "benchmarked: 2 ms per sign-in"
agentready evidence list --task AR-TASK-0001
agentready evidence import reports/junit.xml --parser junit --environment "staging, Chrome 131" --task AR-TASK-0001
agentready evidence import out/e2e.xml --environment windows --level e2e --head 3f2a91c
```

A criterion verified by a test cannot be satisfied by a note. An exception is a path glob that D7 skips for that
task; give the tracking reference in the note. An imported report is stored as a run of kind `import`, labelled with
its environment, its test level (`--level`) and the commit it tested (`--head`, by default the current head). It
counts toward the levels and environments a phase requires (see [Closing a phase](phases.md)); task done and feature
verify still run the gates themselves. The report is read by `--parser` (`junit`, `gotest` for `go test -json`, or
`tap`); a report in which no test passed or failed (empty, or every test skipped) is refused, since it shows nothing.

## Blocking a task

```sh
agentready task block AR-TASK-0002 --kind dependency --reason "needs the session store" --until "AR-TASK-0001 is done"
agentready task unblock AR-TASK-0002 --reason "AR-TASK-0001 is done"
```

The kind is one of `question`, `request`, `dependency` or `environment`. A blocked task releases its lease, `next`
skips it and says why and when it is unblocked, and `status` and `PROGRESS.md` list it. Unblocking restores the
task to where it was.

## Attempts and escalation

A refusal in D5, D6 or D7 counts as an attempt: the work itself is not right yet. When the attempts reach the task's `budget.attempts` (or
`limits.task_attempts`), or the same failure repeats `limits.same_failure_repeats` times in a row, AgentReady opens
an escalation (`AR-ESC-…`) and blocks the task with kind `escalation`. Only a human resolves it; until then
`task done` exits 5 and `task unblock` refuses. The same failure means the same condition with the same failing
gates and tests.

## Budgets

| Budget | Limit | Measured |
|---|---|---|
| attempts | task `budget.attempts`, else `limits.task_attempts` | counted refusals |
| time | task `budget.minutes`, else `budgets.minutes` | since the task was first started |
| commands | `budgets.commands` | `run` commands and gate runs for the task |
| changed files and lines | `budgets.changed_files`, `budgets.changed_lines` | over the linked commits |

An exceeded budget is recorded once (`budget.exceeded`) and printed as warning `AR-W0830` by `run` and `task done`.
With `budgets.mode: block`, an exceeded budget other than attempts also refuses `task done` in D10, and the moment
it is first exceeded (by a `run`, a gate run or `task done`) the task is blocked, its lease released and an escalation
of kind `budget` opened. A human resolves it: `accept` lets the task finish over those budgets (they keep warning),
or `replan`, `takeover`, `cancel`. `task show` lists the budgets exceeded.

AgentReady cannot measure tokens. When a tool reports its usage, it is recorded on the session: an adapter's stop or
session-end hook payload with a `usage` object (`input_tokens`, `output_tokens`) is recorded automatically, and
`agentready session usage --input-tokens N --output-tokens N [--source S]` records it by hand. The counts add up on
the session (`session show`); nothing is estimated, and tokens are not a budget.

## Feature verification and status

```sh
agentready feature verify AR-FEAT-0001
agentready feature status AR-FEAT-0001
```

`feature verify` runs the feature profile (`gate_profiles.feature`) at head on a clean tree on the feature branch and
records the result on the feature. `feature status` lists the prerequisites for review with the command that meets
each one, and exits 1 until all pass:

- F1 every task is done;
- F2 a feature verify passes at the current head on a clean tree;
- F3 the latest review round is PASS at the current head with no blocking finding (see [review.md](review.md));
- F4 a valid human approval covers the head and the plan revision (see [approval.md](approval.md));
- F5 no open blocking request or escalation, and no task cancelled or waiting for a new plan revision after a human
  decision.

The merge prerequisites (F6, F7) arrive with merge. Escalations are resolved by the human with `resolve`; see
[approval.md](approval.md#escalation-decisions).

## The progress view

`views/PROGRESS.md` in the vault is rewritten by `status`, `task done` and `feature verify`. It counts tasks by
status (planned, in progress, blocked, done, reviewed, approved, merged) per plan, phase and feature, lists what
waits for a human and what is blocked, and shows the latest activity. `status --json` carries the same counts under
`tasks`.

### The progress page

The same commands also write `views/PROGRESS.html`, a single page to open in a browser. `agentready report view`
writes it on demand and prints its path; `--lang ar` or `--lang en` picks the language it opens in, and `--json`
returns `{path, language}`.

- **English and Arabic.** A switch in the top corner changes the language and the reading direction (right to
  left for Arabic) without a reload. The switch is pinned to the same physical corner in both directions, so it
  never moves under the pointer when the language changes. The browser remembers the last choice.
- **The language stays.** Regenerating the page without `--lang` keeps the language it was last written in.
- **Gates, branches and rules.** Besides plans, phases, features and recent activity, the page lists every
  configured gate with its latest result, the feature branches in flight with the files another branch also
  changes, and the rules in effect (protected branches, merge mode, approvals, review, scope, MCP pins, the
  release-age wait and trace notes). It is a file, not a server, so it opens no port; the only page AgentReady
  serves is the settings page of `agentready ui`, on 127.0.0.1 while a person runs it.
- **Nothing leaves the machine.** The page carries its data inline, loads nothing from the network, and a
  Content-Security-Policy allows only its own style and script, by hash. Titles from the plan are shown as text,
  never as markup.
- **Not committed.** The page is listed in the vault's `.gitignore`, since it is rebuilt from the same state as
  `PROGRESS.md` and carries the hashes that a secret scan would otherwise question; the page marks those hashes
  with `agentready:allow-secret SEC-ENTROPY`.

## Exit codes

| Code | When |
|---|---|
| 0 | done, or already done |
| 1 | a condition is not met, the task is blocked, or `feature status` is not eligible |
| 2 | a missing or wrong flag, such as an unknown block kind |
| 3 | `task unblock` on a task that is not blocked, a commit not on the feature branch, an unreadable report |
| 5 | the task waits on an escalation that only a human resolves |

## Choices made where the design left room

- The escalation opens on the refusal that reaches the limit; the next `task done` is then refused as blocked.
- Only D5 to D7 refusals count as attempts: the others (lease, clean tree, links, scope, docs, facts, budgets) are
  bookkeeping that a single command fixes, and counting them would escalate tasks for the wrong reason.
- An imported run is never evidence at the protected head, since nobody can tell which tree produced it.
- `PROGRESS.md` gives the time of the latest event rather than the wall clock, so regenerating it without new work
  changes nothing.
- A tracked exception is a path glob per task, so one note covers a file that legitimately carries a placeholder.
- The progress page is written beside `PROGRESS.md` rather than served: a file opens anywhere, needs no port,
  and works offline. Only English and Arabic are offered; any other `--lang` is a usage error.
