# Requests, the emergency stop and the policy

Some actions are never the agent's alone: deleting a file or a branch, running a command with effects outside the
task, or making the project's rules weaker. The agent files a **request** that says exactly what would happen and
why; only a human decides, in their own terminal; and an approved request is used **exactly once**.

## The flow

1. The agent files the request. Nothing runs.

   ```sh
   agentready request delete-file docs/old.md --reason "superseded by docs/guide.md"
   ```

2. AgentReady prints the card. The agent shows it to the human and carries on with other ready work.

   ```text
   AgentReady approval needed — AR-RQ-0003 (request delete-file)
   Effect  : stage the deletion of docs/old.md for the next commit
   Exact   : git rm -- docs/old.md
   Risk    : low: the file stays in the history; the deletion is staged for your next commit
   Reason  : superseded by docs/guide.md
   Task    : AR-TASK-0007
   Approve : in your own terminal →  agentready approve AR-RQ-0003
   Deny    : in your own terminal →  agentready deny AR-RQ-0003 --note "why not"
   Expires : 2026-12-14 09:00 UTC — nothing runs before approval; then 'agentready request run AR-RQ-0003' runs it once
   ```

3. The human approves or denies through the human channel (an interactive terminal, no agent marker, a typed code),
   exactly as for a merge approval. See [approval.md](approval.md#the-human-channel).

4. The agent carries it out once:

   ```sh
   agentready request run AR-RQ-0003
   ```

   Before acting, `request run` checks that the repository still matches what was approved: the file's content
   hash, whether git tracks it, the ref's position. Anything different exits 7 and changes nothing.

## Kinds

| Kind | `request run` does | Used up |
|---|---|---|
| `delete-file <path>…` | stages a tracked path for deletion (`git rm`); moves an untracked path into the vault under `state/backups/<RQ>/` | by the commit that contains the deletion (seen at the next changing command); at once for untracked paths only |
| `delete-branch <branch>` | also filed by `merge` when `git.merge.after_merge` is `archive`; tags the tip as `archive/<branch>` (or checks an existing tag points there), then deletes the branch behind a one-time token | when the branch is gone |
| `delete-tag <tag>` | keeps the tag's name, object, target commit and message in the request record, then deletes the tag behind a one-time token | when the tag is gone |
| `command -- <argv…>` | runs the recorded argument vector unchanged, without a shell, in the recorded directory, and records it like `agentready run` | when the command starts |
| `policy` | nothing to run: the weaker `config.yaml` becomes the approved policy | at the next changing command |
| `worktree-remove` | filed by `worktree retire` when `worktrees.cleanup` is `request`; checks that the worktree's head is unchanged, that it is still clean and merged and that no session works in it, then runs `git worktree remove` without `--force` | when the worktree is gone |
| `remote-protect` | filed by `remote protect --apply`; the card shows the exact `gh api` call and the settings sent; runs it once with those settings on stdin | when GitHub accepts the settings |
| `rollback` | filed by `rollback plan <feature>`; on the current branch, which must contain the feature's merge commit and must not be protected, stages `git revert -m 1 --no-commit <merge commit>`; the agent commits it with the task trailer | when the revert is staged |
| `scope <pattern>… [--feature F]` | nothing to run: from the approval until the feature is merged, the patterns count as inside the feature's scope for the guard, the `pre-commit` hook and D4 of `task done`. Patterns are relative to the project root, never the whole project, the vault or `.git`; asking for paths already in scope is refused (`AR-E0948`) | never; it lasts while the feature is open |
| `dependency --name N --version V --licence L` or `dependency --file F [--licence L]` | nothing to run: the `pre-commit` hook accepts commits that add or change N to version V, or that stage exactly the recorded content of the manifest or lockfile F. The licence must be on `deps.licences` (an SPDX expression such as `MIT OR Apache-2.0` passes when one alternative is allowed). See [Dependencies](#dependencies) | never; the record stays valid for that version or that content |
| `waiver --gate G (--task T \| --feature F)` | nothing to run: the next `task done T`, or the next `verify --feature F` and the merge that uses it, skips gate G. The waiver is bound to the branch tip it was approved at; a new commit voids it, and it never applies to a tree with uncommitted changes. The run that skips the gate is not a full run and records the waiver | by the `task done` or the merge that used it |

A request that is not decided before its expiry (`approval.expiry_hours`) expires, and so does an approved one that
has not run by then. Approved `scope` and `dependency` requests are standing records: the expiry no longer applies to
them.

`worktree-remove`, `remote-protect` and `rollback` requests are not filed by hand (`AR-E0828`). Every deletion stays recoverable: from history, from the archive tag, from the
request record or from the backup.

A path must lie inside the working tree and outside the vault and `.git`. A protected branch (listed in
`git.protected_branches`, or the default branch under `auto`) cannot be requested for deletion, and neither can a name
that differs from one only in capitals (on Windows and macOS `MAIN` and `main` are the same branch file). A branch that is
checked out in a worktree is not deleted.

One-time tokens live in `state/tokens/<id>.json` with their purpose, the ref, the expected old and new object and an
expiry of at most 120 seconds. They are written immediately before the ref update and marked used immediately after,
so that the git hooks (next stage) can tell an engine-made ref change from anybody else's.

## Dependencies

A commit that changes a dependency manifest or a lockfile needs a dependency record for what it brings in
(`AR-E0963`). The `pre-commit` hook reads what the commit stages:

| File | What needs a record |
|---|---|
| `go.mod`, `package.json`, `composer.json`, `Cargo.toml`, `pyproject.toml` (PEP 621, dependency groups and Poetry), `requirements*.txt` | each direct dependency the commit adds or moves to another version, compared with `HEAD`; removing one needs nothing |
| a lockfile (`go.sum`, `package-lock.json`, `yarn.lock`, `pnpm-lock.yaml`, `bun.lock`, `Cargo.lock`, `poetry.lock`, `uv.lock`, `Pipfile.lock`, `composer.lock`, `Gemfile.lock`, …) | nothing when its manifest in the same directory is staged in the same commit and changes a dependency there, which is checked on its own (or the manifest has an approved record of its content); otherwise, as when it changes alone or beside an edit of the manifest that changes no dependency, a record of its exact content |
| a manifest AgentReady does not read (`Gemfile`, `Pipfile`, `pom.xml`, `build.gradle`, `*.csproj`, …) or one that does not parse | a record of its exact content |

A dependency is covered by an entry in `deps.preapproved` (`name`, or `name@version` for one version only) or by an
approved `request dependency`. Versions are compared as the manifest writes them, without a leading `v`, `=`, `^` or
`~`. Filing a request for a dependency that is already covered is refused (`AR-E0962`), and so is a licence that is
not on `deps.licences` (`AR-E0919`). Adding names to `deps.preapproved` or licences to `deps.licences` weakens the
policy, so it needs an approved `request policy`. Concluding a merge is not checked again: the branch was checked
when it committed the change.

```sh
agentready request dependency --name github.com/google/uuid --version v1.6.0 --licence BSD-3-Clause --reason "stable ids for exports"
agentready request dependency --file package-lock.json --licence MIT --reason "npm audit fix updated the lockfile"
```

## Commands

| Command | Who | Exit codes |
|---|---|---|
| `request delete-file\|delete-branch\|delete-tag\|command --reason … [--task T]`, `request waiver --gate G [--task T\|--feature F] --reason …`, `request scope <pattern>… [--feature F] --reason …` (or `scope request …`), `request dependency (--name N --version V \| --file F) --licence L --reason …` | implementer or reviewer session | 0, 2 (missing argument), 3 (path not allowed), 1 (protected branch), 9 (no such file or ref) |
| `request policy --reason …` | anyone, also a human without a session | 0, 1 (`AR-E0937`: nothing is weaker) |
| `request list [--status S]`, `request show <RQ>` | anyone | 0 |
| `request run <RQ>` | the implementer session | 0, 5 pending, 1 denied, expired, cancelled or already used, 7 the repository no longer matches |
| `request cancel <RQ> [--note …]` | implementer or reviewer session | 0, 7 when it has already run or ended |
| `approve <RQ>`, `deny <RQ> --note …` | the human, in their own terminal | 0, 5 refused by the human channel |

With profile `sandbox` and channel `auto`, a request of any kind except `policy` is approved automatically and the
card carries the `SANDBOX` banner. A `policy` request is always decided by a human at a terminal, whatever
`approval.channels` says.

## The approved policy

The policy is the part of `config.yaml` that guards the work: the profile, the protected branches, the gates named
by a gate profile (command, parser, report, coverage, environment variables, isolation, paths and inputs), the gate
profiles (task, feature, merge, phase and release), the attempt, round and repeat limits, budgets, approval settings, required review lenses and security
globs, the minimum plan completeness, scope, deps, guard and Definition-of-Done settings, the merge mode
(`git.merge.mode`), the `checks` settings once a gate in a profile runs a repository check, and the commit rules of
`git.commit` (identity, size, signing) once one is set. Everything else may change freely.

At every changing command AgentReady compares the policy of `config.yaml` with the approved one:

- **Equal**: nothing happens.
- **No approved policy yet**: the first changing command after `init` adopts `config.yaml` (`policy.adopted`). Set up
  the gates right after `init` and the setup needs no request.
- **Stricter or equal in every respect**: adopted at once (`policy.tightened`). Adding a gate to a profile, lowering
  a limit or raising a coverage floor are tightening.
- **Weaker in any respect**: every changing command exits 1 with `AR-E0930`, which lists each weakening, until a
  `policy` request for exactly this configuration is approved. The next changing command then adopts it
  (`policy.approved`) and uses the request up. Reading commands keep working.

Weaker means: removing a gate from a profile, changing a gate's command, parser or report, adding, removing or
changing one of its `env` variables, switching off its `isolated` run, lowering or switching off its coverage floor
or reading its coverage from another file or format, raising a limit or a budget (or removing it), loosening the
budget mode, the approval settings, the review lenses or model diversity, the plan completeness, scope, deps or
guard settings, switching `git.merge.mode` from `local` to `pr`, removing a protected branch, a placeholder pattern
or the new-skip check, or selecting a weaker profile (`sandbox` < `lazy` < `guarded` < `phase-gated`).

The approved policy is kept in `state/policy.json`, and its SHA-256 hash in the worklog. A record that no longer
matches its hash is refused; `agentready doctor` reports it with the way back (`git -C <vault> log --
state/policy.json`). Changing `config.yaml` after a policy request invalidates the request: the approval covers only
the configuration the card showed.

## The emergency stop

```sh
agentready stop --reason "tests are deleting data"
```

writes `state/STOP` and records the stop. From then on every changing command exits 1 with `AR-E0107` and the
reason. What still runs: `status`, `resume --check`, `context`, `log`, `report`, `doctor` without `--fix`, every
other reading command, and `stop --clear`. A `state/STOP` file written by hand counts as a stop too.

Only the human clears it, in their own terminal:

```sh
agentready stop --clear
```

Outside the human channel (no terminal, an agent marker, a wrong code) the clear exits 5.

## Choices made where the design left room

- **Where adoption starts.** `init` does not adopt the policy, so the gates proposed by detection can be adjusted
  before the first changing command. From then on, weakening needs a request.
- **A human weakening the policy** files `request policy` too (no session needed) and approves it: two commands, and
  the decision is in the worklog like any other.
- **A gate's command counts as policy.** Replacing `go test ./...` with `true` would pass every gate, so any change
  to a profiled gate's command, parser or report needs approval.
- **The policy check runs after the approval sweep and before the command**, so an approved policy request adopted
  by a command is used up in the same worklog transaction.
- **Commands exempt from the policy check**: `init`, `request policy|list|show|cancel`, `approve`, `deny`, `stop`,
  `key rotate`, `doctor`, `state rebuild`, `hooks install`, `hooks repair`, `uninstall` and `vault import`, and what
  the git hooks record (a commit linked to its task, a blocked commit), so that a weaker configuration can always be
  approved, stopped or repaired and never hides what happened in the repository.
- **The checkpoint an interrupted command writes before refusing** arrives with recovery.
