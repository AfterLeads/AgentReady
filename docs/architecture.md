# Architecture

AgentReady is one static Go binary. It keeps a private **vault** (`.agentready/`, its own git repository, excluded
from the project's history) and is the only writer of execution state: agents write specifications, plans, memory
and code; the engine writes events, statuses, evidence, review verdicts and approvals.

## Principles

1. **The engine owns state, agents own content.** No status lives in a file an agent edits.
2. **Evidence over declaration.** A task is done only when the engine itself ran the checks for an exact commit.
3. **Three independent gates.** Done (implementer), reviewed (reviewer), approved (human). No role performs another
   role's transition.
4. **Crash-only.** Every command may be killed at any point and repeated; recovery is the normal start path.
5. **Fail closed, explain, offer the next step.** Every refusal says What, Why and Do.
6. **Private by default.** Nothing the engine writes is tracked by the project repository.
7. **Tool-agnostic core, thin adapters.** Everything an adapter does, an agent can do with files and commands.

## Enforcement layers

| Layer | Mechanism | Strength |
|---|---|---|
| L0 Guidance | `AGENTREADY.md`, skills, role definitions, orientation at session start | soft |
| L1 Agent interception | tool hooks → `agentready hook agent` → guard | blocks tool calls where the tool has hooks |
| L2 Git hooks | `pre-commit`, `commit-msg`, `pre-merge-commit`, `pre-push`, `post-commit`, `reference-transaction` | blocks git operations; `reference-transaction` is not skipped by `--no-verify` |
| L3 Engine gates | `task start`, `task done`, `review submit`, `approve`, `merge` | authoritative: every status transition passes here |
| L4 Detection | hash-chained worklog, sealed approvals, baseline hashes, consistency check, checkpoints | finds what slipped through |

## Packages and layers

A package imports only packages of lower layers, plus the same-layer exceptions listed. `test/arch` enforces this.

| Layer | Packages |
|---|---|
| 0 | `brand` (names), `core` (identifiers, errors and the message catalog, clock), `platform` (files, processes, terminal, user directories, fault injection) |
| 1 | `vault` (may import `gitx`: the vault keeps its own repository), `gitx`, `config`, `eventlog`, `items`, `deps`, `checks` |
| 2 | `state`, `verify`, `memory`, `detect`, `speccheck`, `trace` (may import `state`) |
| 3 | `plan`, `session`, `review`, `approval`, `request` (may import `approval`), `guard`, `report` (may import `plan`) |
| 4 | `hooks`, `agenthook`, `adapter`, `ui`, `engine` (the use cases that combine them) |
| 5 | `cli` |
| 6 | `testkit` (test support; imported by tests only) |

The skills, the agent roles and the guard rule table are files under `assets/` at the module root, embedded with `go:embed` (an embed
pattern cannot reach a parent directory); `assets` imports nothing and only `engine` and tests import it.

Fixed rules: only `platform` starts processes and writes files (every write is atomic); only `cli` writes to the
terminal; nothing reads the clock or randomness except through `core`; no network access except through `git` and
`gh` when a remote command is invoked, and one listener: the settings page of `agentready ui`, which listens on
127.0.0.1 only, on a free port, while a person keeps that command running. `test/arch` checks this for every
released system: outside the standard library only `platform` imports a network package (and
`golang.org/x/sys/windows`, for a few address types), only `platform/localserve.go` uses `net` or `net/http`, it
uses only the names that listen and answer (nothing that dials out), and its one `net.Listen` is on the loopback
address. No package that serves remote procedures, mail or debug pages is linked.

On Windows, `platform` runs every command in a job object, so that a timeout stops the whole process tree, also the
children whose parent has already exited (Git Bash starts commands that way). A command starts suspended, joins the
job and is then resumed with `NtResumeProcess`; every git command has a five-minute limit, after which its job is
stopped. Starting git costs far more on Windows than elsewhere, so `gitx` remembers the top level of a working tree
and its common git directory while the file system still shows them, and reads a working tree's branch, commit and
changes from one `git status --porcelain=v2 --branch`. Windows starts only files with a program extension, so a
`#!` script named by its path runs through the `sh` of Git for Windows. The guard reads paths as Windows does:
a path that starts with a slash is absolute (the current drive), `/c/…` and `/cygdrive/c/…` are `C:\…`, and case is
ignored, on macOS too. A folder can also have two names, a Windows short 8.3 name or a symbolic link such as macOS's
`/var`, so containment checks (`platform.Within`, the guard through its context's `Resolve`) compare
`platform.Canonical` forms: links resolved, short names expanded, each name in its stored case.

## Items and plans

Authored items (requirements, specifications, decisions, registers, plans, features, tasks) are read once per
command into an `items.Set`. Reading never fails because of what a file says: every problem becomes a diagnostic
with its file, line and rule, so one broken file never hides the rest. `items.Check` holds the item rules, `plan`
the plan rules, the dependency graph and the ready computation behind `next`, and `trace` the traceability matrix.
Commands that change a YAML file edit its node tree, so comments and layout survive. Identifiers are allocated
under the vault lock after reserving every number already in use; each creation is an `item.created` event, which
is how a deleted item is detected later. See [planning.md](planning.md) for the user's view.

## Execution

Plan revisions are manifests of file hashes (`plan.Manifest`) written to the plan's `revisions/` folder and tagged
in the vault repository; the approved baseline lives in the state, and drift is the difference between the baseline
and the current hashes, judged per feature or task from the files it rests on (`plan.Affected`). The ready
computation takes an environment (`plan.Env`) with the session, the clock and the drift check, so `next`, `task
ready` and `task start` give the same answer. Leases, steps and checkpoints are events (`lease.*`,
`task.step.completed`, `checkpoint.created`); the checkpoint record and the run record are files under `state/`.
The work-in-progress snapshot uses git plumbing only (temporary index, `write-tree`, `commit-tree`, `update-ref`)
with the engine identity. `run` captures output through a bounded head-and-tail buffer in `platform`. See
[execution.md](execution.md) for the user's view.

## Verification

`verify` (the package) is pure: report parsers (JUnit XML, `go test -json`, TAP), criterion mapping, coverage
readers, the flaky comparison and version pins, all working on bytes. The engine runs the gates through the platform
shell wrapper without the vault lock, between a `run.started` and a `run.completed` event, and stores the run record
and logs under `state/runs/`. The tree recorded for a dirty run is written with a temporary index, so two runs on the
same uncommitted content compare equal. The last known good per branch is part of the state, set by
`run.completed`. See [verification.md](verification.md) for the user's view.

## Completion

`task done` lives in `engine/done.go`: conditions D1 to D4 are judged from the state, the items and git
(`gitx.Log` reads the trailers, `gitx.CommitFiles` and `gitx.AddedLines` read each linked commit with
`diff-tree`); D5 is a verify run; D6 to D10 are judged against that run and the evidence notes in the state. A
refusal and a success are each one transaction: links, the refusal or completion, budget events and, when a limit
is reached, the escalation and the block. `engine/progress.go` builds the progress view from the snapshot alone.
See [completion.md](completion.md) for the user's view.

## Review

`internal/review` (layer 3) embeds the lens catalog (`lenses.yaml`: the feature lenses, the plan lenses and the
adversarial questions) and decides the required lenses of a round from the feature declaration and the diff; it
knows nothing about git or the vault. `engine/review.go` runs the workflow: a request records the range with
`gitx.MergeBase` and `gitx.ChangedFiles`, the separation check reads the worklog for every session that touched a
task in scope, the role token is random and only its SHA-256 hash enters an event, and the verdict rules are
checked in one transaction with the submission. `engine/review_record.go` renders `records/reviews/<id>.md` from the
snapshot after every review transaction. Findings live in the snapshot (`Findings`) beside the reviews, so they keep
their identifiers across rounds. See [review.md](review.md) for the user's view.

## Approval

`internal/approval` (layer 3) holds the record format, the key (creation, permissions, location outside every
repository root), the HMAC-SHA-256 seal over the canonical record, the policy read from the configuration and the
card. `engine/approval.go` binds a request to the branch, head, tree, plan revision and hash, records decisions from
the human channel, sweeps live approvals at the start of every changing command (a moved head, a drifted plan item,
expiry) and applies escalation decisions. The CLI's human channel (`cli/human.go`) is the only way in: a terminal, no
agent marker and a typed code. F4 in `feature status` reads the latest merge approval. See [approval.md](approval.md).

## Requests and policy

`internal/request` (layer 3) names the request kinds, their risk and the shell quoting of a recorded command.
`engine/request.go` files a request as an approval record of kind `request` or `policy` with the exact effect,
carries an approved one out once (`request run`) after checking content hashes and ref positions, writes one-time
tokens for ref deletions, and compares the policy of `config.yaml` (`config.PolicyOf`, `config.Weakenings`) with the
approved one at every changing command. The CLI refuses every changing command while a stop is set, before the engine
does any work. See [requests.md](requests.md).

## State model

Commands validate against the current state, append events to `state/events/YYYY/MM/DD.jsonl` (a SHA-256 hash
chain, fsynced), and then write the snapshot `state/state.json`. The log is the truth; the snapshot and the
generated views are caches that `agentready state rebuild` recreates. Writes take the vault lock; reads never do.
Long work (a gate run, a merge) is bracketed by a start and a completion event and runs without the lock.
